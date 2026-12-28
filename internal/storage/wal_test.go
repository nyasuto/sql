package storage

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func TestSafetyDecodeWAL(t *testing.T) {
	page := bytes.Repeat([]byte{'b'}, PageSize)
	whole := encodeWAL(databaseImage{numPages: 3, newPages: 4, pages: map[uint32][]byte{1: page}})
	edit := func(change func(data []byte) []byte) []byte { return change(bytes.Clone(whole)) }

	tests := []struct {
		name    string
		data    []byte
		restore bool
		wantErr bool
	}{
		{"complete", whole, true, false},
		{"commit marker torn", append(bytes.Clone(whole), 0x54, 0x4D), true, false},
		{"committed", binary.LittleEndian.AppendUint32(bytes.Clone(whole), walCommitMark), false, false},
		{"empty", nil, false, false},
		{"header torn", whole[:10], false, false},
		{"record torn", whole[:walHeaderSize+100], false, false},
		{"length written, content not", make([]byte, len(whole)), false, false},
		{"record not written", edit(func(d []byte) []byte { clear(d[walHeaderSize:]); return d }), false, false},
		{"database size not written", edit(func(d []byte) []byte { d[walDBPagesOff] = 0; return d }), false, false},
		{"first format", edit(func(d []byte) []byte { WriteUint32(d, walMagicOff, walMagicOld); return d }), false, true},
		{"other short file", []byte("hi"), false, true},
		{"other file", []byte("important notes, not a WAL"), false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			image, err := decodeWAL(tt.data)
			if (err != nil) != tt.wantErr || (image != nil) != tt.restore {
				t.Fatalf("image %v, err %v", image != nil, err)
			}
			if image != nil && (image.numPages != 3 || image.newPages != 4 || len(image.pages) != 1 || !bytes.Equal(image.pages[1], page)) {
				t.Errorf("wrong image: %d pages in the database, %d saved", image.numPages, len(image.pages))
			}
		})
	}
}

func TestPagerTransactionCommit(t *testing.T) {
	dir := t.TempDir()
	dbFile := filepath.Join(dir, "test.db")

	p, err := OpenPager(dbFile)
	if err != nil {
		t.Fatalf("OpenPager: %v", err)
	}

	// Write initial data
	page := allocateCatalog(t, p)
	copy(page[4:], []byte("initial"))
	if err := p.flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	// Begin transaction
	if err := p.BeginTransaction(); err != nil {
		t.Fatalf("BeginTransaction: %v", err)
	}

	// Modify page
	copy(page[4:], []byte("modified"))

	// Commit
	if err := p.CommitTransaction(); err != nil {
		t.Fatalf("CommitTransaction: %v", err)
	}

	// WAL should be removed
	if _, err := os.Stat(WALFilename(dbFile)); !os.IsNotExist(err) {
		t.Fatal("WAL should be removed after commit")
	}

	// Close and reopen to verify persistence
	if err := p.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	p2, err := OpenPager(dbFile)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() { _ = p2.Close() }()

	page2, _ := p2.GetPage(0)
	if string(page2[4:12]) != "modified" {
		t.Fatalf("expected 'modified' after commit, got %q", string(page2[4:12]))
	}
}

func TestPagerTransactionRollback(t *testing.T) {
	dir := t.TempDir()
	dbFile := filepath.Join(dir, "test.db")

	p, err := OpenPager(dbFile)
	if err != nil {
		t.Fatalf("OpenPager: %v", err)
	}

	// Write initial data
	page := allocateCatalog(t, p)
	copy(page[4:], []byte("initial"))
	if err := p.flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	// Begin transaction
	if err := p.BeginTransaction(); err != nil {
		t.Fatalf("BeginTransaction: %v", err)
	}

	// Modify page
	copy(page[4:], []byte("modified"))

	// Rollback
	if err := p.RollbackTransaction(); err != nil {
		t.Fatalf("RollbackTransaction: %v", err)
	}

	// Page should be restored
	page, _ = p.GetPage(0)
	if string(page[4:11]) != "initial" {
		t.Fatalf("expected 'initial' after rollback, got %q", string(page[4:11]))
	}

	// WAL should be removed
	if _, err := os.Stat(WALFilename(dbFile)); !os.IsNotExist(err) {
		t.Fatal("WAL should be removed after rollback")
	}

	_ = p.Close()
}

func TestMemoryPagerTransaction(t *testing.T) {
	p := NewMemoryPager()

	// Write initial data
	page := allocateCatalog(t, p)
	copy(page[4:], []byte("initial"))

	// Begin transaction
	if err := p.BeginTransaction(); err != nil {
		t.Fatalf("BeginTransaction: %v", err)
	}

	// Modify page
	copy(page[4:], []byte("modified"))

	// Rollback
	if err := p.RollbackTransaction(); err != nil {
		t.Fatalf("RollbackTransaction: %v", err)
	}

	// Page should be restored
	page, _ = p.GetPage(0)
	if string(page[4:11]) != "initial" {
		t.Fatalf("expected 'initial' after rollback, got %q", string(page[4:11]))
	}
}
