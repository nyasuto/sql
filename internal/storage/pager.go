package storage

import (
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
	wal          *WAL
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
	if len(records) > 0 {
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
// Snapshots all currently cached pages for rollback and creates a WAL.
func (p *Pager) BeginTransaction() error {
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

	// Open WAL for crash recovery (file-backed pagers only)
	if p.file != nil {
		wal, err := OpenWAL(p.dbFilename)
		if err != nil {
			p.inTx = false
			p.snapshots = nil
			return err
		}
		// Write before-images to WAL
		for pageNum, data := range p.snapshots {
			if err := wal.SavePage(pageNum, data); err != nil {
				_ = wal.Remove()
				p.inTx = false
				p.snapshots = nil
				return err
			}
		}
		if err := wal.Sync(); err != nil {
			_ = wal.Remove()
			p.inTx = false
			p.snapshots = nil
			return err
		}
		p.wal = wal
	}

	return nil
}

// CommitTransaction commits the current transaction.
// Writes a commit marker to WAL, flushes pages to disk, then removes WAL.
func (p *Pager) CommitTransaction() error {
	if !p.inTx {
		return fmt.Errorf("no transaction in progress")
	}

	if p.wal != nil {
		// Write commit marker to WAL before flushing
		marker := make([]byte, 4)
		binary.LittleEndian.PutUint32(marker, walCommitMark)
		if _, err := p.wal.file.Write(marker); err != nil {
			return fmt.Errorf("write commit marker: %w", err)
		}
		if err := p.wal.Sync(); err != nil {
			return fmt.Errorf("sync WAL commit: %w", err)
		}
	}

	// Flush modified pages to disk
	if err := p.Flush(); err != nil {
		return fmt.Errorf("commit flush: %w", err)
	}

	// Remove WAL (transaction is committed and flushed)
	if p.wal != nil {
		_ = p.wal.Remove()
		p.wal = nil
	}

	p.snapshots = nil
	p.inTx = false
	return nil
}

// RollbackTransaction rolls back the current transaction.
// Restores pages from in-memory snapshots and removes the WAL.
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

	// Remove WAL
	if p.wal != nil {
		_ = p.wal.Remove()
		p.wal = nil
	}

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

	return p.file.Sync()
}

// Close flushes and closes the pager.
func (p *Pager) Close() error {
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
