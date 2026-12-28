package storage

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	PageSize = 4096
	MaxPages = 4096
)

var (
	// ErrLocked is returned when the database file is already open.
	ErrLocked = errors.New("database file is already open")
	// ErrFull is returned when the database cannot grow any more. Pages are not
	// reused, so deleting rows does not make room.
	ErrFull = fmt.Errorf("database is full: it has used all %d pages", MaxPages)
)

// Pager manages fixed-size page I/O to a file.
type Pager struct {
	fs         fileSystem
	file       file // nil in memory
	fileLen    int64
	numPages   uint32
	pages      [MaxPages][]byte
	dbFilename string // absolute, without symbolic links

	// Transaction state
	inTx         bool
	snapshots    map[uint32][]byte // before-images for rollback
	txStartPages uint32            // numPages at transaction start

	// failed is set when a commit stopped partway through writing the database
	// file. The WAL is kept, and reopening the file restores it.
	failed error
}

// OpenPager opens or creates a database file and returns a Pager. If an earlier
// commit stopped partway, the file is first restored to its state before that
// commit.
func OpenPager(filename string) (*Pager, error) {
	return openPager(osFileSystem{}, filename)
}

func openPager(fsys fileSystem, filename string) (*Pager, error) {
	f, err := fsys.Open(filename, true)
	if err != nil {
		return nil, err
	}
	p := &Pager{fs: fsys, file: f}
	if err := p.load(filename); err != nil {
		_ = f.Close()
		return nil, err
	}
	return p, nil
}

func (p *Pager) load(filename string) error {
	// The WAL must be found again whatever name is used next time, even if the
	// working directory changes in between.
	var err error
	if p.dbFilename, err = p.fs.Resolve(filename); err != nil {
		return err
	}
	// Lock before recovery: a WAL next to a file in use belongs to its user.
	if err := p.file.Lock(); err != nil {
		return err
	}
	// Check the format before recovery as well: the WAL next to the file of
	// another program is not ours to touch.
	if err := p.checkFormat(true); err != nil {
		return err
	}
	if err := rejectOldWAL(p.fs, filename); err != nil {
		return err
	}
	if err := recoverDatabase(p.fs, p.file, p.dbFilename); err != nil {
		return fmt.Errorf("WAL recovery: %w", err)
	}
	if err := p.checkFormat(false); err != nil {
		return err
	}

	if p.fileLen, err = p.file.Size(); err != nil {
		return err
	}
	if p.fileLen%PageSize != 0 {
		return fmt.Errorf("corrupt file: size %d is not a multiple of page size %d", p.fileLen, PageSize)
	}
	if p.fileLen > MaxPages*PageSize {
		return fmt.Errorf("corrupt file: size %d is over the maximum of %d", p.fileLen, MaxPages*PageSize)
	}
	p.numPages = uint32(p.fileLen / PageSize)
	return nil
}

