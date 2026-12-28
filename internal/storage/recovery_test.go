package storage

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// committedPages writes two pages filled with 'a' and 'b' and returns the path.
func committedPages(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.db")
	p, err := OpenPager(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.BeginTransaction(); err != nil {
		t.Fatal(err)
	}
	fillPage(t, p, 0, 'a')
	fillPage(t, p, 1, 'b')
	if err := p.CommitTransaction(); err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func fillPage(t *testing.T, p *Pager, pageNum uint32, c byte) {
	t.Helper()
	page, err := p.GetPage(pageNum)
	if err != nil {
		t.Fatal(err)
	}
	copy(page, bytes.Repeat([]byte{c}, PageSize))
}

func checkPages(t *testing.T, path, want string) {
	t.Helper()
	p, err := OpenPager(path)
	if err != nil {
		t.Fatalf("OpenPager: %v", err)
	}
	defer func() { _ = p.Close() }()
	for i := range want {
		page, err := p.GetPage(uint32(i))
		if err != nil {
			t.Fatal(err)
		}
		if page[0] != want[i] || page[PageSize-1] != want[i] {
			t.Errorf("page %d = %q...%q, want %q", i, page[0], page[PageSize-1], want[i])
		}
	}
	if _, err := os.Stat(WALFilename(path)); !os.IsNotExist(err) {
		t.Error("WAL should be gone after recovery")
	}
}

// TestCrashDuringCommit replays every state the files can be in when the
// process dies inside CommitTransaction.
func TestCrashDuringCommit(t *testing.T) {
	path := committedPages(t)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	// Page 1 is changed and page 2 added. Page 1 was not cached when the
	// transaction began.
	p, err := OpenPager(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.BeginTransaction(); err != nil {
		t.Fatal(err)
	}
	fillPage(t, p, 1, 'B')
	fillPage(t, p, 2, 'C')
	_, images, err := p.changedPages()
	if err != nil {
		t.Fatal(err)
	}
	wal, err := OpenWAL(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := wal.saveAll(images); err != nil {
		t.Fatal(err)
	}
	unmarked, err := os.ReadFile(WALFilename(path))
	if err != nil {
		t.Fatal(err)
	}
	if err := wal.Commit(); err != nil {
		t.Fatal(err)
	}
	marked, err := os.ReadFile(WALFilename(path))
	if err != nil {
		t.Fatal(err)
	}
	if err := wal.Remove(); err != nil {
		t.Fatal(err)
	}
	if err := p.CommitTransaction(); err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		db   []byte
		wal  []byte
		want string
	}{
		{"WAL empty", before, nil, "ab"},
		{"WAL header torn", before, unmarked[:5], "ab"},
		{"WAL record torn", before, unmarked[:walHeaderSize+100], "ab"},
		{"WAL complete, database untouched", before, unmarked, "ab"},
		{"first page half written", append(append([]byte{}, before[:PageSize]...), append(bytes.Repeat([]byte{'B'}, 100), before[PageSize+100:]...)...), unmarked, "ab"},
		{"new page half written", after[:2*PageSize+100], unmarked, "ab"},
		{"all pages written, no marker", after, unmarked, "ab"},
		{"all pages written, marker torn", after, marked[:len(marked)-2], "ab"},
		{"marker written, WAL not removed", after, marked, "aBC"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "crash.db")
			if err := os.WriteFile(path, tt.db, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(WALFilename(path), tt.wal, 0600); err != nil {
				t.Fatal(err)
			}
			checkPages(t, path, tt.want)
		})
	}
}

func TestFailedCommitIsRestoredOnReopen(t *testing.T) {
	path := committedPages(t)
	p, err := OpenPager(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.BeginTransaction(); err != nil {
		t.Fatal(err)
	}
	fillPage(t, p, 1, 'B')

	// Reads keep working but every write to the database file fails.
	writable := p.file
	readOnly, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	p.file = readOnly
	if err := p.CommitTransaction(); err == nil {
		t.Fatal("expected commit to fail")
	}
	_ = writable.Close()

	if err := p.RollbackTransaction(); err != nil {
		t.Fatal(err)
	}
	if _, err := p.GetPage(0); err == nil {
		t.Error("GetPage should fail until the database is reopened")
	}
	if err := p.BeginTransaction(); err == nil {
		t.Error("BeginTransaction should fail until the database is reopened")
	}
	if _, err := os.Stat(WALFilename(path)); err != nil {
		t.Errorf("WAL must be kept: %v", err)
	}
	if records, err := RecoverWAL(path); err != nil || records == nil {
		t.Errorf("WAL must not be marked as committed: records %v, err %v", records, err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	checkPages(t, path, "ab")
}

func TestCloseRollsBackOpenTransaction(t *testing.T) {
	path := committedPages(t)
	p, err := OpenPager(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.BeginTransaction(); err != nil {
		t.Fatal(err)
	}
	fillPage(t, p, 0, 'X')
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	checkPages(t, path, "ab")
}
