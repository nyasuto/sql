package storage

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func TestWALCreateAndRecover(t *testing.T) {
	dir := t.TempDir()
	dbFile := filepath.Join(dir, "test.db")

	// Create a database with one page of data
	p, err := OpenPager(dbFile)
	if err != nil {
		t.Fatalf("OpenPager: %v", err)
	}
	page, _ := p.GetPage(0)
	copy(page, []byte("original data"))
	if err := p.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Simulate a crash: create WAL with before-image, then modify the db file
	wal, err := OpenWAL(dbFile)
	if err != nil {
		t.Fatalf("OpenWAL: %v", err)
	}

	// Read original page from disk
	originalPage := make([]byte, PageSize)
	f, _ := os.Open(dbFile)
	_, _ = f.ReadAt(originalPage, 0)
	_ = f.Close()

	// Save before-image to WAL
	if err := wal.SavePage(0, originalPage); err != nil {
		t.Fatalf("SavePage: %v", err)
	}
	if err := wal.Sync(); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	_ = wal.file.Close() // close without commit marker or Remove

	// Corrupt the data file to simulate partial flush
	f2, _ := os.OpenFile(dbFile, os.O_RDWR, 0600)
	corruptData := make([]byte, PageSize)
	copy(corruptData, []byte("corrupted data"))
	_, _ = f2.WriteAt(corruptData, 0)
	_ = f2.Sync()
	_ = f2.Close()

	// Recovery: OpenPager should detect WAL and restore before-image
	p2, err := OpenPager(dbFile)
	if err != nil {
		t.Fatalf("OpenPager after crash: %v", err)
	}
	defer func() { _ = p2.Close() }()

	recoveredPage, _ := p2.GetPage(0)
	if string(recoveredPage[:13]) != "original data" {
		t.Fatalf("expected 'original data' after recovery, got %q", string(recoveredPage[:13]))
	}

	// WAL file should be removed after recovery
	if _, err := os.Stat(WALFilename(dbFile)); !os.IsNotExist(err) {
		t.Fatal("WAL file should be removed after recovery")
	}
}

func TestWALCommittedIsIgnored(t *testing.T) {
	dir := t.TempDir()
	dbFile := filepath.Join(dir, "test.db")

	// Create a database
	p, err := OpenPager(dbFile)
	if err != nil {
		t.Fatalf("OpenPager: %v", err)
	}
	page, _ := p.GetPage(0)
	copy(page, []byte("original"))
	if err := p.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Create WAL with commit marker (simulates completed transaction)
	wal, err := OpenWAL(dbFile)
	if err != nil {
		t.Fatalf("OpenWAL: %v", err)
	}
	oldPage := make([]byte, PageSize)
	copy(oldPage, []byte("before-image"))
	if err := wal.SavePage(0, oldPage); err != nil {
		t.Fatalf("SavePage: %v", err)
	}
	// Write commit marker
	marker := make([]byte, 4)
	binary.LittleEndian.PutUint32(marker, walCommitMark)
	_, _ = wal.file.Write(marker)
	_ = wal.file.Sync()
	_ = wal.file.Close()

	// Modify data file (simulates committed changes)
	f, _ := os.OpenFile(dbFile, os.O_RDWR, 0600)
	newData := make([]byte, PageSize)
	copy(newData, []byte("committed data"))
	_, _ = f.WriteAt(newData, 0)
	_ = f.Sync()
	_ = f.Close()

	// OpenPager should NOT restore WAL (it was committed)
	p2, err := OpenPager(dbFile)
	if err != nil {
		t.Fatalf("OpenPager: %v", err)
	}
	defer func() { _ = p2.Close() }()

	recoveredPage, _ := p2.GetPage(0)
	if string(recoveredPage[:14]) != "committed data" {
		t.Fatalf("committed data should be preserved, got %q", string(recoveredPage[:14]))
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
	page, _ := p.GetPage(0)
	copy(page, []byte("initial"))
	if err := p.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	// Begin transaction
	if err := p.BeginTransaction(); err != nil {
		t.Fatalf("BeginTransaction: %v", err)
	}

	// Modify page
	copy(page, []byte("modified"))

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
	if string(page2[:8]) != "modified" {
		t.Fatalf("expected 'modified' after commit, got %q", string(page2[:8]))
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
	page, _ := p.GetPage(0)
	copy(page, []byte("initial"))
	if err := p.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	// Begin transaction
	if err := p.BeginTransaction(); err != nil {
		t.Fatalf("BeginTransaction: %v", err)
	}

	// Modify page
	copy(page, []byte("modified"))

	// Rollback
	if err := p.RollbackTransaction(); err != nil {
		t.Fatalf("RollbackTransaction: %v", err)
	}

	// Page should be restored
	page, _ = p.GetPage(0)
	if string(page[:7]) != "initial" {
		t.Fatalf("expected 'initial' after rollback, got %q", string(page[:7]))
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
	page, _ := p.GetPage(0)
	copy(page, []byte("initial"))

	// Begin transaction
	if err := p.BeginTransaction(); err != nil {
		t.Fatalf("BeginTransaction: %v", err)
	}

	// Modify page
	copy(page, []byte("modified"))

	// Rollback
	if err := p.RollbackTransaction(); err != nil {
		t.Fatalf("RollbackTransaction: %v", err)
	}

	// Page should be restored
	page, _ = p.GetPage(0)
	if string(page[:7]) != "initial" {
		t.Fatalf("expected 'initial' after rollback, got %q", string(page[:7]))
	}
}
