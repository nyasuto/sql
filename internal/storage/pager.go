package storage

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"os"
)

const (
	PageSize = 4096
	MaxPages = 4096
)

// Pager manages fixed-size page I/O to a file.
type Pager struct {
	file       *os.File
	fileLen    int64
	numPages   uint32
	pages      [MaxPages][]byte
	dbFilename string

	// Transaction state
	inTx         bool
	snapshots    map[uint32][]byte // before-images for rollback
	txStartPages uint32            // numPages at transaction start

	// failed is set when a commit stopped partway through writing the database
	// file. The WAL is kept, and reopening the file restores it.
	failed error
}

// OpenPager opens or creates a database file and returns a Pager.
// If a WAL file exists from an incomplete transaction, before-images
// are restored to the database file.
func OpenPager(filename string) (*Pager, error) {
	// WAL recovery before opening
	records, err := RecoverWAL(filename)
	if err != nil {
		return nil, fmt.Errorf("WAL recovery: %w", err)
	}

	f, err := os.OpenFile(filename, os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, fmt.Errorf("open pager: %w", err)
	}

	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("stat file: %w", err)
	}

	fileLen := fi.Size()
	if records != nil && fileLen%PageSize != 0 {
		// The interrupted commit was extending the file. The partial page is
		// new, so nothing that existed before the transaction is lost.
		fileLen -= fileLen % PageSize
		if err := f.Truncate(fileLen); err != nil {
			_ = f.Close()
			return nil, fmt.Errorf("WAL recovery truncate: %w", err)
		}
	}
	if fileLen%PageSize != 0 {
		_ = f.Close()
		return nil, fmt.Errorf("corrupt file: size %d is not a multiple of page size %d", fileLen, PageSize)
	}

	p := &Pager{
		file:       f,
		fileLen:    fileLen,
		numPages:   uint32(fileLen / PageSize),
		dbFilename: filename,
	}

	// Apply WAL recovery: restore before-images to disk
	if records != nil {
		for pageNum, pageData := range records {
			if pageNum < p.numPages {
				offset := int64(pageNum) * PageSize
				if _, err := f.WriteAt(pageData, offset); err != nil {
					_ = f.Close()
					return nil, fmt.Errorf("WAL recovery write page %d: %w", pageNum, err)
				}
			}
		}
		if err := f.Sync(); err != nil {
			_ = f.Close()
			return nil, fmt.Errorf("WAL recovery sync: %w", err)
		}
		_ = os.Remove(WALFilename(filename))
	}

	return p, nil
}

// NewMemoryPager creates an in-memory pager (no file backing).
func NewMemoryPager() *Pager {
	return &Pager{}
}

// NumPages returns the current number of pages.
func (p *Pager) NumPages() uint32 {
	return p.numPages
}

// InTransaction returns whether a transaction is in progress.
func (p *Pager) InTransaction() bool {
	return p.inTx
}

// GetPage returns the page data for the given page number.
// If the page is beyond the current file, a new empty page is allocated.
func (p *Pager) GetPage(pageNum uint32) ([]byte, error) {
	if p.failed != nil {
		return nil, p.failed
	}
	if pageNum >= MaxPages {
		return nil, fmt.Errorf("page number %d exceeds maximum %d", pageNum, MaxPages)
	}

	if p.pages[pageNum] != nil {
		return p.pages[pageNum], nil
	}

	page := make([]byte, PageSize)

	if p.file != nil && pageNum < p.numPages {
		offset := int64(pageNum) * PageSize
		_, err := p.file.ReadAt(page, offset)
		if err != nil && err != io.EOF {
			return nil, fmt.Errorf("read page %d: %w", pageNum, err)
		}
	}

	p.pages[pageNum] = page
	if pageNum >= p.numPages {
		p.numPages = pageNum + 1
	}
	return page, nil
}

// BeginTransaction starts a new transaction.
// Snapshots all currently cached pages for rollback. Nothing is written to
// disk until the transaction is committed.
func (p *Pager) BeginTransaction() error {
	if p.failed != nil {
		return p.failed
	}
	if p.inTx {
		return fmt.Errorf("transaction already in progress")
	}

	p.inTx = true
	p.txStartPages = p.numPages
	p.snapshots = make(map[uint32][]byte)

	// Snapshot all currently cached pages
	for i := uint32(0); i < p.numPages; i++ {
		if p.pages[i] != nil {
			snapshot := make([]byte, PageSize)
			copy(snapshot, p.pages[i])
			p.snapshots[i] = snapshot
		}
	}

	return nil
}

