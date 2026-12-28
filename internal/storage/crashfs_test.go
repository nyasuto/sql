package storage

import (
	"bytes"
	"errors"
	"io/fs"
	"maps"
	"math/rand"
	"slices"
)

var errStopped = errors.New("stopped by the test")

// crashFS is a file system in memory that can stop at any step and then show
// what a restart would find. Only synced data is sure to survive a power
// failure: of the rest, any part may be missing.
type crashFS struct {
	files      map[string]*crashFile
	syncedDir  map[string]*crashFile // directory entries that survive
	steps      int                   // operations that change something, so far
	stopAt     int                   // step that fails, 0 for none
	failOnce   bool                  // later steps succeed again
	wroteTo    []string              // file name of each WriteAt that succeeded
	stoppedFor string                // name of the file whose operation failed
}

type crashFile struct {
	content []byte // what the running system sees
	synced  []byte
	pending []func([]byte) []byte // changes since the last sync
}

func newCrashFS() *crashFS {
	return &crashFS{files: map[string]*crashFile{}, syncedDir: map[string]*crashFile{}}
}

// step counts an operation and reports whether it fails.
func (c *crashFS) step(name string) error {
	c.steps++
	if c.stopAt > 0 && (c.steps == c.stopAt || c.steps > c.stopAt && !c.failOnce) {
		if c.steps == c.stopAt {
			c.stoppedFor = name
		}
		return errStopped
	}
	return nil
}

// restart returns the files after the process was killed or, if rng is not
// nil, after a power failure.
func (c *crashFS) restart(rng *rand.Rand) *crashFS {
	after := newCrashFS()
	names := maps.Clone(c.files)
	if rng != nil {
		for name, f := range c.syncedDir {
			names[name] = f // a removal may be lost
		}
	}
	for _, name := range slices.Sorted(maps.Keys(names)) { // same rng use every run
		f := names[name]
		if rng != nil && c.files[name] != c.syncedDir[name] && rng.Intn(2) == 0 {
			// The latest change to the directory entry is lost.
			if f = c.syncedDir[name]; f == nil {
				continue
			}
		} else if rng != nil {
			if f = c.files[name]; f == nil {
				continue
			}
		}
		content := bytes.Clone(f.content)
		if rng != nil {
			content = bytes.Clone(f.synced)
			for _, change := range f.pending {
				if rng.Intn(2) == 0 {
					content = change(content)
				}
			}
		}
		restored := &crashFile{content: content, synced: bytes.Clone(content)}
		after.files[name], after.syncedDir[name] = restored, restored
	}
	return after
}

func (c *crashFS) Open(name string, create bool) (file, error) {
	f := c.files[name]
	if f == nil {
		if !create {
			return nil, fs.ErrNotExist
		}
		if err := c.step(name); err != nil {
			return nil, err
		}
		f = &crashFile{}
		c.files[name] = f
	}
	return &crashHandle{c, f, name}, nil
}

func (c *crashFS) Resolve(name string) (string, error) { return name, nil }

func (c *crashFS) Remove(name string) error {
	if err := c.step(name); err != nil {
		return err
	}
	delete(c.files, name)
	return nil
}

func (c *crashFS) SyncDir(dir string) error {
	if err := c.step(dir); err != nil {
		return err
	}
	c.syncedDir = maps.Clone(c.files)
	return nil
}

type crashHandle struct {
	fs   *crashFS
	f    *crashFile
	name string
}

func (h *crashHandle) change(apply func([]byte) []byte) {
	h.f.content = apply(h.f.content)
	h.f.pending = append(h.f.pending, apply)
}

func writeTo(p []byte, off int64) func([]byte) []byte {
	p = bytes.Clone(p)
	return func(content []byte) []byte {
		if missing := off + int64(len(p)) - int64(len(content)); missing > 0 {
			content = append(content, make([]byte, missing)...)
		}
		copy(content[off:], p)
		return content
	}
}

func (h *crashHandle) WriteAt(p []byte, off int64) (int, error) {
	if err := h.fs.step(h.name); err != nil {
		if h.fs.steps == h.fs.stopAt {
			h.change(writeTo(p[:len(p)/2], off)) // a torn write
		}
		return len(p) / 2, err
	}
	h.change(writeTo(p, off))
	h.fs.wroteTo = append(h.fs.wroteTo, h.name)
	return len(p), nil
}

func (h *crashHandle) Truncate(size int64) error {
	if err := h.fs.step(h.name); err != nil {
		return err
	}
	h.change(func(content []byte) []byte {
		if size <= int64(len(content)) {
			return content[:size:size]
		}
		return append(content, make([]byte, size-int64(len(content)))...)
	})
	return nil
}

func (h *crashHandle) Sync() error {
	if err := h.fs.step(h.name); err != nil {
		return err
	}
	h.f.synced = bytes.Clone(h.f.content)
	h.f.pending = nil
	return nil
}

func (h *crashHandle) ReadAt(p []byte, off int64) (int, error) {
	return bytes.NewReader(h.f.content).ReadAt(p, off)
}

func (h *crashHandle) Size() (int64, error) { return int64(len(h.f.content)), nil }
func (h *crashHandle) Lock() error          { return nil }
func (h *crashHandle) Close() error         { return nil }
