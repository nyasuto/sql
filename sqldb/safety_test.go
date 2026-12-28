package sqldb

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSafetyOpenTwice(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("files are not locked on Windows")
	}
	path := filepath.Join(t.TempDir(), "a.db")
	db := open(t, path)
	mustExec(t, db, "CREATE TABLE t (id INTEGER PRIMARY KEY)")
	second, err := Open(path)
	if !errors.Is(err, ErrLocked) {
		t.Errorf("second Open: err = %v, want ErrLocked", err)
	}
	if err == nil {
		queryAll(t, second, "SELECT * FROM t")
	}
	mustExec(t, db, "INSERT INTO t VALUES (1)")
	if err == nil {
		_ = second.Close()
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if n := count(t, open(t, path), "t"); n != 1 {
		t.Errorf("%d rows, want 1", n)
	}
}

func TestSafetyForeignFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notes.db")
	data := bytes.Repeat([]byte("SQLite format 3\x00"), 256)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	db, err := Open(path)
	if !errors.Is(err, ErrNotDatabase) {
		t.Errorf("err = %v, want ErrNotDatabase", err)
	}
	if err == nil {
		_, _ = db.Exec("CREATE TABLE t (id INTEGER PRIMARY KEY)")
		_ = db.Close()
	}
	if now, _ := os.ReadFile(path); !bytes.Equal(now, data) {
		t.Error("the file was changed")
	}
}

// TestOpenCorruptCatalog opens the file twice, since a failed Open must not
// keep it locked.
func TestOpenCorruptCatalog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.db")
	data := bytes.Repeat([]byte{0xff}, 4096)
	copy(data, "CLQS") // the magic number, then a huge number of tables
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := Open(path); err == nil || !strings.Contains(err.Error(), "catalog corrupt") {
			t.Errorf("err = %v, want one about the catalog", err)
		}
	}
}

// TestSafetyTooManyTables creates tables until the catalog page is full, with
// names of different lengths so that every field meets the end of the page.
func TestSafetyTooManyTables(t *testing.T) {
	for length := 5; length < 40; length++ {
		db := openMemory(t, "CREATE TABLE keep (id INTEGER PRIMARY KEY)", "INSERT INTO keep VALUES (1)")
		for i := 0; ; i++ {
			name := fmt.Sprintf("t%0*d", length-1, i)
			if _, err := db.Exec("CREATE TABLE " + name + " (id INTEGER PRIMARY KEY, title TEXT)"); err != nil {
				break
			}
		}
		if n := count(t, db, "keep"); n != 1 {
			t.Errorf("length %d: %d rows, want 1", length, n)
		}
	}
}

// TestSafetyWhereComparesAsColumnType deletes with values as they arrive from
// a web form. Comparing them as text would delete other rows.
func TestSafetyWhereComparesAsColumnType(t *testing.T) {
	db := openMemory(t, "CREATE TABLE t (id INTEGER PRIMARY KEY, n INTEGER)")
	for i, n := range []int{-50, -10, -3, 9, 100} {
		mustExec(t, db, "INSERT INTO t VALUES (?, ?)", i, n)
	}
	mustExec(t, db, "DELETE FROM t WHERE n < ?", "-5")
	mustExec(t, db, "DELETE FROM t WHERE n > ?", "10")
	if got := fmt.Sprint(queryAll(t, db, "SELECT n FROM t")); got != "[[-3] [9]]" {
		t.Errorf("rows left: %s, want [[-3] [9]]", got)
	}
}

func TestSafetyNullPrimaryKey(t *testing.T) {
	db := openMemory(t, "CREATE TABLE t (id INTEGER PRIMARY KEY, s TEXT)", "INSERT INTO t VALUES (1, 'x')")
	for _, query := range []string{"INSERT INTO t (s) VALUES ('no id')", "UPDATE t SET id = NULL"} {
		if _, err := db.Exec(query); err == nil {
			t.Errorf("%s: a row without a primary key was stored as key 0", query)
		}
	}
}

// TestSafetyUnknownColumn: a misspelt condition must not look like "no rows",
// even if no row had to be read.
func TestSafetyUnknownColumn(t *testing.T) {
	db := openMemory(t, "CREATE TABLE t (id INTEGER PRIMARY KEY, n INTEGER)")
	for _, where := range []string{"nosuch = 1", "id = 100 AND nosuch = 1", "nosuch IS NULL OR n = 1", "n LIKE nosuch", "nosuch IS NOT NULL"} {
		if _, err := db.Exec("DELETE FROM t WHERE " + where); err == nil || !strings.Contains(err.Error(), "nosuch") {
			t.Errorf("%s: err = %v, want one about the column", where, err)
		}
	}
}

