package storage

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestMemoryPager(t *testing.T) {
	p := NewMemoryPager()
	if p.NumPages() != 0 {
		t.Fatalf("expected 0 pages, got %d", p.NumPages())
	}

	_, page, err := p.AllocatePage()
	if err != nil {
		t.Fatalf("AllocatePage: %v", err)
	}
	if len(page) != PageSize {
		t.Fatalf("expected page size %d, got %d", PageSize, len(page))
	}
	if p.NumPages() != 1 {
		t.Fatalf("expected 1 page after AllocatePage, got %d", p.NumPages())
	}

	// Write and read back
	copy(page, []byte("hello"))
	page2, err := p.GetPage(0)
	if err != nil {
		t.Fatalf("GetPage(0) again: %v", err)
	}
	if string(page2[:5]) != "hello" {
		t.Fatalf("expected 'hello', got %q", string(page2[:5]))
	}
}

// allocateCatalog adds page 0, which must start like a catalog for the file to
// be opened again.
func allocateCatalog(t *testing.T, p *Pager) []byte {
	t.Helper()
	_, page, err := p.AllocatePage()
	if err != nil {
		t.Fatal(err)
	}
	WriteUint32(page, catalogMagicOffset, CatalogMagic)
	return page
}

func TestFilePager(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.db")

	// Create and write
	p, err := OpenPager(path)
	if err != nil {
		t.Fatalf("OpenPager: %v", err)
	}

	page := allocateCatalog(t, p)
	copy(page[4:], []byte("testdata"))

	if err := p.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Verify file size
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if fi.Size() != PageSize {
		t.Fatalf("expected file size %d, got %d", PageSize, fi.Size())
	}

	// Reopen and read back
	p2, err := OpenPager(path)
	if err != nil {
		t.Fatalf("OpenPager (reopen): %v", err)
	}
	defer func() { _ = p2.Close() }()

	page2, err := p2.GetPage(0)
	if err != nil {
		t.Fatalf("GetPage(0) after reopen: %v", err)
	}
	if string(page2[4:12]) != "testdata" {
		t.Fatalf("expected 'testdata', got %q", string(page2[4:12]))
	}
}

func TestPagerMaxPages(t *testing.T) {
	p := NewMemoryPager()
	for range MaxPages {
		if _, _, err := p.AllocatePage(); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := p.AllocatePage(); !errors.Is(err, ErrFull) {
		t.Errorf("err = %v, want ErrFull", err)
	}
	if _, err := p.GetPage(MaxPages); err == nil {
		t.Error("expected error for a page that does not exist")
	}
}

func TestSerializeDeserializeRow(t *testing.T) {
	schema := &Schema{
		TableName: "users",
		Columns: []ColumnSchema{
			{Name: "id", Type: ColumnTypeInt},
			{Name: "name", Type: ColumnTypeText},
			{Name: "age", Type: ColumnTypeInt},
		},
	}

	row := &Row{
		Values: []Value{
			{Type: ColumnTypeInt, IntVal: 42},
			{Type: ColumnTypeText, StrVal: "Alice"},
			{Type: ColumnTypeInt, IntVal: 30},
		},
	}

	buf := make([]byte, 256)
	n, err := SerializeRow(schema, row, buf)
	if err != nil {
		t.Fatalf("SerializeRow: %v", err)
	}

	row2, n2, err := DeserializeRow(schema, buf[:n])
	if err != nil {
		t.Fatalf("DeserializeRow: %v", err)
	}
	if n != n2 {
		t.Fatalf("byte count mismatch: serialized %d, deserialized %d", n, n2)
	}

	if row2.Values[0].IntVal != 42 {
		t.Errorf("id: expected 42, got %d", row2.Values[0].IntVal)
	}
	if row2.Values[1].StrVal != "Alice" {
		t.Errorf("name: expected Alice, got %s", row2.Values[1].StrVal)
	}
	if row2.Values[2].IntVal != 30 {
		t.Errorf("age: expected 30, got %d", row2.Values[2].IntVal)
	}
}

func TestTableInsertAndScan(t *testing.T) {
	pager := NewMemoryPager()
	schema := &Schema{
		TableName:  "users",
		PrimaryKey: 0,
		Columns: []ColumnSchema{
			{Name: "id", Type: ColumnTypeInt},
			{Name: "name", Type: ColumnTypeText},
		},
	}

	table, err := InitTable(schema, pager)
	if err != nil {
		t.Fatalf("InitTable: %v", err)
	}

	// Insert rows
	for i := int32(1); i <= 5; i++ {
		row := &Row{
			Values: []Value{
				{Type: ColumnTypeInt, IntVal: i},
				{Type: ColumnTypeText, StrVal: "user" + string(rune('0'+i))},
			},
		}
		if err := table.InsertRow(row); err != nil {
			t.Fatalf("InsertRow %d: %v", i, err)
		}
	}

	if table.NumRows != 5 {
		t.Fatalf("expected 5 rows, got %d", table.NumRows)
	}

	// Scan back
	rows, err := table.ScanRows()
	if err != nil {
		t.Fatalf("ScanRows: %v", err)
	}
	if len(rows) != 5 {
		t.Fatalf("expected 5 rows, got %d", len(rows))
	}

	if rows[0].Values[0].IntVal != 1 {
		t.Errorf("first row id: expected 1, got %d", rows[0].Values[0].IntVal)
	}
	if rows[4].Values[0].IntVal != 5 {
		t.Errorf("last row id: expected 5, got %d", rows[4].Values[0].IntVal)
	}
}
