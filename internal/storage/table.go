package storage

import (
	"errors"
	"fmt"
	"slices"
	"sync"
)

// Row format:
//   For each column:
//     INTEGER: 4 bytes (int32)
//     TEXT:    2 bytes length + N bytes data

const (
	ColumnTypeInt  = "INTEGER"
	ColumnTypeText = "TEXT"
)

// ErrKeyNotFound tells a missing row from a failure to read.
var ErrKeyNotFound = errors.New("key not found")

// ErrDuplicateKey is returned when a row with the same key exists.
var ErrDuplicateKey = errors.New("duplicate key")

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
	Key    uint32 // B-Tree key, set when the row is read from a table
}

// Value represents a column value.
type Value struct {
	Type   string
	IntVal int32
	StrVal string
	IsNull bool
}

// leafCellHeaderSize is the size of the key and row size stored before a row.
const leafCellHeaderSize = 4 + 2

// MaxRowSize is the largest serialized row that fits in one page.
const MaxRowSize = PageSize - LeafHeaderSize - leafCellHeaderSize

// serializePool reuses buffers for row serialization in InsertRow.
var serializePool = sync.Pool{
	New: func() any { b := make([]byte, PageSize); return &b },
}

// splitBufPool reuses page-sized buffers for leaf split operations.
var splitBufPool = sync.Pool{
	New: func() any { b := make([]byte, PageSize); return &b },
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
		// Write null flag byte: 1 = NULL, 0 = not NULL
		if offset+1 > len(buf) {
			return 0, fmt.Errorf("buffer overflow serializing null flag")
		}
		if val.IsNull {
			buf[offset] = 1
			offset++
			continue
		}
		buf[offset] = 0
		offset++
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
		// Read null flag byte
		if offset+1 > len(buf) {
			return nil, 0, fmt.Errorf("buffer underflow reading null flag")
		}
		if buf[offset] == 1 {
			row.Values[i] = Value{Type: col.Type, IsNull: true}
			offset++
			continue
		}
		offset++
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

// InitTable creates a new table with an empty leaf node as root.
func InitTable(schema *Schema, pager *Pager) (*Table, error) {
	rootPage, page, err := pager.AllocatePage()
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

// RestoreNextRowID sets NextRowID to follow the largest key in the table.
// The catalog does not record the value on every insert.
func (t *Table) RestoreNextRowID() error {
	rows, err := t.ScanRows()
	if err != nil {
		return err
	}
	t.NextRowID = 1
	if len(rows) > 0 {
		t.NextRowID = rows[len(rows)-1].Key + 1
	}
	return nil
}

// InsertRow adds a row to the table's B-Tree.
func (t *Table) InsertRow(row *Row) error {
	if err := t.checkRow(row); err != nil {
		return err
	}
	return t.insertRow(t.getKey(row), row)
}

// ReplaceRow replaces the row stored under key. In a table without a primary
// key the row keeps its key, and so its position.
func (t *Table) ReplaceRow(key uint32, row *Row) error {
	// Check everything about the new row before the old one is deleted.
	if err := t.checkRow(row); err != nil {
		return err
	}
	newKey := key
	if t.Schema.PrimaryKey >= 0 {
		newKey = t.getKey(row)
	}
	if newKey != key {
		if _, err := t.FindRowByKey(newKey); err == nil {
			return fmt.Errorf("%w: %d", ErrDuplicateKey, int32(newKey))
		} else if !errors.Is(err, ErrKeyNotFound) {
			return err
		}
	}
	if err := t.DeleteRowByKey(key); err != nil {
		return err
	}
	return t.insertRow(newKey, row)
}

// checkRow reports why a row cannot be stored in the table.
func (t *Table) checkRow(row *Row) error {
	if len(row.Values) != len(t.Schema.Columns) {
		return fmt.Errorf("row has %d values, expected %d columns", len(row.Values), len(t.Schema.Columns))
	}
	if pk := t.Schema.PrimaryKey; pk >= 0 && row.Values[pk].IsNull {
		return fmt.Errorf("primary key %q cannot be NULL", t.Schema.Columns[pk].Name)
	}
	size := 0
	for i, col := range t.Schema.Columns {
		size++ // NULL flag
		switch {
		case row.Values[i].IsNull:
		case col.Type == ColumnTypeInt:
			size += 4
		default:
			size += 2 + len(row.Values[i].StrVal)
		}
	}
	if size > MaxRowSize {
		return fmt.Errorf("row too large: %d bytes, maximum is %d", size, MaxRowSize)
	}
	return nil
}

// insertRow stores a row that has passed checkRow.
func (t *Table) insertRow(key uint32, row *Row) error {
	bufPtr := serializePool.Get().(*[]byte)
	buf := *bufPtr
	rowSize, err := SerializeRow(t.Schema, row, buf)
	if err != nil {
		serializePool.Put(bufPtr)
		return err
	}
	rowData := buf[:rowSize]

	// Find the leaf node where this key belongs
	leafPageNum := t.findLeaf(key)

	leafPage, err := t.Pager.GetPage(leafPageNum)
	if err != nil {
		serializePool.Put(bufPtr)
		return err
	}

	// Check for duplicate key with linear walk (no allocation, early exit)
	numCells := GetNumCells(leafPage)
	offset := LeafHeaderSize
	for i := uint32(0); i < numCells; i++ {
		cellKey := ReadUint32(leafPage, offset)
		if cellKey == key {
			serializePool.Put(bufPtr)
			return fmt.Errorf("%w: %d", ErrDuplicateKey, int32(key))
		}
		if cellKey > key {
			break
		}
		rs := int(ReadUint16(leafPage, offset+4))
		offset += 4 + 2 + rs
	}

	// Try to insert into the leaf
	if InsertLeafCell(leafPage, key, rowData) {
		serializePool.Put(bufPtr)
		t.NumRows++
		return nil
	}

	// Leaf is full, need to split
	if err := t.splitAndInsert(leafPageNum, key, rowData); err != nil {
		serializePool.Put(bufPtr)
		return err
	}
	serializePool.Put(bufPtr)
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

// chooseSplit returns how many of the cells go to the left page so that both
// pages fit, staying as close to an even split as possible. sizes are the cell
// sizes in key order. It returns false if no split into two pages fits.
func chooseSplit(sizes []int) (int, bool) {
	const capacity = PageSize - LeafHeaderSize
	total := 0
	for _, size := range sizes {
		total += size
	}

	best, found := 0, false
	middle := len(sizes) / 2
	left := 0
	for i := 1; i < len(sizes); i++ {
		left += sizes[i-1]
		if left > capacity || total-left > capacity {
			continue
		}
		if !found || abs(i-middle) < abs(best-middle) {
			best, found = i, true
		}
	}
	return best, found
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// splitAndInsert splits a full leaf and inserts the key+rowData.
// Uses a temp buffer and direct byte copies to avoid per-cell allocations.
func (t *Table) splitAndInsert(oldPageNum uint32, key uint32, rowData []byte) error {
	oldPage, err := t.Pager.GetPage(oldPageNum)
	if err != nil {
		return err
	}

	// Allocate a new page for the right half
	newPageNum, newPage, err := t.Pager.AllocatePage()
	if err != nil {
		return err
	}
	InitLeafNode(newPage)

	oldNumCells := GetNumCells(oldPage)
	totalCells := oldNumCells + 1

	// Save pointers before re-initializing the old page
	oldParent := GetParentPage(oldPage)
	oldNextLeaf := GetLeafNextLeaf(oldPage)

	// Copy old page to temp buffer so we can read cells after re-init
	tmpBufPtr := splitBufPool.Get().(*[]byte)
	tmpBuf := *tmpBufPtr
	copy(tmpBuf, oldPage)

	// Precompute offsets on the temp buffer
	offsets := LeafCellOffsets(tmpBuf, oldNumCells)

	// Find insertion point for the new cell in sorted order
	insertIdx := uint32(0)
	for insertIdx < oldNumCells && ReadUint32(tmpBuf, offsets[insertIdx]) < key {
		insertIdx++
	}

	sizes := make([]int, 0, totalCells)
	for i := uint32(0); i < oldNumCells; i++ {
		sizes = append(sizes, offsets[i+1]-offsets[i])
	}
	split, ok := chooseSplit(slices.Insert(sizes, int(insertIdx), leafCellHeaderSize+len(rowData)))
	if !ok {
		// The new row is so large that it needs a page of its own between its
		// neighbours. Split the existing cells around it, then insert again.
		split = int(insertIdx)
		totalCells = oldNumCells
		insertIdx = totalCells // not placed in this pass
	}
	splitPoint := uint32(split)

	// Re-initialize old page as leaf
	InitLeafNode(oldPage)
	SetParentPage(oldPage, oldParent)

	// Distribute cells directly to target pages using leafAppendCell
	leftOffset := LeafHeaderSize
	rightOffset := LeafHeaderSize

	for logicalIdx := uint32(0); logicalIdx < totalCells; logicalIdx++ {
		var cellKey uint32
		var cellData []byte

		if logicalIdx == insertIdx {
			cellKey = key
			cellData = rowData
		} else {
			physIdx := logicalIdx
			if logicalIdx > insertIdx {
				physIdx = logicalIdx - 1
			}
			cellKey = ReadUint32(tmpBuf, offsets[physIdx])
			rs := int(ReadUint16(tmpBuf, offsets[physIdx]+4))
			cellData = tmpBuf[offsets[physIdx]+6 : offsets[physIdx]+6+rs]
		}

		if logicalIdx < splitPoint {
			leftOffset = leafAppendCell(oldPage, leftOffset, cellKey, cellData)
		} else {
			rightOffset = leafAppendCell(newPage, rightOffset, cellKey, cellData)
		}
	}

	splitBufPool.Put(tmpBufPtr)

	// Maintain next-leaf pointers
	SetLeafNextLeaf(newPage, oldNextLeaf)
	SetLeafNextLeaf(oldPage, newPageNum)

	// The max key of the left (old) node becomes the separator key
	separatorKey := GetMaxKey(oldPage)

	// Update the parent
	if oldPageNum == t.RootPage {
		err = t.createNewRoot(oldPageNum, newPageNum, separatorKey)
	} else {
		err = t.insertIntoParent(oldPageNum, newPageNum, separatorKey)
	}
	if err != nil || ok {
		return err
	}

	// The key is larger than the separator, so it belongs at the start of the
	// new page. It either fits there or can be split off in front.
	if InsertLeafCell(newPage, key, rowData) {
		return nil
	}
	return t.splitAndInsert(newPageNum, key, rowData)
}

// createNewRoot creates a new root internal node when the original root splits.
func (t *Table) createNewRoot(leftPageNum, rightPageNum uint32, separatorKey uint32) error {
	// Allocate a new page for the left child (copy old root content there)
	newLeftPageNum, newLeftPage, err := t.Pager.AllocatePage()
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
// If the parent is full, it splits the internal node and recurses upward.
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

	// Build the complete list of (child, key) entries for the parent after insertion
	type icell struct {
		child uint32
		key   uint32
	}

	numCells := GetNumCells(parentPage)
	entries := make([]icell, 0, numCells+2)
	var finalRightChild uint32

	if GetInternalRightChild(parentPage) == leftPageNum {
		// Left was the right child: add existing cells, then (left, separator)
		for i := uint32(0); i < numCells; i++ {
			entries = append(entries, icell{InternalCellChild(parentPage, i), InternalCellKey(parentPage, i)})
		}
		entries = append(entries, icell{leftPageNum, separatorKey})
		finalRightChild = rightPageNum
	} else {
		// Left was a cell child: replace cell[i] with two entries
		for i := uint32(0); i < numCells; i++ {
			child := InternalCellChild(parentPage, i)
			key := InternalCellKey(parentPage, i)
			if child == leftPageNum {
				entries = append(entries, icell{leftPageNum, separatorKey})
				entries = append(entries, icell{rightPageNum, key})
			} else {
				entries = append(entries, icell{child, key})
			}
		}
		finalRightChild = GetInternalRightChild(parentPage)
	}

	if len(entries) <= MaxInternalCells {
		// Fits in the parent node - rebuild it
		oldParent := GetParentPage(parentPage)
		InitInternalNode(parentPage)
		SetParentPage(parentPage, oldParent)
		for _, e := range entries {
			_ = InsertInternalCell(parentPage, e.child, e.key)
		}
		SetInternalRightChild(parentPage, finalRightChild)
		return nil
	}

	// Parent is full - split the internal node
	splitIdx := len(entries) / 2
	medianKey := entries[splitIdx].key
	medianChild := entries[splitIdx].child

	newPageNum, newPage, err := t.Pager.AllocatePage()
	if err != nil {
		return err
	}

	// Left half stays in old page
	oldParent := GetParentPage(parentPage)
	InitInternalNode(parentPage)
	SetParentPage(parentPage, oldParent)
	for i := 0; i < splitIdx; i++ {
		_ = InsertInternalCell(parentPage, entries[i].child, entries[i].key)
	}
	SetInternalRightChild(parentPage, medianChild)

	// Right half goes to new page
	InitInternalNode(newPage)
	for i := splitIdx + 1; i < len(entries); i++ {
		_ = InsertInternalCell(newPage, entries[i].child, entries[i].key)
	}
	SetInternalRightChild(newPage, finalRightChild)

	// Update children's parent pointers for both nodes
	if err := t.updateChildrenParent(parentPageNum); err != nil {
		return err
	}
	if err := t.updateChildrenParent(newPageNum); err != nil {
		return err
	}

	// Propagate median key upward
	if parentPageNum == t.RootPage {
		return t.createNewRoot(parentPageNum, newPageNum, medianKey)
	}
	return t.insertIntoParent(parentPageNum, newPageNum, medianKey)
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
		offsets := LeafCellOffsets(page, numCells)
		for i := uint32(0); i < numCells; i++ {
			rs := int(ReadUint16(page, offsets[i]+4))
			rowData := page[offsets[i]+6 : offsets[i]+6+rs]
			row, _, err := DeserializeRow(t.Schema, rowData)
			if err != nil {
				return nil, fmt.Errorf("deserialize row on page %d cell %d: %w", pageNum, i, err)
			}
			row.Key = ReadUint32(page, offsets[i])
			rows = append(rows, row)
		}

		pageNum = GetLeafNextLeaf(page)
	}

	return rows, nil
}

// ScanRowsInRange returns all rows with keys in [minKey, maxKey] (inclusive).
// Uses findLeaf to locate the starting leaf, then scans forward via next-leaf pointers.
func (t *Table) ScanRowsInRange(minKey, maxKey uint32) ([]*Row, error) {
	var rows []*Row

	// Find the leaf that would contain minKey
	pageNum := t.findLeaf(minKey)

	for pageNum != NoPage {
		page, err := t.Pager.GetPage(pageNum)
		if err != nil {
			return nil, err
		}

		numCells := GetNumCells(page)
		offset := LeafHeaderSize
		for i := uint32(0); i < numCells; i++ {
			cellKey := ReadUint32(page, offset)
			if cellKey > maxKey {
				return rows, nil
			}
			rowStart := offset + leafCellHeaderSize
			offset = rowStart + int(ReadUint16(page, offset+4))
			if cellKey >= minKey {
				rowData := page[rowStart:offset]
				row, _, err := DeserializeRow(t.Schema, rowData)
				if err != nil {
					return nil, fmt.Errorf("deserialize row on page %d cell %d: %w", pageNum, i, err)
				}
				row.Key = cellKey
				rows = append(rows, row)
			}
		}

		pageNum = GetLeafNextLeaf(page)
	}

	return rows, nil
}

// FindRowByKey searches for a row with the given key using B-Tree traversal.
// It returns ErrKeyNotFound if there is none.
// Uses a single linear walk with early exit (no allocation).
func (t *Table) FindRowByKey(key uint32) (*Row, error) {
	leafPageNum := t.findLeaf(key)
	page, err := t.Pager.GetPage(leafPageNum)
	if err != nil {
		return nil, err
	}

	numCells := GetNumCells(page)
	offset := LeafHeaderSize
	for i := uint32(0); i < numCells; i++ {
		cellKey := ReadUint32(page, offset)
		rs := int(ReadUint16(page, offset+4))
		if cellKey == key {
			rowData := page[offset+6 : offset+6+rs]
			row, _, err := DeserializeRow(t.Schema, rowData)
			if err != nil {
				return nil, err
			}
			row.Key = key
			return row, nil
		}
		if cellKey > key {
			break
		}
		offset += 4 + 2 + rs
	}

	return nil, fmt.Errorf("%w: %d", ErrKeyNotFound, key)
}

// DeleteRowByKey removes a row with the given key from the B-Tree.
// It returns ErrKeyNotFound if there is none.
// Uses a single linear walk with early exit (no allocation).
func (t *Table) DeleteRowByKey(key uint32) error {
	leafPageNum := t.findLeaf(key)
	page, err := t.Pager.GetPage(leafPageNum)
	if err != nil {
		return err
	}

	numCells := GetNumCells(page)
	offset := LeafHeaderSize
	for i := uint32(0); i < numCells; i++ {
		cellKey := ReadUint32(page, offset)
		if cellKey == key {
			DeleteLeafCell(page, i)
			t.NumRows--
			return nil
		}
		if cellKey > key {
			break
		}
		rs := int(ReadUint16(page, offset+4))
		offset += 4 + 2 + rs
	}

	return fmt.Errorf("%w: %d", ErrKeyNotFound, key)
}
