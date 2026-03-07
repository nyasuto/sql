package storage

import (
	"fmt"
)

// Row format:
//   For each column:
//     INTEGER: 4 bytes (int32)
//     TEXT:    2 bytes length + N bytes data

const (
	ColumnTypeInt  = "INTEGER"
	ColumnTypeText = "TEXT"
)

// Schema defines a table's structure.
type Schema struct {
	TableName  string
	Columns    []ColumnSchema
	PrimaryKey int // index of primary key column, -1 if none
}

// ColumnSchema defines a single column.
type ColumnSchema struct {
	Name string
	Type string // "INTEGER" or "TEXT"
}

// Row represents a single row of data.
type Row struct {
	Values []Value
}

// Value represents a column value.
type Value struct {
	Type   string
	IntVal int32
	StrVal string
	IsNull bool
}

// Table manages data storage for a single table using a B-Tree.
type Table struct {
	Schema    *Schema
	Pager     *Pager
	RootPage  uint32
	NumRows   uint32
	NextRowID uint32 // auto-increment row ID when no primary key
}

// SerializeRow writes a row into the buffer.
// Returns the number of bytes written.
func SerializeRow(schema *Schema, row *Row, buf []byte) (int, error) {
	if len(row.Values) != len(schema.Columns) {
		return 0, fmt.Errorf("row has %d values, expected %d columns", len(row.Values), len(schema.Columns))
	}

	offset := 0
	for i, col := range schema.Columns {
		val := row.Values[i]
		switch col.Type {
		case ColumnTypeInt:
			if offset+4 > len(buf) {
				return 0, fmt.Errorf("buffer overflow serializing INTEGER")
			}
			WriteUint32(buf, offset, uint32(val.IntVal))
			offset += 4
		case ColumnTypeText:
			strBytes := []byte(val.StrVal)
			if offset+2+len(strBytes) > len(buf) {
				return 0, fmt.Errorf("buffer overflow serializing TEXT")
			}
			WriteUint16(buf, offset, uint16(len(strBytes)))
			offset += 2
			copy(buf[offset:], strBytes)
			offset += len(strBytes)
		default:
			return 0, fmt.Errorf("unknown column type: %s", col.Type)
		}
	}
	return offset, nil
}

// DeserializeRow reads a row from the buffer.
// Returns the row and the number of bytes consumed.
func DeserializeRow(schema *Schema, buf []byte) (*Row, int, error) {
	row := &Row{Values: make([]Value, len(schema.Columns))}
	offset := 0

	for i, col := range schema.Columns {
		switch col.Type {
		case ColumnTypeInt:
			if offset+4 > len(buf) {
				return nil, 0, fmt.Errorf("buffer underflow reading INTEGER")
			}
			val := int32(ReadUint32(buf, offset))
			row.Values[i] = Value{Type: ColumnTypeInt, IntVal: val}
			offset += 4
		case ColumnTypeText:
			if offset+2 > len(buf) {
				return nil, 0, fmt.Errorf("buffer underflow reading TEXT length")
			}
			strLen := int(ReadUint16(buf, offset))
			offset += 2
			if offset+strLen > len(buf) {
				return nil, 0, fmt.Errorf("buffer underflow reading TEXT data")
			}
			str := string(buf[offset : offset+strLen])
			row.Values[i] = Value{Type: ColumnTypeText, StrVal: str}
			offset += strLen
		default:
			return nil, 0, fmt.Errorf("unknown column type: %s", col.Type)
		}
	}
	return row, offset, nil
}

// InitTable initializes a new table with an empty leaf node as root.
func InitTable(schema *Schema, pager *Pager, rootPage uint32) (*Table, error) {
	page, err := pager.GetPage(rootPage)
	if err != nil {
		return nil, err
	}
	InitLeafNode(page)

	return &Table{
		Schema:    schema,
		Pager:     pager,
		RootPage:  rootPage,
		NextRowID: 1,
	}, nil
}

// getKey extracts the key for a row (primary key value, or auto-increment rowid).
func (t *Table) getKey(row *Row) uint32 {
	if t.Schema.PrimaryKey >= 0 {
		return uint32(row.Values[t.Schema.PrimaryKey].IntVal)
	}
	key := t.NextRowID
	t.NextRowID++
	return key
}