// checkFormat returns ErrNotDatabase unless the file is empty or starts like a
// database. A first commit that stopped before it wrote page 0 leaves zeros
// there, which are accepted if beforeRecovery is set.
func (p *Pager) checkFormat(beforeRecovery bool) error {
	size, err := p.file.Size()
	if err != nil || size == 0 {
		return err
	}
	start := make([]byte, min(size, 4))
	if _, err := p.file.ReadAt(start, 0); err != nil {
		return err
	}
	isDatabase := len(start) == 4 && ReadUint32(start, 0) == CatalogMagic
	if isDatabase || beforeRecovery && isZero(start) {
		return nil
	}
	return ErrNotDatabase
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

// GetPage returns the data of an existing page. Changes to it are written to
// disk by the next commit.
func (p *Pager) GetPage(pageNum uint32) ([]byte, error) {
	if p.failed != nil {
		return nil, p.failed
	}
	if pageNum >= p.numPages {
		return nil, fmt.Errorf("page %d does not exist: the database has %d pages", pageNum, p.numPages)
	}
	if p.pages[pageNum] != nil {
		return p.pages[pageNum], nil
	}

	page := make([]byte, PageSize)
	if _, err := p.file.ReadAt(page, int64(pageNum)*PageSize); err != nil {
		return nil, fmt.Errorf("read page %d: %w", pageNum, err)
	}
	p.pages[pageNum] = page
	return page, nil
}

// AllocatePage adds a zeroed page to the end of the database. It is the only
// way to get a new page, so that no two tables share one.
func (p *Pager) AllocatePage() (uint32, []byte, error) {
	if p.failed != nil {
		return 0, nil, p.failed
	}
	if p.numPages >= MaxPages {
		return 0, nil, ErrFull
	}
	pageNum := p.numPages
	p.pages[pageNum] = make([]byte, PageSize)
	p.numPages++
	return pageNum, p.pages[pageNum], nil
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
// If it returns an error, the transaction is still open and must be rolled back.
func (p *Pager) CommitTransaction() error {
	if !p.inTx {
		return fmt.Errorf("no transaction in progress")
	}
	if err := p.flush(); err != nil {
		return err
	}
	p.snapshots = nil
	p.inTx = false
	return nil
}

// flush writes the changed pages to disk, all of them or none. It is the only
// place that writes to an open database file.
//
// The content about to be overwritten is saved to the WAL and synced before the
// database file is touched. The WAL is marked as committed only after the
// database file is synced, so a crash at any earlier point restores the state
// before the call. In a transaction only CommitTransaction may call it.
func (p *Pager) flush() error {
	if p.file == nil {
		return nil
	}
	if p.failed != nil {
		return p.failed
	}
	changed, before, err := p.changedPages()
	if err != nil {
		return err
	}
	if len(changed) == 0 {
		return nil
	}

	w, err := createWAL(p.fs, p.dbFilename, before)
	if err != nil {
		return err
	}
	for _, i := range changed {
		if _, err := p.file.WriteAt(p.pages[i], int64(i)*PageSize); err != nil {
			return p.fail(w, fmt.Errorf("write page %d: %w", i, err))
		}
	}
	if err := p.file.Sync(); err != nil {
		return p.fail(w, fmt.Errorf("sync database: %w", err))
	}
	if err := w.commit(); err != nil {
		return p.fail(w, err)
	}
	p.fileLen = int64(p.numPages) * PageSize

	_ = w.remove() // already marked as committed, so a leftover file is harmless
	return nil
}

// changedPages returns the cached pages that differ from the database file, and
// what the file contains now.
func (p *Pager) changedPages() ([]uint32, databaseImage, error) {
	var changed []uint32
	before := databaseImage{numPages: uint32(p.fileLen / PageSize), newPages: p.numPages, pages: make(map[uint32][]byte)}
	disk := make([]byte, PageSize)

	for i := uint32(0); i < p.numPages; i++ {
		if p.pages[i] == nil {
			continue
		}
		if i < before.numPages {
			if _, err := p.file.ReadAt(disk, int64(i)*PageSize); err != nil {
				return nil, before, fmt.Errorf("read page %d: %w", i, err)
			}
			if bytes.Equal(disk, p.pages[i]) {
				continue
			}
			before.pages[i] = bytes.Clone(disk)
		}
		changed = append(changed, i)
	}
	return changed, before, nil
}

// fail records that the database file may be half written. The WAL stays on
// disk so that the next OpenPager restores the file.
func (p *Pager) fail(w *wal, err error) error {
	_ = w.file.Close()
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

// Close writes the changes made outside a transaction and closes the pager. A
// transaction still in progress is rolled back.
func (p *Pager) Close() error {
	if p.inTx {
		if err := p.RollbackTransaction(); err != nil {
			return err
		}
	}
	if p.file == nil {
		return nil
	}
	if p.failed != nil {
		return p.file.Close() // the failed commit has already been reported
	}
	return errors.Join(p.flush(), p.file.Close())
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
