package vm

import (
	"fmt"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/nyasuto/sql/internal/compiler"
	"github.com/nyasuto/sql/internal/storage"
)

func newTestVM() *VM {
	v, err := New(storage.NewMemoryPager())
	if err != nil {
		panic(err)
	}
	return v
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

func TestCatalogPersistence(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"

	// Session 1: create table and insert data
	{
		pager, err := storage.OpenPager(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		v, err := New(pager)
		if err != nil {
			t.Fatal(err)
		}

		execSQL(t, v, "CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT, age INTEGER)")
		execSQL(t, v, "INSERT INTO users VALUES (1, 'Alice', 30)")
		execSQL(t, v, "INSERT INTO users VALUES (2, 'Bob', 25)")
		execSQL(t, v, "INSERT INTO users VALUES (3, 'Charlie', 35)")

		if err := pager.Close(); err != nil {
			t.Fatal(err)
		}
	}

	// Session 2: reopen and verify data survives
	{
		pager, err := storage.OpenPager(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		v, err := New(pager)
		if err != nil {
			t.Fatal(err)
		}

		result := execSQL(t, v, "SELECT * FROM users")
		if len(result.Rows) != 3 {
			t.Fatalf("expected 3 rows after reopen, got %d", len(result.Rows))
		}
		if result.Rows[0][0] != "1" || result.Rows[0][1] != "Alice" {
			t.Errorf("unexpected row 0: %v", result.Rows[0])
		}
		if result.Rows[1][0] != "2" || result.Rows[1][1] != "Bob" {
			t.Errorf("unexpected row 1: %v", result.Rows[1])
		}
		if result.Rows[2][0] != "3" || result.Rows[2][1] != "Charlie" {
			t.Errorf("unexpected row 2: %v", result.Rows[2])
		}

		// Insert more data and verify
		execSQL(t, v, "INSERT INTO users VALUES (4, 'Diana', 28)")
		result = execSQL(t, v, "SELECT * FROM users WHERE id = 4")
		if len(result.Rows) != 1 || result.Rows[0][1] != "Diana" {
			t.Errorf("unexpected result for new insert: %v", result.Rows)
		}

		if err := pager.Close(); err != nil {
			t.Fatal(err)
		}
	}

	// Session 3: verify the new data also persisted
	{
		pager, err := storage.OpenPager(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		v, err := New(pager)
		if err != nil {
			t.Fatal(err)
		}

		result := execSQL(t, v, "SELECT * FROM users")
		if len(result.Rows) != 4 {
			t.Fatalf("expected 4 rows after second reopen, got %d", len(result.Rows))
		}
		if result.Rows[3][0] != "4" || result.Rows[3][1] != "Diana" {
			t.Errorf("unexpected row 3: %v", result.Rows[3])
		}

		if err := pager.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCatalogMultipleTables(t *testing.T) {
	dbPath := t.TempDir() + "/multi.db"

	// Session 1: create two tables
	{
		pager, err := storage.OpenPager(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		v, err := New(pager)
		if err != nil {
			t.Fatal(err)
		}

		execSQL(t, v, "CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT)")
		execSQL(t, v, "CREATE TABLE items (id INTEGER PRIMARY KEY, title TEXT, price INTEGER)")
		execSQL(t, v, "INSERT INTO users VALUES (1, 'Alice')")
		execSQL(t, v, "INSERT INTO items VALUES (100, 'Widget', 999)")

		if err := pager.Close(); err != nil {
			t.Fatal(err)
		}
	}

	// Session 2: verify both tables
	{
		pager, err := storage.OpenPager(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		v, err := New(pager)
		if err != nil {
			t.Fatal(err)
		}

		users := execSQL(t, v, "SELECT * FROM users")
		if len(users.Rows) != 1 || users.Rows[0][1] != "Alice" {
			t.Errorf("unexpected users: %v", users.Rows)
		}

		items := execSQL(t, v, "SELECT * FROM items")
		if len(items.Rows) != 1 || items.Rows[0][1] != "Widget" || items.Rows[0][2] != "999" {
			t.Errorf("unexpected items: %v", items.Rows)
		}

		// Create table should fail for existing
		p := compiler.NewParser("CREATE TABLE users (id INTEGER)")
		stmt, _ := p.Parse()
		_, err = v.Execute(stmt)
		if err == nil {
			t.Fatal("expected error for duplicate table after reopen")
		}

		if err := pager.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOrderByAsc(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT, age INTEGER)")
	execSQL(t, v, "INSERT INTO t VALUES (3, 'Charlie', 35)")
	execSQL(t, v, "INSERT INTO t VALUES (1, 'Alice', 30)")
	execSQL(t, v, "INSERT INTO t VALUES (2, 'Bob', 25)")

	result := execSQL(t, v, "SELECT * FROM t ORDER BY age")
	if len(result.Rows) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(result.Rows))
	}
	if result.Rows[0][1] != "Bob" || result.Rows[1][1] != "Alice" || result.Rows[2][1] != "Charlie" {
		t.Errorf("unexpected order: %v", result.Rows)
	}
}

func TestOrderByDesc(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT, age INTEGER)")
	execSQL(t, v, "INSERT INTO t VALUES (1, 'Alice', 30)")
	execSQL(t, v, "INSERT INTO t VALUES (2, 'Bob', 25)")
	execSQL(t, v, "INSERT INTO t VALUES (3, 'Charlie', 35)")

	result := execSQL(t, v, "SELECT * FROM t ORDER BY age DESC")
	if len(result.Rows) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(result.Rows))
	}
	if result.Rows[0][1] != "Charlie" || result.Rows[1][1] != "Alice" || result.Rows[2][1] != "Bob" {
		t.Errorf("unexpected order: %v", result.Rows)
	}
}

func TestOrderByMultipleColumns(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, group_id INTEGER, name TEXT)")
	execSQL(t, v, "INSERT INTO t VALUES (1, 2, 'B')")
	execSQL(t, v, "INSERT INTO t VALUES (2, 1, 'A')")
	execSQL(t, v, "INSERT INTO t VALUES (3, 2, 'A')")
	execSQL(t, v, "INSERT INTO t VALUES (4, 1, 'B')")

	result := execSQL(t, v, "SELECT * FROM t ORDER BY group_id, name")
	if len(result.Rows) != 4 {
		t.Fatalf("expected 4 rows, got %d", len(result.Rows))
	}
	// group_id=1, name=A (id=2), group_id=1, name=B (id=4), group_id=2, name=A (id=3), group_id=2, name=B (id=1)
	expected := []string{"2", "4", "3", "1"}
	for i, exp := range expected {
		if result.Rows[i][0] != exp {
			t.Errorf("row %d: expected id=%s, got id=%s", i, exp, result.Rows[i][0])
		}
	}
}

func TestOrderByWithWhere(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, val INTEGER)")
	for i := 1; i <= 5; i++ {
		execSQL(t, v, fmt.Sprintf("INSERT INTO t VALUES (%d, %d)", i, i*10))
	}

	result := execSQL(t, v, "SELECT * FROM t WHERE val >= 30 ORDER BY val DESC")
	if len(result.Rows) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(result.Rows))
	}
	if result.Rows[0][1] != "50" || result.Rows[1][1] != "40" || result.Rows[2][1] != "30" {
		t.Errorf("unexpected order: %v", result.Rows)
	}
}