// InsertRow adds a row to the table's B-Tree.
func (t *Table) InsertRow(row *Row) error {
	buf := make([]byte, PageSize)
	rowSize, err := SerializeRow(t.Schema, row, buf)
	if err != nil {
		return err
	}
	rowData := buf[:rowSize]

	key := t.getKey(row)

	// Find the leaf node where this key belongs
	leafPageNum := t.findLeaf(key)

	leafPage, err := t.Pager.GetPage(leafPageNum)
	if err != nil {
		return err
	}

	// Check for duplicate key
	numCells := GetNumCells(leafPage)
	for i := uint32(0); i < numCells; i++ {
		if LeafCellKey(leafPage, i) == key {
			return fmt.Errorf("duplicate key: %d", key)
		}
	}

	// Try to insert into the leaf
	if InsertLeafCell(leafPage, key, rowData) {
		t.NumRows++
		return nil
	}

	// Leaf is full, need to split
	if err := t.splitAndInsert(leafPageNum, key, rowData); err != nil {
		return err
	}
	t.NumRows++
	return nil
}

// findLeaf traverses the B-Tree from root to find the leaf node for a key.
func (t *Table) findLeaf(key uint32) uint32 {
	pageNum := t.RootPage
	for {
		page, err := t.Pager.GetPage(pageNum)
		if err != nil {
			return pageNum
		}
		if GetNodeType(page) == NodeLeaf {
			return pageNum
		}
		pageNum = FindChildForKey(page, key)
	}
}

// splitAndInsert splits a full leaf and inserts the key+rowData.
func (t *Table) splitAndInsert(oldPageNum uint32, key uint32, rowData []byte) error {
	oldPage, err := t.Pager.GetPage(oldPageNum)
	if err != nil {
		return err
	}

	// Allocate a new page for the right half
	newPageNum := t.Pager.NumPages()
	newPage, err := t.Pager.GetPage(newPageNum)
	if err != nil {
		return err
	}
	InitLeafNode(newPage)

	// Collect all existing cells + the new one, sorted by key
	oldNumCells := GetNumCells(oldPage)
	type cell struct {
		key     uint32
		rowData []byte
	}
	cells := make([]cell, 0, oldNumCells+1)

	for i := uint32(0); i < oldNumCells; i++ {
		cells = append(cells, cell{
			key:     LeafCellKey(oldPage, i),
			rowData: append([]byte(nil), LeafCellValue(oldPage, i)...),
		})
	}

	// Insert the new cell in sorted order
	inserted := false
	sorted := make([]cell, 0, len(cells)+1)
	for _, c := range cells {
		if !inserted && key < c.key {
			sorted = append(sorted, cell{key: key, rowData: rowData})
			inserted = true
		}
		sorted = append(sorted, c)
	}
	if !inserted {
		sorted = append(sorted, cell{key: key, rowData: rowData})
	}

	// Split point: left gets roughly half
	splitPoint := uint32(len(sorted)) / 2

	// Re-initialize old page as leaf
	InitLeafNode(oldPage)
	for i := uint32(0); i < splitPoint; i++ {
		InsertLeafCell(oldPage, sorted[i].key, sorted[i].rowData)
	}

	// Fill new page
	for i := splitPoint; i < uint32(len(sorted)); i++ {
		InsertLeafCell(newPage, sorted[i].key, sorted[i].rowData)
	}

	// Maintain next-leaf pointers
	SetLeafNextLeaf(newPage, GetLeafNextLeaf(oldPage))
	SetLeafNextLeaf(oldPage, newPageNum)

	// The max key of the left (old) node becomes the separator key
	separatorKey := GetMaxKey(oldPage)

	// Update the parent
	if oldPageNum == t.RootPage {
		return t.createNewRoot(oldPageNum, newPageNum, separatorKey)
	}

	return t.insertIntoParent(oldPageNum, newPageNum, separatorKey)
}

// createNewRoot creates a new root internal node when the original root splits.
func (t *Table) createNewRoot(leftPageNum, rightPageNum uint32, separatorKey uint32) error {
	// Allocate a new page for the left child (copy old root content there)
	newLeftPageNum := t.Pager.NumPages()
	newLeftPage, err := t.Pager.GetPage(newLeftPageNum)
	if err != nil {
		return err
	}

	oldRootPage, err := t.Pager.GetPage(leftPageNum)
	if err != nil {
		return err
	}

	// Copy old root to the new left page
	copy(newLeftPage, oldRootPage)
	SetParentPage(newLeftPage, leftPageNum)

	// Update parent of right child
	rightPage, err := t.Pager.GetPage(rightPageNum)
	if err != nil {
		return err
	}
	SetParentPage(rightPage, leftPageNum)

	// Convert the old root page into an internal node
	InitInternalNode(oldRootPage)
	if err := InsertInternalCell(oldRootPage, newLeftPageNum, separatorKey); err != nil {
		return err
	}
	SetInternalRightChild(oldRootPage, rightPageNum)

	// Update parent pointers for children of the copied left node (if it's internal)
	if GetNodeType(newLeftPage) == NodeInternal {
		if err := t.updateChildrenParent(newLeftPageNum); err != nil {
			return err
		}
	}

	return nil
}