// CommitTransaction commits the current transaction. When it returns nil, the
// changes are on disk.
//
// The on-disk content of every page about to change is saved to the WAL and
// synced before the database file is touched. The commit marker is written only
// after the database file is synced, so a crash at any earlier point restores
// the state before the transaction.
//
// If it returns an error, the transaction is still open and must be rolled back.
func (p *Pager) CommitTransaction() error {
	if !p.inTx {
		return fmt.Errorf("no transaction in progress")
	}

	if p.file != nil {
		if err := p.commitToDisk(); err != nil {
			return err
		}
	}

	p.snapshots = nil
	p.inTx = false
	return nil
}

func (p *Pager) commitToDisk() error {
	changed, before, err := p.changedPages()
	if err != nil {
		return err
	}
	if len(changed) == 0 {
		return nil
	}

	wal, err := OpenWAL(p.dbFilename)
	if err != nil {
		return err
	}
	if err := wal.saveAll(before); err != nil {
		_ = wal.Remove() // the database file has not been touched yet
		return err
	}

	for _, i := range changed {
		if _, err := p.file.WriteAt(p.pages[i], int64(i)*PageSize); err != nil {
			return p.fail(wal, fmt.Errorf("commit page %d: %w", i, err))
		}
	}
	if err := p.file.Sync(); err != nil {
		return p.fail(wal, fmt.Errorf("commit sync: %w", err))
	}
	if err := wal.Commit(); err != nil {
		return p.fail(wal, err)
	}
	p.fileLen = max(p.fileLen, int64(p.numPages)*PageSize)

	_ = wal.Remove() // already marked as committed, so a leftover file is harmless
	return nil
}

// changedPages returns the cached pages that differ from the database file, and
// the on-disk content of those that already exist there.
func (p *Pager) changedPages() ([]uint32, map[uint32][]byte, error) {
	var changed []uint32
	before := make(map[uint32][]byte)
	disk := make([]byte, PageSize)

	for i := uint32(0); i < p.numPages; i++ {
		if p.pages[i] == nil {
			continue
		}
		offset := int64(i) * PageSize
		if offset < p.fileLen {
			if _, err := p.file.ReadAt(disk, offset); err != nil {
				return nil, nil, fmt.Errorf("read page %d: %w", i, err)
			}
			if bytes.Equal(disk, p.pages[i]) {
				continue
			}
			before[i] = bytes.Clone(disk)
		}
		changed = append(changed, i)
	}
	return changed, before, nil
}

// fail records that the database file may be half written. The WAL stays on
// disk so that the next OpenPager restores the file.
func (p *Pager) fail(wal *WAL, err error) error {
	_ = wal.file.Close()
	p.failed = fmt.Errorf("database must be reopened after a failed commit: %w", err)
	return p.failed
}

// RollbackTransaction rolls back the current transaction.
// Restores pages from in-memory snapshots. The database file is not involved.
func (p *Pager) RollbackTransaction() error {
	if !p.inTx {
		return fmt.Errorf("no transaction in progress")
	}

	// Restore snapshotted pages
	for pageNum, snapshot := range p.snapshots {
		copy(p.pages[pageNum], snapshot)
	}

	// Remove pages loaded or created during the transaction
	for i := uint32(0); i < p.numPages; i++ {
		if p.pages[i] != nil {
			if _, wasSnapshot := p.snapshots[i]; !wasSnapshot {
				p.pages[i] = nil
			}
		}
	}

	// Restore page count
	p.numPages = p.txStartPages

	p.snapshots = nil
	p.inTx = false
	return nil
}

// Flush writes all cached pages to disk.
func (p *Pager) Flush() error {
	if p.file == nil {
		return nil
	}

	for i := uint32(0); i < p.numPages; i++ {
		if p.pages[i] == nil {
			continue
		}
		offset := int64(i) * PageSize
		if _, err := p.file.WriteAt(p.pages[i], offset); err != nil {
			return fmt.Errorf("flush page %d: %w", i, err)
		}
	}

	if err := p.file.Sync(); err != nil {
		return err
	}
	p.fileLen = max(p.fileLen, int64(p.numPages)*PageSize)
	return nil
}

// Close flushes and closes the pager. A transaction still in progress is
// rolled back.
func (p *Pager) Close() error {
	if p.inTx {
		if err := p.RollbackTransaction(); err != nil {
			return err
		}
	}
	if p.failed != nil {
		return p.file.Close() // cached pages must not reach the file
	}
	if err := p.Flush(); err != nil {
		return err
	}
	if p.file != nil {
		return p.file.Close()
	}
	return nil
}

// Helper functions for encoding/decoding within pages.

func WriteUint16(page []byte, offset int, val uint16) {
	binary.LittleEndian.PutUint16(page[offset:], val)
}

func ReadUint16(page []byte, offset int) uint16 {
	return binary.LittleEndian.Uint16(page[offset:])
}

func WriteUint32(page []byte, offset int, val uint32) {
	binary.LittleEndian.PutUint32(page[offset:], val)
}

func ReadUint32(page []byte, offset int) uint32 {
	return binary.LittleEndian.Uint32(page[offset:])
}
