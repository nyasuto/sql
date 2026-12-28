package storage

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"path/filepath"
)

const (
	walMagic      = 0x57414C32 // "WAL2"
	walMagicOld   = 0x57414C00 // first format, without the sizes of the database
	walCommitMark = 0x434F4D54 // "COMT"

	walHeaderSize = 24
	walRecordSize = 4 + PageSize
	walMaxSize    = walHeaderSize + MaxPages*walRecordSize + 4

	walMagicOff    = 0
	walPageSizeOff = 4
	walDBPagesOff  = 8
	walNewPagesOff = 12
	walCountOff    = 16
	walChecksumOff = 20
)

// wal is the undo log of one commit. It holds what the database file contained
// before the commit, so that a commit that stops partway can be undone.
// docs/file_format.md describes the format.
type wal struct {
	fs   fileSystem
	file file
	name string
	size int64 // without the commit marker
}

// databaseImage is the part of the database file that a commit changes.
type databaseImage struct {
	numPages uint32            // size of the database file
	newPages uint32            // size after the commit, never smaller
	pages    map[uint32][]byte // content of the pages to be overwritten
}

// WALFilename returns the WAL filename for a given database file.
func WALFilename(dbFilename string) string {
	return dbFilename + "-wal"
}

// createWAL writes the image of the database file and makes it durable. After
// an error no WAL is left behind.
func createWAL(fsys fileSystem, dbFilename string, before databaseImage) (*wal, error) {
	name := WALFilename(dbFilename)
	f, err := fsys.Open(name, true)
	if err != nil {
		return nil, fmt.Errorf("open WAL: %w", err)
	}
	data := encodeWAL(before)
	w := &wal{fs: fsys, file: f, name: name, size: int64(len(data))}
	if err := w.write(data); err != nil {
		_ = w.remove()
		return nil, fmt.Errorf("write WAL: %w", err)
	}
	return w, nil
}

func (w *wal) write(data []byte) error {
	// A WAL whose removal was lost may still be there.
	if err := w.file.Truncate(0); err != nil {
		return err
	}
	if _, err := w.file.WriteAt(data, 0); err != nil {
		return err
	}
	if err := w.file.Sync(); err != nil {
		return err
	}
	return w.fs.SyncDir(filepath.Dir(w.name))
}

// commit marks the WAL as no longer needed. The database file must already be
// synced: recovery ignores the image once the marker is present.
func (w *wal) commit() error {
	marker := binary.LittleEndian.AppendUint32(nil, walCommitMark)
	_, err := w.file.WriteAt(marker, w.size)
	if err == nil {
		err = w.file.Sync()
	}
	if err != nil {
		// The caller reports a failed commit, so recovery must undo it.
		_ = w.file.Truncate(w.size)
		return fmt.Errorf("mark WAL as committed: %w", err)
	}
	return nil
}

// remove closes and deletes the WAL file.
func (w *wal) remove() error {
	_ = w.file.Close()
	return w.fs.Remove(w.name)
}

func encodeWAL(image databaseImage) []byte {
	data := make([]byte, walHeaderSize, walHeaderSize+len(image.pages)*walRecordSize)
	WriteUint32(data, walMagicOff, walMagic)
	WriteUint32(data, walPageSizeOff, PageSize)
	WriteUint32(data, walDBPagesOff, image.numPages)
	WriteUint32(data, walNewPagesOff, image.newPages)
	WriteUint32(data, walCountOff, uint32(len(image.pages)))
	for pageNum, page := range image.pages {
		data = binary.LittleEndian.AppendUint32(data, pageNum)
		data = append(data, page...)
	}
	WriteUint32(data, walChecksumOff, walChecksum(data))
	return data
}

// walChecksum covers the header, apart from the checksum itself, and the
// records.
func walChecksum(data []byte) uint32 {
	sum := crc32.ChecksumIEEE(data[:walChecksumOff])
	return crc32.Update(sum, crc32.IEEETable, data[walHeaderSize:])
}