func TestOrderByPrimaryKeyAsc(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT)")
	execSQL(t, v, "INSERT INTO t VALUES (3, 'c')")
	execSQL(t, v, "INSERT INTO t VALUES (1, 'a')")
	execSQL(t, v, "INSERT INTO t VALUES (2, 'b')")

	// B-Tree already guarantees PK order, ORDER BY id ASC should work
	result := execSQL(t, v, "SELECT * FROM t ORDER BY id")
	if result.Rows[0][0] != "1" || result.Rows[1][0] != "2" || result.Rows[2][0] != "3" {
		t.Errorf("unexpected order: %v", result.Rows)
	}
}

func TestOrderByString(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT)")
	execSQL(t, v, "INSERT INTO t VALUES (1, 'Charlie')")
	execSQL(t, v, "INSERT INTO t VALUES (2, 'Alice')")
	execSQL(t, v, "INSERT INTO t VALUES (3, 'Bob')")

	result := execSQL(t, v, "SELECT * FROM t ORDER BY name")
	if result.Rows[0][1] != "Alice" || result.Rows[1][1] != "Bob" || result.Rows[2][1] != "Charlie" {
		t.Errorf("unexpected order: %v", result.Rows)
	}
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

// --- Transaction tests ---

func execSQLErr(t *testing.T, vm *VM, sql string) error {
	t.Helper()
	p := compiler.NewParser(sql)
	stmt, err := p.Parse()
	if err != nil {
		return err
	}
	_, err = vm.Execute(stmt)
	return err
}

func TestBeginCommit(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT)")
	execSQL(t, v, "INSERT INTO t VALUES (1, 'a')")

	execSQL(t, v, "BEGIN")
	execSQL(t, v, "INSERT INTO t VALUES (2, 'b')")
	execSQL(t, v, "COMMIT")

	sel := execSQL(t, v, "SELECT * FROM t")
	if len(sel.Rows) != 2 {
		t.Fatalf("expected 2 rows after commit, got %d", len(sel.Rows))
	}
}