// TestSafetyReopenWhileForking reopens a database while other goroutines start
// processes, which hold copies of its lock for a moment.
func TestSafetyReopenWhileForking(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.db")
	stop := make(chan struct{})
	var started sync.WaitGroup
	started.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
				_ = exec.Command(os.Args[0], "-test.run=^$").Run()
			}
		}
	})
	defer started.Wait()
	defer close(stop)
	for end := time.Now().Add(500 * time.Millisecond); time.Now().Before(end); {
		db, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLikeWithManyWildcards(t *testing.T) {
	db := openMemory(t, "CREATE TABLE t (id INTEGER PRIMARY KEY, s TEXT)")
	mustExec(t, db, "INSERT INTO t VALUES (1, ?)", strings.Repeat("a", 200))
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = db.Query("SELECT id FROM t WHERE s LIKE ?", strings.Repeat("%a", 20)+"%b")
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("LIKE did not finish")
	}
}

func TestBigIntegerInTextColumn(t *testing.T) {
	db := openMemory(t, "CREATE TABLE t (id INTEGER PRIMARY KEY, isbn TEXT)")
	mustExec(t, db, "INSERT INTO t VALUES (1, ?)", int64(9784101010014))
	if got := queryAll(t, db, "SELECT id FROM t WHERE isbn = ?", int64(9784101010014)); len(got) != 1 {
		t.Errorf("rows = %v, want one", got)
	}
}

// TestErrorHidesValue: an argument in the wrong place may be a secret, and
// errors end up in logs.
func TestErrorHidesValue(t *testing.T) {
	db := openMemory(t, "CREATE TABLE t (id INTEGER PRIMARY KEY, n INTEGER)")
	_, err := db.Exec("INSERT INTO t VALUES (1, ?)", "secret-token")
	if err == nil || strings.Contains(err.Error(), "secret-token") || !strings.Contains(err.Error(), `"n"`) {
		t.Errorf("err = %v, want one that names the column but not the value", err)
	}
	_, err = db.Exec("INSERT INTO t VALUES (1, ?)", "4111111111111111")
	if err == nil || strings.Contains(err.Error(), "4111") || !strings.Contains(err.Error(), `"n"`) {
		t.Errorf("err = %v, want one that names the column but not the value", err)
	}
}

// TestSafetyFailedTxExec covers failures before and in the engine.
func TestSafetyFailedTxExec(t *testing.T) {
	db := openMemory(t, "CREATE TABLE t (id INTEGER PRIMARY KEY)")
	for _, query := range []string{"DELETE FROM t WHER id = 1", "INSERT INTO missing VALUES (1)"} {
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		mustExec(t, tx, "INSERT INTO t VALUES (1)")
		if _, err := tx.Exec(query); err == nil {
			t.Fatalf("%s: expected an error", query)
		}
		if err := tx.Commit(); !errors.Is(err, ErrTxFailed) {
			t.Errorf("%s: Commit = %v, want ErrTxFailed", query, err)
		}
		// No Rollback: the DB must not stay locked by the failed Commit.
		if n := count(t, db, "t"); n != 0 {
			t.Errorf("%s: %d rows, want 0", query, n)
		}
	}
}

// TestSafetyCommitFailsBeforeWriting makes the WAL impossible to create. The
// database file is untouched, so the DB must stay usable.
func TestSafetyCommitFailsBeforeWriting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.db")
	db := open(t, path)
	mustExec(t, db, "CREATE TABLE t (id INTEGER PRIMARY KEY)")
	wal := path + "-wal"
	if err := os.Mkdir(wal, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO t VALUES (1)"); err == nil {
		t.Fatal("expected the commit to fail")
	}
	// Exec would hide a Tx.Commit that does not end the transaction.
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, tx, "INSERT INTO t VALUES (1)")
	if err := tx.Commit(); err == nil {
		t.Fatal("expected the commit to fail")
	}
	if err := os.Remove(wal); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := db.Exec("INSERT INTO t VALUES (2)")
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the DB is still locked by the failed commit")
	}
	if got := fmt.Sprint(queryAll(t, db, "SELECT id FROM t")); got != "[[2]]" {
		t.Errorf("rows = %s, want [[2]]", got)
	}
}
