package sqldb

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func open(t *testing.T, path string) *DB {
	t.Helper()
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func openMemory(t *testing.T, schema ...string) *DB {
	t.Helper()
	db := open(t, Memory)
	for _, query := range schema {
		mustExec(t, db, query)
	}
	return db
}

type execer interface {
	Exec(query string, args ...any) (Result, error)
}

type querier interface {
	Query(query string, args ...any) (*Rows, error)
}

func mustExec(t *testing.T, e execer, query string, args ...any) {
	t.Helper()
	if _, err := e.Exec(query, args...); err != nil {
		t.Fatalf("Exec(%q, %v): %v", query, args, err)
	}
}

func queryAll(t *testing.T, q querier, query string, args ...any) [][]any {
	t.Helper()
	rows, err := q.Query(query, args...)
	if err != nil {
		t.Fatalf("Query(%q, %v): %v", query, args, err)
	}
	var all [][]any
	for rows.Next() {
		row := make([]any, len(rows.Columns()))
		dest := make([]any, len(row))
		for i := range row {
			dest[i] = &row[i]
		}
		if err := rows.Scan(dest...); err != nil {
			t.Fatal(err)
		}
		all = append(all, row)
	}
	return all
}

func count(t *testing.T, q querier, table string) int64 {
	t.Helper()
	return queryAll(t, q, "SELECT COUNT(*) FROM "+table)[0][0].(int64)
}

func TestSafetyValuesSurviveReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.db")
	want := [][]any{
		{int64(-1), "O'Brien"},
		{int64(1), "'); DELETE FROM people; --"},
		{int64(2), "吾輩は'猫'である ? | \x00\n"},
		{int64(3), ""},
		{int64(4), nil},
	}

	db := open(t, path)
	mustExec(t, db, "CREATE TABLE people (id INTEGER PRIMARY KEY, name TEXT)")
	for _, row := range want {
		mustExec(t, db, "INSERT INTO people VALUES (?, ?)", row...)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db = open(t, path)
	if got := queryAll(t, db, "SELECT * FROM people ORDER BY id"); !reflect.DeepEqual(got, want) {
		t.Errorf("rows = %q, want %q", got, want)
	}
	for _, row := range want[:4] {
		got := queryAll(t, db, "SELECT id FROM people WHERE name = ?", row[1])
		if !reflect.DeepEqual(got, [][]any{{row[0]}}) {
			t.Errorf("search for %q = %v, want id %v", row[1], got, row[0])
		}
	}
}

func TestArgTypes(t *testing.T) {
	type userID string
	db := openMemory(t, "CREATE TABLE t (n INTEGER, s TEXT)")
	tests := []struct {
		n, s any
		want []any
	}{
		{1, "a", []any{int64(1), "a"}},
		{int8(-2), userID("b"), []any{int64(-2), "b"}},
		{uint16(3), 45, []any{int64(3), "45"}},
		{true, sql.NullString{String: "c", Valid: true}, []any{int64(1), "c"}},
		{false, sql.NullString{}, []any{int64(0), nil}},
		{"6", nil, []any{int64(6), nil}},
		{nil, (*sql.NullString)(nil), []any{nil, nil}},
	}
	for _, tt := range tests {
		mustExec(t, db, "DELETE FROM t")
		mustExec(t, db, "INSERT INTO t VALUES (?, ?)", tt.n, tt.s)
		if got := queryAll(t, db, "SELECT * FROM t")[0]; !reflect.DeepEqual(got, tt.want) {
			t.Errorf("(%#v, %#v) stored as %#v, want %#v", tt.n, tt.s, got, tt.want)
		}
	}

	mustExec(t, db, "DELETE FROM t")
	for _, bad := range []any{1.5, []byte("x"), time.Now(), int64(1) << 31, uint64(1) << 63, "abc", struct{}{}} {
		if _, err := db.Exec("INSERT INTO t (n) VALUES (?)", bad); err == nil {
			t.Errorf("Exec with %T(%v): expected error", bad, bad)
		}
	}
	if n := count(t, db, "t"); n != 0 {
		t.Errorf("rejected values left %d rows", n)
	}
}

func TestScan(t *testing.T) {
	db := openMemory(t, "CREATE TABLE t (n INTEGER, s TEXT, e TEXT, z TEXT)", "INSERT INTO t VALUES (300, 'x', '', NULL)")
	row := func() *Rows {
		rows, err := db.Query("SELECT * FROM t")
		if err != nil {
			t.Fatal(err)
		}
		if !rows.Next() {
			t.Fatal("no row")
		}
		return rows
	}

	var (
		n        int
		s        string
		empty, z sql.NullString
		pn       *int64
		ps, pz   *string
		ns       string
		f        float64
		a        any
	)
	if err := row().Scan(&n, &s, &empty, &z); err != nil {
		t.Fatal(err)
	}
	if n != 300 || s != "x" || !empty.Valid || empty.String != "" || z.Valid {
		t.Errorf("got %v %v %+v %+v", n, s, empty, z)
	}
	if err := row().Scan(&pn, &ps, &a, &pz); err != nil {
		t.Fatal(err)
	}
	if *pn != 300 || *ps != "x" || a != "" || pz != nil {
		t.Errorf("got %v %v %#v %v", *pn, *ps, a, pz)
	}
	if err := row().Scan(&ns, &s, &s, &a); err != nil {
		t.Fatal(err)
	}
	if ns != "300" || a != nil {
		t.Errorf("got %q %v", ns, a)
	}
	if err := row().Scan(&f, &a, &a, &a); err != nil || f != 300 {
		t.Errorf("got %v, err %v", f, err)
	}

	var small int8
	var flag bool
	bad := []struct {
		name string
		dest []any
	}{
		{"NULL into string", []any{&n, &s, &s, &s}},
		{"text into int", []any{&n, &n, &a, &a}},
		{"overflow", []any{&small, &a, &a, &a}},
		{"300 into bool", []any{&flag, &a, &a, &a}},
		{"not a pointer", []any{n, &a, &a, &a}},
		{"nil", []any{nil, &a, &a, &a}},
		{"too few", []any{&n}},
	}
	for _, tt := range bad {
		if err := row().Scan(tt.dest...); err == nil {
			t.Errorf("%s: expected error", tt.name)
		}
	}

	rows := row()
	if rows.Next() || rows.Scan(&a, &a, &a, &a) == nil {
		t.Error("rows should be exhausted after one row")
	}
}

func TestSafetyRejectedStatements(t *testing.T) {
	db := openMemory(t, "CREATE TABLE t (id INTEGER PRIMARY KEY)", "INSERT INTO t VALUES (1)")
	for _, query := range []string{
		"SELECT * FROM t", "BEGIN", "COMMIT", "ROLLBACK", "", "nonsense",
		"INSERT INTO t VALUES (?)", "DELETE FROM t; DELETE FROM t", "DELETE FROM t WHER id = 9",
	} {
		if _, err := db.Exec(query); err == nil {
			t.Errorf("Exec(%q): expected error", query)
		}
	}
	for _, query := range []string{"DELETE FROM t", "BEGIN", "SELECT nope FROM t", "SELECT * FROM t WHERE id = ?"} {
		if _, err := db.Query(query); err == nil {
			t.Errorf("Query(%q): expected error", query)
		}
	}
	if n := count(t, db, "t"); n != 1 {
		t.Errorf("table has %d rows, want 1", n)
	}
}

func TestSafetyFailedExecChangesNothing(t *testing.T) {
	db := openMemory(t, "CREATE TABLE t (id INTEGER PRIMARY KEY, s TEXT)")
	for id := 1; id <= 3; id++ {
		mustExec(t, db, "INSERT INTO t VALUES (?, 'x')", id)
	}
	before := queryAll(t, db, "SELECT * FROM t")
	// Row 1 becomes 9, then row 2 collides with it.
	if _, err := db.Exec("UPDATE t SET id = 9"); err == nil {
		t.Fatal("expected duplicate key error")
	}
	if got := queryAll(t, db, "SELECT * FROM t"); !reflect.DeepEqual(got, before) {
		t.Errorf("rows = %v, want %v", got, before)
	}
}

func TestExecResult(t *testing.T) {
	db := openMemory(t)
	for _, tt := range []struct {
		query string
		want  int64
	}{
		{"CREATE TABLE t (id INTEGER PRIMARY KEY, n INTEGER)", 0},
		{"INSERT INTO t VALUES (1, 5)", 1},
		{"INSERT INTO t VALUES (2, 6)", 1},
		{"UPDATE t SET n = 5", 2},
		{"UPDATE t SET n = 7 WHERE id = 3", 0},
		{"DELETE FROM t WHERE id = 1", 1},
	} {
		result, err := db.Exec(tt.query)
		if err != nil {
			t.Fatal(err)
		}
		if result.RowsAffected != tt.want {
			t.Errorf("%s: RowsAffected = %d, want %d", tt.query, result.RowsAffected, tt.want)
		}
	}
	if _, err := db.Exec("INSERT INTO t VALUES (2, 0)"); !errors.Is(err, ErrDuplicateKey) {
		t.Errorf("err = %v, want ErrDuplicateKey", err)
	}
}

func TestRowsClose(t *testing.T) {
	db := openMemory(t, "CREATE TABLE t (id INTEGER)", "INSERT INTO t VALUES (1)")
	rows, err := db.Query("SELECT * FROM t")
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(rows.Close(), rows.Close(), rows.Err()); err != nil {
		t.Error(err)
	}
	if rows.Next() {
		t.Error("Next after Close = true")
	}
}

func TestTx(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.db")
	db := open(t, path)
	mustExec(t, db, "CREATE TABLE t (id INTEGER PRIMARY KEY)")

	begin := func() *Tx {
		t.Helper()
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		return tx
	}

	tx := begin()
	mustExec(t, tx, "INSERT INTO t VALUES (1)")
	mustExec(t, tx, "INSERT INTO t VALUES (2)")
	if n := count(t, tx, "t"); n != 2 {
		t.Errorf("transaction sees %d rows, want 2", n)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	_, execErr := tx.Exec("DELETE FROM t")
	for name, err := range map[string]error{
		"Commit": tx.Commit(), "Rollback": tx.Rollback(), "Exec": execErr,
	} {
		if !errors.Is(err, ErrTxDone) {
			t.Errorf("%s after Commit = %v, want ErrTxDone", name, err)
		}
	}

	tx = begin()
	mustExec(t, tx, "DELETE FROM t")
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}

	tx = begin()
	mustExec(t, tx, "INSERT INTO t VALUES (3)")
	if _, err := tx.Exec("INSERT INTO t VALUES (3)"); err == nil {
		t.Error("expected duplicate key error")
	}
	if err := tx.Commit(); !errors.Is(err, ErrTxFailed) {
		t.Errorf("Commit after a failed Exec = %v, want ErrTxFailed", err)
	}
	if err := tx.Rollback(); !errors.Is(err, ErrTxDone) {
		t.Errorf("Rollback after a failed Commit = %v, want ErrTxDone", err)
	}
	if n := count(t, db, "t"); n != 2 {
		t.Errorf("table has %d rows, want 2", n)
	}

	// Close with an open transaction discards it.
	tx = begin()
	mustExec(t, tx, "DELETE FROM t")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); !errors.Is(err, ErrClosed) {
		t.Errorf("Commit after Close = %v, want ErrClosed", err)
	}
	if n := count(t, open(t, path), "t"); n != 2 {
		t.Errorf("table has %d rows after reopen, want 2", n)
	}
}