func TestBeginRollbackInsert(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT)")
	execSQL(t, v, "INSERT INTO t VALUES (1, 'a')")

	execSQL(t, v, "BEGIN")
	execSQL(t, v, "INSERT INTO t VALUES (2, 'b')")
	execSQL(t, v, "INSERT INTO t VALUES (3, 'c')")

	// Verify rows exist within transaction
	sel := execSQL(t, v, "SELECT * FROM t")
	if len(sel.Rows) != 3 {
		t.Fatalf("expected 3 rows within tx, got %d", len(sel.Rows))
	}

	execSQL(t, v, "ROLLBACK")

	// After rollback, only original row should remain
	sel = execSQL(t, v, "SELECT * FROM t")
	if len(sel.Rows) != 1 {
		t.Fatalf("expected 1 row after rollback, got %d", len(sel.Rows))
	}
	if sel.Rows[0][0] != "1" || sel.Rows[0][1] != "a" {
		t.Errorf("unexpected row after rollback: %v", sel.Rows[0])
	}
}

func TestRollbackDelete(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT)")
	execSQL(t, v, "INSERT INTO t VALUES (1, 'a')")
	execSQL(t, v, "INSERT INTO t VALUES (2, 'b')")

	execSQL(t, v, "BEGIN")
	execSQL(t, v, "DELETE FROM t WHERE id = 1")

	sel := execSQL(t, v, "SELECT * FROM t")
	if len(sel.Rows) != 1 {
		t.Fatalf("expected 1 row within tx, got %d", len(sel.Rows))
	}

	execSQL(t, v, "ROLLBACK")

	sel = execSQL(t, v, "SELECT * FROM t")
	if len(sel.Rows) != 2 {
		t.Fatalf("expected 2 rows after rollback, got %d", len(sel.Rows))
	}
}

func TestRollbackUpdate(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT)")
	execSQL(t, v, "INSERT INTO t VALUES (1, 'a')")

	execSQL(t, v, "BEGIN")
	execSQL(t, v, "UPDATE t SET name = 'modified' WHERE id = 1")

	sel := execSQL(t, v, "SELECT name FROM t WHERE id = 1")
	if sel.Rows[0][0] != "modified" {
		t.Fatalf("expected 'modified' within tx, got %q", sel.Rows[0][0])
	}

	execSQL(t, v, "ROLLBACK")

	sel = execSQL(t, v, "SELECT name FROM t WHERE id = 1")
	if sel.Rows[0][0] != "a" {
		t.Fatalf("expected 'a' after rollback, got %q", sel.Rows[0][0])
	}
}

func TestRollbackCreateTable(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t1 (id INTEGER PRIMARY KEY)")

	execSQL(t, v, "BEGIN")
	execSQL(t, v, "CREATE TABLE t2 (id INTEGER PRIMARY KEY)")
	execSQL(t, v, "INSERT INTO t2 VALUES (1)")
	execSQL(t, v, "ROLLBACK")

	// t2 should not exist after rollback
	err := execSQLErr(t, v, "SELECT * FROM t2")
	if err == nil {
		t.Fatal("expected error selecting from rolled-back table t2")
	}
}

func TestTransactionErrors(t *testing.T) {
	v := newTestVM()

	// COMMIT without BEGIN
	if err := execSQLErr(t, v, "COMMIT"); err == nil {
		t.Error("expected error on COMMIT without BEGIN")
	}

	// ROLLBACK without BEGIN
	if err := execSQLErr(t, v, "ROLLBACK"); err == nil {
		t.Error("expected error on ROLLBACK without BEGIN")
	}

	// Nested BEGIN
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY)")
	execSQL(t, v, "BEGIN")
	if err := execSQLErr(t, v, "BEGIN"); err == nil {
		t.Error("expected error on nested BEGIN")
	}
	execSQL(t, v, "ROLLBACK")
}

func TestCountStar(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT, val INTEGER)")
	execSQL(t, v, "INSERT INTO t VALUES (1, 'a', 10)")
	execSQL(t, v, "INSERT INTO t VALUES (2, 'b', 20)")
	execSQL(t, v, "INSERT INTO t VALUES (3, 'c', 30)")

	result := execSQL(t, v, "SELECT COUNT(*) FROM t")
	if len(result.Rows) != 1 || result.Rows[0][0] != "3" {
		t.Errorf("expected COUNT(*)=3, got %v", result.Rows)
	}

	// COUNT with WHERE
	result = execSQL(t, v, "SELECT COUNT(*) FROM t WHERE val > 15")
	if len(result.Rows) != 1 || result.Rows[0][0] != "2" {
		t.Errorf("expected COUNT(*)=2, got %v", result.Rows)
	}

	// COUNT with no matches
	result = execSQL(t, v, "SELECT COUNT(*) FROM t WHERE val > 100")
	if len(result.Rows) != 1 || result.Rows[0][0] != "0" {
		t.Errorf("expected COUNT(*)=0, got %v", result.Rows)
	}
}

