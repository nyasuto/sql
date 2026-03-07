package vm

import (
	"fmt"
	"testing"

	"github.com/yast/sql/internal/compiler"
	"github.com/yast/sql/internal/storage"
)

func newTestVM() *VM {
	return New(storage.NewMemoryPager())
}

func execSQL(t *testing.T, vm *VM, sql string) *Result {
	t.Helper()
	p := compiler.NewParser(sql)
	stmt, err := p.Parse()
	if err != nil {
		t.Fatalf("parse %q: %v", sql, err)
	}
	result, err := vm.Execute(stmt)
	if err != nil {
		t.Fatalf("execute %q: %v", sql, err)
	}
	return result
}

func TestCreateTable(t *testing.T) {
	vm := newTestVM()
	result := execSQL(t, vm, "CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT)")

	if result.Message == "" {
		t.Fatal("expected message for CREATE TABLE")
	}

	// Duplicate table should fail
	p := compiler.NewParser("CREATE TABLE users (id INTEGER)")
	stmt, _ := p.Parse()
	_, err := vm.Execute(stmt)
	if err == nil {
		t.Fatal("expected error for duplicate table")
	}
}

func TestInsertAndSelect(t *testing.T) {
	vm := newTestVM()
	execSQL(t, vm, "CREATE TABLE users (id INTEGER, name TEXT, age INTEGER)")

	execSQL(t, vm, "INSERT INTO users VALUES (1, 'Alice', 30)")
	execSQL(t, vm, "INSERT INTO users VALUES (2, 'Bob', 25)")
	execSQL(t, vm, "INSERT INTO users VALUES (3, 'Charlie', 35)")

	result := execSQL(t, vm, "SELECT * FROM users")
	if len(result.Columns) != 3 {
		t.Fatalf("expected 3 columns, got %d", len(result.Columns))
	}
	if len(result.Rows) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(result.Rows))
	}

	// Verify data
	if result.Rows[0][0] != "1" || result.Rows[0][1] != "Alice" || result.Rows[0][2] != "30" {
		t.Errorf("row 0: got %v", result.Rows[0])
	}
	if result.Rows[1][0] != "2" || result.Rows[1][1] != "Bob" || result.Rows[1][2] != "25" {
		t.Errorf("row 1: got %v", result.Rows[1])
	}
}

func TestSelectSpecificColumns(t *testing.T) {
	vm := newTestVM()
	execSQL(t, vm, "CREATE TABLE users (id INTEGER, name TEXT, age INTEGER)")
	execSQL(t, vm, "INSERT INTO users VALUES (1, 'Alice', 30)")

	result := execSQL(t, vm, "SELECT name, age FROM users")
	if len(result.Columns) != 2 {
		t.Fatalf("expected 2 columns, got %d", len(result.Columns))
	}
	if result.Columns[0] != "name" || result.Columns[1] != "age" {
		t.Errorf("columns: got %v", result.Columns)
	}
	if result.Rows[0][0] != "Alice" || result.Rows[0][1] != "30" {
		t.Errorf("row: got %v", result.Rows[0])
	}
}

func TestSelectWithWhere(t *testing.T) {
	vm := newTestVM()
	execSQL(t, vm, "CREATE TABLE users (id INTEGER, name TEXT, age INTEGER)")
	execSQL(t, vm, "INSERT INTO users VALUES (1, 'Alice', 30)")
	execSQL(t, vm, "INSERT INTO users VALUES (2, 'Bob', 25)")
	execSQL(t, vm, "INSERT INTO users VALUES (3, 'Charlie', 35)")

	// Equality
	result := execSQL(t, vm, "SELECT * FROM users WHERE id = 2")
	if len(result.Rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(result.Rows))
	}
	if result.Rows[0][1] != "Bob" {
		t.Errorf("expected Bob, got %s", result.Rows[0][1])
	}

	// Greater than
	result = execSQL(t, vm, "SELECT name FROM users WHERE age > 28")
	if len(result.Rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(result.Rows))
	}

	// AND
	result = execSQL(t, vm, "SELECT * FROM users WHERE age >= 30 AND id < 3")
	if len(result.Rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(result.Rows))
	}
	if result.Rows[0][1] != "Alice" {
		t.Errorf("expected Alice, got %s", result.Rows[0][1])
	}

	// OR
	result = execSQL(t, vm, "SELECT name FROM users WHERE id = 1 OR id = 3")
	if len(result.Rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(result.Rows))
	}
}

