package mp4inquire

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
)

// writeExampleFile materializes a synthetic MP4 with one video track using
// the given codec fourcc and returns its path. Caller removes it.
func writeExampleFile(codec string) string {
	path := filepath.Join(os.TempDir(),
		fmt.Sprintf("mp4inquire_example_%s_%d.mp4", codec, os.Getpid()))
	if err := os.WriteFile(path, sampleFile(codec, "vide"), 0o644); err != nil {
		panic(err)
	}
	return path
}

// ProbeFile reports the codec of every track. An avc1 file is not an
// error: it simply reports Family "AVC" and HEVC false.
func ExampleProbeFile() {
	path := writeExampleFile("avc1")
	defer os.Remove(path)

	rep, err := ProbeFile(path)
	if err != nil {
		panic(err)
	}
	for _, t := range rep.Tracks {
		fmt.Printf("track %d (%s): %s [%s]\n", t.ID, t.Kind, t.Codec, t.Family)
	}
	fmt.Println("HEVC:", rep.HEVC)

	// Output:
	// track 7 (vide): avc1 [AVC]
	// HEVC: false
}

// TagFile rewrites hev1 sample entries to hvc1 in place, so the file plays
// on Apple platforms. The fourcc occupies exactly four bytes, so the file
// size never changes.
func ExampleTagFile() {
	path := writeExampleFile("hev1")
	defer os.Remove(path)

	res, err := TagFile(path, false)
	if err != nil {
		panic(err)
	}
	fmt.Println("changed:", res.Changed())

	rep, err := ProbeFile(path)
	if err != nil {
		panic(err)
	}
	fmt.Println("codec now:", rep.Tracks[0].Codec)

	// Output:
	// changed: true
	// codec now: hvc1
}

// exampleEncoder stands in for a real HEVC encoder (e.g. FFmpeg): it
// "transcodes" by writing an hvc1 file. Any implementation of Encoder can
// be injected into ConvertToHEVC.
type exampleEncoder struct{}

func (exampleEncoder) EncodeHEVC(_ context.Context, _, dst string, _ EncodeOptions) error {
	return os.WriteFile(dst, sampleFile("hvc1", "vide"), 0o644)
}

// ConvertToHEVC probes the source and transcodes avc1 video to HEVC.
// Files that are already HEVC are skipped, never re-encoded.
func ExampleConvertToHEVC() {
	src := writeExampleFile("avc1")
	defer os.Remove(src)
	dst := src + ".hevc.mp4"
	defer os.Remove(dst)

	res, err := ConvertToHEVC(context.Background(), src, dst,
		exampleEncoder{}, DefaultEncodeOptions())
	if err != nil {
		panic(err)
	}
	fmt.Println("converted:", res.Converted)
	fmt.Printf("%s -> %s\n", res.SrcCodec, res.DstCodec)

	// Output:
	// converted: true
	// avc1 -> hvc1
}

// ConvertToHEVC skips files that already are HEVC and reports why.
func ExampleConvertToHEVC_alreadyHEVC() {
	src := writeExampleFile("hvc1")
	defer os.Remove(src)
	dst := src + ".out.mp4"
	defer os.Remove(dst)

	res, err := ConvertToHEVC(context.Background(), src, dst,
		exampleEncoder{}, DefaultEncodeOptions())
	if err != nil {
		panic(err)
	}
	fmt.Println("converted:", res.Converted)
	fmt.Println("reason:", res.Reason)

	// Output:
	// converted: false
	// reason: already HEVC
}