func TestMinMax(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT, val INTEGER)")
	execSQL(t, v, "INSERT INTO t VALUES (1, 'Charlie', 30)")
	execSQL(t, v, "INSERT INTO t VALUES (2, 'Alice', 10)")
	execSQL(t, v, "INSERT INTO t VALUES (3, 'Bob', 20)")

	// MIN integer
	result := execSQL(t, v, "SELECT MIN(val) FROM t")
	if len(result.Rows) != 1 || result.Rows[0][0] != "10" {
		t.Errorf("expected MIN(val)=10, got %v", result.Rows)
	}

	// MAX integer
	result = execSQL(t, v, "SELECT MAX(val) FROM t")
	if len(result.Rows) != 1 || result.Rows[0][0] != "30" {
		t.Errorf("expected MAX(val)=30, got %v", result.Rows)
	}

	// MIN string
	result = execSQL(t, v, "SELECT MIN(name) FROM t")
	if len(result.Rows) != 1 || result.Rows[0][0] != "Alice" {
		t.Errorf("expected MIN(name)=Alice, got %v", result.Rows)
	}

	// MAX string
	result = execSQL(t, v, "SELECT MAX(name) FROM t")
	if len(result.Rows) != 1 || result.Rows[0][0] != "Charlie" {
		t.Errorf("expected MAX(name)=Charlie, got %v", result.Rows)
	}

	// MIN with WHERE
	result = execSQL(t, v, "SELECT MIN(val) FROM t WHERE val > 15")
	if len(result.Rows) != 1 || result.Rows[0][0] != "20" {
		t.Errorf("expected MIN(val)=20 with WHERE, got %v", result.Rows)
	}
}

func TestMultipleAggregates(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, val INTEGER)")
	execSQL(t, v, "INSERT INTO t VALUES (1, 10)")
	execSQL(t, v, "INSERT INTO t VALUES (2, 20)")
	execSQL(t, v, "INSERT INTO t VALUES (3, 30)")

	result := execSQL(t, v, "SELECT COUNT(*), MIN(val), MAX(val) FROM t")
	if len(result.Rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(result.Rows))
	}
	if result.Rows[0][0] != "3" {
		t.Errorf("COUNT(*)=%s, want 3", result.Rows[0][0])
	}
	if result.Rows[0][1] != "10" {
		t.Errorf("MIN(val)=%s, want 10", result.Rows[0][1])
	}
	if result.Rows[0][2] != "30" {
		t.Errorf("MAX(val)=%s, want 30", result.Rows[0][2])
	}
}

func TestCountEmptyTable(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT)")

	result := execSQL(t, v, "SELECT COUNT(*) FROM t")
	if len(result.Rows) != 1 || result.Rows[0][0] != "0" {
		t.Errorf("expected COUNT(*)=0, got %v", result.Rows)
	}

	// MIN/MAX on empty table should return empty string
	result = execSQL(t, v, "SELECT MIN(id) FROM t")
	if len(result.Rows) != 1 || result.Rows[0][0] != "" {
		t.Errorf("expected MIN(id)=empty, got %v", result.Rows)
	}
}

func TestSumAvg(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, val INTEGER)")
	execSQL(t, v, "INSERT INTO t VALUES (1, 10)")
	execSQL(t, v, "INSERT INTO t VALUES (2, 20)")
	execSQL(t, v, "INSERT INTO t VALUES (3, 30)")

	// SUM
	result := execSQL(t, v, "SELECT SUM(val) FROM t")
	if len(result.Rows) != 1 || result.Rows[0][0] != "60" {
		t.Errorf("expected SUM(val)=60, got %v", result.Rows)
	}

	// AVG with exact integer result
	result = execSQL(t, v, "SELECT AVG(val) FROM t")
	if len(result.Rows) != 1 || result.Rows[0][0] != "20" {
		t.Errorf("expected AVG(val)=20, got %v", result.Rows)
	}

	// SUM with WHERE
	result = execSQL(t, v, "SELECT SUM(val) FROM t WHERE val > 15")
	if len(result.Rows) != 1 || result.Rows[0][0] != "50" {
		t.Errorf("expected SUM(val)=50, got %v", result.Rows)
	}

	// AVG with non-integer result
	result = execSQL(t, v, "SELECT AVG(val) FROM t WHERE val > 15")
	if len(result.Rows) != 1 || result.Rows[0][0] != "25" {
		t.Errorf("expected AVG(val)=25, got %v", result.Rows)
	}

	// Combined aggregates
	result = execSQL(t, v, "SELECT COUNT(*), SUM(val), AVG(val), MIN(val), MAX(val) FROM t")
	if len(result.Rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(result.Rows))
	}
	expected := []string{"3", "60", "20", "10", "30"}
	for i, want := range expected {
		if result.Rows[0][i] != want {
			t.Errorf("col %d: got %s, want %s", i, result.Rows[0][i], want)
		}
	}
}

