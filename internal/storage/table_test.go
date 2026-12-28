package storage

import (
	"math/rand"
	"strings"
	"testing"
)

func newTextTable(t *testing.T, primaryKey int) *Table {
	t.Helper()
	schema := &Schema{
		TableName:  "t",
		Columns:    []ColumnSchema{{Name: "id", Type: ColumnTypeInt}, {Name: "s", Type: ColumnTypeText}},
		PrimaryKey: primaryKey,
	}
	table, err := InitTable(schema, NewMemoryPager())
	if err != nil {
		t.Fatal(err)
	}
	return table
}

func textRow(id, size int) *Row {
	text := strings.Repeat(string(rune('a'+id%26)), size)
	return &Row{Values: []Value{{Type: ColumnTypeInt, IntVal: int32(id)}, {Type: ColumnTypeText, StrVal: text}}}
}

func TestSafetyInsertRowsOfMixedSizes(t *testing.T) {
	const overhead = 5 + 3 // INTEGER, then NULL flag and length of TEXT
	maxText := MaxRowSize - overhead

	type insert struct{ id, size int }
	random := func(seed int64) []insert {
		rng := rand.New(rand.NewSource(seed))
		var rows []insert
		for _, id := range rng.Perm(600) {
			size := rng.Intn(40)
			if rng.Intn(4) == 0 {
				size = rng.Intn(maxText + 1)
			}
			rows = append(rows, insert{id, size})
		}
		return rows
	}
	tests := []struct {
		name string
		rows []insert
	}{
		{"large row after medium rows", []insert{{0, 1300}, {1, 1300}, {2, 1300}, {3, 3000}}},
		{"page-sized row between two rows", []insert{{1, 1900}, {3, 1900}, {2, maxText}}},
		{"page-sized row in a deeper tree", []insert{{1, maxText}, {9, maxText}, {4, 1900}, {6, 1900}, {5, maxText}, {7, 10}}},
		{"random order 1", random(1)},
		{"random order 2", random(2)},
		{"random order 3", random(3)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			table := newTextTable(t, 0)
			for _, r := range tt.rows {
				if err := table.InsertRow(textRow(r.id, r.size)); err != nil {
					t.Fatalf("insert id %d: %v", r.id, err)
				}
			}

			rows, err := table.ScanRows()
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) != len(tt.rows) {
				t.Fatalf("scan returned %d rows, want %d", len(rows), len(tt.rows))
			}
			for i := 1; i < len(rows); i++ {
				if rows[i-1].Key >= rows[i].Key {
					t.Fatalf("keys out of order: %d before %d", rows[i-1].Key, rows[i].Key)
				}
			}
			for _, r := range tt.rows {
				row, err := table.FindRowByKey(uint32(r.id))
				if err != nil {
					t.Fatalf("find id %d: %v", r.id, err)
				}
				if row.Values[1].StrVal != textRow(r.id, r.size).Values[1].StrVal {
					t.Errorf("id %d has the wrong text", r.id)
				}
			}
		})
	}
}

func TestSafetyInsertRowTooLarge(t *testing.T) {
	table := newTextTable(t, 0)
	if err := table.InsertRow(textRow(1, MaxRowSize-8)); err != nil {
		t.Errorf("largest row: %v", err)
	}
	for _, size := range []int{MaxRowSize - 7, PageSize, 70000} {
		if err := table.InsertRow(textRow(2, size)); err == nil {
			t.Errorf("text of %d bytes: expected error", size)
		}
	}
	if rows, err := table.ScanRows(); err != nil || len(rows) != 1 {
		t.Errorf("got %d rows, err %v, want 1 row", len(rows), err)
	}
}

func TestSafetyReplaceRow(t *testing.T) {
	table := newTextTable(t, 0)
	for id := 1; id <= 2; id++ {
		if err := table.InsertRow(textRow(id, 3)); err != nil {
			t.Fatal(err)
		}
	}
	if err := table.ReplaceRow(1, textRow(2, 5)); err == nil {
		t.Error("expected error when the new key is taken")
	}
	if err := table.ReplaceRow(1, textRow(1, MaxRowSize)); err == nil {
		t.Error("expected error when the new row is too large")
	}
	if _, err := table.FindRowByKey(1); err != nil {
		t.Errorf("row 1 should remain after the failed replace: %v", err)
	}
	if err := table.ReplaceRow(1, textRow(3, 5)); err != nil {
		t.Fatal(err)
	}
	if _, err := table.FindRowByKey(3); err != nil {
		t.Error(err)
	}
}
