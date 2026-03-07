package storage

import (
	"fmt"
)

// Catalog page (page 0) format:
//
//	Bytes 0-3:   magic number (0x53514C43 = "SQLC")
//	Bytes 4-7:   number of tables (uint32)
//	Bytes 8-11:  next page number (uint32) — global page allocator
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
	catalogNextPageOff  = 8
	catalogEntriesOff   = 12
)

// CatalogEntry holds the metadata for a single table in the catalog.
type CatalogEntry struct {
	Schema    *Schema
	RootPage  uint32
	NextRowID uint32
}

// SerializeCatalog writes the table catalog to page 0.
func SerializeCatalog(page []byte, entries []*CatalogEntry, nextPage uint32) error {
	// Clear the page
	for i := range page {
		page[i] = 0
	}

	WriteUint32(page, catalogMagicOffset, CatalogMagic)
	WriteUint32(page, catalogNumTablesOff, uint32(len(entries)))
	WriteUint32(page, catalogNextPageOff, nextPage)

	offset := catalogEntriesOff
	for _, e := range entries {
		// Root page
		if offset+4 > PageSize {
			return fmt.Errorf("catalog overflow: too many tables")
		}
		WriteUint32(page, offset, e.RootPage)
		offset += 4

		// Next row ID
		WriteUint32(page, offset, e.NextRowID)
		offset += 4

		// Primary key index (as int16)
		WriteUint16(page, offset, uint16(int16(e.Schema.PrimaryKey)))
		offset += 2

		// Number of columns
		numCols := uint16(len(e.Schema.Columns))
		WriteUint16(page, offset, numCols)
		offset += 2

		// Table name
		nameBytes := []byte(e.Schema.TableName)
		WriteUint16(page, offset, uint16(len(nameBytes)))
		offset += 2
		if offset+len(nameBytes) > PageSize {
			return fmt.Errorf("catalog overflow: table name too long")
		}
		copy(page[offset:], nameBytes)
		offset += len(nameBytes)

		// Columns
		for _, col := range e.Schema.Columns {
			colNameBytes := []byte(col.Name)
			if offset+2+len(colNameBytes)+1 > PageSize {
				return fmt.Errorf("catalog overflow: column definition too long")
			}
			WriteUint16(page, offset, uint16(len(colNameBytes)))
			offset += 2
			copy(page[offset:], colNameBytes)
			offset += len(colNameBytes)

			// Column type: 0 = INTEGER, 1 = TEXT
			switch col.Type {
			case ColumnTypeInt:
				page[offset] = 0
			case ColumnTypeText:
				page[offset] = 1
			default:
				return fmt.Errorf("unknown column type: %s", col.Type)
			}
			offset++
		}
	}

	return nil
}

// DeserializeCatalog reads the table catalog from page 0.
// Returns nil entries and nextPage=1 if the page has no valid catalog.
func DeserializeCatalog(page []byte) ([]*CatalogEntry, uint32, error) {
	magic := ReadUint32(page, catalogMagicOffset)
	if magic != CatalogMagic {
		return nil, 1, nil // No catalog yet
	}

	numTables := ReadUint32(page, catalogNumTablesOff)
	nextPage := ReadUint32(page, catalogNextPageOff)

	entries := make([]*CatalogEntry, 0, numTables)
	offset := catalogEntriesOff

	for i := uint32(0); i < numTables; i++ {
		if offset+12 > PageSize {
			return nil, 0, fmt.Errorf("catalog corrupt: unexpected end of data")
		}

		rootPage := ReadUint32(page, offset)
		offset += 4

		nextRowID := ReadUint32(page, offset)
		offset += 4

		pkIndex := int16(ReadUint16(page, offset))
		offset += 2

		numCols := ReadUint16(page, offset)
		offset += 2

		// Table name
		nameLen := int(ReadUint16(page, offset))
		offset += 2
		if offset+nameLen > PageSize {
			return nil, 0, fmt.Errorf("catalog corrupt: table name overflow")
		}
		tableName := string(page[offset : offset+nameLen])
		offset += nameLen

		// Columns
		columns := make([]ColumnSchema, numCols)
		for j := uint16(0); j < numCols; j++ {
			if offset+2 > PageSize {
				return nil, 0, fmt.Errorf("catalog corrupt: column overflow")
			}
			colNameLen := int(ReadUint16(page, offset))
			offset += 2
			if offset+colNameLen+1 > PageSize {
				return nil, 0, fmt.Errorf("catalog corrupt: column name overflow")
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
				return nil, 0, fmt.Errorf("catalog corrupt: unknown column type %d", page[offset])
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

	return entries, nextPage, nil
}
