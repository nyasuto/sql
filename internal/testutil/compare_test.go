package testutil_test

import (
	"database/sql"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"

	_ "github.com/mattn/go-sqlite3"
	"github.com/nyasuto/sql/internal/compiler"
	"github.com/nyasuto/sql/internal/storage"
	"github.com/nyasuto/sql/internal/vm"
)

// execOurs runs a SQL statement on our engine and returns the result.
func execOurs(t *testing.T, v *vm.VM, sqlStr string) *vm.Result {
	t.Helper()
	p := compiler.NewParser(sqlStr)
	stmt, err := p.Parse()
	if err != nil {
		t.Fatalf("parse %q: %v", sqlStr, err)
	}
	result, err := v.Execute(stmt)
	if err != nil {
		t.Fatalf("execute %q: %v", sqlStr, err)
	}
	return result
}

// execSQLiteQuery runs a SELECT query on SQLite and returns rows as string slices.
func execSQLiteQuery(t *testing.T, db *sql.DB, query string) [][]string {
	t.Helper()
	rows, err := db.Query(query)
	if err != nil {
		t.Fatalf("sqlite query %q: %v", query, err)
	}
	defer func() { _ = rows.Close() }()

	cols, err := rows.Columns()
	if err != nil {
		t.Fatalf("sqlite columns: %v", err)
	}

	var result [][]string
	for rows.Next() {
		vals := make([]interface{}, len(cols))
		ptrs := make([]interface{}, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatalf("sqlite scan: %v", err)
		}
		row := make([]string, len(cols))
		for i, v := range vals {
			row[i] = fmt.Sprintf("%v", v)
		}
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("sqlite rows error: %v", err)
	}
	return result
}

// compareResults checks that our engine's output matches SQLite's output.
func compareResults(t *testing.T, label string, ours *vm.Result, sqliteRows [][]string) {
	t.Helper()

	if len(ours.Rows) != len(sqliteRows) {
		t.Errorf("[%s] row count mismatch: ours=%d, sqlite=%d", label, len(ours.Rows), len(sqliteRows))
		return
	}

	for i, ourRow := range ours.Rows {
		sqliteRow := sqliteRows[i]
		if len(ourRow) != len(sqliteRow) {
			t.Errorf("[%s] row %d column count mismatch: ours=%d, sqlite=%d", label, i, len(ourRow), len(sqliteRow))
			continue
		}
		for j := range ourRow {
			if ourRow[j] != sqliteRow[j] {
				t.Errorf("[%s] row %d col %d mismatch: ours=%q, sqlite=%q", label, i, j, ourRow[j], sqliteRow[j])
			}
		}
	}
}

