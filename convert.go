package mp4inquire

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
)

// EncodeOptions tunes the HEVC encode.
type EncodeOptions struct {
	// CRF is the x265 constant-rate-factor (0-51, lower = better quality).
	// Zero selects the encoder default (28 for libx265). For transcodes of
	// already-compressed sources, 30-34 usually beats the source size.
	CRF int
	// Preset is the x265 speed/quality trade-off (ultrafast..veryslow).
	// Empty selects "medium".
	Preset string
	// CopyAudio keeps the audio stream untouched (default true).
	CopyAudio bool
	// TagHVC1 rewrites hev1 sample entries to hvc1 after encoding
	// (default true), so the output plays on Apple platforms.
	TagHVC1 bool
	// MinSrcBitrateKbps skips conversion when the source's overall
	// bitrate is already below this value: transcoding such files
	// cannot win on size and only adds generation loss.
	// 0 disables the guard; DefaultEncodeOptions sets 1500.
	MinSrcBitrateKbps int
}

func (o *EncodeOptions) withDefaults() EncodeOptions {
	out := *o
	if out.Preset == "" {
		out.Preset = "medium"
	}
	// CopyAudio and TagHVC1 default to true; the caller gets zero-value
	// structs via DefaultEncodeOptions().
	return out
}

// DefaultEncodeOptions returns the recommended settings.
func DefaultEncodeOptions() EncodeOptions {
	return EncodeOptions{
		Preset:            "medium",
		CopyAudio:         true,
		TagHVC1:           true,
		MinSrcBitrateKbps: 1500,
	}
}

// Encoder turns a source file into an HEVC (H.265) MP4 at dst.
// Implementations wrap real encoders; the interface keeps ConvertToHEVC
// testable and lets callers plug in hardware encoders, remote farms, fakes…
type Encoder interface {
	EncodeHEVC(ctx context.Context, src, dst string, opts EncodeOptions) error
}

// FFmpeg encodes via the ffmpeg CLI using libx265.
type FFmpeg struct {
	// Path is the ffmpeg binary; empty resolves "ffmpeg" via $PATH.
	Path string
}

func (f FFmpeg) EncodeHEVC(ctx context.Context, src, dst string, opts EncodeOptions) error {
	bin := f.Path
	if bin == "" {
		bin = "ffmpeg"
	}

	crf := opts.CRF
	if crf == 0 {
		crf = 28
	}
	preset := opts.Preset
	if preset == "" {
		preset = "medium"
	}

	args := []string{
		"-hide_banner", "-loglevel", "error", "-y", "-i", src,
		"-c:v", "libx265",
		"-crf", fmt.Sprint(crf),
		"-preset", preset,
		"-tag:v", "hvc1",
	}
	if opts.CopyAudio {
		args = append(args, "-c:a", "copy")
	} else {
		args = append(args, "-c:a", "aac", "-b:a", "160k")
	}
	args = append(args, "-movflags", "+faststart", dst)

	cmd := exec.CommandContext(ctx, bin, args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("ffmpeg: %w: %s", err, out)
	}
	return nil
}

// ConvertResult reports what ConvertToHEVC did.
type ConvertResult struct {
	Src       string
	Dst       string
	Converted bool   // true when a transcode actually ran
	Reason    string // why it was skipped, when Converted is false
	SrcCodec  string // fourcc of the source's first video track
	DstCodec  string // fourcc of the result's first video track
	// SrcBitrateKbps is the source's overall bitrate, when known.
	SrcBitrateKbps int
}

// ErrNoAVCVideo is returned when the source has no avc1 video track and is
// not HEVC either — there is nothing this function knows how to convert.
var ErrNoAVCVideo = errors.New("mp4inquire: no avc1 video track to convert")

// ConvertToHEVC probes src and, when its video is AVC (H.264, fourcc "avc1"),
// transcodes it to HEVC (H.265) at dst using enc. Files that are already
// HEVC are reported as skipped, not re-encoded. When the encoder leaves
// "hev1" tags behind and opts.TagHVC1 is set, they are rewritten to "hvc1".
//
// src and dst must differ; dst is overwritten when it exists.
func ConvertToHEVC(ctx context.Context, src, dst string, enc Encoder, opts EncodeOptions) (*ConvertResult, error) {
	if src == dst {
		return nil, errors.New("mp4inquire: src and dst must differ")
	}
	if enc == nil {
		return nil, errors.New("mp4inquire: nil encoder")
	}

	rep, err := ProbeFile(src)
	if err != nil {
		return nil, fmt.Errorf("probe %s: %w", src, err)
	}
	res := &ConvertResult{Src: src, Dst: dst, SrcCodec: firstVideoCodec(rep), SrcBitrateKbps: rep.BitrateKbps}

	opts = opts.withDefaults()

	switch {
	case rep.HEVC:
		res.Reason = "already HEVC"
		return res, nil
	case CodecFamily(res.SrcCodec) != FamilyAVC:
		return res, ErrNoAVCVideo
	case opts.MinSrcBitrateKbps > 0 && rep.Duration > 0 && rep.BitrateKbps < opts.MinSrcBitrateKbps:
		res.Reason = fmt.Sprintf("source bitrate %d kbps already below %d kbps; transcoding cannot win on size",
			rep.BitrateKbps, opts.MinSrcBitrateKbps)
		return res, nil
	}

	if err := enc.EncodeHEVC(ctx, src, dst, opts); err != nil {
		return res, err
	}

	// Encoders may still emit "hev1"; normalize to "hvc1" for Apple playback.
	if opts.TagHVC1 {
		if _, err := TagFile(dst, false); err != nil {
			return res, fmt.Errorf("tag %s: %w", dst, err)
		}
	}

	out, err := ProbeFile(dst)
	if err != nil {
		return res, fmt.Errorf("probe output %s: %w", dst, err)
	}
	res.DstCodec = firstVideoCodec(out)
	res.Converted = true
	if !out.HEVC {
		return res, fmt.Errorf("mp4inquire: encoder produced %q, expected HEVC", res.DstCodec)
	}
	return res, nil
}

// firstVideoCodec returns the codec fourcc of the first video track
// ("" when there is none).
func firstVideoCodec(rep *Report) string {
	for _, t := range rep.Tracks {
		if t.Kind == "vide" {
			return t.Codec
		}
	}
	// Fall back to the first video-family track: some files use handler
	// types other than "vide" (e.g. "alis").
	for _, t := range rep.Tracks {
		switch t.Family {
		case FamilyAVC, FamilyHEVC, FamilyAV1, FamilyVP9:
			return t.Codec
		}
	}
	return ""
}

// ConvertFileToHEVC is ConvertToHEVC with the default FFmpeg encoder.
func ConvertFileToHEVC(ctx context.Context, src, dst string, opts EncodeOptions) (*ConvertResult, error) {
	return ConvertToHEVC(ctx, src, dst, FFmpeg{}, opts)
}
