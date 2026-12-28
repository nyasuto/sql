package testutil_test

import (
	"database/sql"
	"fmt"
	"testing"

	_ "github.com/mattn/go-sqlite3"
	"github.com/nyasuto/sql/internal/compiler"
	"github.com/nyasuto/sql/internal/storage"
	"github.com/nyasuto/sql/internal/vm"
)

// setupOurEngine creates our VM with a table ready for benchmarks.
func setupOurEngine(b *testing.B) *vm.VM {
	b.Helper()
	v, err := vm.New(storage.NewMemoryPager())
	if err != nil {
		b.Fatal(err)
	}
	p := compiler.NewParser("CREATE TABLE bench (id INTEGER PRIMARY KEY, name TEXT, value INTEGER)")
	stmt, err := p.Parse()
	if err != nil {
		b.Fatal(err)
	}
	if _, err := v.Execute(stmt); err != nil {
		b.Fatal(err)
	}
	return v
}

// setupSQLiteEngine creates a SQLite connection with a table ready for benchmarks.
func setupSQLiteEngine(b *testing.B) *sql.DB {
	b.Helper()
	dbPath := b.TempDir() + "/bench.db"
	db, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = db.Close() })

	_, err = db.Exec("CREATE TABLE bench (id INTEGER PRIMARY KEY, name TEXT, value INTEGER)")
	if err != nil {
		b.Fatal(err)
	}
	return db
}

// execOurStmt parses and executes a SQL statement on our engine.
func execOurStmt(b *testing.B, v *vm.VM, sqlStr string) {
	b.Helper()
	p := compiler.NewParser(sqlStr)
	stmt, err := p.Parse()
	if err != nil {
		b.Fatalf("parse %q: %v", sqlStr, err)
	}
	if _, err := v.Execute(stmt); err != nil {
		b.Fatalf("execute %q: %v", sqlStr, err)
	}
}

// --- INSERT Benchmarks ---

func BenchmarkOurs_Insert10000(b *testing.B) {
	for n := 0; n < b.N; n++ {
		v := setupOurEngine(b)
		for i := 1; i <= 10000; i++ {
			execOurStmt(b, v, fmt.Sprintf("INSERT INTO bench (id, name, value) VALUES (%d, 'user%d', %d)", i, i, i*10))
		}
	}
}