func TestSumAvgEmptyTable(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, val INTEGER)")

	// SUM on empty table
	result := execSQL(t, v, "SELECT SUM(val) FROM t")
	if len(result.Rows) != 1 || result.Rows[0][0] != "" {
		t.Errorf("expected SUM(val)=empty, got %v", result.Rows)
	}

	// AVG on empty table
	result = execSQL(t, v, "SELECT AVG(val) FROM t")
	if len(result.Rows) != 1 || result.Rows[0][0] != "" {
		t.Errorf("expected AVG(val)=empty, got %v", result.Rows)
	}
}

func TestAvgNonInteger(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, val INTEGER)")
	execSQL(t, v, "INSERT INTO t VALUES (1, 10)")
	execSQL(t, v, "INSERT INTO t VALUES (2, 20)")
	execSQL(t, v, "INSERT INTO t VALUES (3, 33)")

	// AVG(10,20,33) = 63/3 = 21.0 (exact)
	result := execSQL(t, v, "SELECT AVG(val) FROM t")
	if len(result.Rows) != 1 || result.Rows[0][0] != "21" {
		t.Errorf("expected AVG(val)=21, got %v", result.Rows)
	}

	// Add a 4th row to make non-integer avg: (10+20+33+40)/4 = 103/4 = 25.75
	execSQL(t, v, "INSERT INTO t VALUES (4, 40)")
	result = execSQL(t, v, "SELECT AVG(val) FROM t")
	if len(result.Rows) != 1 || result.Rows[0][0] != "25.75" {
		t.Errorf("expected AVG(val)=25.75, got %v", result.Rows)
	}
}

func TestBeginTransactionSyntax(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT)")

	// BEGIN TRANSACTION syntax
	execSQL(t, v, "BEGIN TRANSACTION")
	execSQL(t, v, "INSERT INTO t VALUES (1, 'a')")
	execSQL(t, v, "COMMIT TRANSACTION")

	sel := execSQL(t, v, "SELECT * FROM t")
	if len(sel.Rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(sel.Rows))
	}
}

func TestLimitOnly(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, val INTEGER)")
	for i := 1; i <= 10; i++ {
		execSQL(t, v, fmt.Sprintf("INSERT INTO t VALUES (%d, %d)", i, i*10))
	}

	sel := execSQL(t, v, "SELECT * FROM t LIMIT 3")
	if len(sel.Rows) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(sel.Rows))
	}
	if sel.Rows[0][0] != "1" || sel.Rows[2][0] != "3" {
		t.Errorf("unexpected rows: first=%s, last=%s", sel.Rows[0][0], sel.Rows[2][0])
	}
}

func TestLimitOffset(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, val INTEGER)")
	for i := 1; i <= 10; i++ {
		execSQL(t, v, fmt.Sprintf("INSERT INTO t VALUES (%d, %d)", i, i*10))
	}

	sel := execSQL(t, v, "SELECT * FROM t LIMIT 3 OFFSET 5")
	if len(sel.Rows) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(sel.Rows))
	}
	if sel.Rows[0][0] != "6" || sel.Rows[2][0] != "8" {
		t.Errorf("unexpected rows: first=%s, last=%s", sel.Rows[0][0], sel.Rows[2][0])
	}
}

func TestLimitOffsetBeyondRows(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, val INTEGER)")
	for i := 1; i <= 5; i++ {
		execSQL(t, v, fmt.Sprintf("INSERT INTO t VALUES (%d, %d)", i, i*10))
	}

	// OFFSET beyond total rows
	sel := execSQL(t, v, "SELECT * FROM t LIMIT 10 OFFSET 100")
	if len(sel.Rows) != 0 {
		t.Fatalf("expected 0 rows, got %d", len(sel.Rows))
	}

	// LIMIT larger than remaining rows after OFFSET
	sel = execSQL(t, v, "SELECT * FROM t LIMIT 100 OFFSET 3")
	if len(sel.Rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(sel.Rows))
	}
}

func TestLimitWithOrderBy(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, val INTEGER)")
	for i := 1; i <= 10; i++ {
		execSQL(t, v, fmt.Sprintf("INSERT INTO t VALUES (%d, %d)", i, (11-i)*10))
	}

	sel := execSQL(t, v, "SELECT * FROM t ORDER BY val ASC LIMIT 3")
	if len(sel.Rows) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(sel.Rows))
	}
	// val ASC: 10, 20, 30 → id = 10, 9, 8
	if sel.Rows[0][0] != "10" || sel.Rows[1][0] != "9" || sel.Rows[2][0] != "8" {
		t.Errorf("unexpected order: %v, %v, %v", sel.Rows[0], sel.Rows[1], sel.Rows[2])
	}
}