// insertIntoParent inserts a new child pointer into the parent internal node.
func (t *Table) insertIntoParent(leftPageNum, rightPageNum uint32, separatorKey uint32) error {
	leftPage, err := t.Pager.GetPage(leftPageNum)
	if err != nil {
		return err
	}

	parentPageNum := GetParentPage(leftPage)
	parentPage, err := t.Pager.GetPage(parentPageNum)
	if err != nil {
		return err
	}

	// Set parent for the new right child
	rightPage, err := t.Pager.GetPage(rightPageNum)
	if err != nil {
		return err
	}
	SetParentPage(rightPage, parentPageNum)

	// Find the old right child of the parent that was leftPageNum
	// and update accordingly
	numCells := GetNumCells(parentPage)

	// If leftPageNum was the right child, the new separator goes in as a cell,
	// and rightPageNum becomes the new right child.
	if GetInternalRightChild(parentPage) == leftPageNum {
		if err := InsertInternalCell(parentPage, leftPageNum, separatorKey); err != nil {
			// Parent is full - need to split internal node (simplified: error for now)
			return fmt.Errorf("internal node split not yet implemented")
		}
		SetInternalRightChild(parentPage, rightPageNum)
		return nil
	}

	// Otherwise, find the cell pointing to leftPageNum and update
	for i := uint32(0); i < numCells; i++ {
		if InternalCellChild(parentPage, i) == leftPageNum {
			// Insert new cell for the right child after this position
			oldKey := InternalCellKey(parentPage, i)
			// Update this cell's key to the separator
			SetInternalCell(parentPage, i, leftPageNum, separatorKey)
			_ = oldKey
			if err := InsertInternalCell(parentPage, rightPageNum, oldKey); err != nil {
				return fmt.Errorf("internal node split not yet implemented")
			}
			// Actually, the logic is: left keeps its position with new separator key,
			// and we insert right child with the old key that was the boundary.
			// Let me fix: the cell for left gets separatorKey, and we insert
			// (rightPageNum, oldKey) which then gets sorted into place.
			return nil
		}
	}

	return fmt.Errorf("could not find child %d in parent %d", leftPageNum, parentPageNum)
}

// updateChildrenParent updates the parent pointer for all children of an internal node.
func (t *Table) updateChildrenParent(pageNum uint32) error {
	page, err := t.Pager.GetPage(pageNum)
	if err != nil {
		return err
	}

	numCells := GetNumCells(page)
	for i := uint32(0); i < numCells; i++ {
		childNum := InternalCellChild(page, i)
		childPage, err := t.Pager.GetPage(childNum)
		if err != nil {
			return err
		}
		SetParentPage(childPage, pageNum)
	}

	rightChild := GetInternalRightChild(page)
	if rightChild != 0 {
		childPage, err := t.Pager.GetPage(rightChild)
		if err != nil {
			return err
		}
		SetParentPage(childPage, pageNum)
	}

	return nil
}

// ScanRows reads all rows from the table by traversing leaf nodes.
func (t *Table) ScanRows() ([]*Row, error) {
	var rows []*Row

	// Find the leftmost leaf
	pageNum := t.RootPage
	for {
		page, err := t.Pager.GetPage(pageNum)
		if err != nil {
			return nil, err
		}
		if GetNodeType(page) == NodeLeaf {
			break
		}
		// Go to the leftmost child
		if GetNumCells(page) > 0 {
			pageNum = InternalCellChild(page, 0)
		} else {
			pageNum = GetInternalRightChild(page)
		}
	}

	// Traverse leaf nodes using next-leaf pointers
	for pageNum != NoPage {
		page, err := t.Pager.GetPage(pageNum)
		if err != nil {
			return nil, err
		}

		numCells := GetNumCells(page)
		for i := uint32(0); i < numCells; i++ {
			rowData := LeafCellValue(page, i)
			row, _, err := DeserializeRow(t.Schema, rowData)
			if err != nil {
				return nil, fmt.Errorf("deserialize row on page %d cell %d: %w", pageNum, i, err)
			}
			rows = append(rows, row)
		}

		pageNum = GetLeafNextLeaf(page)
	}

	return rows, nil
}

// FindRowByKey searches for a row with the given key using B-Tree traversal.
func (t *Table) FindRowByKey(key uint32) (*Row, error) {
	leafPageNum := t.findLeaf(key)
	page, err := t.Pager.GetPage(leafPageNum)
	if err != nil {
		return nil, err
	}

	numCells := GetNumCells(page)
	for i := uint32(0); i < numCells; i++ {
		if LeafCellKey(page, i) == key {
			rowData := LeafCellValue(page, i)
			row, _, err := DeserializeRow(t.Schema, rowData)
			if err != nil {
				return nil, err
			}
			return row, nil
		}
	}

	return nil, fmt.Errorf("key %d not found", key)
}
