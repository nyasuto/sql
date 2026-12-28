package sqldb

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

const crashPathEnv = "SQLDB_CRASH_TEST_PATH"

// TestSafetyKillDuringWrites kills a writing process with SIGKILL again and again.
// Every acknowledged loan must survive, and the two tables must always agree.
//
// The kill rarely hits the short time in which files are written, and the kernel
// keeps unsynced data. TestSafetyCrashAtEveryStep in internal/storage covers both.
func TestSafetyKillDuringWrites(t *testing.T) {
	if path := os.Getenv(crashPathEnv); path != "" {
		writeUntilKilled(t, path)
		return
	}

	path := filepath.Join(t.TempDir(), "library.db")
	db := open(t, path)
	mustExec(t, db, "CREATE TABLE loans (id INTEGER PRIMARY KEY, who TEXT)")
	mustExec(t, db, "CREATE TABLE counter (id INTEGER PRIMARY KEY, n INTEGER)")
	mustExec(t, db, "INSERT INTO counter VALUES (1, 0)")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	acknowledged := int64(0)
	for round := range 15 {
		last := runAndKill(t, path, time.Duration(5+round*7)*time.Millisecond)
		acknowledged = max(acknowledged, last)

		db := open(t, path)
		n := queryAll(t, db, "SELECT n FROM counter WHERE id = 1")[0][0].(int64)
		loans := queryAll(t, db, "SELECT COUNT(*), MAX(id) FROM loans")[0]
		if loans[0] != n || (n > 0 && loans[1] != n) {
			t.Fatalf("round %d: counter is %d but loans has %v rows, max id %v", round, n, loans[0], loans[1])
		}
		if n < acknowledged || n > acknowledged+1 {
			t.Fatalf("round %d: %d loans stored, %d acknowledged", round, n, acknowledged)
		}
		acknowledged = n
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if acknowledged == 0 {
		t.Fatal("the writer never committed anything")
	}
	t.Logf("%d loans survived", acknowledged)
}

// runAndKill starts a writer, kills it after it has been writing for the given
// time, and returns the last id it reported as committed.
func runAndKill(t *testing.T, path string, after time.Duration) int64 {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestSafetyKillDuringWrites$")
	cmd.Env = append(os.Environ(), crashPathEnv+"="+path)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	last := int64(0)
	lines := bufio.NewScanner(stdout)
	for lines.Scan() {
		id, err := strconv.ParseInt(lines.Text(), 10, 64)
		if err != nil {
			t.Fatalf("writer said %q", lines.Text())
		}
		if last == 0 {
			time.AfterFunc(after, func() { _ = cmd.Process.Kill() })
		}
		last = id
	}
	_ = cmd.Wait() // killed, so always an error
	return last
}

func writeUntilKilled(t *testing.T, path string) {
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	id := queryAll(t, db, "SELECT n FROM counter WHERE id = 1")[0][0].(int64)
	for {
		id++
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		mustExec(t, tx, "INSERT INTO loans VALUES (?, ?)", id, "O'Brien with a rather long name to fill the pages")
		mustExec(t, tx, "UPDATE counter SET n = ? WHERE id = 1", id)
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		_, _ = os.Stdout.WriteString(strconv.FormatInt(id, 10) + "\n")
	}
}