// --- NULL tests ---

func TestInsertNullLiteral(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT, val INTEGER)")
	execSQL(t, v, "INSERT INTO t VALUES (1, NULL, 10)")
	execSQL(t, v, "INSERT INTO t VALUES (2, 'Bob', NULL)")

	result := execSQL(t, v, "SELECT * FROM t")
	if len(result.Rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(result.Rows))
	}
	// NULL is formatted as empty string
	if result.Rows[0][1] != "" {
		t.Errorf("expected NULL (empty), got %q", result.Rows[0][1])
	}
	if result.Rows[1][2] != "" {
		t.Errorf("expected NULL (empty), got %q", result.Rows[1][2])
	}
}

func TestIsNull(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT, val INTEGER)")
	execSQL(t, v, "INSERT INTO t VALUES (1, NULL, 10)")
	execSQL(t, v, "INSERT INTO t VALUES (2, 'Bob', 20)")
	execSQL(t, v, "INSERT INTO t VALUES (3, NULL, 30)")

	result := execSQL(t, v, "SELECT id FROM t WHERE name IS NULL")
	if len(result.Rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(result.Rows))
	}
	if result.Rows[0][0] != "1" || result.Rows[1][0] != "3" {
		t.Errorf("unexpected rows: %v", result.Rows)
	}
}

func TestIsNotNull(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT, val INTEGER)")
	execSQL(t, v, "INSERT INTO t VALUES (1, NULL, 10)")
	execSQL(t, v, "INSERT INTO t VALUES (2, 'Bob', 20)")
	execSQL(t, v, "INSERT INTO t VALUES (3, NULL, 30)")

	result := execSQL(t, v, "SELECT id FROM t WHERE name IS NOT NULL")
	if len(result.Rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(result.Rows))
	}
	if result.Rows[0][0] != "2" {
		t.Errorf("expected id=2, got %q", result.Rows[0][0])
	}
}

func TestNullComparison(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, val INTEGER)")
	execSQL(t, v, "INSERT INTO t VALUES (1, NULL)")
	execSQL(t, v, "INSERT INTO t VALUES (2, 10)")

	// NULL = NULL → false (SQL standard)
	result := execSQL(t, v, "SELECT id FROM t WHERE val = val")
	if len(result.Rows) != 1 {
		t.Fatalf("expected 1 row (NULL=NULL is false), got %d", len(result.Rows))
	}
	if result.Rows[0][0] != "2" {
		t.Errorf("expected id=2, got %q", result.Rows[0][0])
	}

	// NULL != 10 → false (SQL standard)
	result = execSQL(t, v, "SELECT id FROM t WHERE val != 10")
	if len(result.Rows) != 0 {
		t.Fatalf("expected 0 rows (NULL!=10 is false), got %d", len(result.Rows))
	}
}

func TestInsertColumnListNullDefault(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT, val INTEGER)")
	// Only provide id and name — val should default to NULL
	execSQL(t, v, "INSERT INTO t (id, name) VALUES (1, 'Alice')")

	result := execSQL(t, v, "SELECT * FROM t")
	if len(result.Rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(result.Rows))
	}
	if result.Rows[0][2] != "" {
		t.Errorf("expected NULL (empty) for val, got %q", result.Rows[0][2])
	}

	// Verify IS NULL works on the default-NULL column
	result = execSQL(t, v, "SELECT id FROM t WHERE val IS NULL")
	if len(result.Rows) != 1 || result.Rows[0][0] != "1" {
		t.Errorf("expected id=1 for IS NULL, got %v", result.Rows)
	}
}

// --- DROP TABLE tests ---

func TestDropTable(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT)")
	execSQL(t, v, "INSERT INTO t VALUES (1, 'Alice')")

	result := execSQL(t, v, "DROP TABLE t")
	if result.Message == "" {
		t.Fatal("expected message for DROP TABLE")
	}

	// Table should no longer exist
	err := execSQLErr(t, v, "SELECT * FROM t")
	if err == nil {
		t.Fatal("expected error selecting from dropped table")
	}

	// DROP non-existent table should error
	err = execSQLErr(t, v, "DROP TABLE t")
	if err == nil {
		t.Fatal("expected error dropping non-existent table")
	}
}

