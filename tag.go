package mp4inquire

import (
	"fmt"
	"io"
	"os"
)

// Source is the minimal interface the library needs to read an MP4 stream.
// *os.File satisfies it, as do bytes.Reader, http response bodies wrapped
// in a seeker, in-memory buffers, etc.
type Source interface {
	io.ReadSeeker
}

// MutableSource is a Source that additionally supports in-place writes at
// absolute offsets. *os.File opened for writing satisfies it. Tagging only
// ever rewrites fourcc bytes, so WriterAt is all that is required — the
// stream is never truncated, grown, or reallocated.
type MutableSource interface {
	Source
	io.WriterAt
}

// syncer is implemented by sources that can flush to stable storage
// (e.g. *os.File). Tag flushes after writing when the source supports it.
type syncer interface {
	Sync() error
}

// TagResult describes what Tag did (or would do, on a dry run).
type TagResult struct {
	// Fixed lists the absolute offsets where "hev1" was (or would be)
	// rewritten to "hvc1".
	Fixed []int64
	// DryRun is true when no bytes were actually written.
	DryRun bool
}

// Changed reports whether the stream contains (or contained) hev1 entries.
func (r *TagResult) Changed() bool { return len(r.Fixed) > 0 }

// Tag makes an HEVC stream advertise the "hvc1" sample entry tag.
//
// HEVC video in MP4 can be tagged "hev1" or "hvc1". Apple platforms
// (QuickTime, Safari, iOS) only accept "hvc1", so files produced by encoders
// that emit "hev1" fail to play there. Since both tags occupy exactly four
// bytes at the sample entry's fourcc, the fix is a safe in-place rewrite:
// the stream size never changes and no media data is touched.
//
// src must be positioned anywhere; Tag seeks as needed and leaves the
// read position unspecified. Streams that are not HEVC, or already carry
// "hvc1", are left untouched and report Changed() == false. With dryRun the
// stream is only probed and the would-be-fixed offsets are reported without
// writing anything.
//
// After writing, Tag calls Sync when src implements it.
func Tag(src MutableSource, size int64, dryRun bool) (*TagResult, error) {
	rep, err := Inspect(src, size)
	if err != nil {
		return nil, fmt.Errorf("probe: %w", err)
	}

	res := &TagResult{DryRun: dryRun}
	for _, t := range rep.Tracks {
		if t.Family != FamilyHEVC {
			continue
		}
		for _, e := range t.Entries {
			if e.FourCC == "hev1" {
				res.Fixed = append(res.Fixed, e.Offset)
			}
		}
	}

	if !res.Changed() || dryRun {
		return res, nil
	}

	tag := []byte("hvc1")
	for _, off := range res.Fixed {
		if _, err := src.WriteAt(tag, off); err != nil {
			return res, fmt.Errorf("write hvc1 tag at %d: %w", off, err)
		}
	}
	if s, ok := src.(syncer); ok {
		if err := s.Sync(); err != nil {
			return res, fmt.Errorf("sync: %w", err)
		}
	}
	return res, nil
}

// TagFile is a convenience wrapper around Tag for a file on disk.
// The file is opened read-write, tagged in place, synced and closed.
func TagFile(path string, dryRun bool) (*TagResult, error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat %s: %w", path, err)
	}

	res, err := Tag(f, st.Size(), dryRun)
	if err != nil {
		return nil, fmt.Errorf("tag %s: %w", path, err)
	}
	return res, nil
}
