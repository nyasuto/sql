package storage

import "fmt"

// B-Tree node types
const (
	NodeLeaf     uint8 = 1
	NodeInternal uint8 = 2
)

// NoPage is the sentinel value for "no page" (used in next-leaf pointers, etc.)
const NoPage uint32 = 0xFFFFFFFF

// Common header layout (shared by all nodes):
//
//	Byte  0:     node type (uint8)
//	Bytes 1-4:   parent page (uint32), 0 = no parent (root)
//	Bytes 5-8:   num cells (uint32)
const (
	NodeTypeOffset   = 0
	NodeTypeSize     = 1
	ParentPageOffset = 1
	ParentPageSize   = 4
	NumCellsOffset   = 5
	NumCellsSize     = 4
	CommonHeaderSize = NodeTypeSize + ParentPageSize + NumCellsSize // 9 bytes
)

// Leaf node layout:
//
//	Bytes 0-8:   common header
//	Bytes 9-12:  next leaf page (uint32), 0 = no next leaf
//	Bytes 13+:   cells: [key(uint32) + rowSize(uint16) + rowData...]
const (
	LeafNextLeafOffset = CommonHeaderSize // 9
	LeafNextLeafSize   = 4
	LeafHeaderSize     = CommonHeaderSize + LeafNextLeafSize // 13
)

// Internal node layout:
//
//	Bytes 0-8:   common header
//	Bytes 9-12:  right child page (uint32)
//	Bytes 13+:   cells: [child page(uint32) + key(uint32)]
const (
	InternalRightChildOffset = CommonHeaderSize // 9
	InternalRightChildSize   = 4
	InternalHeaderSize       = CommonHeaderSize + InternalRightChildSize // 13
	InternalCellSize         = 4 + 4                                     // child(4) + key(4)
)

// MaxLeafCells is the approximate max cells in a leaf before splitting.
// We reserve space for the header and split when we can't fit more.
// Actual limit depends on row size, so we check dynamically.

// MaxInternalCells is the max cells in an internal node.
var MaxInternalCells = (PageSize - InternalHeaderSize) / InternalCellSize

// --- Node accessors ---

func GetNodeType(page []byte) uint8 {
	return page[NodeTypeOffset]
}

func SetNodeType(page []byte, nodeType uint8) {
	page[NodeTypeOffset] = nodeType
}

func GetParentPage(page []byte) uint32 {
	return ReadUint32(page, ParentPageOffset)
}

func SetParentPage(page []byte, parentPage uint32) {
	WriteUint32(page, ParentPageOffset, parentPage)
}

func GetNumCells(page []byte) uint32 {
	return ReadUint32(page, NumCellsOffset)
}

func SetNumCells(page []byte, n uint32) {
	WriteUint32(page, NumCellsOffset, n)
}

// IsRootNode checks if this node has no parent (parent == 0 and is the actual root).
// We use a separate flag approach: root's parent is set to its own page number.
// Actually, simpler: we'll track root page in the Table struct.

// --- Leaf node accessors ---

func GetLeafNextLeaf(page []byte) uint32 {
	return ReadUint32(page, LeafNextLeafOffset)
}

func SetLeafNextLeaf(page []byte, nextPage uint32) {
	WriteUint32(page, LeafNextLeafOffset, nextPage)
}

// leafCellOffset returns the byte offset of the start of cell at index i.
// Leaf cells are variable-size, so we walk from the beginning.
func leafCellOffset(page []byte, cellIndex uint32) int {
	offset := LeafHeaderSize
	for i := uint32(0); i < cellIndex; i++ {
		// key(4) + rowSize(2) + rowData(rowSize)
		rowSize := int(ReadUint16(page, offset+4))
		offset += 4 + 2 + rowSize
	}
	return offset
}

// LeafCellOffsets computes byte offsets for all cells in one O(n) pass.
// Returns n+1 entries: offsets[i] = start of cell i, offsets[n] = total used bytes.
func LeafCellOffsets(page []byte, numCells uint32) []int {
	offsets := make([]int, numCells+1)
	offset := LeafHeaderSize
	for i := uint32(0); i < numCells; i++ {
		offsets[i] = offset
		rowSize := int(ReadUint16(page, offset+4))
		offset += 4 + 2 + rowSize
	}
	offsets[numCells] = offset
	return offsets
}

// LeafCellKey returns the key of the cell at index i.
func LeafCellKey(page []byte, cellIndex uint32) uint32 {
	offset := leafCellOffset(page, cellIndex)
	return ReadUint32(page, offset)
}

// LeafCellValue returns the row data (without key prefix) of the cell at index i.
func LeafCellValue(page []byte, cellIndex uint32) []byte {
	offset := leafCellOffset(page, cellIndex)
	rowSize := int(ReadUint16(page, offset+4))
	return page[offset+6 : offset+6+rowSize]
}

// LeafCellTotalSize returns the total byte size of cell at index i.
func LeafCellTotalSize(page []byte, cellIndex uint32) int {
	offset := leafCellOffset(page, cellIndex)
	rowSize := int(ReadUint16(page, offset+4))
	return 4 + 2 + rowSize // key + rowSize header + rowData
}

// InitLeafNode initializes a page as an empty leaf node.
func InitLeafNode(page []byte) {
	SetNodeType(page, NodeLeaf)
	SetParentPage(page, 0)
	SetNumCells(page, 0)
	SetLeafNextLeaf(page, NoPage)
}

