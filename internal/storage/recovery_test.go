package storage

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

const testDB = "/data/test.db"

// fillPage writes one letter all over a page, except that page 0 starts like a
// catalog.
func fillPage(pageNum uint32, page []byte, letter byte) {
	copy(page, bytes.Repeat([]byte{letter}, PageSize))
	if pageNum == CatalogPage {
		WriteUint32(page, catalogMagicOffset, CatalogMagic)
	}
}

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
		fillPage(uint32(i), page, letter)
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
		letter := page[PageSize-1]
		want := make([]byte, PageSize)
		if fillPage(i, want, letter); !bytes.Equal(page, want) {
			return "", fmt.Errorf("page %d is half written", i)
		}
		letters.WriteByte(letter)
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
	page[PageSize-1] = 'X'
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
	leftover, err := createWAL(fsys, testDB, databaseImage{numPages: 2, newPages: 2, pages: map[uint32][]byte{0: make([]byte, PageSize)}})
	if err != nil {
		t.Fatal(err)
	}
	if err := leftover.commit(); err != nil {
		t.Fatal(err)
	}

	// Stop at the write to the database file, after creating the WAL anew.
	fsys.stopAtWriteTo(testDB, 1)
	if err := commitPages(p, "aB"); err == nil {
		t.Fatal("expected the commit to stop")
	}
	if got, err := readPages(fsys.restart(nil)); err != nil || got != "ab" {
		t.Errorf("database is %q, want %q, err %v", got, "ab", err)
	}
}

// halfCommitted returns the files after a process was killed between two writes
// to the database file. The state to restore is "ab".
func halfCommitted(t *testing.T) *crashFS {
	t.Helper()
	fsys := newCrashFS()
	p, err := openPager(fsys, testDB)
	if err != nil {
		t.Fatal(err)
	}
	if err := commitPages(p, "ab"); err != nil {
		t.Fatal(err)
	}
	fsys.stopAtWriteTo(testDB, 2)
	if err := commitPages(p, "ABc"); err == nil {
		t.Fatal("expected the commit to stop")
	}
	return fsys.restart(nil)
}

// TestSafetyLockBeforeRecovery opens a database that another process is about
// to commit to. Its WAL must not be applied.
func TestSafetyLockBeforeRecovery(t *testing.T) {
	fsys := halfCommitted(t)
	fsys.locked = true
	if _, err := openPager(fsys, testDB); !errors.Is(err, ErrLocked) {
		t.Errorf("err = %v, want ErrLocked", err)
	}
	if fsys.steps != 0 {
		t.Errorf("%d operations changed files in use", fsys.steps)
	}
}

// TestSafetyFailedRecoveryKeepsWAL lets one operation of the recovery fail while
// the later ones, such as removing the WAL, would succeed.
func TestSafetyFailedRecoveryKeepsWAL(t *testing.T) {
	for failAt := 1; ; failAt++ {
		fsys := halfCommitted(t)
		fsys.stopAt, fsys.failOnce = failAt, true
		_, err := readPages(fsys)
		if fsys.steps < failAt {
			return
		}
		if err == nil {
			t.Errorf("failure at step %d was not reported", failAt)
		}
		if got, err := readPages(fsys); err != nil || got != "ab" {
			t.Errorf("failure at step %d: database is %q, want %q, err %v", failAt, got, "ab", err)
		}
	}
}

// TestSafetyReadFailureInRecovery lets each read while opening fail once.
// Ignoring the failure would leave the database half written.
func TestSafetyReadFailureInRecovery(t *testing.T) {
	for failAt := 1; ; failAt++ {
		fsys := halfCommitted(t)
		fsys.reads, fsys.failReadAt = 0, failAt
		_, err := openPager(fsys, testDB)
		if fsys.reads < failAt {
			if err != nil {
				t.Errorf("without a failure: %v", err)
			}
			return
		}
		if !errors.Is(err, errStopped) {
			t.Errorf("read %d fails: err = %v", failAt, err)
		}
		if got, err := readPages(fsys); err != nil || got != "ab" {
			t.Errorf("read %d fails: database is %q, want %q, err %v", failAt, got, "ab", err)
		}
	}
}

