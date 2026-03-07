package storage

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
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

// Sync flushes the WAL to disk.
func (w *WAL) Sync() error {
	return w.file.Sync()
}

// Remove closes and deletes the WAL file.
func (w *WAL) Remove() error {
	_ = w.file.Close()
	return os.Remove(w.filename)
}

// RecoverWAL checks for a WAL file and restores before-images if an
// incomplete transaction is detected (WAL exists without commit marker).
// Returns true if recovery was performed.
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
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			break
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
			return nil, fmt.Errorf("read WAL page data: %w", err)
		}

		pageNum := marker
		pageData := make([]byte, PageSize)
		copy(pageData, record[4:])
		records[pageNum] = pageData
	}

	_ = f.Close()

	if committed {
		// Transaction was committed successfully, WAL is stale — just remove it
		_ = os.Remove(walFile)
		return nil, nil
	}

	// Uncommitted transaction — return before-images for recovery
	return records, nil
}
