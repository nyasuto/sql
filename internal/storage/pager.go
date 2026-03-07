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
	file     *os.File
	fileLen  int64
	numPages uint32
	pages    [MaxPages][]byte
}

// OpenPager opens or creates a database file and returns a Pager.
func OpenPager(filename string) (*Pager, error) {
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
		file:     f,
		fileLen:  fileLen,
		numPages: uint32(fileLen / PageSize),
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
