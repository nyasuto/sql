//go:build linux || darwin

package sqldb

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// failWritesBeyond makes writes past the first n bytes of any file fail until
// the returned function is called.
func failWritesBeyond(t *testing.T, n uint64) func() {
	t.Helper()
	var old syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
		t.Fatal(err)
	}
	set := func(cur uint64) {
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: cur, Max: old.Max}); err != nil {
			t.Fatal(err)
		}
	}
	set(n)
	return func() { set(old.Cur) }
}

// TestSafetyFirstCommitFails covers a new file, which has no earlier content
// that a recovery could restore.
func TestSafetyFirstCommitFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.db")
	db := open(t, path)
	restore := failWritesBeyond(t, 4096) // only the first page fits
	_, err := db.Exec("CREATE TABLE t (id INTEGER PRIMARY KEY)")
	_ = db.Close()
	restore()
	if err == nil {
		t.Fatal("expected the commit to fail")
	}
	db = open(t, path)
	mustExec(t, db, "CREATE TABLE t (id INTEGER PRIMARY KEY)")
	mustExec(t, db, "INSERT INTO t VALUES (1)")
}

// TestSafetyRecoverUnderAnotherName fails a commit on a database opened through
// a symbolic link and reopens it under its real name.
func TestSafetyRecoverUnderAnotherName(t *testing.T) {
	dir := t.TempDir()
	path, link := filepath.Join(dir, "real.db"), filepath.Join(dir, "link.db")
	row := strings.Repeat("x", 3000)
	db := open(t, path)
	mustExec(t, db, "CREATE TABLE t (id INTEGER PRIMARY KEY, s TEXT)")
	for i := range 6 {
		mustExec(t, db, "INSERT INTO t VALUES (?, ?)", i*10, row)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real.db", link); err != nil {
		t.Fatal(err)
	}

	db = open(t, link)
	restore := failWritesBeyond(t, uint64(info.Size()))
	_, err = db.Exec("INSERT INTO t VALUES (5, ?)", row)
	_ = db.Close()
	restore()
	if err == nil {
		t.Fatal("expected the commit to fail")
	}
	if n := count(t, open(t, path), "t"); n != 6 {
		t.Errorf("%d rows, want 6", n)
	}
}

// TestSafetyFailedCommitReportsErrors checks that a database that must be
// reopened never answers as if rows were missing.
func TestSafetyFailedCommitReportsErrors(t *testing.T) {
	db := open(t, filepath.Join(t.TempDir(), "a.db"))
	mustExec(t, db, "CREATE TABLE t (id INTEGER PRIMARY KEY, s TEXT)")
	for i := range 40 {
		mustExec(t, db, "INSERT INTO t VALUES (?, ?)", i, strings.Repeat("x", 1000))
	}
	restore := failWritesBeyond(t, 30000)
	_, err := db.Exec("INSERT INTO t VALUES (100, ?)", strings.Repeat("x", 1000))
	restore()
	if err == nil {
		t.Fatal("expected the commit to fail")
	}
	if rows, err := db.Query("SELECT s FROM t WHERE id = 1"); err == nil {
		t.Errorf("Query returned %d rows and no error", rows.Len())
	}
	if _, err := db.Exec("DELETE FROM t WHERE id = 1"); err == nil {
		t.Error("Exec should fail")
	}
}

// TestSafetyRecoverAfterChdir opens a database by a relative path and changes
// the working directory before a commit fails.
func TestSafetyRecoverAfterChdir(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	db := open(t, "a.db")
	mustExec(t, db, "CREATE TABLE t (id INTEGER PRIMARY KEY, s TEXT)")
	mustExec(t, db, "INSERT INTO t VALUES (1, 'x')")
	t.Chdir(t.TempDir())
	restore := failWritesBeyond(t, 8192+100)
	_, err := db.Exec("INSERT INTO t VALUES (2, ?)", strings.Repeat("x", 4060))
	_ = db.Close()
	restore()
	if err == nil {
		t.Fatal("expected the commit to fail")
	}
	if n := count(t, open(t, filepath.Join(dir, "a.db")), "t"); n != 1 {
		t.Errorf("%d rows, want 1", n)
	}
}

// TestSafetyOldWALNextToSymlink: the first WAL format was put next to the name
// used to open the database. Missing it would leave a half written database.
func TestSafetyOldWALNextToSymlink(t *testing.T) {
	dir := t.TempDir()
	path, link := filepath.Join(dir, "real.db"), filepath.Join(dir, "link.db")
	if err := open(t, path).Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(link+"-wal", []byte("\x00LAW\x01\x00\x00\x00\x00\x10\x00\x00"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(link); err == nil || !strings.Contains(err.Error(), "older version") {
		t.Errorf("err = %v, want one about the older version", err)
	}
}
