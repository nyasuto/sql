package storage

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io/fs"
	"path/filepath"
)

const (
	walMagic      = 0x57414C00 // "WAL\0"
	walVersion    = 2
	walCommitMark = 0x434F4D54 // "COMT"

	walHeaderSize = 24
	walRecordSize = 4 + PageSize

	walMagicOff    = 0
	walVersionOff  = 4
	walPageSizeOff = 8
	walDBPagesOff  = 12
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
	WriteUint32(data, walVersionOff, walVersion)
	WriteUint32(data, walPageSizeOff, PageSize)
	WriteUint32(data, walDBPagesOff, image.numPages)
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
	if len(data) < walVersionOff+4 || len(bytes.Trim(data[:walVersionOff+4], "\x00")) == 0 {
		return nil, nil
	}
	if magic := ReadUint32(data, walMagicOff); magic != walMagic {
		return nil, fmt.Errorf("not a WAL of this database engine (magic %x)", magic)
	}
	if version := ReadUint32(data, walVersionOff); version != walVersion {
		return nil, fmt.Errorf("WAL has format version %d, this version reads %d; open the database once with the version that wrote it", version, walVersion)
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

	image := &databaseImage{numPages: ReadUint32(data, walDBPagesOff), pages: make(map[uint32][]byte)}
	for record := data[walHeaderSize:end]; len(record) > 0; record = record[walRecordSize:] {
		image.pages[ReadUint32(record, 0)] = record[4:walRecordSize]
	}
	return image, nil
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
	data, err := readAll(f)
	_ = f.Close()
	if err != nil {
		return fmt.Errorf("read WAL: %w", err)
	}

	image, err := decodeWAL(data)
	if err != nil {
		return err
	}
	if image != nil {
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

func readAll(f file) ([]byte, error) {
	size, err := f.Size()
	if err != nil {
		return nil, err
	}
	data := make([]byte, size)
	if size == 0 {
		return data, nil
	}
	_, err = f.ReadAt(data, 0)
	return data, err
}