func TestSelectFromNonexistentTable(t *testing.T) {
	vm := newTestVM()
	p := compiler.NewParser("SELECT * FROM nonexistent")
	stmt, _ := p.Parse()
	_, err := vm.Execute(stmt)
	if err == nil {
		t.Fatal("expected error for nonexistent table")
	}
}

func TestInsertWithColumnList(t *testing.T) {
	vm := newTestVM()
	execSQL(t, vm, "CREATE TABLE users (id INTEGER, name TEXT, age INTEGER)")
	execSQL(t, vm, "INSERT INTO users (id, name, age) VALUES (1, 'Alice', 30)")

	result := execSQL(t, vm, "SELECT * FROM users")
	if len(result.Rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(result.Rows))
	}
	if result.Rows[0][0] != "1" || result.Rows[0][1] != "Alice" || result.Rows[0][2] != "30" {
		t.Errorf("row: got %v", result.Rows[0])
	}
}

func TestWhereWithStringComparison(t *testing.T) {
	vm := newTestVM()
	execSQL(t, vm, "CREATE TABLE users (id INTEGER, name TEXT)")
	execSQL(t, vm, "INSERT INTO users VALUES (1, 'Alice')")
	execSQL(t, vm, "INSERT INTO users VALUES (2, 'Bob')")

	result := execSQL(t, vm, "SELECT * FROM users WHERE name = 'Bob'")
	if len(result.Rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(result.Rows))
	}
	if result.Rows[0][0] != "2" {
		t.Errorf("expected id 2, got %s", result.Rows[0][0])
	}
}

func TestMultipleInserts(t *testing.T) {
	vm := newTestVM()
	execSQL(t, vm, "CREATE TABLE items (id INTEGER, value TEXT)")

	for i := 1; i <= 100; i++ {
		execSQL(t, vm, "INSERT INTO items VALUES ("+itoa(i)+", 'item')")
	}

	result := execSQL(t, vm, "SELECT * FROM items")
	if len(result.Rows) != 100 {
		t.Fatalf("expected 100 rows, got %d", len(result.Rows))
	}
}

func TestUpdateByPrimaryKey(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT, val INTEGER)")
	execSQL(t, v, "INSERT INTO t VALUES (1, 'a', 10)")
	execSQL(t, v, "INSERT INTO t VALUES (2, 'b', 20)")
	execSQL(t, v, "INSERT INTO t VALUES (3, 'c', 30)")

	result := execSQL(t, v, "UPDATE t SET name = 'updated' WHERE id = 2")
	if result.Message != "1 row(s) updated." {
		t.Errorf("expected '1 row(s) updated.', got %q", result.Message)
	}

	sel := execSQL(t, v, "SELECT * FROM t")
	if len(sel.Rows) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(sel.Rows))
	}
	// Row with id=2 should have updated name but same val
	if sel.Rows[1][1] != "updated" || sel.Rows[1][2] != "20" {
		t.Errorf("unexpected row: %v", sel.Rows[1])
	}
}

