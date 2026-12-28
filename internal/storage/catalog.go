package storage

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// Catalog page (page 0) format:
//
//	Bytes 0-3:   magic number (0x53514C43 = "SQLC")
//	Bytes 4-7:   number of tables (uint32)
//	Bytes 8-11:  number of pages when the catalog was written (uint32). Not
//	             read any more, but older versions allocate from here.
//	Bytes 12+:   table entries (variable length)
//
// Table entry format:
//
//	Bytes 0-3:   root page number (uint32)
//	Bytes 4-7:   next row ID (uint32)
//	Bytes 8-9:   primary key index (int16, -1 = none)
//	Bytes 10-11: number of columns (uint16)
//	Bytes 12-13: table name length (uint16)
//	Bytes 14+:   table name (variable)
//	For each column:
//	  2 bytes: column name length (uint16)
//	  N bytes: column name
//	  1 byte:  column type (0 = INTEGER, 1 = TEXT)

const (
	CatalogPage  uint32 = 0
	CatalogMagic uint32 = 0x53514C43 // "SQLC"

	catalogMagicOffset  = 0
	catalogNumTablesOff = 4
	catalogEntriesOff   = 12

	catalogEntrySize = 14 // without the names and columns
)

// CatalogEntry holds the metadata for a single table in the catalog.
type CatalogEntry struct {
	Schema    *Schema
	RootPage  uint32
	NextRowID uint32
}

// ErrNotDatabase is returned when a file does not start with a catalog.
var ErrNotDatabase = errors.New("file is not a sqldb database")

// SerializeCatalog writes the table catalog to page 0. After an error the page
// is unchanged.
func SerializeCatalog(page []byte, entries []*CatalogEntry, nextPage uint32) error {
	le := binary.LittleEndian
	data := make([]byte, 0, PageSize)
	data = le.AppendUint32(data, CatalogMagic)
	data = le.AppendUint32(data, uint32(len(entries)))
	data = le.AppendUint32(data, nextPage)

	for _, e := range entries {
		data = le.AppendUint32(data, e.RootPage)
		data = le.AppendUint32(data, e.NextRowID)
		data = le.AppendUint16(data, uint16(int16(e.Schema.PrimaryKey)))
		data = le.AppendUint16(data, uint16(len(e.Schema.Columns)))
		data = le.AppendUint16(data, uint16(len(e.Schema.TableName)))
		data = append(data, e.Schema.TableName...)

		for _, col := range e.Schema.Columns {
			data = le.AppendUint16(data, uint16(len(col.Name)))
			data = append(data, col.Name...)
			switch col.Type {
			case ColumnTypeInt:
				data = append(data, 0)
			case ColumnTypeText:
				data = append(data, 1)
			default:
				return fmt.Errorf("unknown column type: %s", col.Type)
			}
		}
	}

	if len(data) > PageSize {
		return fmt.Errorf("too many tables or columns: their definitions take %d bytes, maximum is %d", len(data), PageSize)
	}
	clear(page)
	copy(page, data)
	return nil
}

// DeserializeCatalog reads the table catalog from page 0.
func DeserializeCatalog(page []byte) ([]*CatalogEntry, error) {
	if ReadUint32(page, catalogMagicOffset) != CatalogMagic {
		return nil, ErrNotDatabase
	}

	numTables := ReadUint32(page, catalogNumTablesOff)

	var entries []*CatalogEntry // numTables is not trusted with an allocation
	offset := catalogEntriesOff

	for i := uint32(0); i < numTables; i++ {
		if offset+catalogEntrySize > PageSize {
			return nil, fmt.Errorf("catalog corrupt: unexpected end of data")
		}

		rootPage := ReadUint32(page, offset)
		offset += 4

		nextRowID := ReadUint32(page, offset)
		offset += 4

		pkIndex := int16(ReadUint16(page, offset))
		offset += 2

		numCols := ReadUint16(page, offset)
		offset += 2

		if int(pkIndex) < -1 || int(pkIndex) >= int(numCols) {
			return nil, fmt.Errorf("catalog corrupt: primary key is column %d of %d", pkIndex, numCols)
		}

		// Table name
		nameLen := int(ReadUint16(page, offset))
		offset += 2
		if offset+nameLen > PageSize {
			return nil, fmt.Errorf("catalog corrupt: table name overflow")
		}
		tableName := string(page[offset : offset+nameLen])
		offset += nameLen

		// Columns
		columns := make([]ColumnSchema, numCols)
		for j := uint16(0); j < numCols; j++ {
			if offset+2 > PageSize {
				return nil, fmt.Errorf("catalog corrupt: column overflow")
			}
			colNameLen := int(ReadUint16(page, offset))
			offset += 2
			if offset+colNameLen+1 > PageSize {
				return nil, fmt.Errorf("catalog corrupt: column name overflow")
			}
			colName := string(page[offset : offset+colNameLen])
			offset += colNameLen

			var colType string
			switch page[offset] {
			case 0:
				colType = ColumnTypeInt
			case 1:
				colType = ColumnTypeText
			default:
				return nil, fmt.Errorf("catalog corrupt: unknown column type %d", page[offset])
			}
			offset++

			columns[j] = ColumnSchema{Name: colName, Type: colType}
		}

		entries = append(entries, &CatalogEntry{
			Schema: &Schema{
				TableName:  tableName,
				Columns:    columns,
				PrimaryKey: int(pkIndex),
			},
			RootPage:  rootPage,
			NextRowID: nextRowID,
		})
	}

	return entries, nil
}
