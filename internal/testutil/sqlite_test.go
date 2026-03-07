package testutil_test

import (
	"database/sql"
	"testing"

	_ "github.com/mattn/go-sqlite3"
)

func TestSQLiteReference(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	db, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		t.Fatalf("failed to open sqlite3: %v", err)
	}
	defer func() { _ = db.Close() }()

	_, err = db.Exec("CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT, email TEXT)")
	if err != nil {
		t.Fatalf("failed to create table: %v", err)
	}

	_, err = db.Exec("INSERT INTO users (id, name, email) VALUES (1, 'Alice', 'alice@example.com')")
	if err != nil {
		t.Fatalf("failed to insert: %v", err)
	}

	var id int
	var name, email string
	err = db.QueryRow("SELECT id, name, email FROM users WHERE id = 1").Scan(&id, &name, &email)
	if err != nil {
		t.Fatalf("failed to select: %v", err)
	}

	if id != 1 || name != "Alice" || email != "alice@example.com" {
		t.Errorf("unexpected result: id=%d, name=%s, email=%s", id, name, email)
	}
}
