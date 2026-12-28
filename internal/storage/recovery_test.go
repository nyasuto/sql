package storage

import (
	"bytes"
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

const testDB = "/data/test.db"

// commitPages makes the database contain exactly one page per letter of want,
// which must not be shorter than the database, and commits.
func commitPages(p *Pager, want string) error {
	if err := p.BeginTransaction(); err != nil {
		return err
	}
	for i, letter := range []byte(want) {
		var page []byte
		var err error
		if uint32(i) < p.NumPages() {
			page, err = p.GetPage(uint32(i))
		} else {
			_, page, err = p.AllocatePage()
		}
		if err != nil {
			return err
		}
		copy(page, bytes.Repeat([]byte{letter}, PageSize))
	}
	return p.CommitTransaction()
}

// readPages opens the database and returns one letter per page.
func readPages(fsys fileSystem) (string, error) {
	p, err := openPager(fsys, testDB)
	if err != nil {
		return "", err
	}
	var letters strings.Builder
	for i := range p.NumPages() {
		page, err := p.GetPage(i)
		if err != nil {
			return "", err
		}
		if n := bytes.Count(page, page[:1]); n != PageSize {
			return "", fmt.Errorf("page %d is half written", i)
		}
		letters.WriteByte(page[0])
	}
	return letters.String(), p.Close()
}

// The states of the database after each commit of a scenario. The first commit
// creates the file, the others change, add and keep pages.
var commitScenario = []string{"", "ab", "aBc", "ABcde"}

// runCommits performs the commits of the scenario and returns how many of them
// returned success.
func runCommits(fsys fileSystem) int {
	acknowledged := 0
	p, err := openPager(fsys, testDB)
	if err != nil {
		return 0
	}
	for _, want := range commitScenario[1:] {
		if err := commitPages(p, want); err != nil {
			break
		}
		acknowledged++
	}
	return acknowledged
}

// TestSafetyCrashAtEveryStep stops the commits, and then the recovery, at every
// operation that touches a file. Whether the process was killed or the power
// failed, the next open must find the state after the last acknowledged commit
// or, since the answer may have been lost, after the one that was running.
func TestSafetyCrashAtEveryStep(t *testing.T) {
	complete := newCrashFS()
	if n := runCommits(complete); n != len(commitScenario)-1 {
		t.Fatalf("only %d commits succeeded", n)
	}

	restarts := map[string]*rand.Rand{"killed": nil}
	for seed := range int64(20) {
		restarts[fmt.Sprintf("power failure %d", seed)] = rand.New(rand.NewSource(seed))
	}
	// The last value does not stop the commits, only what comes after them.
	for stopAt := 1; stopAt <= complete.steps+1; stopAt++ {
		for name, rng := range restarts {
			fsys := newCrashFS()
			fsys.stopAt = stopAt
			acknowledged := runCommits(fsys)

			allowed := commitScenario[acknowledged:min(acknowledged+2, len(commitScenario))]
			check := func(when string, fsys *crashFS) {
				got, err := readPages(fsys)
				if err != nil {
					t.Errorf("%s at step %d, %s: %v", name, stopAt, when, err)
					return
				}
				for _, want := range allowed {
					if got == want {
						return
					}
				}
				t.Errorf("%s at step %d, %s: database is %q, want one of %q", name, stopAt, when, got, allowed)
			}
			check("reopened", fsys.restart(rng))

			for recoveryStop := 1; ; recoveryStop++ {
				again := fsys.restart(rng)
				again.stopAt = recoveryStop
				_, _ = readPages(again)
				check(fmt.Sprintf("recovery stopped at step %d", recoveryStop), again.restart(rng))
				if again.steps < recoveryStop {
					break
				}
			}
		}
	}
}

// TestSafetyFailedCommitIsUndone lets one operation of a commit fail while the
// process goes on. A commit that returned an error must not be found later.
func TestSafetyFailedCommitIsUndone(t *testing.T) {
	const before, after = "ab", "aBc"
	failures := 0
	for failAt := 1; ; failAt++ {
		fsys := newCrashFS()
		p, err := openPager(fsys, testDB)
		if err != nil {
			t.Fatal(err)
		}
		if err := commitPages(p, before); err != nil {
			t.Fatal(err)
		}

		fsys.steps, fsys.stopAt, fsys.failOnce = 0, failAt, true
		err = commitPages(p, after)
		if fsys.steps < failAt {
			break // every operation has failed once
		}
		want := after
		if err != nil {
			failures++
			want = before
			_ = p.RollbackTransaction()

			// Unless the database file may have been touched, the pager must
			// stay usable. Otherwise nothing may be read from it.
			_, readErr := p.GetPage(0)
			if touched := p.failed != nil; touched != (readErr != nil) {
				t.Errorf("failure at step %d (%s): GetPage err = %v", failAt, fsys.stoppedFor, readErr)
			}
			if fsys.stoppedFor == testDB && p.failed == nil {
				t.Errorf("failure at step %d: pager is in use although the database file is half written", failAt)
			}
		}
		if err := p.Close(); err != nil {
			t.Errorf("failure at step %d: Close: %v", failAt, err)
		}
		if got, err := readPages(fsys); err != nil || got != want {
			t.Errorf("failure at step %d (%s): database is %q, want %q, err %v", failAt, fsys.stoppedFor, got, want, err)
		}
	}
	if failures < 5 {
		t.Errorf("only %d operations made the commit fail", failures)
	}
}

func TestSafetyCloseRollsBackOpenTransaction(t *testing.T) {
	fsys := newCrashFS()
	p, err := openPager(fsys, testDB)
	if err != nil {
		t.Fatal(err)
	}
	if err := commitPages(p, "ab"); err != nil {
		t.Fatal(err)
	}
	if err := p.BeginTransaction(); err != nil {
		t.Fatal(err)
	}
	page, err := p.GetPage(0)
	if err != nil {
		t.Fatal(err)
	}
	page[0] = 'X'
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if got, err := readPages(fsys); err != nil || got != "ab" {
		t.Errorf("database is %q, want %q, err %v", got, "ab", err)
	}
}

// TestCloseWithoutChanges: reading a database must not write to it.
func TestCloseWithoutChanges(t *testing.T) {
	fsys := newCrashFS()
	if n := runCommits(fsys); n == 0 {
		t.Fatal("no commit succeeded")
	}
	fsys.wroteTo = nil
	if _, err := readPages(fsys); err != nil {
		t.Fatal(err)
	}
	if len(fsys.wroteTo) > 0 {
		t.Errorf("wrote to %v", fsys.wroteTo)
	}
}

// TestSafetyLeftoverWAL starts a commit while the WAL of an earlier one, of the
// same size and marked as committed, could not be removed.
func TestSafetyLeftoverWAL(t *testing.T) {
	fsys := newCrashFS()
	p, err := openPager(fsys, testDB)
	if err != nil {
		t.Fatal(err)
	}
	if err := commitPages(p, "ab"); err != nil {
		t.Fatal(err)
	}
	leftover, err := createWAL(fsys, testDB, databaseImage{numPages: 2, pages: map[uint32][]byte{0: make([]byte, PageSize)}})
	if err != nil {
		t.Fatal(err)
	}
	if err := leftover.commit(); err != nil {
		t.Fatal(err)
	}

	// Stop at the write to the database file, after creating the WAL anew.
	fsys.steps, fsys.stopAt = 0, 5
	if err := commitPages(p, "aB"); err == nil || fsys.stoppedFor != testDB {
		t.Fatalf("err = %v while writing to %q", err, fsys.stoppedFor)
	}
	if got, err := readPages(fsys.restart(nil)); err != nil || got != "ab" {
		t.Errorf("database is %q, want %q, err %v", got, "ab", err)
	}
}