// TestSafetyWALOfAnotherFile replaces the database file while a WAL is left.
// Restoring would fill the new file with pages of the old one.
func TestSafetyWALOfAnotherFile(t *testing.T) {
	// The commit was growing the database from 2 pages to 3.
	copyOf := func(pages int) []byte {
		content := bytes.Repeat([]byte{'z'}, pages*PageSize)
		fillPage(0, content[:PageSize], 'z')
		return content
	}
	for name, content := range map[string][]byte{"deleted": nil, "smaller": copyOf(1), "larger": copyOf(4)} {
		fsys := halfCommitted(t)
		fsys.files[testDB] = &crashFile{content: content}
		if _, err := openPager(fsys, testDB); err == nil {
			t.Errorf("%s: expected an error", name)
		}
		if !bytes.Equal(fsys.files[testDB].content, content) || fsys.files[WALFilename(testDB)] == nil {
			t.Errorf("%s: files were changed", name)
		}
	}
}

// TestSafetyForeignFiles: neither the file of another program nor what lies
// next to it may be changed.
func TestSafetyForeignFiles(t *testing.T) {
	sqlite := append([]byte("SQLite format 3\x00"), make([]byte, PageSize-16)...)
	for _, tt := range []struct {
		name          string
		db, wal       []byte
		isNotDatabase bool
	}{
		{"SQLite with an empty WAL", sqlite, []byte{}, true},
		{"SQLite with a short WAL", sqlite, []byte("x"), true},
		{"short text", []byte("hi"), []byte("hi"), true},
		{"text of no particular size", []byte("hello, my notes"), nil, true},
		{"too large", append(bytes.Clone(sqlite), make([]byte, MaxPages*PageSize)...), nil, true},
		{"zeros", make([]byte, PageSize), nil, true},
		{"new database next to an empty file", []byte{}, []byte{}, false},
		{"new database next to another file", []byte{}, []byte("hi"), false},
		{"new database next to a huge file", []byte{}, append([]byte("huge"), make([]byte, walMaxSize)...), false},
		{"new database next to an old WAL", []byte{}, []byte("\x00LAW\x01\x00\x00\x00"), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fsys := newCrashFS()
			fsys.files[testDB] = &crashFile{content: tt.db}
			if tt.wal != nil {
				fsys.files[WALFilename(testDB)] = &crashFile{content: tt.wal}
			}
			_, err := openPager(fsys, testDB)
			if wantErr := len(tt.db)+len(tt.wal) > 0; (err != nil) != wantErr || errors.Is(err, ErrNotDatabase) != tt.isNotDatabase {
				t.Errorf("err = %v, want an error: %v, ErrNotDatabase: %v", err, wantErr, tt.isNotDatabase)
			}
			if fsys.steps > 0 {
				t.Errorf("%d operations changed files", fsys.steps)
			}
		})
	}
}

// TestSafetyReadFailureInTree lets each read of a page fail once. Taking an
// inner node for a leaf would lose rows.
func TestSafetyReadFailureInTree(t *testing.T) {
	disk := newCrashFS()
	p, err := openPager(disk, testDB)
	if err != nil {
		t.Fatal(err)
	}
	catalog, page, err := p.AllocatePage()
	if err != nil {
		t.Fatal(err)
	}
	fillPage(catalog, page, 0)
	table, err := InitTable(newTextTable(t, 0).Schema, p)
	if err != nil {
		t.Fatal(err)
	}
	for id := range 100 {
		if err := table.InsertRow(textRow(id*2, 400)); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}

	for name, run := range map[string]func() error{
		"find":    func() error { _, err := table.FindRowByKey(100); return err },
		"scan":    func() error { _, err := table.ScanRows(); return err },
		"range":   func() error { _, err := table.ScanRowsInRange(100, 120); return err },
		"insert":  func() error { return table.InsertRow(textRow(101, 1)) },
		"delete":  func() error { return table.DeleteRowByKey(100) },
		"replace": func() error { return table.ReplaceRow(100, textRow(103, 1)) },
	} {
		for failAt := 1; ; failAt++ {
			fsys := disk.restart(nil)
			if table.Pager, err = openPager(fsys, testDB); err != nil {
				t.Fatal(err)
			}
			fsys.reads, fsys.failReadAt = 0, failAt
			err := run()
			if fsys.reads < failAt {
				if err != nil {
					t.Errorf("%s without a failure: %v", name, err)
				}
				break
			}
			if !errors.Is(err, errStopped) {
				t.Errorf("%s, read %d fails: err = %v", name, failAt, err)
			}
		}
	}
}
