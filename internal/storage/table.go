package storage

import (
	"fmt"
)

// Page layout for data pages:
//   Offset 0-1: numRows (uint16)
//   Offset 2-3: freeOffset (uint16) - next free byte for row data
//   Offset 4+:  row data (packed sequentially)
//
// Row format:
//   For each column:
//     INTEGER: 4 bytes (int32)
//     TEXT:    2 bytes length + N bytes data

const (
	PageHeaderSize = 4
	MaxRowsPerPage = 512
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

// Table manages data storage for a single table.
type Table struct {
	Schema   *Schema
	Pager    *Pager
	RootPage uint32
	NumRows  uint32
}

// SerializeRow writes a row into the page at the given offset.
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

// DeserializeRow reads a row from the buffer at the given offset.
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

// InsertRow adds a row to the table's data pages.
func (t *Table) InsertRow(row *Row) error {
	// Serialize the row to a temporary buffer
	buf := make([]byte, PageSize)
	rowSize, err := SerializeRow(t.Schema, row, buf)
	if err != nil {
		return err
	}

	// Store 2 bytes for row size prefix + row data
	totalSize := 2 + rowSize

	// Find a page with enough space, or allocate a new one
	pageNum := t.RootPage
	for {
		page, err := t.Pager.GetPage(pageNum)
		if err != nil {
			return err
		}

		numRows := ReadUint16(page, 0)
		freeOffset := ReadUint16(page, 2)
		if freeOffset == 0 {
			freeOffset = PageHeaderSize
		}

		if int(freeOffset)+totalSize <= PageSize {
			// Write row size prefix
			WriteUint16(page, int(freeOffset), uint16(rowSize))
			// Write row data
			copy(page[int(freeOffset)+2:], buf[:rowSize])
			// Update header
			WriteUint16(page, 0, numRows+1)
			WriteUint16(page, 2, freeOffset+uint16(totalSize))
			t.NumRows++
			return nil
		}

		// Page is full, try next page
		nextPage := pageNum + 1
		if nextPage >= MaxPages {
			return fmt.Errorf("table is full: maximum pages reached")
		}
		pageNum = nextPage
	}
}

// ScanRows reads all rows from the table.
func (t *Table) ScanRows() ([]*Row, error) {
	var rows []*Row

	for pageNum := t.RootPage; pageNum < t.Pager.NumPages(); pageNum++ {
		page, err := t.Pager.GetPage(pageNum)
		if err != nil {
			return nil, err
		}

		numRows := ReadUint16(page, 0)
		if numRows == 0 {
			continue
		}

		offset := PageHeaderSize
		for i := uint16(0); i < numRows; i++ {
			rowSize := int(ReadUint16(page, offset))
			offset += 2

			row, _, err := DeserializeRow(t.Schema, page[offset:offset+rowSize])
			if err != nil {
				return nil, fmt.Errorf("deserialize row %d on page %d: %w", i, pageNum, err)
			}
			rows = append(rows, row)
			offset += rowSize
		}
	}

	return rows, nil
}