func BenchmarkSQLite_Insert10000(b *testing.B) {
	for n := 0; n < b.N; n++ {
		db := setupSQLiteEngine(b)
		tx, err := db.Begin()
		if err != nil {
			b.Fatal(err)
		}
		for i := 1; i <= 10000; i++ {
			_, err := tx.Exec(fmt.Sprintf("INSERT INTO bench (id, name, value) VALUES (%d, 'user%d', %d)", i, i, i*10))
			if err != nil {
				b.Fatal(err)
			}
		}
		if err := tx.Commit(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkOurs_Insert100000(b *testing.B) {
	for n := 0; n < b.N; n++ {
		v := setupOurEngine(b)
		for i := 1; i <= 100000; i++ {
			execOurStmt(b, v, fmt.Sprintf("INSERT INTO bench (id, name, value) VALUES (%d, 'user%d', %d)", i, i, i*10))
		}
	}
}

func BenchmarkSQLite_Insert100000(b *testing.B) {
	for n := 0; n < b.N; n++ {
		db := setupSQLiteEngine(b)
		tx, err := db.Begin()
		if err != nil {
			b.Fatal(err)
		}
		for i := 1; i <= 100000; i++ {
			_, err := tx.Exec(fmt.Sprintf("INSERT INTO bench (id, name, value) VALUES (%d, 'user%d', %d)", i, i, i*10))
			if err != nil {
				b.Fatal(err)
			}
		}
		if err := tx.Commit(); err != nil {
			b.Fatal(err)
		}
	}
}

// --- SELECT Benchmarks (key lookup via B-Tree) ---

func BenchmarkOurs_SelectByKey(b *testing.B) {
	v := setupOurEngine(b)
	for i := 1; i <= 10000; i++ {
		execOurStmt(b, v, fmt.Sprintf("INSERT INTO bench (id, name, value) VALUES (%d, 'user%d', %d)", i, i, i*10))
	}

	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		execOurStmt(b, v, "SELECT * FROM bench WHERE id = 5000")
	}
}

func BenchmarkSQLite_SelectByKey(b *testing.B) {
	db := setupSQLiteEngine(b)
	tx, err := db.Begin()
	if err != nil {
		b.Fatal(err)
	}
	for i := 1; i <= 10000; i++ {
		_, err := tx.Exec(fmt.Sprintf("INSERT INTO bench (id, name, value) VALUES (%d, 'user%d', %d)", i, i, i*10))
		if err != nil {
			b.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		rows, err := db.Query("SELECT * FROM bench WHERE id = 5000")
		if err != nil {
			b.Fatal(err)
		}
		for rows.Next() {
			var id, value int
			var name string
			if err := rows.Scan(&id, &name, &value); err != nil {
				b.Fatal(err)
			}
		}
		_ = rows.Close()
	}
}

// --- SELECT Full Scan Benchmarks ---

func BenchmarkOurs_SelectFullScan(b *testing.B) {
	v := setupOurEngine(b)
	for i := 1; i <= 10000; i++ {
		execOurStmt(b, v, fmt.Sprintf("INSERT INTO bench (id, name, value) VALUES (%d, 'user%d', %d)", i, i, i*10))
	}

	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		execOurStmt(b, v, "SELECT * FROM bench")
	}
}

func BenchmarkSQLite_SelectFullScan(b *testing.B) {
	db := setupSQLiteEngine(b)
	tx, err := db.Begin()
	if err != nil {
		b.Fatal(err)
	}
	for i := 1; i <= 10000; i++ {
		_, err := tx.Exec(fmt.Sprintf("INSERT INTO bench (id, name, value) VALUES (%d, 'user%d', %d)", i, i, i*10))
		if err != nil {
			b.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		rows, err := db.Query("SELECT * FROM bench")
		if err != nil {
			b.Fatal(err)
		}
		for rows.Next() {
			var id, value int
			var name string
			if err := rows.Scan(&id, &name, &value); err != nil {
				b.Fatal(err)
			}
		}
		_ = rows.Close()
	}
}

// --- SELECT with PK Range Scan Benchmarks ---

func BenchmarkOurs_SelectPKRange(b *testing.B) {
	v := setupOurEngine(b)
	for i := 1; i <= 10000; i++ {
		execOurStmt(b, v, fmt.Sprintf("INSERT INTO bench (id, name, value) VALUES (%d, 'user%d', %d)", i, i, i*10))
	}

	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		execOurStmt(b, v, "SELECT * FROM bench WHERE id >= 4000 AND id <= 6000")
	}
}

func BenchmarkSQLite_SelectPKRange(b *testing.B) {
	db := setupSQLiteEngine(b)
	tx, err := db.Begin()
	if err != nil {
		b.Fatal(err)
	}
	for i := 1; i <= 10000; i++ {
		_, err := tx.Exec(fmt.Sprintf("INSERT INTO bench (id, name, value) VALUES (%d, 'user%d', %d)", i, i, i*10))
		if err != nil {
			b.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		rows, err := db.Query("SELECT * FROM bench WHERE id >= 4000 AND id <= 6000")
		if err != nil {
			b.Fatal(err)
		}
		for rows.Next() {
			var id, value int
			var name string
			if err := rows.Scan(&id, &name, &value); err != nil {
				b.Fatal(err)
			}
		}
		_ = rows.Close()
	}
}

// --- SELECT with Non-PK Range Filter Benchmarks ---

func BenchmarkOurs_SelectRange(b *testing.B) {
	v := setupOurEngine(b)
	for i := 1; i <= 10000; i++ {
		execOurStmt(b, v, fmt.Sprintf("INSERT INTO bench (id, name, value) VALUES (%d, 'user%d', %d)", i, i, i*10))
	}

	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		execOurStmt(b, v, "SELECT * FROM bench WHERE value >= 5000 AND value <= 6000")
	}
}

func BenchmarkSQLite_SelectRange(b *testing.B) {
	db := setupSQLiteEngine(b)
	tx, err := db.Begin()
	if err != nil {
		b.Fatal(err)
	}
	for i := 1; i <= 10000; i++ {
		_, err := tx.Exec(fmt.Sprintf("INSERT INTO bench (id, name, value) VALUES (%d, 'user%d', %d)", i, i, i*10))
		if err != nil {
			b.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		rows, err := db.Query("SELECT * FROM bench WHERE value >= 5000 AND value <= 6000")
		if err != nil {
			b.Fatal(err)
		}
		for rows.Next() {
			var id, value int
			var name string
			if err := rows.Scan(&id, &name, &value); err != nil {
				b.Fatal(err)
			}
		}
		_ = rows.Close()
	}
}
