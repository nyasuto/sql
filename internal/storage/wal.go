package storage

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
)

const (
	walMagic      = 0x57414C00 // "WAL\0"
	walVersion    = 1
	walHeaderSize = 12         // magic(4) + version(4) + pageSize(4)
	walCommitMark = 0x434F4D54 // "COMT"
)

// WAL implements a Write-Ahead Log for crash recovery.
// It stores before-images of pages modified during a transaction.
// On crash during COMMIT (partial flush), WAL is used to restore
// the database file to its pre-transaction state.
type WAL struct {
	file     *os.File
	filename string
	saved    map[uint32]bool
}

// WALFilename returns the WAL filename for a given database file.
func WALFilename(dbFilename string) string {
	return dbFilename + "-wal"
}

// OpenWAL creates a new WAL file and writes the header.
func OpenWAL(dbFilename string) (*WAL, error) {
	filename := WALFilename(dbFilename)
	f, err := os.OpenFile(filename, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return nil, fmt.Errorf("open WAL: %w", err)
	}

	header := make([]byte, walHeaderSize)
	binary.LittleEndian.PutUint32(header[0:], walMagic)
	binary.LittleEndian.PutUint32(header[4:], walVersion)
	binary.LittleEndian.PutUint32(header[8:], PageSize)

	if _, err := f.Write(header); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("write WAL header: %w", err)
	}

	return &WAL{
		file:     f,
		filename: filename,
		saved:    make(map[uint32]bool),
	}, nil
}

// SavePage writes the before-image of a page to the WAL.
// Each page is saved at most once per transaction.
func (w *WAL) SavePage(pageNum uint32, pageData []byte) error {
	if w.saved[pageNum] {
		return nil
	}

	record := make([]byte, 4+PageSize)
	binary.LittleEndian.PutUint32(record[0:], pageNum)
	copy(record[4:], pageData)

	if _, err := w.file.Write(record); err != nil {
		return fmt.Errorf("write WAL record: %w", err)
	}

	w.saved[pageNum] = true
	return nil
}

// saveAll writes the before-images and makes the WAL durable.
func (w *WAL) saveAll(pages map[uint32][]byte) error {
	for pageNum, data := range pages {
		if err := w.SavePage(pageNum, data); err != nil {
			return err
		}
	}
	if err := w.Sync(); err != nil {
		return fmt.Errorf("sync WAL: %w", err)
	}
	return syncDir(filepath.Dir(w.filename))
}

// Commit marks the transaction as completed. The database file must already be
// synced: recovery discards the before-images once the marker is present.
func (w *WAL) Commit() error {
	marker := make([]byte, 4)
	binary.LittleEndian.PutUint32(marker, walCommitMark)
	if _, err := w.file.Write(marker); err != nil {
		return fmt.Errorf("write commit marker: %w", err)
	}
	if err := w.Sync(); err != nil {
		return fmt.Errorf("sync commit marker: %w", err)
	}
	return nil
}

// Sync flushes the WAL to disk.
func (w *WAL) Sync() error {
	return w.file.Sync()
}

// syncDir makes newly created files in dir survive a power failure.
func syncDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil // directories cannot be synced there
	}
	d, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("open directory: %w", err)
	}
	defer func() { _ = d.Close() }()
	if err := d.Sync(); err != nil {
		return fmt.Errorf("sync directory: %w", err)
	}
	return nil
}

// Remove closes and deletes the WAL file.
func (w *WAL) Remove() error {
	_ = w.file.Close()
	return os.Remove(w.filename)
}

// RecoverWAL checks for a WAL file and restores before-images if an
// incomplete transaction is detected (WAL exists without commit marker).
// Returns nil if there is nothing to restore.
//
// The database file is only touched after the WAL is complete and synced, so a
// WAL that ends in the middle of the header or a record means the database file
// is intact and the WAL can be discarded.
func RecoverWAL(dbFilename string) (map[uint32][]byte, error) {
	walFile := WALFilename(dbFilename)
	f, err := os.Open(walFile)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil // no WAL, nothing to recover
		}
		return nil, err
	}
	defer func() { _ = f.Close() }()

	// Read header
	header := make([]byte, walHeaderSize)
	if _, err := io.ReadFull(f, header); err != nil {
		if isShortRead(err) {
			return nil, discardWAL(f)
		}
		return nil, fmt.Errorf("read WAL header: %w", err)
	}

	magic := binary.LittleEndian.Uint32(header[0:])
	if magic != walMagic {
		return nil, fmt.Errorf("invalid WAL magic: %x", magic)
	}

	// Read records
	records := make(map[uint32][]byte)
	record := make([]byte, 4+PageSize)
	committed := false

	for {
		_, err := io.ReadFull(f, record[:4])
		if err == io.EOF {
			break
		}
		if err == io.ErrUnexpectedEOF {
			if len(records) > 0 {
				break // possibly a torn commit marker: restoring is always safe
			}
			return nil, discardWAL(f)
		}
		if err != nil {
			return nil, fmt.Errorf("read WAL record header: %w", err)
		}

		marker := binary.LittleEndian.Uint32(record[0:4])
		if marker == walCommitMark {
			committed = true
			break
		}

		// It's a page number, read the page data
		if _, err := io.ReadFull(f, record[4:]); err != nil {
			if isShortRead(err) {
				return nil, discardWAL(f)
			}
			return nil, fmt.Errorf("read WAL page data: %w", err)
		}

		pageNum := marker
		pageData := make([]byte, PageSize)
		copy(pageData, record[4:])
		records[pageNum] = pageData
	}

	if committed {
		// Transaction was committed successfully, WAL is stale — just remove it
		return nil, discardWAL(f)
	}

	// Uncommitted transaction — return before-images for recovery
	return records, nil
}

func isShortRead(err error) bool {
	return err == io.EOF || err == io.ErrUnexpectedEOF
}

func discardWAL(f *os.File) error {
	_ = f.Close()
	if err := os.Remove(f.Name()); err != nil {
		return fmt.Errorf("remove stale WAL: %w", err)
	}
	return nil
}
