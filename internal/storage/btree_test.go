package storage

import (
	"fmt"
	"testing"
)

func TestLeafNodeInit(t *testing.T) {
	page := make([]byte, PageSize)
	InitLeafNode(page)

	if GetNodeType(page) != NodeLeaf {
		t.Fatalf("expected NodeLeaf, got %d", GetNodeType(page))
	}
	if GetNumCells(page) != 0 {
		t.Fatalf("expected 0 cells, got %d", GetNumCells(page))
	}
	if GetLeafNextLeaf(page) != NoPage {
		t.Fatalf("expected NoPage, got %d", GetLeafNextLeaf(page))
	}
}

func TestInternalNodeInit(t *testing.T) {
	page := make([]byte, PageSize)
	InitInternalNode(page)

	if GetNodeType(page) != NodeInternal {
		t.Fatalf("expected NodeInternal, got %d", GetNodeType(page))
	}
	if GetNumCells(page) != 0 {
		t.Fatalf("expected 0 cells, got %d", GetNumCells(page))
	}
}

func TestLeafInsertAndRead(t *testing.T) {
	page := make([]byte, PageSize)
	InitLeafNode(page)

	// Insert keys in order
	for i := uint32(1); i <= 5; i++ {
		data := []byte(fmt.Sprintf("row%d", i))
		if !InsertLeafCell(page, i, data) {
			t.Fatalf("failed to insert key %d", i)
		}
	}

	if GetNumCells(page) != 5 {
		t.Fatalf("expected 5 cells, got %d", GetNumCells(page))
	}

	// Verify keys are in order
	for i := uint32(0); i < 5; i++ {
		key := LeafCellKey(page, i)
		if key != i+1 {
			t.Errorf("cell %d: expected key %d, got %d", i, i+1, key)
		}
		val := LeafCellValue(page, i)
		expected := fmt.Sprintf("row%d", i+1)
		if string(val) != expected {
			t.Errorf("cell %d: expected %q, got %q", i, expected, string(val))
		}
	}
}

func TestLeafInsertSorted(t *testing.T) {
	page := make([]byte, PageSize)
	InitLeafNode(page)

	// Insert keys out of order
	InsertLeafCell(page, 5, []byte("e"))
	InsertLeafCell(page, 1, []byte("a"))
	InsertLeafCell(page, 3, []byte("c"))
	InsertLeafCell(page, 2, []byte("b"))
	InsertLeafCell(page, 4, []byte("d"))

	// Verify sorted order
	for i := uint32(0); i < 5; i++ {
		if LeafCellKey(page, i) != i+1 {
			t.Errorf("cell %d: expected key %d, got %d", i, i+1, LeafCellKey(page, i))
		}
	}
}

func TestInternalNodeInsertAndFind(t *testing.T) {
	page := make([]byte, PageSize)
	InitInternalNode(page)

	// child0 has keys <= 10, child1 has keys <= 20, rightChild has keys > 20
	if err := InsertInternalCell(page, 100, 10); err != nil { // child page 100, key 10
		t.Fatal(err)
	}
	if err := InsertInternalCell(page, 200, 20); err != nil { // child page 200, key 20
		t.Fatal(err)
	}
	SetInternalRightChild(page, 300)

	// Test FindChildForKey
	tests := []struct {
		key      uint32
		expected uint32
	}{
		{5, 100},  // <= 10 -> child 100
		{10, 100}, // <= 10 -> child 100
		{15, 200}, // <= 20 -> child 200
		{20, 200}, // <= 20 -> child 200
		{25, 300}, // > 20 -> right child 300
	}

	for _, tt := range tests {
		got := FindChildForKey(page, tt.key)
		if got != tt.expected {
			t.Errorf("FindChildForKey(%d): expected page %d, got %d", tt.key, tt.expected, got)
		}
	}
}

