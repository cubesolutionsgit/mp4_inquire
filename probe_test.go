package mp4inquire

import (
	"bytes"
	"encoding/binary"
	"io"
	"testing"
)

// box builds a simple 8-byte-header box.
func box(typ string, payload []byte) []byte {
	b := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint32(b[0:4], uint32(len(b)))
	copy(b[4:8], typ)
	copy(b[8:], payload)
	return b
}

// fullBox builds a full box (version/flags header) with the given payload.
func fullBox(typ string, version byte, payload []byte) []byte {
	vf := []byte{version, 0, 0, 0}
	return box(typ, append(vf, payload...))
}

// sampleFile assembles a minimal MP4 with one track using the given codec fourcc.
func sampleFile(codec, handler string) []byte {
	// ftyp: major brand "isom", minor 0, compatible "isom", "hvc1"
	ftypPayload := append([]byte("isom"), 0, 0, 0, 0)
	ftypPayload = append(ftypPayload, []byte("isom")...)
	ftypPayload = append(ftypPayload, []byte("hvc1")...)
	ftyp := box("ftyp", ftypPayload)

	// stsd: one sample entry
	entry := box(codec, make([]byte, 78)) // minimal visual sample entry stub
	stsdPayload := make([]byte, 4)
	binary.BigEndian.PutUint32(stsdPayload, 1)
	stsd := fullBox("stsd", 0, append(stsdPayload, entry...))

	stbl := box("stbl", stsd)
	minf := box("minf", stbl)
	hdlr := fullBox("hdlr", 0, append([]byte{0, 0, 0, 0}, []byte(handler)...))
	mdia := box("mdia", append(hdlr, minf...))

	// tkhd version 0: track_ID at box-payload offset 12; fullBox prepends
	// the 4-byte version/flags, so within tkhdPayload it sits at offset 8.
	tkhdPayload := make([]byte, 80)
	binary.BigEndian.PutUint32(tkhdPayload[8:12], 7)
	tkhd := fullBox("tkhd", 0, tkhdPayload)

	trak := box("trak", append(tkhd, mdia...))
	moov := box("moov", trak)

	return append(ftyp, moov...)
}

func inspectBytes(t *testing.T, data []byte) *Report {
	t.Helper()
	rep, err := Inspect(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("Inspect: %v", err)
	}
	return rep
}

func TestInspectHEVC(t *testing.T) {
	rep := inspectBytes(t, sampleFile("hvc1", "vide"))
	if !rep.HEVC {
		t.Fatal("expected HEVC to be detected")
	}
	if len(rep.Tracks) != 1 {
		t.Fatalf("expected 1 track, got %d", len(rep.Tracks))
	}
	tr := rep.Tracks[0]
	if tr.Codec != "hvc1" || tr.Family != FamilyHEVC {
		t.Errorf("unexpected codec %q family %q", tr.Codec, tr.Family)
	}
	if tr.Kind != "vide" {
		t.Errorf("unexpected kind %q", tr.Kind)
	}
	if tr.ID != 7 {
		t.Errorf("unexpected track id %d", tr.ID)
	}
	if len(rep.Brands) != 3 || rep.Brands[0] != "isom" {
		t.Errorf("unexpected brands %v", rep.Brands)
	}
}

func TestInspectAVCNotHEVC(t *testing.T) {
	rep := inspectBytes(t, sampleFile("avc1", "vide"))
	if rep.HEVC {
		t.Fatal("avc1 must not be reported as HEVC")
	}
	if rep.Tracks[0].Family != FamilyAVC {
		t.Errorf("unexpected family %q", rep.Tracks[0].Family)
	}
}

func TestCodecFamily(t *testing.T) {
	cases := map[string]string{
		"hvc1": FamilyHEVC,
		"hev1": FamilyHEVC,
		"avc1": FamilyAVC,
		"av01": FamilyAV1,
		"vp09": FamilyVP9,
		"mp4a": FamilyAAC,
		"zzzz": FamilyOther,
	}
	for fourcc, want := range cases {
		if got := CodecFamily(fourcc); got != want {
			t.Errorf("CodecFamily(%q) = %q, want %q", fourcc, got, want)
		}
	}
}

func TestReaderBoundaryCheck(t *testing.T) {
	// A box claiming a size larger than the container must error.
	data := make([]byte, 8)
	binary.BigEndian.PutUint32(data[0:4], 1000)
	copy(data[4:8], "moov")
	r := NewReader(bytes.NewReader(data), 0, int64(len(data)))
	if _, err := r.Next(); err == nil {
		t.Fatal("expected boundary error, got nil")
	}
}

func TestReaderLargesize(t *testing.T) {
	payload := []byte("hello")
	b := make([]byte, 16+len(payload))
	binary.BigEndian.PutUint32(b[0:4], 1) // largesize marker
	copy(b[4:8], "free")
	binary.BigEndian.PutUint64(b[8:16], uint64(len(b)))
	copy(b[16:], payload)

	r := NewReader(bytes.NewReader(b), 0, int64(len(b)))
	got, err := r.Next()
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	if got.HeaderSize != 16 || got.Size != int64(len(b)) || got.PayloadSize() != int64(len(payload)) {
		t.Errorf("unexpected box: %+v", got)
	}
	if _, err := r.Next(); err != io.EOF {
		t.Errorf("expected io.EOF, got %v", err)
	}
}
