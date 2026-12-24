package mp4inquire

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"time"
)

// Codec families we classify sample entries into.
const (
	FamilyHEVC  = "HEVC"
	FamilyAVC   = "AVC"
	FamilyAV1   = "AV1"
	FamilyVP9   = "VP9"
	FamilyAAC   = "AAC"
	FamilyOther = "other"
)

// SampleEntry is one entry of a track's sample description (stsd).
type SampleEntry struct {
	FourCC string // codec fourcc, e.g. "hvc1"
	// Offset is the absolute file offset of the fourcc itself, which allows
	// cheap in-place rewrites (four bytes, file size never changes).
	Offset int64
}

// TrackInfo describes one track discovered in the file.
type TrackInfo struct {
	ID      int64  // track id from tkhd, -1 when unknown
	Kind    string // handler type: "vide", "soun", etc. ("" if unknown)
	Codec   string // first sample entry fourcc, e.g. "hvc1"
	Family  string // classified codec family
	HEVCTag string // brand that marks HEVC: "hvc1" or "hev1", empty otherwise
	// Entries lists every sample description entry of this track.
	Entries []SampleEntry
}

// Report is the result of inspecting one MP4 file.
type Report struct {
	Brands []string // major brand + compatible brands from ftyp
	Tracks []TrackInfo
	HEVC   bool // true when at least one video track is HEVC
	// Duration is the movie duration from mvhd; zero when unknown
	// (e.g. fragmented files without a duration).
	Duration time.Duration
	// BitrateKbps is the overall container bitrate (file size over
	// duration). Only meaningful when Duration > 0.
	BitrateKbps int
}

// CodecFamily maps a sample-entry fourcc to a coarse codec family.
func CodecFamily(fourcc string) string {
	switch fourcc {
	case "hvc1", "hev1", "hvc2", "hev2":
		return FamilyHEVC
	case "avc1", "avc2", "avc3", "avc4":
		return FamilyAVC
	case "av01":
		return FamilyAV1
	case "vp09":
		return FamilyVP9
	case "mp4a":
		return FamilyAAC
	default:
		return FamilyOther
	}
}

// Inspect parses the box tree of an MP4 stream and reports its tracks.
// It never decodes media data; it only walks container metadata.
func Inspect(rs io.ReadSeeker, size int64) (*Report, error) {
	rep := &Report{}
	r := NewReader(rs, 0, size)
	for {
		b, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch b.Type {
		case "ftyp":
			brands, err := readFtyp(rs, b)
			if err != nil {
				return nil, err
			}
			rep.Brands = brands
		case "moov":
			if err := inspectMoov(rs, b, rep); err != nil {
				return nil, err
			}
		}
	}
	if rep.Duration > 0 {
		rep.BitrateKbps = int(size * 8 / int64(rep.Duration/time.Second) / 1000)
	}
	return rep, nil
}

func readFtyp(rs io.ReadSeeker, b Box) ([]string, error) {
	payload := make([]byte, b.PayloadSize())
	if _, err := rs.Seek(b.PayloadOffset(), io.SeekStart); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(rs, payload); err != nil {
		return nil, fmt.Errorf("read ftyp: %w", err)
	}
	var brands []string
	// major_brand (4) + minor_version (4), then compatible brands
	if len(payload) >= 4 {
		brands = append(brands, string(payload[0:4]))
	}
	for i := 8; i+4 <= len(payload); i += 4 {
		brands = append(brands, string(payload[i:i+4]))
	}
	return brands, nil
}

func inspectMoov(rs io.ReadSeeker, moov Box, rep *Report) error {
	r := NewReader(rs, moov.PayloadOffset(), moov.Offset+moov.Size)
	for {
		b, err := r.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if b.Type == "mvhd" {
			if d, err := readMvhdDuration(rs, b); err == nil {
				rep.Duration = d
			}
		}
		if b.Type == "trak" {
			ti, err := inspectTrak(rs, b)
			if err != nil {
				return err
			}
			rep.Tracks = append(rep.Tracks, *ti)
			if ti.Family == FamilyHEVC {
				rep.HEVC = true
			}
		}
	}
}

func inspectTrak(rs io.ReadSeeker, trak Box) (*TrackInfo, error) {
	ti := &TrackInfo{ID: -1}
	err := walk(rs, trak.PayloadOffset(), trak.Offset+trak.Size, func(b Box) (bool, error) {
		switch b.Type {
		case "tkhd":
			id, err := readTkhdID(rs, b)
			if err == nil {
				ti.ID = id
			}
		case "hdlr":
			kind, err := readHdlr(rs, b)
			if err == nil {
				ti.Kind = kind
			}
		case "stsd":
			entries, err := readStsd(rs, b)
			if err != nil {
				return false, err
			}
			ti.Entries = entries
			if len(entries) > 0 {
				ti.Codec = entries[0].FourCC
				ti.Family = CodecFamily(ti.Codec)
				if ti.Family == FamilyHEVC {
					ti.HEVCTag = ti.Codec
				}
			}
		}
		return true, nil
	})
	if err != nil {
		return nil, err
	}
	return ti, nil
}