func TestBTreeSplitLeaf(t *testing.T) {
	pager := NewMemoryPager()
	schema := &Schema{
		TableName:  "items",
		PrimaryKey: 0,
		Columns: []ColumnSchema{
			{Name: "id", Type: ColumnTypeInt},
			{Name: "data", Type: ColumnTypeText},
		},
	}

	table, err := InitTable(schema, pager, 0)
	if err != nil {
		t.Fatalf("InitTable: %v", err)
	}

	// Insert enough rows to trigger a leaf split.
	// Each row: id(4 bytes) + data length(2 bytes) + data(~50 bytes) = ~56 bytes
	// Leaf cell: key(4) + rowSize(2) + row(~56) = ~62 bytes
	// Page(4096) - header(13) = 4083 bytes / ~62 bytes = ~65 rows per leaf
	numRows := 200
	for i := 1; i <= numRows; i++ {
		row := &Row{
			Values: []Value{
				{Type: ColumnTypeInt, IntVal: int32(i)},
				{Type: ColumnTypeText, StrVal: fmt.Sprintf("data-%03d-padding-to-make-it-bigger", i)},
			},
		}
		if err := table.InsertRow(row); err != nil {
			t.Fatalf("InsertRow %d: %v", i, err)
		}
	}

	if table.NumRows != uint32(numRows) {
		t.Fatalf("expected %d rows, got %d", numRows, table.NumRows)
	}

	// Verify the root is now an internal node (split happened)
	rootPage, err := pager.GetPage(0)
	if err != nil {
		t.Fatal(err)
	}
	if GetNodeType(rootPage) != NodeInternal {
		t.Fatal("expected root to be internal node after splits")
	}

	// Scan all rows and verify order and count
	rows, err := table.ScanRows()
	if err != nil {
		t.Fatalf("ScanRows: %v", err)
	}
	if len(rows) != numRows {
		t.Fatalf("expected %d rows, got %d", numRows, len(rows))
	}

	// Verify rows are in order by primary key
	for i, row := range rows {
		expected := int32(i + 1)
		if row.Values[0].IntVal != expected {
			t.Errorf("row %d: expected id %d, got %d", i, expected, row.Values[0].IntVal)
		}
	}
}

func TestBTreeFindByKey(t *testing.T) {
	pager := NewMemoryPager()
	schema := &Schema{
		TableName:  "items",
		PrimaryKey: 0,
		Columns: []ColumnSchema{
			{Name: "id", Type: ColumnTypeInt},
			{Name: "name", Type: ColumnTypeText},
		},
	}

	table, err := InitTable(schema, pager, 0)
	if err != nil {
		t.Fatal(err)
	}

	for i := 1; i <= 100; i++ {
		row := &Row{
			Values: []Value{
				{Type: ColumnTypeInt, IntVal: int32(i)},
				{Type: ColumnTypeText, StrVal: fmt.Sprintf("item-%d", i)},
			},
		}
		if err := table.InsertRow(row); err != nil {
			t.Fatalf("InsertRow %d: %v", i, err)
		}
	}

	// Find specific keys
	for _, key := range []uint32{1, 50, 100} {
		row, err := table.FindRowByKey(key)
		if err != nil {
			t.Fatalf("FindRowByKey(%d): %v", key, err)
		}
		expected := fmt.Sprintf("item-%d", key)
		if row.Values[1].StrVal != expected {
			t.Errorf("FindRowByKey(%d): expected %q, got %q", key, expected, row.Values[1].StrVal)
		}
	}

	// Non-existent key
	_, err = table.FindRowByKey(999)
	if err == nil {
		t.Fatal("expected error for non-existent key")
	}
}

func TestBTreeDuplicateKey(t *testing.T) {
	pager := NewMemoryPager()
	schema := &Schema{
		TableName:  "items",
		PrimaryKey: 0,
		Columns: []ColumnSchema{
			{Name: "id", Type: ColumnTypeInt},
		},
	}

	table, err := InitTable(schema, pager, 0)
	if err != nil {
		t.Fatal(err)
	}

	row := &Row{Values: []Value{{Type: ColumnTypeInt, IntVal: 1}}}
	if err := table.InsertRow(row); err != nil {
		t.Fatal(err)
	}

	// Duplicate should fail
	row2 := &Row{Values: []Value{{Type: ColumnTypeInt, IntVal: 1}}}
	if err := table.InsertRow(row2); err == nil {
		t.Fatal("expected error for duplicate key")
	}
}

