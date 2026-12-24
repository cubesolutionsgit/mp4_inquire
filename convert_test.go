package mp4inquire

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// fakeEncoder simulates a real encoder: it "transcodes" by writing a
// synthetic MP4 with the given output codec, and records how it was called.
type fakeEncoder struct {
	outCodec string
	called   bool
	lastOpts EncodeOptions
	err      error
}

func (f *fakeEncoder) EncodeHEVC(_ context.Context, _, dst string, opts EncodeOptions) error {
	f.called = true
	f.lastOpts = opts
	if f.err != nil {
		return f.err
	}
	return os.WriteFile(dst, sampleFile(f.outCodec, "vide"), 0o644)
}

func convertSrc(t *testing.T, codec string) string {
	t.Helper()
	return writeTempMP4(t, codec)
}

func dstPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "out.mp4")
}

func TestConvertAVC1ToHEVC(t *testing.T) {
	enc := &fakeEncoder{outCodec: "hvc1"}
	res, err := ConvertToHEVC(context.Background(), convertSrc(t, "avc1"), dstPath(t), enc, DefaultEncodeOptions())
	if err != nil {
		t.Fatalf("ConvertToHEVC: %v", err)
	}
	if !res.Converted {
		t.Fatal("expected a conversion")
	}
	if !enc.called {
		t.Fatal("encoder was not invoked")
	}
	if res.SrcCodec != "avc1" || res.DstCodec != "hvc1" {
		t.Fatalf("unexpected codecs: src=%q dst=%q", res.SrcCodec, res.DstCodec)
	}
}

func TestConvertNormalizesHev1OutputToHvc1(t *testing.T) {
	// A sloppy encoder emits hev1; TagHVC1 must fix it in place.
	enc := &fakeEncoder{outCodec: "hev1"}
	dst := dstPath(t)
	res, err := ConvertToHEVC(context.Background(), convertSrc(t, "avc1"), dst, enc, DefaultEncodeOptions())
	if err != nil {
		t.Fatalf("ConvertToHEVC: %v", err)
	}
	if res.DstCodec != "hvc1" {
		t.Fatalf("dst codec = %q, want hvc1 (hev1 must be normalized)", res.DstCodec)
	}
}

func TestConvertSkipsHEVCSource(t *testing.T) {
	enc := &fakeEncoder{outCodec: "hvc1"}
	res, err := ConvertToHEVC(context.Background(), convertSrc(t, "hvc1"), dstPath(t), enc, DefaultEncodeOptions())
	if err != nil {
		t.Fatalf("ConvertToHEVC: %v", err)
	}
	if res.Converted {
		t.Fatal("HEVC source must not be re-encoded")
	}
	if enc.called {
		t.Fatal("encoder must not be invoked for HEVC source")
	}
	if res.Reason != "already HEVC" {
		t.Fatalf("unexpected reason %q", res.Reason)
	}
}

func TestConvertRejectsNonAVCSource(t *testing.T) {
	enc := &fakeEncoder{outCodec: "hvc1"}
	_, err := ConvertToHEVC(context.Background(), convertSrc(t, "av01"), dstPath(t), enc, DefaultEncodeOptions())
	if !errors.Is(err, ErrNoAVCVideo) {
		t.Fatalf("expected ErrNoAVCVideo, got %v", err)
	}
}

func TestConvertValidatesArgs(t *testing.T) {
	src := convertSrc(t, "avc1")
	if _, err := ConvertToHEVC(context.Background(), src, src, &fakeEncoder{}, DefaultEncodeOptions()); err == nil {
		t.Fatal("same src/dst must fail")
	}
	if _, err := ConvertToHEVC(context.Background(), src, dstPath(t), nil, DefaultEncodeOptions()); err == nil {
		t.Fatal("nil encoder must fail")
	}
}

func TestConvertSkipsLowBitrateSource(t *testing.T) {
	// Source with a known (tiny) bitrate below the default 1500 kbps guard.
	src := filepath.Join(t.TempDir(), "low.mp4")
	if err := os.WriteFile(src, sampleFileDur("avc1", "vide", 10*time.Second), 0o644); err != nil {
		t.Fatal(err)
	}
	enc := &fakeEncoder{outCodec: "hvc1"}
	res, err := ConvertToHEVC(context.Background(), src, dstPath(t), enc, DefaultEncodeOptions())
	if err != nil {
		t.Fatalf("ConvertToHEVC: %v", err)
	}
	if res.Converted {
		t.Fatal("low-bitrate source must be skipped")
	}
	if enc.called {
		t.Fatal("encoder must not run for a guarded source")
	}
	if res.Reason == "" {
		t.Fatal("expected a skip reason")
	}
}

func TestConvertGuardDisabled(t *testing.T) {
	src := filepath.Join(t.TempDir(), "low.mp4")
	if err := os.WriteFile(src, sampleFileDur("avc1", "vide", 10*time.Second), 0o644); err != nil {
		t.Fatal(err)
	}
	enc := &fakeEncoder{outCodec: "hvc1"}
	opts := DefaultEncodeOptions()
	opts.MinSrcBitrateKbps = 0 // disable the guard
	res, err := ConvertToHEVC(context.Background(), src, dstPath(t), enc, opts)
	if err != nil {
		t.Fatalf("ConvertToHEVC: %v", err)
	}
	if !res.Converted {
		t.Fatalf("with the guard disabled the file must convert (reason: %s)", res.Reason)
	}
}

func TestConvertGuardIgnoresUnknownDuration(t *testing.T) {
	// No mvhd -> duration unknown -> the guard cannot assess, so it converts.
	enc := &fakeEncoder{outCodec: "hvc1"}
	res, err := ConvertToHEVC(context.Background(), convertSrc(t, "avc1"), dstPath(t), enc, DefaultEncodeOptions())
	if err != nil {
		t.Fatalf("ConvertToHEVC: %v", err)
	}
	if !res.Converted {
		t.Fatalf("unknown duration must not trigger the guard (reason: %s)", res.Reason)
	}
}

func TestConvertPropagatesEncoderError(t *testing.T) {
	enc := &fakeEncoder{err: errors.New("boom")}
	_, err := ConvertToHEVC(context.Background(), convertSrc(t, "avc1"), dstPath(t), enc, DefaultEncodeOptions())
	if err == nil || err.Error() != "boom" {
		t.Fatalf("expected encoder error, got %v", err)
	}
}