func TestUpdateMultipleColumns(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT, val INTEGER)")
	execSQL(t, v, "INSERT INTO t VALUES (1, 'a', 10)")
	execSQL(t, v, "INSERT INTO t VALUES (2, 'b', 20)")

	result := execSQL(t, v, "UPDATE t SET name = 'x', val = 99 WHERE id = 1")
	if result.Message != "1 row(s) updated." {
		t.Errorf("expected '1 row(s) updated.', got %q", result.Message)
	}

	sel := execSQL(t, v, "SELECT * FROM t WHERE id = 1")
	if sel.Rows[0][1] != "x" || sel.Rows[0][2] != "99" {
		t.Errorf("unexpected row: %v", sel.Rows[0])
	}
}

func TestUpdateByCondition(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, val INTEGER)")
	for i := 1; i <= 5; i++ {
		execSQL(t, v, fmt.Sprintf("INSERT INTO t VALUES (%d, %d)", i, i*10))
	}

	result := execSQL(t, v, "UPDATE t SET val = 0 WHERE val > 30")
	if result.Message != "2 row(s) updated." {
		t.Errorf("expected '2 row(s) updated.', got %q", result.Message)
	}

	sel := execSQL(t, v, "SELECT * FROM t")
	for _, row := range sel.Rows {
		id := row[0]
		val := row[1]
		if id == "4" || id == "5" {
			if val != "0" {
				t.Errorf("id=%s should have val=0, got %s", id, val)
			}
		}
	}
}

func TestUpdateAll(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT)")
	execSQL(t, v, "INSERT INTO t VALUES (1, 'a')")
	execSQL(t, v, "INSERT INTO t VALUES (2, 'b')")

	result := execSQL(t, v, "UPDATE t SET name = 'all'")
	if result.Message != "2 row(s) updated." {
		t.Errorf("expected '2 row(s) updated.', got %q", result.Message)
	}

	sel := execSQL(t, v, "SELECT * FROM t")
	for _, row := range sel.Rows {
		if row[1] != "all" {
			t.Errorf("expected 'all', got %s", row[1])
		}
	}
}

func itoa(i int) string {
	return fmt.Sprintf("%d", i)
}

func TestDeleteByPrimaryKey(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT)")
	execSQL(t, v, "INSERT INTO t VALUES (1, 'a')")
	execSQL(t, v, "INSERT INTO t VALUES (2, 'b')")
	execSQL(t, v, "INSERT INTO t VALUES (3, 'c')")

	result := execSQL(t, v, "DELETE FROM t WHERE id = 2")
	if result.Message != "1 row(s) deleted." {
		t.Errorf("expected '1 row(s) deleted.', got %q", result.Message)
	}

	sel := execSQL(t, v, "SELECT * FROM t")
	if len(sel.Rows) != 2 {
		t.Fatalf("expected 2 rows after delete, got %d", len(sel.Rows))
	}
	if sel.Rows[0][0] != "1" || sel.Rows[1][0] != "3" {
		t.Errorf("unexpected rows: %v", sel.Rows)
	}
}

func TestDeleteByCondition(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, val INTEGER)")
	for i := 1; i <= 5; i++ {
		execSQL(t, v, fmt.Sprintf("INSERT INTO t VALUES (%d, %d)", i, i*10))
	}

	result := execSQL(t, v, "DELETE FROM t WHERE val > 30")
	if result.Message != "2 row(s) deleted." {
		t.Errorf("expected '2 row(s) deleted.', got %q", result.Message)
	}

	sel := execSQL(t, v, "SELECT * FROM t")
	if len(sel.Rows) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(sel.Rows))
	}
}

func TestDeleteAll(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT)")
	execSQL(t, v, "INSERT INTO t VALUES (1, 'a')")
	execSQL(t, v, "INSERT INTO t VALUES (2, 'b')")

	result := execSQL(t, v, "DELETE FROM t")
	if result.Message != "2 row(s) deleted." {
		t.Errorf("expected '2 row(s) deleted.', got %q", result.Message)
	}

	sel := execSQL(t, v, "SELECT * FROM t")
	if len(sel.Rows) != 0 {
		t.Fatalf("expected 0 rows after delete all, got %d", len(sel.Rows))
	}
}