func TestClosed(t *testing.T) {
	db := openMemory(t, "CREATE TABLE t (id INTEGER)")
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	waiting := make(chan error)
	go func() {
		_, err := db.Exec("DELETE FROM t")
		waiting <- err
	}()
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	_, queryErr := db.Query("SELECT * FROM t")
	_, beginErr := db.Begin()
	for name, err := range map[string]error{
		"waiting Exec": <-waiting, "Query": queryErr, "Begin": beginErr, "Rollback": tx.Rollback(),
	} {
		if !errors.Is(err, ErrClosed) {
			t.Errorf("%s = %v, want ErrClosed", name, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
}

func TestOpenError(t *testing.T) {
	if _, err := Open(filepath.Join(t.TempDir(), "missing", "x.db")); err == nil {
		t.Error("expected error")
	}
}

// TestSafetyConcurrentLoans lets many goroutines compete for the same books. Each
// book must be lent exactly once.
func TestSafetyConcurrentLoans(t *testing.T) {
	const books, borrowers = 10, 8
	db := openMemory(t,
		"CREATE TABLE books (id INTEGER PRIMARY KEY, borrower INTEGER)",
		"CREATE TABLE loans (book INTEGER, borrower INTEGER)")
	for id := range books {
		mustExec(t, db, "INSERT INTO books VALUES (?, NULL)", id)
	}

	lend := func(book, borrower int) error {
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		rows, err := tx.Query("SELECT id FROM books WHERE id = ? AND borrower IS NULL", book)
		if err != nil || !rows.Next() {
			return err
		}
		if _, err := tx.Exec("UPDATE books SET borrower = ? WHERE id = ?", borrower, book); err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO loans VALUES (?, ?)", book, borrower); err != nil {
			return err
		}
		return tx.Commit()
	}

	var wg sync.WaitGroup
	for borrower := range borrowers {
		wg.Go(func() {
			for book := range books {
				if err := lend(book, borrower); err != nil {
					t.Error(err)
				}
				if _, err := db.Query("SELECT * FROM loans"); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	if n := count(t, db, "loans"); n != books {
		t.Errorf("%d loans, want %d", n, books)
	}
}

func TestSafetyManyRowsInTwoTables(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.db")
	db := open(t, path)
	for i, table := range []string{"a", "b"} {
		mustExec(t, db, fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY, s TEXT)", table))
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		for id := range 2000 {
			mustExec(t, tx, fmt.Sprintf("INSERT INTO %s VALUES (?, ?)", table), id, strings.Repeat("x", id%(50*(i+1))))
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = open(t, path)
	for _, table := range []string{"a", "b"} {
		if n := count(t, db, table); n != 2000 {
			t.Errorf("table %s has %d rows, want 2000", table, n)
		}
	}
}