// InsertLeafCell inserts a key+row into a leaf node at the correct sorted position.
// Returns false if the page is full and needs splitting.
func InsertLeafCell(page []byte, key uint32, rowData []byte) bool {
	cellSize := 4 + 2 + len(rowData) // key + rowSize + data
	numCells := GetNumCells(page)
	offsets := LeafCellOffsets(page, numCells)
	used := offsets[numCells]
	if used+cellSize > PageSize {
		return false // needs split
	}

	// Find insertion point (sorted by key) using precomputed offsets
	insertIdx := uint32(0)
	for insertIdx < numCells && ReadUint32(page, offsets[insertIdx]) < key {
		insertIdx++
	}

	// Shift cells right to make room
	if insertIdx < numCells {
		srcOffset := offsets[insertIdx]
		shiftLen := used - srcOffset
		copy(page[srcOffset+cellSize:], page[srcOffset:srcOffset+shiftLen])
	}

	// Write the new cell
	offset := offsets[insertIdx]
	WriteUint32(page, offset, key)
	WriteUint16(page, offset+4, uint16(len(rowData)))
	copy(page[offset+6:], rowData)

	SetNumCells(page, numCells+1)
	return true
}

// leafAppendCell appends a cell at the given byte offset without searching for
// the insertion point. Used during splits where cells are written in order.
// Returns the offset after the written cell.
func leafAppendCell(page []byte, offset int, key uint32, rowData []byte) int {
	WriteUint32(page, offset, key)
	WriteUint16(page, offset+4, uint16(len(rowData)))
	copy(page[offset+6:], rowData)
	n := GetNumCells(page)
	SetNumCells(page, n+1)
	return offset + 4 + 2 + len(rowData)
}

// --- Internal node accessors ---

func GetInternalRightChild(page []byte) uint32 {
	return ReadUint32(page, InternalRightChildOffset)
}

func SetInternalRightChild(page []byte, childPage uint32) {
	WriteUint32(page, InternalRightChildOffset, childPage)
}

func internalCellOffset(cellIndex uint32) int {
	return InternalHeaderSize + int(cellIndex)*InternalCellSize
}

func InternalCellChild(page []byte, cellIndex uint32) uint32 {
	offset := internalCellOffset(cellIndex)
	return ReadUint32(page, offset)
}

func InternalCellKey(page []byte, cellIndex uint32) uint32 {
	offset := internalCellOffset(cellIndex)
	return ReadUint32(page, offset+4)
}

func SetInternalCell(page []byte, cellIndex uint32, childPage, key uint32) {
	offset := internalCellOffset(cellIndex)
	WriteUint32(page, offset, childPage)
	WriteUint32(page, offset+4, key)
}

func InitInternalNode(page []byte) {
	SetNodeType(page, NodeInternal)
	SetParentPage(page, 0)
	SetNumCells(page, 0)
	SetInternalRightChild(page, 0)
}

// InsertInternalCell inserts a (child, key) pair into an internal node at the sorted position.
func InsertInternalCell(page []byte, childPage, key uint32) error {
	numCells := GetNumCells(page)
	if int(numCells) >= MaxInternalCells {
		return fmt.Errorf("internal node is full")
	}

	// Find insertion point
	insertIdx := uint32(0)
	for insertIdx < numCells && InternalCellKey(page, insertIdx) < key {
		insertIdx++
	}

	// Shift cells right
	for i := numCells; i > insertIdx; i-- {
		srcOffset := internalCellOffset(i - 1)
		dstOffset := internalCellOffset(i)
		copy(page[dstOffset:dstOffset+InternalCellSize], page[srcOffset:srcOffset+InternalCellSize])
	}

	SetInternalCell(page, insertIdx, childPage, key)
	SetNumCells(page, numCells+1)
	return nil
}

// FindChildForKey returns the child page number that should contain the given key.
func FindChildForKey(page []byte, key uint32) uint32 {
	numCells := GetNumCells(page)
	for i := uint32(0); i < numCells; i++ {
		if key <= InternalCellKey(page, i) {
			return InternalCellChild(page, i)
		}
	}
	return GetInternalRightChild(page)
}

// DeleteLeafCell removes the cell at the given index from a leaf node by shifting
// subsequent cells left and decrementing the cell count.
func DeleteLeafCell(page []byte, cellIndex uint32) {
	numCells := GetNumCells(page)
	if cellIndex >= numCells {
		return
	}

	offsets := LeafCellOffsets(page, numCells)
	cellStart := offsets[cellIndex]
	cellEnd := offsets[cellIndex+1]
	cellSize := cellEnd - cellStart
	endOffset := offsets[numCells]

	// Shift everything after the deleted cell left
	copy(page[cellStart:], page[cellEnd:endOffset])

	// Zero out the freed space at the end
	for i := endOffset - cellSize; i < endOffset; i++ {
		page[i] = 0
	}

	SetNumCells(page, numCells-1)
}

// GetMaxKey returns the maximum key stored in a node.
func GetMaxKey(page []byte) uint32 {
	numCells := GetNumCells(page)
	if numCells == 0 {
		return 0
	}
	switch GetNodeType(page) {
	case NodeLeaf:
		offsets := LeafCellOffsets(page, numCells)
		return ReadUint32(page, offsets[numCells-1])
	case NodeInternal:
		return InternalCellKey(page, numCells-1)
	default:
		return 0
	}
}
