package mp4inquire

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// memSource is an in-memory MutableSource: proof that Tag works against the
// interface alone, with no file on disk.
type memSource struct {
	buf    []byte
	pos    int64
	synced bool
}

func (m *memSource) Read(p []byte) (int, error) {
	if m.pos >= int64(len(m.buf)) {
		return 0, io.EOF
	}
	n := copy(p, m.buf[m.pos:])
	m.pos += int64(n)
	return n, nil
}

func (m *memSource) Seek(offset int64, whence int) (int64, error) {
	var abs int64
	switch whence {
	case io.SeekStart:
		abs = offset
	case io.SeekCurrent:
		abs = m.pos + offset
	case io.SeekEnd:
		abs = int64(len(m.buf)) + offset
	}
	if abs < 0 {
		return 0, errors.New("negative position")
	}
	m.pos = abs
	return abs, nil
}

func (m *memSource) WriteAt(p []byte, off int64) (int, error) {
	return copy(m.buf[off:], p), nil
}

func (m *memSource) Sync() error { m.synced = true; return nil }

func TestTagWorksOnAnyMutableSource(t *testing.T) {
	src := &memSource{buf: sampleFile("hev1", "vide")}

	res, err := Tag(src, int64(len(src.buf)), false)
	if err != nil {
		t.Fatalf("Tag: %v", err)
	}
	if !res.Changed() {
		t.Fatal("expected the hev1 entry to be tagged")
	}
	if !src.synced {
		t.Fatal("Tag must call Sync when the source supports it")
	}

	// Re-probe through the same interface.
	rep, err := Inspect(src, int64(len(src.buf)))
	if err != nil {
		t.Fatal(err)
	}
	if rep.Tracks[0].Codec != "hvc1" {
		t.Fatalf("codec after tagging = %q, want hvc1", rep.Tracks[0].Codec)
	}
}

func TestTagDryRunLeavesSourceUntouched(t *testing.T) {
	data := sampleFile("hev1", "vide")
	src := &memSource{buf: append([]byte(nil), data...)}

	res, err := Tag(src, int64(len(src.buf)), true)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Changed() || !res.DryRun {
		t.Fatalf("unexpected result %+v", res)
	}
	if string(src.buf) != string(data) {
		t.Fatal("dry run modified the source")
	}
}

func writeTempMP4(t *testing.T, codec string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sample.mp4")
	if err := os.WriteFile(path, sampleFile(codec, "vide"), 0o644); err != nil {
		t.Fatalf("write temp file: %v", err)
	}
	return path
}

func TestTagFileRewritesHev1(t *testing.T) {
	path := writeTempMP4(t, "hev1")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	res, err := TagFile(path, false)
	if err != nil {
		t.Fatalf("TagFile: %v", err)
	}
	if !res.Changed() || len(res.Fixed) != 1 {
		t.Fatalf("expected 1 fix, got %+v", res)
	}

	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Fatalf("file size changed: %d -> %d", len(before), len(after))
	}

	// Only the four tag bytes may differ.
	diff := 0
	for i := range before {
		if before[i] != after[i] {
			diff++
		}
	}
	if diff != 2 { // hev1 -> hvc1: 'e'->'v' and 'v'->'c'
		t.Fatalf("expected 2 changed bytes, got %d", diff)
	}

	rep, err := ProbeFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Tracks[0].Codec != "hvc1" {
		t.Fatalf("codec after tagging = %q, want hvc1", rep.Tracks[0].Codec)
	}

	// Tagging again must be a no-op.
	res2, err := TagFile(path, false)
	if err != nil {
		t.Fatal(err)
	}
	if res2.Changed() {
		t.Fatal("second run must not change anything")
	}
}

func TestTagFileSkipsNonHEVC(t *testing.T) {
	path := writeTempMP4(t, "avc1")
	res, err := TagFile(path, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Changed() {
		t.Fatal("avc1 file must not be tagged")
	}
}

func TestProbeFile(t *testing.T) {
	path := writeTempMP4(t, "hvc1")
	rep, err := ProbeFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.HEVC {
		t.Fatal("expected HEVC report")
	}
}
