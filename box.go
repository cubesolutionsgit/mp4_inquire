// Package mp4 provides a minimal, dependency-free ISO BMFF (MP4) box reader
// focused on discovering track codecs without decoding any media data.
package mp4inquire

import (
	"encoding/binary"
	"fmt"
	"io"
)

// Box is a single ISO BMFF box header.
type Box struct {
	Type string // 4-character box type, e.g. "moov"
	Size int64  // total box size in bytes, including the header
	// HeaderSize is the size of the box header itself (8 or 16 bytes).
	HeaderSize int64
	// Offset is the absolute file offset where the box starts.
	Offset int64
}

// PayloadOffset returns the absolute offset of the box payload.
func (b Box) PayloadOffset() int64 { return b.Offset + b.HeaderSize }

// PayloadSize returns the size of the box payload in bytes.
func (b Box) PayloadSize() int64 { return b.Size - b.HeaderSize }

// Reader iterates over top-level or nested boxes of an MP4 stream.
type Reader struct {
	rs  io.ReadSeeker
	end int64 // absolute offset of the end of the current container
	off int64 // absolute offset of the next box header
}

// NewReader creates a Reader spanning [start, end) of rs.
func NewReader(rs io.ReadSeeker, start, end int64) *Reader {
	return &Reader{rs: rs, end: end, off: start}
}

// Next reads the next box header, or io.EOF when the container is exhausted.
func (r *Reader) Next() (Box, error) {
	if r.off >= r.end {
		return Box{}, io.EOF
	}
	if _, err := r.rs.Seek(r.off, io.SeekStart); err != nil {
		return Box{}, fmt.Errorf("seek to %d: %w", r.off, err)
	}
	var hdr [8]byte
	if _, err := io.ReadFull(r.rs, hdr[:]); err != nil {
		return Box{}, fmt.Errorf("read header at %d: %w", r.off, err)
	}
	size := int64(binary.BigEndian.Uint32(hdr[0:4]))
	typ := string(hdr[4:8])
	headerSize := int64(8)

	switch size {
	case 1: // 64-bit largesize follows
		var ls [8]byte
		if _, err := io.ReadFull(r.rs, ls[:]); err != nil {
			return Box{}, fmt.Errorf("read largesize at %d: %w", r.off, err)
		}
		size = int64(binary.BigEndian.Uint64(ls[:]))
		headerSize = 16
	case 0: // box extends to the end of the container
		size = r.end - r.off
	}

	if size < headerSize {
		return Box{}, fmt.Errorf("invalid box size %d for %q at %d", size, typ, r.off)
	}
	if r.off+size > r.end {
		return Box{}, fmt.Errorf("box %q at %d exceeds container boundary", typ, r.off)
	}

	b := Box{Type: typ, Size: size, HeaderSize: headerSize, Offset: r.off}
	r.off += size
	return b, nil
}

// containerTypes are boxes whose payload is a sequence of child boxes.
var containerTypes = map[string]bool{
	"moov": true,
	"trak": true,
	"mdia": true,
	"minf": true,
	"stbl": true,
	"edts": true,
	"dinf": true,
	"udta": true,
}

// IsContainer reports whether boxes of this type contain child boxes
// that can be iterated directly.
func IsContainer(typ string) bool { return containerTypes[typ] }