func TestDropTableRecreate(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT)")
	execSQL(t, v, "INSERT INTO t VALUES (1, 'Alice')")
	execSQL(t, v, "INSERT INTO t VALUES (2, 'Bob')")

	execSQL(t, v, "DROP TABLE t")

	// Recreate the same table
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, val INTEGER)")
	execSQL(t, v, "INSERT INTO t VALUES (10, 100)")

	result := execSQL(t, v, "SELECT * FROM t")
	if len(result.Rows) != 1 {
		t.Fatalf("expected 1 row after recreate, got %d", len(result.Rows))
	}
	if result.Rows[0][0] != "10" || result.Rows[0][1] != "100" {
		t.Errorf("unexpected row: %v", result.Rows[0])
	}
}

func TestDropTableMultiple(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t1 (id INTEGER PRIMARY KEY)")
	execSQL(t, v, "CREATE TABLE t2 (id INTEGER PRIMARY KEY)")
	execSQL(t, v, "INSERT INTO t1 VALUES (1)")
	execSQL(t, v, "INSERT INTO t2 VALUES (2)")

	execSQL(t, v, "DROP TABLE t1")

	// t1 should be gone
	err := execSQLErr(t, v, "SELECT * FROM t1")
	if err == nil {
		t.Fatal("expected error selecting from dropped t1")
	}

	// t2 should still work
	result := execSQL(t, v, "SELECT * FROM t2")
	if len(result.Rows) != 1 || result.Rows[0][0] != "2" {
		t.Errorf("t2 should be unaffected, got %v", result.Rows)
	}
}

func TestLikeBasic(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT)")
	execSQL(t, v, "INSERT INTO t VALUES (1, 'Alice')")
	execSQL(t, v, "INSERT INTO t VALUES (2, 'Bob')")
	execSQL(t, v, "INSERT INTO t VALUES (3, 'Charlie')")
	execSQL(t, v, "INSERT INTO t VALUES (4, 'alice')")

	// % wildcard - prefix match
	result := execSQL(t, v, "SELECT name FROM t WHERE name LIKE 'A%'")
	if len(result.Rows) != 2 {
		t.Fatalf("expected 2 rows for LIKE 'A%%', got %d: %v", len(result.Rows), result.Rows)
	}

	// % wildcard - contains
	result = execSQL(t, v, "SELECT name FROM t WHERE name LIKE '%li%'")
	if len(result.Rows) != 3 {
		t.Fatalf("expected 3 rows for LIKE '%%li%%', got %d: %v", len(result.Rows), result.Rows)
	}

	// _ wildcard - single char
	result = execSQL(t, v, "SELECT name FROM t WHERE name LIKE 'Bo_'")
	if len(result.Rows) != 1 || result.Rows[0][0] != "Bob" {
		t.Errorf("expected Bob for LIKE 'Bo_', got %v", result.Rows)
	}

	// exact match
	result = execSQL(t, v, "SELECT name FROM t WHERE name LIKE 'Bob'")
	if len(result.Rows) != 1 {
		t.Errorf("expected 1 row for LIKE 'Bob', got %d", len(result.Rows))
	}
}

func TestNotLike(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT)")
	execSQL(t, v, "INSERT INTO t VALUES (1, 'Alice')")
	execSQL(t, v, "INSERT INTO t VALUES (2, 'Bob')")
	execSQL(t, v, "INSERT INTO t VALUES (3, 'Charlie')")

	result := execSQL(t, v, "SELECT name FROM t WHERE name NOT LIKE '%li%'")
	if len(result.Rows) != 1 || result.Rows[0][0] != "Bob" {
		t.Errorf("expected only Bob for NOT LIKE '%%li%%', got %v", result.Rows)
	}
}

func TestLikeWithNull(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT)")
	execSQL(t, v, "INSERT INTO t VALUES (1, 'Alice')")
	execSQL(t, v, "INSERT INTO t (id) VALUES (2)")

	result := execSQL(t, v, "SELECT id FROM t WHERE name LIKE '%'")
	if len(result.Rows) != 1 || result.Rows[0][0] != "1" {
		t.Errorf("NULL LIKE should be false, got %v", result.Rows)
	}
}

func TestSafetyCreateTableAfterPageSplits(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE a (id INTEGER PRIMARY KEY, s TEXT)")
	for i := 0; i < 1000; i++ {
		execSQL(t, v, fmt.Sprintf("INSERT INTO a VALUES (%d, 'some text')", i))
	}
	execSQL(t, v, "CREATE TABLE b (id INTEGER PRIMARY KEY)")
	execSQL(t, v, "INSERT INTO b VALUES (1)")

	if got := len(execSQL(t, v, "SELECT * FROM a").Rows); got != 1000 {
		t.Errorf("table a has %d rows, want 1000", got)
	}
	if got := len(execSQL(t, v, "SELECT * FROM b").Rows); got != 1 {
		t.Errorf("table b has %d rows, want 1", got)
	}
}

func TestSafetyTableWithoutPrimaryKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	open := func() (*VM, *storage.Pager) {
		pager, err := storage.OpenPager(path)
		if err != nil {
			t.Fatal(err)
		}
		v, err := New(pager)
		if err != nil {
			t.Fatal(err)
		}
		return v, pager
	}

	v, pager := open()
	execSQL(t, v, "CREATE TABLE t (n INTEGER, s TEXT)")
	for _, s := range []string{"a", "b", "c"} {
		execSQL(t, v, "INSERT INTO t VALUES (1, '"+s+"')")
	}
	execSQL(t, v, "UPDATE t SET n = 2 WHERE s = 'a'")
	execSQL(t, v, "DELETE FROM t WHERE s = 'b'")
	if err := pager.Close(); err != nil {
		t.Fatal(err)
	}

	v, pager = open()
	defer func() { _ = pager.Close() }()
	execSQL(t, v, "INSERT INTO t VALUES (3, 'd')")
	got := fmt.Sprint(execSQL(t, v, "SELECT * FROM t").Rows)
	if want := "[[2 a] [1 c] [3 d]]"; got != want {
		t.Errorf("rows = %s, want %s", got, want)
	}
}

func TestSafetyRollbackDropTable(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, s TEXT)")
	execSQL(t, v, "INSERT INTO t VALUES (1, 'a')")
	execSQL(t, v, "BEGIN")
	execSQL(t, v, "DROP TABLE t")
	execSQL(t, v, "CREATE TABLE t (other TEXT)")
	execSQL(t, v, "ROLLBACK")

	got := fmt.Sprint(execSQL(t, v, "SELECT id, s FROM t").Rows)
	if want := "[[1 a]]"; got != want {
		t.Errorf("rows = %s, want %s", got, want)
	}
}

func TestSafetyInsertConvertsToColumnType(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (n INTEGER, s TEXT)")
	execSQL(t, v, "INSERT INTO t VALUES ('12', 34)")
	execSQL(t, v, "UPDATE t SET n = '-5' WHERE s = '34'")
	got := fmt.Sprint(execSQL(t, v, "SELECT * FROM t").Rows)
	if want := "[[-5 34]]"; got != want {
		t.Errorf("rows = %s, want %s", got, want)
	}
	for _, sql := range []string{
		"INSERT INTO t VALUES ('abc', 'x')",
		"INSERT INTO t VALUES ('', 'x')",
		"INSERT INTO t VALUES (2147483648, 'x')",
	} {
		if err := execSQLErr(t, v, sql); err == nil {
			t.Errorf("%s: expected error", sql)
		}
	}
}

func TestAggregateBadArgument(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY)") // no rows: still an error
	for _, call := range []string{
		"COUNT(nope)", "COUNT(id, id)", "COUNT(SUM(id))",
		"MIN(nope)", "MAX(*)", "SUM(id, id)", "AVG()",
	} {
		if err := execSQLErr(t, v, "SELECT "+call+" FROM t"); err == nil {
			t.Errorf("%s returned no error", call)
		}
	}
}

func TestAggregateColumnNames(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, n INTEGER)")
	got := execSQL(t, v, "SELECT count(*), COUNT(n), MIN(n), MAX(n), SUM(n), AVG(n) FROM t").Columns
	want := []string{"COUNT(*)", "COUNT(n)", "MIN(n)", "MAX(n)", "SUM(n)", "AVG(n)"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("columns = %q, want %q", got, want)
	}
}

func TestResultValuesKeepNull(t *testing.T) {
	v := newTestVM()
	execSQL(t, v, "CREATE TABLE t (id INTEGER PRIMARY KEY, s TEXT)")
	execSQL(t, v, "INSERT INTO t VALUES (1, NULL)")
	execSQL(t, v, "INSERT INTO t VALUES (2, '')")
	execSQL(t, v, "INSERT INTO t VALUES (4, 'x')")
	tests := []struct {
		sql  string
		want [][]any
	}{
		{"SELECT * FROM t", [][]any{{int64(1), nil}, {int64(2), ""}, {int64(4), "x"}}},
		{"SELECT s FROM t WHERE id = 1", [][]any{{nil}}},
		{"SELECT COUNT(*), SUM(id), MIN(id), MAX(id) FROM t", [][]any{{int64(3), int64(7), int64(1), int64(4)}}},
		{"SELECT AVG(id) FROM t WHERE id < 3", [][]any{{1.5}}},
		{"SELECT SUM(id), MIN(id), AVG(id) FROM t WHERE id > 9", [][]any{{nil, nil, nil}}},
	}
	for _, tt := range tests {
		if got := execSQL(t, v, tt.sql).Values; !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s = %v, want %v", tt.sql, got, tt.want)
		}
	}
}