func TestBTreeInternalNodeSplit(t *testing.T) {
	pager := NewMemoryPager()
	schema := &Schema{
		TableName:  "large",
		PrimaryKey: 0,
		Columns: []ColumnSchema{
			{Name: "id", Type: ColumnTypeInt},
			{Name: "data", Type: ColumnTypeText},
		},
	}

	table, err := InitTable(schema, pager, 0)
	if err != nil {
		t.Fatalf("InitTable: %v", err)
	}

	// Insert 100,000 rows to trigger internal node splits
	numRows := 100000
	for i := 1; i <= numRows; i++ {
		row := &Row{
			Values: []Value{
				{Type: ColumnTypeInt, IntVal: int32(i)},
				{Type: ColumnTypeText, StrVal: fmt.Sprintf("row-%06d", i)},
			},
		}
		if err := table.InsertRow(row); err != nil {
			t.Fatalf("InsertRow %d: %v", i, err)
		}
	}

	if table.NumRows != uint32(numRows) {
		t.Fatalf("expected %d rows, got %d", numRows, table.NumRows)
	}

	// Verify root is internal
	rootPage, err := pager.GetPage(0)
	if err != nil {
		t.Fatal(err)
	}
	if GetNodeType(rootPage) != NodeInternal {
		t.Fatal("expected root to be internal node")
	}

	// Scan all rows and verify order and count
	rows, err := table.ScanRows()
	if err != nil {
		t.Fatalf("ScanRows: %v", err)
	}
	if len(rows) != numRows {
		t.Fatalf("expected %d rows, got %d", numRows, len(rows))
	}

	for i, row := range rows {
		expected := int32(i + 1)
		if row.Values[0].IntVal != expected {
			t.Errorf("row %d: expected id %d, got %d", i, expected, row.Values[0].IntVal)
			break
		}
	}

	// Verify key lookup works
	for _, key := range []uint32{1, 50000, 100000} {
		row, err := table.FindRowByKey(key)
		if err != nil {
			t.Fatalf("FindRowByKey(%d): %v", key, err)
		}
		expected := fmt.Sprintf("row-%06d", key)
		if row.Values[1].StrVal != expected {
			t.Errorf("FindRowByKey(%d): expected %q, got %q", key, expected, row.Values[1].StrVal)
		}
	}
}

func TestScanRowsInRange(t *testing.T) {
	pager := NewMemoryPager()
	schema := &Schema{
		TableName:  "items",
		PrimaryKey: 0,
		Columns: []ColumnSchema{
			{Name: "id", Type: ColumnTypeInt},
			{Name: "name", Type: ColumnTypeText},
		},
	}

	table, err := InitTable(schema, pager, 0)
	if err != nil {
		t.Fatal(err)
	}

	// Insert 500 rows (triggers leaf splits)
	for i := 1; i <= 500; i++ {
		row := &Row{
			Values: []Value{
				{Type: ColumnTypeInt, IntVal: int32(i)},
				{Type: ColumnTypeText, StrVal: fmt.Sprintf("item-%d", i)},
			},
		}
		if err := table.InsertRow(row); err != nil {
			t.Fatalf("InsertRow %d: %v", i, err)
		}
	}

	t.Run("range within data", func(t *testing.T) {
		rows, err := table.ScanRowsInRange(100, 200)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 101 {
			t.Fatalf("expected 101 rows, got %d", len(rows))
		}
		// Verify boundaries
		if rows[0].Values[0].IntVal != 100 {
			t.Errorf("first row: expected id 100, got %d", rows[0].Values[0].IntVal)
		}
		if rows[100].Values[0].IntVal != 200 {
			t.Errorf("last row: expected id 200, got %d", rows[100].Values[0].IntVal)
		}
	})

	t.Run("boundary values", func(t *testing.T) {
		rows, err := table.ScanRowsInRange(1, 1)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 {
			t.Fatalf("expected 1 row, got %d", len(rows))
		}
		if rows[0].Values[0].IntVal != 1 {
			t.Errorf("expected id 1, got %d", rows[0].Values[0].IntVal)
		}
	})

	t.Run("empty result", func(t *testing.T) {
		rows, err := table.ScanRowsInRange(600, 700)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 0 {
			t.Fatalf("expected 0 rows, got %d", len(rows))
		}
	})

	t.Run("all rows", func(t *testing.T) {
		rows, err := table.ScanRowsInRange(1, 500)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 500 {
			t.Fatalf("expected 500 rows, got %d", len(rows))
		}
	})

	t.Run("sorted order", func(t *testing.T) {
		rows, err := table.ScanRowsInRange(50, 60)
		if err != nil {
			t.Fatal(err)
		}
		for i, row := range rows {
			expected := int32(50 + i)
			if row.Values[0].IntVal != expected {
				t.Errorf("row %d: expected id %d, got %d", i, expected, row.Values[0].IntVal)
			}
		}
	})
}

func TestGetMaxKey(t *testing.T) {
	page := make([]byte, PageSize)
	InitLeafNode(page)

	InsertLeafCell(page, 10, []byte("a"))
	InsertLeafCell(page, 20, []byte("b"))
	InsertLeafCell(page, 30, []byte("c"))

	if GetMaxKey(page) != 30 {
		t.Errorf("expected max key 30, got %d", GetMaxKey(page))
	}
}
