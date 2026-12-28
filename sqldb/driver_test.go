package sqldb

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func openSQL(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqldb", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func execSQL(t *testing.T, db *sql.DB, query string, args ...any) int64 {
	t.Helper()
	result, err := db.Exec(query, args...)
	if err != nil {
		t.Fatalf("Exec(%q): %v", query, err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestDriver(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.db")
	db := openSQL(t, path)
	execSQL(t, db, "CREATE TABLE books (id INTEGER PRIMARY KEY, title TEXT, borrower TEXT)")

	insert, err := db.Prepare("INSERT INTO books VALUES (?, ?, ?)")
	if err != nil {
		t.Fatal(err)
	}
	for id, title := range []string{"It's", "こころ", "Emma"} {
		if _, err := insert.Exec(id, title, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := insert.Close(); err != nil {
		t.Fatal(err)
	}

	if n := execSQL(t, db, "INSERT INTO books VALUES (9, 'x', NULL)"); n != 1 {
		t.Errorf("INSERT affected %d rows, want 1", n)
	}
	if n := execSQL(t, db, "DELETE FROM books WHERE id >= 9"); n != 1 {
		t.Errorf("DELETE affected %d rows, want 1", n)
	}

	// RowsAffected tells whether the book was still available.
	lend := "UPDATE books SET borrower = ? WHERE id = ? AND borrower IS NULL"
	if n := execSQL(t, db, lend, "O'Brien", 1); n != 1 {
		t.Errorf("first loan affected %d rows, want 1", n)
	}
	if n := execSQL(t, db, lend, "Sato", 1); n != 0 {
		t.Errorf("second loan affected %d rows, want 0", n)
	}

	var title string
	var borrower sql.NullString
	if err := db.QueryRow("SELECT title, borrower FROM books WHERE id = ?", 1).Scan(&title, &borrower); err != nil {
		t.Fatal(err)
	}
	if title != "こころ" || borrower.String != "O'Brien" {
		t.Errorf("got %q lent to %q", title, borrower.String)
	}
	if err := db.QueryRow("SELECT title FROM books WHERE id = 9").Scan(&title); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("missing row: %v, want ErrNoRows", err)
	}
	if _, err := db.Exec("DELETE FROM books WHERE id = ?", sql.Named("id", 1)); err == nil {
		t.Error("named argument: expected error")
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := openSQL(t, path).QueryRow("SELECT COUNT(*) FROM books").Scan(&n); err != nil || n != 3 {
		t.Errorf("after reopen: %d rows, err %v, want 3", n, err)
	}
}

func TestDriverTx(t *testing.T) {
	db := openSQL(t, Memory)
	execSQL(t, db, "CREATE TABLE t (id INTEGER PRIMARY KEY)")

	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec("INSERT INTO t VALUES (1)"); err != nil {
		t.Fatal(err)
	}
	// Another connection waits for the transaction, but not past its deadline.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := db.ExecContext(ctx, "INSERT INTO t VALUES (2)"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Exec during a transaction = %v, want DeadlineExceeded", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	// A failed Commit must not leave the database locked.
	if tx, err = db.Begin(); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec("INSERT INTO t VALUES (1)"); err == nil {
		t.Error("expected duplicate key error")
	}
	if err := tx.Commit(); !errors.Is(err, ErrTxFailed) {
		t.Errorf("Commit = %v, want ErrTxFailed", err)
	}

	if tx, err = db.Begin(); err != nil {
		t.Fatal(err)
	}
	result, err := tx.Exec("DELETE FROM t")
	if err != nil {
		t.Fatal(err)
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		t.Errorf("DELETE affected %d rows, err %v, want 1", n, err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM t").Scan(&n); err != nil || n != 1 {
		t.Errorf("%d rows, err %v, want 1", n, err)
	}
}

func TestDriverCanceledContext(t *testing.T) {
	db := openSQL(t, Memory)
	execSQL(t, db, "CREATE TABLE t (id INTEGER PRIMARY KEY)")
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for i := range 50 {
		if _, err := conn.ExecContext(ctx, "INSERT INTO t VALUES (?)", i); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	}
}