// walk iterates boxes in [start, end), recursing into known containers.
// The callback returning descend=false skips recursion for that box.
func walk(rs io.ReadSeeker, start, end int64, fn func(b Box) (descend bool, err error)) error {
	r := NewReader(rs, start, end)
	for {
		b, err := r.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		descend, err := fn(b)
		if err != nil {
			return err
		}
		if descend && IsContainer(b.Type) {
			if err := walk(rs, b.PayloadOffset(), b.Offset+b.Size, fn); err != nil {
				return err
			}
		}
	}
}

// readMvhdDuration extracts the movie duration from an mvhd full box.
// Version 0: timescale at payload offset 12, duration (32-bit) at 16.
// Version 1: timescale at payload offset 20, duration (64-bit) at 24.
func readMvhdDuration(rs io.ReadSeeker, b Box) (time.Duration, error) {
	buf := make([]byte, 32)
	if _, err := rs.Seek(b.PayloadOffset(), io.SeekStart); err != nil {
		return 0, err
	}
	if _, err := io.ReadFull(rs, buf); err != nil {
		return 0, fmt.Errorf("read mvhd: %w", err)
	}
	var timescale, duration uint64
	switch buf[0] {
	case 0:
		timescale = uint64(binary.BigEndian.Uint32(buf[12:16]))
		duration = uint64(binary.BigEndian.Uint32(buf[16:20]))
	case 1:
		timescale = uint64(binary.BigEndian.Uint32(buf[20:24]))
		duration = binary.BigEndian.Uint64(buf[24:32])
	default:
		return 0, fmt.Errorf("unsupported mvhd version %d", buf[0])
	}
	if timescale == 0 {
		return 0, fmt.Errorf("mvhd timescale is zero")
	}
	return time.Duration(duration) * time.Second / time.Duration(timescale), nil
}

// readTkhdID extracts the track_ID from a tkhd full box.
// Version 0: track_ID at payload offset 12; version 1: at offset 20.
func readTkhdID(rs io.ReadSeeker, b Box) (int64, error) {
	buf := make([]byte, 24)
	if _, err := rs.Seek(b.PayloadOffset(), io.SeekStart); err != nil {
		return -1, err
	}
	if _, err := io.ReadFull(rs, buf); err != nil {
		return -1, fmt.Errorf("read tkhd: %w", err)
	}
	version := buf[0]
	switch version {
	case 0:
		return int64(binary.BigEndian.Uint32(buf[12:16])), nil
	case 1:
		return int64(binary.BigEndian.Uint32(buf[20:24])), nil
	default:
		return -1, fmt.Errorf("unsupported tkhd version %d", version)
	}
}

// readHdlr returns the 4cc handler type (e.g. "vide") from an hdlr box.
func readHdlr(rs io.ReadSeeker, b Box) (string, error) {
	buf := make([]byte, 12)
	if _, err := rs.Seek(b.PayloadOffset(), io.SeekStart); err != nil {
		return "", err
	}
	if _, err := io.ReadFull(rs, buf); err != nil {
		return "", fmt.Errorf("read hdlr: %w", err)
	}
	// version/flags (4) + pre_defined (4) + handler_type (4)
	return string(buf[8:12]), nil
}

// readStsd returns every sample entry in an stsd box.
func readStsd(rs io.ReadSeeker, b Box) ([]SampleEntry, error) {
	buf := make([]byte, 8)
	if _, err := rs.Seek(b.PayloadOffset(), io.SeekStart); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(rs, buf); err != nil {
		return nil, fmt.Errorf("read stsd header: %w", err)
	}
	count := binary.BigEndian.Uint32(buf[4:8])
	var out []SampleEntry
	r := NewReader(rs, b.PayloadOffset()+8, b.Offset+b.Size)
	for i := uint32(0); i < count; i++ {
		entry, err := r.Next()
		if err != nil {
			return out, fmt.Errorf("read stsd entry %d: %w", i, err)
		}
		out = append(out, SampleEntry{FourCC: entry.Type, Offset: entry.Offset + 4})
	}
	return out, nil
}

// ProbeFile is a convenience wrapper around Inspect for a file on disk.
func ProbeFile(path string) (*Report, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	return Inspect(f, st.Size())
}