// decodeWAL returns the image to restore, or nil if the database file is as it
// should be: either the commit finished, or the WAL is incomplete, which means
// that the commit stopped before it touched the database file.
func decodeWAL(data []byte) (*databaseImage, error) {
	start := data[:min(len(data), 4)]
	if isZero(start) {
		return nil, nil
	}
	if len(start) < 4 || ReadUint32(start, 0) != walMagic {
		if len(start) == 4 && ReadUint32(start, 0) == walMagicOld {
			return nil, errOldWAL
		}
		return nil, errors.New("the file is not a WAL of this database engine")
	}
	if len(data) < walHeaderSize {
		return nil, nil
	}

	end := walHeaderSize + int64(ReadUint32(data, walCountOff))*walRecordSize
	if int64(len(data)) < end || ReadUint32(data, walChecksumOff) != walChecksum(data[:end]) {
		return nil, nil
	}
	if marker := data[end:]; len(marker) >= 4 && ReadUint32(marker, 0) == walCommitMark {
		return nil, nil
	}

	image := &databaseImage{
		numPages: ReadUint32(data, walDBPagesOff),
		newPages: ReadUint32(data, walNewPagesOff),
		pages:    make(map[uint32][]byte),
	}
	for record := data[walHeaderSize:end]; len(record) > 0; record = record[walRecordSize:] {
		image.pages[ReadUint32(record, 0)] = record[4:walRecordSize]
	}
	return image, nil
}

var errOldWAL = errors.New("the WAL was left by an older version of sqldb; open the database once with that version, by the name of the WAL without -wal")

// rejectOldWAL looks for a WAL of the first format next to a symbolic link.
// That format was put next to the name used to open the database, where
// recoverDatabase does not look.
func rejectOldWAL(fsys fileSystem, filename string) error {
	name := WALFilename(filename)
	f, err := fsys.Open(name, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	start := make([]byte, 4)
	if _, err := f.ReadAt(start, 0); err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("read WAL: %w", err)
	}
	if ReadUint32(start, 0) == walMagicOld {
		return fmt.Errorf("%s: %w", name, errOldWAL)
	}
	return nil
}

// recoverDatabase undoes a commit that stopped partway, if there was one.
func recoverDatabase(fsys fileSystem, db file, dbFilename string) error {
	name := WALFilename(dbFilename)
	f, err := fsys.Open(name, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	data, err := readWAL(f)
	_ = f.Close()
	if err != nil {
		return fmt.Errorf("read WAL: %w", err)
	}
	if len(data) == 0 {
		return nil // nothing in it, and it may belong to another program
	}

	image, err := decodeWAL(data)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if image != nil {
		// The commit left the size somewhere between the old and the new one.
		// Any other file has replaced the database since.
		if size, err := db.Size(); err != nil {
			return err
		} else if size < int64(image.numPages)*PageSize || size > int64(image.newPages)*PageSize {
			return fmt.Errorf("%s belongs to another database file, of a different size; put that file back, or delete the WAL to use this one", name)
		}
		if err := image.restore(db); err != nil {
			return err
		}
	}
	return fsys.Remove(name)
}

// restore writes the image back and cuts off the pages the commit added.
func (image *databaseImage) restore(db file) error {
	for pageNum, page := range image.pages {
		if _, err := db.WriteAt(page, int64(pageNum)*PageSize); err != nil {
			return fmt.Errorf("restore page %d: %w", pageNum, err)
		}
	}
	if err := db.Truncate(int64(image.numPages) * PageSize); err != nil {
		return fmt.Errorf("restore size: %w", err)
	}
	return db.Sync()
}

// readWAL returns the content of a WAL. A longer file is not one, but its start
// is returned for decodeWAL to tell.
func readWAL(f file) ([]byte, error) {
	size, err := f.Size()
	if err != nil || size == 0 {
		return nil, err
	}
	data := make([]byte, min(size, walMaxSize))
	_, err = f.ReadAt(data, 0)
	return data, err
}

func isZero(data []byte) bool { return len(bytes.Trim(data, "\x00")) == 0 }
