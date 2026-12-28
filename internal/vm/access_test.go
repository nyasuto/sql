package vm

import (
	"testing"

	"github.com/nyasuto/sql/internal/compiler"
	"github.com/nyasuto/sql/internal/storage"
)

// TestPrimaryKeyRange checks which conditions avoid a full scan. The rows found
// are the same either way, so no other test would notice.
func TestPrimaryKeyRange(t *testing.T) {
	schema := &storage.Schema{
		Columns:    []storage.ColumnSchema{{Name: "id", Type: storage.ColumnTypeInt}, {Name: "n", Type: storage.ColumnTypeInt}},
		PrimaryKey: 0,
	}
	for _, tt := range []struct {
		where    string
		min, max uint32
		ok       bool
	}{
		{"id = 5", 5, 5, true},
		{"5 = ID", 5, 5, true},
		{"id = '5'", 5, 5, true},
		{"n = 1 AND id = 5", 5, 5, true},
		{"id >= '2' AND id <= '10'", 2, 10, true},
		{"20 <= id AND 30 > id", 20, 30, true},
		{"id > 1 AND id > 3 AND id < 9 AND id < 7", 3, 7, true},
		{"id >= 2", 0, 0, false},
		{"id = '-5'", 0, 0, false},
		{"id >= '-5' AND id <= 5", 0, 0, false},
		{"id = 5 OR id = 6", 0, 0, false},
		{"id != 5", 0, 0, false},
		{"n = 5", 0, 0, false},
	} {
		stmt, err := compiler.NewParser("SELECT * FROM t WHERE " + tt.where).Parse()
		if err != nil {
			t.Fatal(err)
		}
		minKey, maxKey, ok := primaryKeyRange(schema, stmt.(*compiler.SelectStatement).Where)
		if ok != tt.ok || ok && (minKey != tt.min || maxKey != tt.max) {
			t.Errorf("%s: %d, %d, %v, want %d, %d, %v", tt.where, minKey, maxKey, ok, tt.min, tt.max, tt.ok)
		}
	}
}
