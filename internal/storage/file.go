package storage

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
)

// fileSystem is everything the pager and the WAL need from the operating
// system. Tests replace it to stop or lose writes at a chosen point.
type fileSystem interface {
	// Open opens a file for reading and writing, creating it if create is set.
	Open(name string, create bool) (file, error)
	// Resolve returns an absolute name without symbolic links for an existing
	// file.
	Resolve(name string) (string, error)
	Remove(name string) error
	// SyncDir makes files created in dir survive a power failure.
	SyncDir(dir string) error
}

type file interface {
	io.ReaderAt
	io.WriterAt
	Size() (int64, error)
	Truncate(size int64) error
	Sync() error
	// Lock takes an exclusive lock that ends when the file is closed. It
	// returns ErrLocked if the file is open elsewhere.
	Lock() error
	Close() error
}

type osFileSystem struct{}

func (osFileSystem) Open(name string, create bool) (file, error) {
	flag := os.O_RDWR
	if create {
		flag |= os.O_CREATE
	}
	f, err := os.OpenFile(name, flag, 0600)
	if err != nil {
		return nil, err
	}
	return osFile{f}, nil
}

func (osFileSystem) Resolve(name string) (string, error) {
	name, err := filepath.EvalSymlinks(name)
	if err != nil {
		return "", err
	}
	return filepath.Abs(name)
}

func (osFileSystem) Remove(name string) error { return os.Remove(name) }

func (osFileSystem) SyncDir(dir string) error {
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

type osFile struct{ *os.File }

func (f osFile) Size() (int64, error) {
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

func (f osFile) Lock() error { return lockFile(f.File) }

func (f osFile) Close() error {
	// A child process that is just being started holds copies of all open files
	// for a moment, and with them the lock, unless it is released first.
	unlockFile(f.File)
	return f.File.Close()
}