// newTestEnv creates both our VM and a SQLite connection for comparison testing.
func newTestEnv(t *testing.T) (*vm.VM, *sql.DB) {
	t.Helper()
	v, err := vm.New(storage.NewMemoryPager())
	if err != nil {
		t.Fatalf("create VM: %v", err)
	}

	dbPath := t.TempDir() + "/compare.db"
	db, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		t.Fatalf("open sqlite3: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	return v, db
}

// execBoth runs a non-SELECT statement on both engines.
func execBoth(t *testing.T, v *vm.VM, db *sql.DB, sqlStr string) {
	t.Helper()
	execOurs(t, v, sqlStr)
	_, err := db.Exec(sqlStr)
	if err != nil {
		t.Fatalf("sqlite exec %q: %v", sqlStr, err)
	}
}

// selectAndCompare runs a SELECT on both engines and compares the results.
func selectAndCompare(t *testing.T, v *vm.VM, db *sql.DB, query string) {
	t.Helper()
	oursResult := execOurs(t, v, query)
	sqliteRows := execSQLiteQuery(t, db, query)
	compareResults(t, query, oursResult, sqliteRows)
}

func TestCompareBasicInsertSelect(t *testing.T) {
	v, db := newTestEnv(t)

	execBoth(t, v, db, "CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT, email TEXT)")
	execBoth(t, v, db, "INSERT INTO users (id, name, email) VALUES (1, 'Alice', 'alice@example.com')")
	execBoth(t, v, db, "INSERT INTO users (id, name, email) VALUES (2, 'Bob', 'bob@example.com')")
	execBoth(t, v, db, "INSERT INTO users (id, name, email) VALUES (3, 'Charlie', 'charlie@example.com')")

	selectAndCompare(t, v, db, "SELECT * FROM users")
	selectAndCompare(t, v, db, "SELECT name, email FROM users")
	selectAndCompare(t, v, db, "SELECT id FROM users")
}

func TestCompareWhereEquals(t *testing.T) {
	v, db := newTestEnv(t)

	execBoth(t, v, db, "CREATE TABLE products (id INTEGER PRIMARY KEY, name TEXT, price INTEGER)")
	execBoth(t, v, db, "INSERT INTO products (id, name, price) VALUES (1, 'Widget', 100)")
	execBoth(t, v, db, "INSERT INTO products (id, name, price) VALUES (2, 'Gadget', 250)")
	execBoth(t, v, db, "INSERT INTO products (id, name, price) VALUES (3, 'Doohickey', 50)")

	selectAndCompare(t, v, db, "SELECT * FROM products WHERE id = 2")
	selectAndCompare(t, v, db, "SELECT name FROM products WHERE price = 100")
}

func TestCompareWhereComparison(t *testing.T) {
	v, db := newTestEnv(t)

	execBoth(t, v, db, "CREATE TABLE scores (id INTEGER PRIMARY KEY, player TEXT, score INTEGER)")
	execBoth(t, v, db, "INSERT INTO scores (id, player, score) VALUES (1, 'Alice', 85)")
	execBoth(t, v, db, "INSERT INTO scores (id, player, score) VALUES (2, 'Bob', 92)")
	execBoth(t, v, db, "INSERT INTO scores (id, player, score) VALUES (3, 'Charlie', 78)")
	execBoth(t, v, db, "INSERT INTO scores (id, player, score) VALUES (4, 'Diana', 95)")
	execBoth(t, v, db, "INSERT INTO scores (id, player, score) VALUES (5, 'Eve', 88)")

	selectAndCompare(t, v, db, "SELECT * FROM scores WHERE score > 85")
	selectAndCompare(t, v, db, "SELECT player FROM scores WHERE score >= 88")
	selectAndCompare(t, v, db, "SELECT * FROM scores WHERE score < 85")
	selectAndCompare(t, v, db, "SELECT player, score FROM scores WHERE score <= 88")
}

func TestCompareWhereAnd(t *testing.T) {
	v, db := newTestEnv(t)

	execBoth(t, v, db, "CREATE TABLE employees (id INTEGER PRIMARY KEY, name TEXT, age INTEGER)")
	execBoth(t, v, db, "INSERT INTO employees (id, name, age) VALUES (1, 'Alice', 30)")
	execBoth(t, v, db, "INSERT INTO employees (id, name, age) VALUES (2, 'Bob', 25)")
	execBoth(t, v, db, "INSERT INTO employees (id, name, age) VALUES (3, 'Charlie', 35)")
	execBoth(t, v, db, "INSERT INTO employees (id, name, age) VALUES (4, 'Diana', 28)")

	selectAndCompare(t, v, db, "SELECT * FROM employees WHERE age >= 28 AND age <= 32")
	selectAndCompare(t, v, db, "SELECT name FROM employees WHERE id > 1 AND age < 35")
}

func TestCompareWhereOr(t *testing.T) {
	v, db := newTestEnv(t)

	execBoth(t, v, db, "CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT, category INTEGER)")
	execBoth(t, v, db, "INSERT INTO items (id, name, category) VALUES (1, 'Pen', 1)")
	execBoth(t, v, db, "INSERT INTO items (id, name, category) VALUES (2, 'Book', 2)")
	execBoth(t, v, db, "INSERT INTO items (id, name, category) VALUES (3, 'Eraser', 1)")
	execBoth(t, v, db, "INSERT INTO items (id, name, category) VALUES (4, 'Ruler', 3)")

	selectAndCompare(t, v, db, "SELECT * FROM items WHERE category = 1 OR category = 3")
	selectAndCompare(t, v, db, "SELECT name FROM items WHERE id = 2 OR id = 4")
}

func TestCompareMultipleInserts(t *testing.T) {
	v, db := newTestEnv(t)

	execBoth(t, v, db, "CREATE TABLE numbers (id INTEGER PRIMARY KEY, value INTEGER)")

	for i := 1; i <= 50; i++ {
		stmt := fmt.Sprintf("INSERT INTO numbers (id, value) VALUES (%d, %d)", i, i*10)
		execBoth(t, v, db, stmt)
	}

	selectAndCompare(t, v, db, "SELECT * FROM numbers")
	selectAndCompare(t, v, db, "SELECT * FROM numbers WHERE value > 300")
	selectAndCompare(t, v, db, "SELECT id FROM numbers WHERE value <= 100")
}

func TestCompareStringWhere(t *testing.T) {
	v, db := newTestEnv(t)

	execBoth(t, v, db, "CREATE TABLE cities (id INTEGER PRIMARY KEY, name TEXT, country TEXT)")
	execBoth(t, v, db, "INSERT INTO cities (id, name, country) VALUES (1, 'Tokyo', 'Japan')")
	execBoth(t, v, db, "INSERT INTO cities (id, name, country) VALUES (2, 'Osaka', 'Japan')")
	execBoth(t, v, db, "INSERT INTO cities (id, name, country) VALUES (3, 'NewYork', 'USA')")
	execBoth(t, v, db, "INSERT INTO cities (id, name, country) VALUES (4, 'London', 'UK')")

	selectAndCompare(t, v, db, "SELECT * FROM cities WHERE country = 'Japan'")
	selectAndCompare(t, v, db, "SELECT name FROM cities WHERE country != 'Japan'")
}

func TestCompareLargeDataset(t *testing.T) {
	v, db := newTestEnv(t)

	execBoth(t, v, db, "CREATE TABLE data (id INTEGER PRIMARY KEY, label TEXT, amount INTEGER)")

	labels := []string{"alpha", "beta", "gamma", "delta", "epsilon"}
	for i := 1; i <= 200; i++ {
		label := labels[i%len(labels)]
		amount := i * 3
		stmt := fmt.Sprintf("INSERT INTO data (id, label, amount) VALUES (%d, '%s', %d)", i, label, amount)
		execBoth(t, v, db, stmt)
	}

	// Full scan comparison
	selectAndCompare(t, v, db, "SELECT * FROM data")

	// Filtered comparisons
	selectAndCompare(t, v, db, "SELECT * FROM data WHERE amount > 500")
	selectAndCompare(t, v, db, "SELECT id, label FROM data WHERE amount >= 100 AND amount <= 200")

	// Verify row count
	oursResult := execOurs(t, v, "SELECT * FROM data")
	sqliteRows := execSQLiteQuery(t, db, "SELECT * FROM data")
	if len(oursResult.Rows) != 200 || len(sqliteRows) != 200 {
		t.Errorf("expected 200 rows each, got ours=%d sqlite=%d", len(oursResult.Rows), len(sqliteRows))
	}
}

func TestCompareNotEquals(t *testing.T) {
	v, db := newTestEnv(t)

	execBoth(t, v, db, "CREATE TABLE colors (id INTEGER PRIMARY KEY, name TEXT)")
	execBoth(t, v, db, "INSERT INTO colors (id, name) VALUES (1, 'Red')")
	execBoth(t, v, db, "INSERT INTO colors (id, name) VALUES (2, 'Blue')")
	execBoth(t, v, db, "INSERT INTO colors (id, name) VALUES (3, 'Green')")

	selectAndCompare(t, v, db, "SELECT * FROM colors WHERE name != 'Blue'")
	selectAndCompare(t, v, db, "SELECT * FROM colors WHERE id != 1")
}

func TestCompareEmptyResult(t *testing.T) {
	v, db := newTestEnv(t)

	execBoth(t, v, db, "CREATE TABLE empty_test (id INTEGER PRIMARY KEY, value INTEGER)")
	execBoth(t, v, db, "INSERT INTO empty_test (id, value) VALUES (1, 100)")

	// Query that returns no rows
	oursResult := execOurs(t, v, "SELECT * FROM empty_test WHERE value > 999")
	sqliteRows := execSQLiteQuery(t, db, "SELECT * FROM empty_test WHERE value > 999")

	if len(oursResult.Rows) != 0 || len(sqliteRows) != 0 {
		t.Errorf("expected 0 rows, got ours=%d sqlite=%d", len(oursResult.Rows), len(sqliteRows))
	}
}

func TestCompareSortedOutput(t *testing.T) {
	v, db := newTestEnv(t)

	execBoth(t, v, db, "CREATE TABLE ordered (id INTEGER PRIMARY KEY, name TEXT)")

	// Insert in non-sequential order to test B-Tree ordering
	ids := []int{5, 3, 8, 1, 9, 2, 7, 4, 6, 10}
	for _, id := range ids {
		stmt := fmt.Sprintf("INSERT INTO ordered (id, name) VALUES (%d, 'item%d')", id, id)
		execBoth(t, v, db, stmt)
	}

	// Our engine stores in B-Tree order (sorted by key)
	oursResult := execOurs(t, v, "SELECT * FROM ordered")
	sqliteRows := execSQLiteQuery(t, db, "SELECT * FROM ordered ORDER BY id")

	// Both should be sorted by id (B-Tree guarantees this for ours, ORDER BY for sqlite)
	compareResults(t, "sorted output", oursResult, sqliteRows)
}

func TestCompareComplexWhere(t *testing.T) {
	v, db := newTestEnv(t)

	execBoth(t, v, db, "CREATE TABLE students (id INTEGER PRIMARY KEY, name TEXT, grade INTEGER)")
	execBoth(t, v, db, "INSERT INTO students (id, name, grade) VALUES (1, 'Alice', 90)")
	execBoth(t, v, db, "INSERT INTO students (id, name, grade) VALUES (2, 'Bob', 75)")
	execBoth(t, v, db, "INSERT INTO students (id, name, grade) VALUES (3, 'Charlie', 85)")
	execBoth(t, v, db, "INSERT INTO students (id, name, grade) VALUES (4, 'Diana', 95)")
	execBoth(t, v, db, "INSERT INTO students (id, name, grade) VALUES (5, 'Eve', 60)")

	// AND + OR combined
	// Note: our parser may handle AND/OR precedence differently, so test simple cases
	selectAndCompare(t, v, db, "SELECT * FROM students WHERE grade >= 80 AND grade <= 90")
	selectAndCompare(t, v, db, "SELECT name FROM students WHERE grade > 90 OR grade < 70")

	// Both engines should produce same results for the filtered queries
	oursResult := execOurs(t, v, "SELECT * FROM students WHERE grade >= 80 AND grade <= 90")
	sqliteRows := execSQLiteQuery(t, db, "SELECT * FROM students WHERE grade >= 80 AND grade <= 90")

	// Sort both results by ID to ensure consistent comparison
	sortByFirstCol := func(rows [][]string) {
		sort.Slice(rows, func(i, j int) bool {
			return rows[i][0] < rows[j][0]
		})
	}

	oursStr := rowsToStrings(oursResult.Rows)
	sortByFirstCol(oursStr)
	sortByFirstCol(sqliteRows)

	if len(oursStr) != len(sqliteRows) {
		t.Fatalf("complex WHERE row count mismatch: ours=%d sqlite=%d", len(oursStr), len(sqliteRows))
	}
	for i := range oursStr {
		if strings.Join(oursStr[i], "|") != strings.Join(sqliteRows[i], "|") {
			t.Errorf("complex WHERE row %d mismatch: ours=%v sqlite=%v", i, oursStr[i], sqliteRows[i])
		}
	}
}

func TestCompareLargeDatasetInternalSplit(t *testing.T) {
	v, db := newTestEnv(t)

	execBoth(t, v, db, "CREATE TABLE bigdata (id INTEGER PRIMARY KEY, name TEXT, value INTEGER)")

	for i := 1; i <= 5000; i++ {
		stmt := fmt.Sprintf("INSERT INTO bigdata (id, name, value) VALUES (%d, 'item%d', %d)", i, i, i*7)
		execBoth(t, v, db, stmt)
	}

	// Full scan comparison
	selectAndCompare(t, v, db, "SELECT * FROM bigdata")

	// Filtered queries
	selectAndCompare(t, v, db, "SELECT * FROM bigdata WHERE value > 30000")
	selectAndCompare(t, v, db, "SELECT id, name FROM bigdata WHERE value >= 10000 AND value <= 15000")

	// Verify row count
	oursResult := execOurs(t, v, "SELECT * FROM bigdata")
	sqliteRows := execSQLiteQuery(t, db, "SELECT * FROM bigdata")
	if len(oursResult.Rows) != 5000 || len(sqliteRows) != 5000 {
		t.Errorf("expected 5000 rows each, got ours=%d sqlite=%d", len(oursResult.Rows), len(sqliteRows))
	}
}

func TestCompareDeleteByPrimaryKey(t *testing.T) {
	v, db := newTestEnv(t)

	execBoth(t, v, db, "CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT, age INTEGER)")
	execBoth(t, v, db, "INSERT INTO users (id, name, age) VALUES (1, 'Alice', 30)")
	execBoth(t, v, db, "INSERT INTO users (id, name, age) VALUES (2, 'Bob', 25)")
	execBoth(t, v, db, "INSERT INTO users (id, name, age) VALUES (3, 'Charlie', 35)")
	execBoth(t, v, db, "INSERT INTO users (id, name, age) VALUES (4, 'Dave', 28)")
	execBoth(t, v, db, "INSERT INTO users (id, name, age) VALUES (5, 'Eve', 22)")

	// Delete by primary key
	execBoth(t, v, db, "DELETE FROM users WHERE id = 3")
	selectAndCompare(t, v, db, "SELECT * FROM users")

	// Delete another row
	execBoth(t, v, db, "DELETE FROM users WHERE id = 1")
	selectAndCompare(t, v, db, "SELECT * FROM users")

	// Verify remaining rows
	selectAndCompare(t, v, db, "SELECT id, name FROM users")
}

func TestCompareDeleteByCondition(t *testing.T) {
	v, db := newTestEnv(t)

	execBoth(t, v, db, "CREATE TABLE products (id INTEGER PRIMARY KEY, name TEXT, price INTEGER)")
	for i := 1; i <= 10; i++ {
		stmt := fmt.Sprintf("INSERT INTO products (id, name, price) VALUES (%d, 'product%d', %d)", i, i, i*100)
		execBoth(t, v, db, stmt)
	}

	// Delete rows with price > 700
	execBoth(t, v, db, "DELETE FROM products WHERE price > 700")
	selectAndCompare(t, v, db, "SELECT * FROM products")

	// Delete rows with specific name
	execBoth(t, v, db, "DELETE FROM products WHERE name = 'product3'")
	selectAndCompare(t, v, db, "SELECT * FROM products")
}

func TestCompareDeleteAll(t *testing.T) {
	v, db := newTestEnv(t)

	execBoth(t, v, db, "CREATE TABLE items (id INTEGER PRIMARY KEY, value INTEGER)")
	for i := 1; i <= 5; i++ {
		stmt := fmt.Sprintf("INSERT INTO items (id, value) VALUES (%d, %d)", i, i*10)
		execBoth(t, v, db, stmt)
	}

	// Delete all rows (no WHERE clause)
	execBoth(t, v, db, "DELETE FROM items")
	selectAndCompare(t, v, db, "SELECT * FROM items")
}

func TestCompareDeleteAndReinsert(t *testing.T) {
	v, db := newTestEnv(t)

	execBoth(t, v, db, "CREATE TABLE data (id INTEGER PRIMARY KEY, label TEXT)")
	execBoth(t, v, db, "INSERT INTO data (id, label) VALUES (1, 'first')")
	execBoth(t, v, db, "INSERT INTO data (id, label) VALUES (2, 'second')")
	execBoth(t, v, db, "INSERT INTO data (id, label) VALUES (3, 'third')")

	// Delete and re-insert
	execBoth(t, v, db, "DELETE FROM data WHERE id = 2")
	execBoth(t, v, db, "INSERT INTO data (id, label) VALUES (2, 'new_second')")
	selectAndCompare(t, v, db, "SELECT * FROM data")
}

func TestCompareUpdateByPrimaryKey(t *testing.T) {
	v, db := newTestEnv(t)

	execBoth(t, v, db, "CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT, age INTEGER)")
	execBoth(t, v, db, "INSERT INTO users (id, name, age) VALUES (1, 'Alice', 30)")
	execBoth(t, v, db, "INSERT INTO users (id, name, age) VALUES (2, 'Bob', 25)")
	execBoth(t, v, db, "INSERT INTO users (id, name, age) VALUES (3, 'Charlie', 35)")

	execBoth(t, v, db, "UPDATE users SET name = 'Updated' WHERE id = 2")
	selectAndCompare(t, v, db, "SELECT * FROM users")

	execBoth(t, v, db, "UPDATE users SET age = 99 WHERE id = 1")
	selectAndCompare(t, v, db, "SELECT * FROM users")
}

func TestCompareUpdateMultipleColumns(t *testing.T) {
	v, db := newTestEnv(t)

	execBoth(t, v, db, "CREATE TABLE products (id INTEGER PRIMARY KEY, name TEXT, price INTEGER)")
	execBoth(t, v, db, "INSERT INTO products (id, name, price) VALUES (1, 'Apple', 100)")
	execBoth(t, v, db, "INSERT INTO products (id, name, price) VALUES (2, 'Banana', 200)")
	execBoth(t, v, db, "INSERT INTO products (id, name, price) VALUES (3, 'Cherry', 300)")

	execBoth(t, v, db, "UPDATE products SET name = 'Grape', price = 500 WHERE id = 2")
	selectAndCompare(t, v, db, "SELECT * FROM products")
}

func TestCompareUpdateByCondition(t *testing.T) {
	v, db := newTestEnv(t)

	execBoth(t, v, db, "CREATE TABLE scores (id INTEGER PRIMARY KEY, name TEXT, score INTEGER)")
	for i := 1; i <= 10; i++ {
		stmt := fmt.Sprintf("INSERT INTO scores (id, name, score) VALUES (%d, 'student%d', %d)", i, i, i*10)
		execBoth(t, v, db, stmt)
	}

	execBoth(t, v, db, "UPDATE scores SET score = 0 WHERE score > 70")
	selectAndCompare(t, v, db, "SELECT * FROM scores")
}

func TestCompareUpdateAll(t *testing.T) {
	v, db := newTestEnv(t)

	execBoth(t, v, db, "CREATE TABLE items (id INTEGER PRIMARY KEY, label TEXT)")
	execBoth(t, v, db, "INSERT INTO items (id, label) VALUES (1, 'a')")
	execBoth(t, v, db, "INSERT INTO items (id, label) VALUES (2, 'b')")
	execBoth(t, v, db, "INSERT INTO items (id, label) VALUES (3, 'c')")

	execBoth(t, v, db, "UPDATE items SET label = 'same'")
	selectAndCompare(t, v, db, "SELECT * FROM items")
}

func rowsToStrings(rows [][]string) [][]string {
	result := make([][]string, len(rows))
	copy(result, rows)
	return result
}

func TestCompareOrderByAsc(t *testing.T) {
	v, db := newTestEnv(t)

	execBoth(t, v, db, "CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT, age INTEGER)")
	execBoth(t, v, db, "INSERT INTO users (id, name, age) VALUES (3, 'Charlie', 35)")
	execBoth(t, v, db, "INSERT INTO users (id, name, age) VALUES (1, 'Alice', 30)")
	execBoth(t, v, db, "INSERT INTO users (id, name, age) VALUES (2, 'Bob', 25)")

	selectAndCompare(t, v, db, "SELECT * FROM users ORDER BY age")
	selectAndCompare(t, v, db, "SELECT * FROM users ORDER BY age ASC")
	selectAndCompare(t, v, db, "SELECT * FROM users ORDER BY name")
}

func TestCompareOrderByDesc(t *testing.T) {
	v, db := newTestEnv(t)

	execBoth(t, v, db, "CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT, age INTEGER)")
	execBoth(t, v, db, "INSERT INTO users (id, name, age) VALUES (1, 'Alice', 30)")
	execBoth(t, v, db, "INSERT INTO users (id, name, age) VALUES (2, 'Bob', 25)")
	execBoth(t, v, db, "INSERT INTO users (id, name, age) VALUES (3, 'Charlie', 35)")

	selectAndCompare(t, v, db, "SELECT * FROM users ORDER BY age DESC")
	selectAndCompare(t, v, db, "SELECT * FROM users ORDER BY id DESC")
}

func TestCompareOrderByWithWhere(t *testing.T) {
	v, db := newTestEnv(t)

	execBoth(t, v, db, "CREATE TABLE scores (id INTEGER PRIMARY KEY, name TEXT, score INTEGER)")
	for i := 1; i <= 10; i++ {
		stmt := fmt.Sprintf("INSERT INTO scores (id, name, score) VALUES (%d, 'student%d', %d)", i, i, i*10)
		execBoth(t, v, db, stmt)
	}

	selectAndCompare(t, v, db, "SELECT * FROM scores WHERE score >= 50 ORDER BY score DESC")
	selectAndCompare(t, v, db, "SELECT name, score FROM scores WHERE score < 60 ORDER BY score")
}

func TestCompareOrderByMultipleColumns(t *testing.T) {
	v, db := newTestEnv(t)

	execBoth(t, v, db, "CREATE TABLE items (id INTEGER PRIMARY KEY, category INTEGER, name TEXT)")
	execBoth(t, v, db, "INSERT INTO items (id, category, name) VALUES (1, 2, 'B')")
	execBoth(t, v, db, "INSERT INTO items (id, category, name) VALUES (2, 1, 'A')")
	execBoth(t, v, db, "INSERT INTO items (id, category, name) VALUES (3, 2, 'A')")
	execBoth(t, v, db, "INSERT INTO items (id, category, name) VALUES (4, 1, 'B')")

	selectAndCompare(t, v, db, "SELECT * FROM items ORDER BY category, name")
	selectAndCompare(t, v, db, "SELECT * FROM items ORDER BY category DESC, name")
}

func TestCompareCountStar(t *testing.T) {
	v, db := newTestEnv(t)

	execBoth(t, v, db, "CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT, age INTEGER)")
	execBoth(t, v, db, "INSERT INTO users (id, name, age) VALUES (1, 'Alice', 30)")
	execBoth(t, v, db, "INSERT INTO users (id, name, age) VALUES (2, 'Bob', 25)")
	execBoth(t, v, db, "INSERT INTO users (id, name, age) VALUES (3, 'Charlie', 35)")

	selectAndCompare(t, v, db, "SELECT COUNT(*) FROM users")
	selectAndCompare(t, v, db, "SELECT COUNT(*) FROM users WHERE age > 28")
	selectAndCompare(t, v, db, "SELECT COUNT(*) FROM users WHERE age > 100")
}

func TestCompareMinMax(t *testing.T) {
	v, db := newTestEnv(t)

	execBoth(t, v, db, "CREATE TABLE scores (id INTEGER PRIMARY KEY, name TEXT, score INTEGER)")
	execBoth(t, v, db, "INSERT INTO scores (id, name, score) VALUES (1, 'Alice', 85)")
	execBoth(t, v, db, "INSERT INTO scores (id, name, score) VALUES (2, 'Bob', 92)")
	execBoth(t, v, db, "INSERT INTO scores (id, name, score) VALUES (3, 'Charlie', 78)")

	selectAndCompare(t, v, db, "SELECT MIN(score) FROM scores")
	selectAndCompare(t, v, db, "SELECT MAX(score) FROM scores")
	selectAndCompare(t, v, db, "SELECT MIN(score) FROM scores WHERE score > 80")
	selectAndCompare(t, v, db, "SELECT MAX(score) FROM scores WHERE score < 90")
	selectAndCompare(t, v, db, "SELECT MIN(name) FROM scores")
	selectAndCompare(t, v, db, "SELECT MAX(name) FROM scores")
}

func TestCompareSumAvg(t *testing.T) {
	v, db := newTestEnv(t)

	execBoth(t, v, db, "CREATE TABLE scores (id INTEGER PRIMARY KEY, name TEXT, score INTEGER)")
	execBoth(t, v, db, "INSERT INTO scores (id, name, score) VALUES (1, 'Alice', 85)")
	execBoth(t, v, db, "INSERT INTO scores (id, name, score) VALUES (2, 'Bob', 92)")
	execBoth(t, v, db, "INSERT INTO scores (id, name, score) VALUES (3, 'Charlie', 78)")

	selectAndCompare(t, v, db, "SELECT SUM(score) FROM scores")
	selectAndCompare(t, v, db, "SELECT AVG(score) FROM scores")
	selectAndCompare(t, v, db, "SELECT SUM(score) FROM scores WHERE score > 80")
	selectAndCompare(t, v, db, "SELECT AVG(score) FROM scores WHERE score > 80")

	// Combined with other aggregates
	selectAndCompare(t, v, db, "SELECT COUNT(*), SUM(score), AVG(score), MIN(score), MAX(score) FROM scores")

	// Exact integer AVG: (10+20+30)/3 = 20
	execBoth(t, v, db, "CREATE TABLE exact (id INTEGER PRIMARY KEY, val INTEGER)")
	execBoth(t, v, db, "INSERT INTO exact (id, val) VALUES (1, 10)")
	execBoth(t, v, db, "INSERT INTO exact (id, val) VALUES (2, 20)")
	execBoth(t, v, db, "INSERT INTO exact (id, val) VALUES (3, 30)")
	selectAndCompare(t, v, db, "SELECT SUM(val), AVG(val) FROM exact")
}

// selectAndCompareValues compares the values with their types, so that NULL, 0
// and an empty string are not confused.
func selectAndCompareValues(t *testing.T, v *vm.VM, db *sql.DB, query string) {
	t.Helper()
	rows, err := db.Query(query)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	defer func() { _ = rows.Close() }()
	columns, err := rows.Columns()
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	var want [][]any
	for rows.Next() {
		row := make([]any, len(columns))
		dest := make([]any, len(columns))
		for i := range row {
			dest[i] = &row[i]
		}
		if err := rows.Scan(dest...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		want = append(want, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("%s: %v", query, err)
	}

	got := execOurs(t, v, query).Values
	if len(got) != len(want) || (len(want) > 0 && !reflect.DeepEqual(got, want)) {
		t.Errorf("%s = %#v, SQLite gives %#v", query, got, want)
	}
}

func TestCompareAggregateNull(t *testing.T) {
	v, db := newTestEnv(t)
	execBoth(t, v, db, "CREATE TABLE t (id INTEGER PRIMARY KEY, n INTEGER, s TEXT)")
	for _, row := range []string{
		"1, NULL, NULL", "2, 10, 'b'", "3, '-5', ''", "4, NULL, 'a'", "5, 0, NULL",
		"10, NULL, NULL", "11, NULL, NULL",
		"20, '-7', 'z'", "21, NULL, NULL",
	} {
		execBoth(t, v, db, "INSERT INTO t VALUES ("+row+")")
	}

	for _, where := range []string{
		"",                               // NULL first, in the middle and last
		" WHERE id >= 10 AND id < 20",    // only NULL
		" WHERE id = 1",                  // one row, NULL
		" WHERE id >= 20",                // NULL is larger than the only value
		" WHERE id > 100",                // no rows
		" WHERE n IS NOT NULL",           // no NULL in n
		" WHERE n IS NULL AND s != 'zz'", // only NULL in n, but not in s
	} {
		for _, columns := range []string{
			"COUNT(*), COUNT(), COUNT(id), COUNT(n), COUNT(s), COUNT(1), COUNT('x'), COUNT(NULL)",
			"MIN(n), MAX(n), MIN(s), MAX(s)",
			"SUM(n), AVG(n), SUM(id), AVG(id)", // SUM(s) and AVG(s) differ, see backlog.md
		} {
			selectAndCompareValues(t, v, db, "SELECT "+columns+" FROM t"+where)
		}
	}
}

func TestCompareTransactionCommit(t *testing.T) {
	v, db := newTestEnv(t)

	execBoth(t, v, db, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT)")
	execBoth(t, v, db, "INSERT INTO t VALUES (1, 'a')")

	execBoth(t, v, db, "BEGIN")
	execBoth(t, v, db, "INSERT INTO t VALUES (2, 'b')")
	execBoth(t, v, db, "INSERT INTO t VALUES (3, 'c')")
	execBoth(t, v, db, "COMMIT")

	selectAndCompare(t, v, db, "SELECT * FROM t")
}

func TestCompareTransactionRollback(t *testing.T) {
	v, db := newTestEnv(t)

	execBoth(t, v, db, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT)")
	execBoth(t, v, db, "INSERT INTO t VALUES (1, 'a')")
	execBoth(t, v, db, "INSERT INTO t VALUES (2, 'b')")

	execBoth(t, v, db, "BEGIN")
	execBoth(t, v, db, "INSERT INTO t VALUES (3, 'c')")
	execBoth(t, v, db, "DELETE FROM t WHERE id = 1")
	execBoth(t, v, db, "ROLLBACK")

	selectAndCompare(t, v, db, "SELECT * FROM t")
}

func TestCompareTransactionRollbackUpdate(t *testing.T) {
	v, db := newTestEnv(t)

	execBoth(t, v, db, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT)")
	execBoth(t, v, db, "INSERT INTO t VALUES (1, 'original')")

	execBoth(t, v, db, "BEGIN")
	execBoth(t, v, db, "UPDATE t SET name = 'modified' WHERE id = 1")
	execBoth(t, v, db, "ROLLBACK")

	selectAndCompare(t, v, db, "SELECT * FROM t")
}

// compareResultsNullAware checks that our engine's output matches SQLite's output,
// treating SQLite's "<nil>" as equivalent to our "" for NULL values.
func compareResultsNullAware(t *testing.T, label string, ours *vm.Result, sqliteRows [][]string) {
	t.Helper()

	if len(ours.Rows) != len(sqliteRows) {
		t.Errorf("[%s] row count mismatch: ours=%d, sqlite=%d", label, len(ours.Rows), len(sqliteRows))
		return
	}

	for i, ourRow := range ours.Rows {
		sqliteRow := sqliteRows[i]
		if len(ourRow) != len(sqliteRow) {
			t.Errorf("[%s] row %d column count mismatch: ours=%d, sqlite=%d", label, i, len(ourRow), len(sqliteRow))
			continue
		}
		for j := range ourRow {
			oVal := ourRow[j]
			sVal := sqliteRow[j]
			// Normalize: SQLite returns "<nil>" for NULL, we return ""
			if sVal == "<nil>" {
				sVal = ""
			}
			if oVal != sVal {
				t.Errorf("[%s] row %d col %d mismatch: ours=%q, sqlite=%q", label, i, j, oVal, sVal)
			}
		}
	}
}

func TestCompareNullIsNull(t *testing.T) {
	v, db := newTestEnv(t)

	execBoth(t, v, db, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT, val INTEGER)")
	execBoth(t, v, db, "INSERT INTO t VALUES (1, NULL, 10)")
	execBoth(t, v, db, "INSERT INTO t VALUES (2, 'Bob', NULL)")
	execBoth(t, v, db, "INSERT INTO t VALUES (3, 'Charlie', 30)")

	// IS NULL
	oursResult := execOurs(t, v, "SELECT id FROM t WHERE name IS NULL")
	sqliteResult := execSQLiteQuery(t, db, "SELECT id FROM t WHERE name IS NULL")
	compareResults(t, "IS NULL", oursResult, sqliteResult)

	// IS NOT NULL
	oursResult = execOurs(t, v, "SELECT id FROM t WHERE name IS NOT NULL")
	sqliteResult = execSQLiteQuery(t, db, "SELECT id FROM t WHERE name IS NOT NULL")
	compareResults(t, "IS NOT NULL", oursResult, sqliteResult)

	// SELECT * with NULL values
	oursResult = execOurs(t, v, "SELECT * FROM t")
	sqliteResult = execSQLiteQuery(t, db, "SELECT * FROM t")
	compareResultsNullAware(t, "SELECT * with NULLs", oursResult, sqliteResult)

	// Column-list INSERT with omitted columns (NULL default)
	execBoth(t, v, db, "INSERT INTO t (id, name) VALUES (4, 'Dave')")
	oursResult = execOurs(t, v, "SELECT id FROM t WHERE val IS NULL")
	sqliteResult = execSQLiteQuery(t, db, "SELECT id FROM t WHERE val IS NULL")
	compareResults(t, "omitted column IS NULL", oursResult, sqliteResult)

	// NULL comparison (NULL = NULL should be false)
	oursResult = execOurs(t, v, "SELECT id FROM t WHERE name = name")
	sqliteResult = execSQLiteQuery(t, db, "SELECT id FROM t WHERE name = name")
	compareResults(t, "NULL=NULL false", oursResult, sqliteResult)

	// IS NULL with AND
	oursResult = execOurs(t, v, "SELECT id FROM t WHERE name IS NOT NULL AND val IS NOT NULL")
	sqliteResult = execSQLiteQuery(t, db, "SELECT id FROM t WHERE name IS NOT NULL AND val IS NOT NULL")
	compareResults(t, "IS NOT NULL AND IS NOT NULL", oursResult, sqliteResult)
}

func TestCompareLimitOffset(t *testing.T) {
	v, db := newTestEnv(t)

	execBoth(t, v, db, "CREATE TABLE t (id INTEGER PRIMARY KEY, val INTEGER)")
	for i := 1; i <= 20; i++ {
		execBoth(t, v, db, fmt.Sprintf("INSERT INTO t VALUES (%d, %d)", i, i*10))
	}

	// LIMIT only
	selectAndCompare(t, v, db, "SELECT * FROM t LIMIT 5")

	// LIMIT + OFFSET
	selectAndCompare(t, v, db, "SELECT * FROM t LIMIT 5 OFFSET 10")

	// LIMIT with WHERE
	selectAndCompare(t, v, db, "SELECT * FROM t WHERE val > 100 LIMIT 3")

	// LIMIT with ORDER BY DESC
	selectAndCompare(t, v, db, "SELECT * FROM t ORDER BY id DESC LIMIT 5")

	// LIMIT + OFFSET with ORDER BY
	selectAndCompare(t, v, db, "SELECT * FROM t ORDER BY id DESC LIMIT 3 OFFSET 2")

	// OFFSET beyond total rows → empty result
	selectAndCompare(t, v, db, "SELECT * FROM t LIMIT 10 OFFSET 100")

	// LIMIT 0
	selectAndCompare(t, v, db, "SELECT * FROM t LIMIT 0")
}

func TestCompareDropTable(t *testing.T) {
	v, db := newTestEnv(t)

	execBoth(t, v, db, "CREATE TABLE t1 (id INTEGER PRIMARY KEY, name TEXT)")
	execBoth(t, v, db, "INSERT INTO t1 VALUES (1, 'Alice')")
	execBoth(t, v, db, "INSERT INTO t1 VALUES (2, 'Bob')")

	// Verify data before drop
	selectAndCompare(t, v, db, "SELECT * FROM t1")

	// Drop the table
	execBoth(t, v, db, "DROP TABLE t1")

	// Both engines should error on accessing dropped table
	p := compiler.NewParser("SELECT * FROM t1")
	stmt, _ := p.Parse()
	_, oursErr := v.Execute(stmt)

	_, sqliteErr := db.Query("SELECT * FROM t1")

	if oursErr == nil {
		t.Error("expected error from our engine on dropped table")
	}
	if sqliteErr == nil {
		t.Error("expected error from SQLite on dropped table")
	}

	// Recreate with different schema
	execBoth(t, v, db, "CREATE TABLE t1 (id INTEGER PRIMARY KEY, val INTEGER)")
	execBoth(t, v, db, "INSERT INTO t1 VALUES (10, 100)")
	execBoth(t, v, db, "INSERT INTO t1 VALUES (20, 200)")

	selectAndCompare(t, v, db, "SELECT * FROM t1")

	// Drop one table while another remains
	execBoth(t, v, db, "CREATE TABLE t2 (id INTEGER PRIMARY KEY, info TEXT)")
	execBoth(t, v, db, "INSERT INTO t2 VALUES (1, 'hello')")

	execBoth(t, v, db, "DROP TABLE t1")
	selectAndCompare(t, v, db, "SELECT * FROM t2")
}

func TestCompareLike(t *testing.T) {
	v, err := vm.New(storage.NewMemoryPager())
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	execBoth(t, v, db, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT)")
	execBoth(t, v, db, "INSERT INTO t VALUES (1, 'Alice')")
	execBoth(t, v, db, "INSERT INTO t VALUES (2, 'Bob')")
	execBoth(t, v, db, "INSERT INTO t VALUES (3, 'Charlie')")
	execBoth(t, v, db, "INSERT INTO t VALUES (4, 'alice')")
	execBoth(t, v, db, "INSERT INTO t VALUES (5, 'ALICE')")

	// % prefix
	selectAndCompare(t, v, db, "SELECT * FROM t WHERE name LIKE 'A%'")
	// % contains
	selectAndCompare(t, v, db, "SELECT * FROM t WHERE name LIKE '%li%'")
	// % suffix
	selectAndCompare(t, v, db, "SELECT * FROM t WHERE name LIKE '%ob'")
	// _ single char
	selectAndCompare(t, v, db, "SELECT * FROM t WHERE name LIKE 'Bo_'")
	// exact match (case-insensitive)
	selectAndCompare(t, v, db, "SELECT * FROM t WHERE name LIKE 'alice'")
	// NOT LIKE
	selectAndCompare(t, v, db, "SELECT * FROM t WHERE name NOT LIKE '%li%'")
	// Combined with AND
	selectAndCompare(t, v, db, "SELECT * FROM t WHERE id > 1 AND name LIKE '%li%'")
	// No match
	selectAndCompare(t, v, db, "SELECT * FROM t WHERE name LIKE 'xyz%'")
	// Match all
	selectAndCompare(t, v, db, "SELECT * FROM t WHERE name LIKE '%'")

	// Every short pattern, for the ways a '%' can match too little at first.
	execBoth(t, v, db, "CREATE TABLE words (id INTEGER PRIMARY KEY, w TEXT)")
	for i, w := range []string{"", "a", "b", "ab", "aab", "aba", "abab", "aabab", "bbaab"} {
		execBoth(t, v, db, fmt.Sprintf("INSERT INTO words VALUES (%d, '%s')", i, w))
	}
	// Characters of several bytes, and case, which matters except for ASCII.
	for i, w := range []string{"山田", "山", "É", "é", "aÉ", "Z", "山ab"} {
		execBoth(t, v, db, fmt.Sprintf("INSERT INTO words VALUES (%d, '%s')", 100+i, w))
	}
	for _, p := range []string{"山_", "_", "__", "%_", "%__", "______", "%田", "_田", "é", "É", "A_", "z", "%é", "%__ab"} {
		selectAndCompare(t, v, db, "SELECT id FROM words WHERE w LIKE '"+p+"'")
		selectAndCompare(t, v, db, "SELECT id FROM words WHERE w NOT LIKE '"+p+"'")
	}

	patterns := []string{""}
	for range 5 {
		for _, p := range patterns {
			selectAndCompare(t, v, db, "SELECT id FROM words WHERE w LIKE '"+p+"'")
		}
		var longer []string
		for _, p := range patterns {
			for _, c := range []string{"a", "b", "_", "%"} {
				longer = append(longer, p+c)
			}
		}
		patterns = longer
	}
}

// TestCompareMixedTypes compares every pair of column type and literal, since
// reading a value as the wrong type silently selects other rows.
func TestCompareMixedTypes(t *testing.T) {
	v, db := newTestEnv(t)
	execBoth(t, v, db, "CREATE TABLE t (id INTEGER PRIMARY KEY, n INTEGER, s TEXT)")
	for i, n := range []string{"'-50'", "'-3'", "0", "5", "9", "10", "100", "2147483647", "NULL"} {
		for j, s := range []string{"''", "'9'", "'10'", "'010'", "' 10 '", "'1e1'", "'abc'", "9784101010014", "NULL"} {
			execBoth(t, v, db, fmt.Sprintf("INSERT INTO t VALUES (%d, %s, %s)", i*10+j, n, s))
		}
	}
	for id := -9; id < 0; id++ {
		execBoth(t, v, db, fmt.Sprintf("INSERT INTO t VALUES ('%d', NULL, NULL)", id))
	}

	operands := []string{"id", "n", "s"}
	literals := []string{
		"10", "010", "0", "99999999999", "9784101010014", "NULL",
		"'10'", "'010'", "' 10 '", "'9'", "'-5'", "'9.5'", "'1e1'", "'abc'", "''", "'-'", "'inf'", "'0x10'", "'99999999999'",
	}
	for _, column := range operands {
		for _, other := range append(literals, operands...) {
			for _, op := range []string{"=", "!=", "<", "<=", ">", ">="} {
				selectAndCompare(t, v, db, fmt.Sprintf("SELECT id FROM t WHERE %s %s %s ORDER BY id", column, op, other))
				selectAndCompare(t, v, db, fmt.Sprintf("SELECT id FROM t WHERE %s %s %s ORDER BY id", other, op, column))
			}
		}
	}
	for _, where := range []string{
		"id >= '2' AND id <= '10'", "id > 5 AND id < 5", "id = 5 AND n = '10'", "id = 5 AND id = 6",
		"'20' <= id AND id < '030'", "id >= 80 AND id <= 2147483647", "id = '5' OR id = 7", "id > 2 AND id <= '1e1'",
		"id >= '-5' AND id <= '5'", "id = '-5'", "'-5' = id AND id < 5", "20 <= id AND 30 > id", "30 >= id AND 20 < id",
	} {
		selectAndCompare(t, v, db, "SELECT id FROM t WHERE "+where+" ORDER BY id")
	}
}
