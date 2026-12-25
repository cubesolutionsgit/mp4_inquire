// mp4_inquire inspects MP4 files and reports their track codecs,
// with a focus on detecting HEVC (H.265) video. It can also tag HEVC
// files with the Apple-compatible "hvc1" sample entry.
//
// Usage:
//
//	mp4_inquire [-json] [-quiet] [-tag] [-dry-run] [-convert] file.mp4 [more.mp4 ...]
//
// Exit codes:
//
//	0 — at least one input contains HEVC video
//	1 — no HEVC video found
//	2 — an error occurred
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	mp4inquire "github.com/cubesolutionsgit/mp4_inquire"
)

const (
	exitHEVC  = 0
	exitNoHEV = 1
	exitError = 2
)

type fileReport struct {
	Path        string       `json:"path"`
	Brands      []string     `json:"brands,omitempty"`
	Duration    string       `json:"duration,omitempty"`
	BitrateKbps int          `json:"bitrate_kbps,omitempty"`
	Tracks      []trackJSON  `json:"tracks"`
	HEVC        bool         `json:"hevc"`
	Tagged      *tagJSON     `json:"tagged,omitempty"`
	Convert     *convertJSON `json:"convert,omitempty"`
}

type trackJSON struct {
	ID     int64  `json:"id"`
	Kind   string `json:"kind,omitempty"`
	Codec  string `json:"codec"`
	Family string `json:"family"`
}

type tagJSON struct {
	Changed bool    `json:"changed"`
	DryRun  bool    `json:"dry_run"`
	Fixed   []int64 `json:"fixed_offsets,omitempty"`
}

type convertJSON struct {
	Dst       string `json:"dst,omitempty"`
	Converted bool   `json:"converted"`
	Reason    string `json:"reason,omitempty"`
	DstCodec  string `json:"dst_codec,omitempty"`
}

func main() {
	asJSON := flag.Bool("json", false, "print machine-readable JSON")
	quiet := flag.Bool("quiet", false, "print nothing; use exit code only")
	tag := flag.Bool("tag", false, `rewrite "hev1" sample entries to "hvc1" in-place`)
	dryRun := flag.Bool("dry-run", false, "with -tag: report what would change, write nothing")
	convert := flag.Bool("convert", false, "transcode avc1 (H.264) video to HEVC (H.265) via ffmpeg")
	out := flag.String("o", "", "output path for -convert (single input only; default <name>.hevc.mp4)")
	crf := flag.Int("crf", 0, "x265 CRF quality (0 = encoder default 28; 30-34 shrinks transcodes)")
	preset := flag.String("preset", "", "x265 preset (ultrafast..veryslow; default medium)")
	minKbps := flag.Int("min-src-kbps", 0, "skip -convert when source bitrate is below this (0 = default 1500, negative disables)")
	flag.Parse()

	if flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: mp4_inquire [-json] [-quiet] [-tag] [-dry-run] [-convert] [-o out.mp4] file.mp4 [more.mp4 ...]")
		os.Exit(exitError)
	}
	if *out != "" && flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "mp4_inquire: -o requires exactly one input file")
		os.Exit(exitError)
	}

	foundHEVC := false
	hadError := false
	var reports []fileReport

	for _, path := range flag.Args() {
		rep, err := inspectFile(path)
		if err != nil {
			fmt.Fprintf(os.Stderr, "mp4_inquire: %s: %v\n", path, err)
			hadError = true
			continue
		}
		if *tag {
			tres, err := mp4inquire.TagFile(path, *dryRun)
			if err != nil {
				fmt.Fprintf(os.Stderr, "mp4_inquire: tag %s: %v\n", path, err)
				hadError = true
			} else {
				rep.Tagged = &tagJSON{Changed: tres.Changed(), DryRun: tres.DryRun, Fixed: tres.Fixed}
				if tres.Changed() && !tres.DryRun {
					// re-probe so the report reflects the new tags
					if rep2, err := inspectFile(path); err == nil {
						rep2.Tagged = rep.Tagged
						rep = rep2
					}
				}
			}
		}
		if *convert {
			dst := *out
			if dst == "" {
				dst = convertDst(path)
			}
			opts := mp4inquire.DefaultEncodeOptions()
			opts.CRF = *crf
			opts.Preset = *preset
			if *minKbps > 0 {
				opts.MinSrcBitrateKbps = *minKbps
			} else if *minKbps < 0 {
				opts.MinSrcBitrateKbps = 0
			}
			cres, err := mp4inquire.ConvertFileToHEVC(context.Background(), path, dst, opts)
			switch {
			case err != nil:
				fmt.Fprintf(os.Stderr, "mp4_inquire: convert %s: %v\n", path, err)
				hadError = true
			case cres.Converted:
				rep.Convert = &convertJSON{Dst: cres.Dst, Converted: true, DstCodec: cres.DstCodec}
			default:
				rep.Convert = &convertJSON{Reason: cres.Reason}
			}
		}
		if rep.HEVC {
			foundHEVC = true
		}
		reports = append(reports, rep)
		if !*quiet && !*asJSON {
			printHuman(rep)
		}
	}

	switch {
	case hadError && len(reports) == 0:
		os.Exit(exitError)
	case *asJSON && !*quiet:
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(reports); err != nil {
			fmt.Fprintf(os.Stderr, "mp4_inquire: encode json: %v\n", err)
			os.Exit(exitError)
		}
	}

	if foundHEVC {
		os.Exit(exitHEVC)
	}
	os.Exit(exitNoHEV)
}

func inspectFile(path string) (fileReport, error) {
	rep, err := mp4inquire.ProbeFile(path)
	if err != nil {
		return fileReport{}, err
	}

	out := fileReport{Path: path, Brands: rep.Brands, HEVC: rep.HEVC}
	if rep.Duration > 0 {
		out.Duration = rep.Duration.String()
		out.BitrateKbps = rep.BitrateKbps
	}
	for _, t := range rep.Tracks {
		out.Tracks = append(out.Tracks, trackJSON{
			ID:     t.ID,
			Kind:   t.Kind,
			Codec:  t.Codec,
			Family: t.Family,
		})
	}
	return out, nil
}

func printHuman(r fileReport) {
	verdict := "no HEVC"
	if r.HEVC {
		verdict = "HEVC detected"
	}
	fmt.Printf("%s\n", r.Path)
	if len(r.Brands) > 0 {
		fmt.Printf("  brands: %v\n", r.Brands)
	}
	if r.Duration != "" {
		fmt.Printf("  duration: %s, bitrate: %d kbps\n", r.Duration, r.BitrateKbps)
	}
	for _, t := range r.Tracks {
		fmt.Printf("  track %d (%s): %s [%s]\n", t.ID, t.Kind, t.Codec, t.Family)
	}
	fmt.Printf("  => %s\n", verdict)
	if r.Tagged != nil {
		switch {
		case !r.Tagged.Changed:
			fmt.Println("  => tag: nothing to do (no hev1 entries)")
		case r.Tagged.DryRun:
			fmt.Printf("  => tag: would rewrite %d entr%s to hvc1 (dry run)\n",
				len(r.Tagged.Fixed), plural(len(r.Tagged.Fixed)))
		default:
			fmt.Printf("  => tag: rewrote %d entr%s to hvc1\n",
				len(r.Tagged.Fixed), plural(len(r.Tagged.Fixed)))
		}
	}
	if r.Convert != nil {
		if r.Convert.Converted {
			fmt.Printf("  => convert: %s -> %s\n", r.Convert.DstCodec, r.Convert.Dst)
		} else {
			fmt.Printf("  => convert: skipped (%s)\n", r.Convert.Reason)
		}
	}
}

// convertDst derives the default output path: <name>.hevc.mp4 next to src.
func convertDst(src string) string {
	ext := filepath.Ext(src)
	base := strings.TrimSuffix(src, ext)
	return base + ".hevc" + ext
}

func plural(n int) string {
	if n == 1 {
		return "y"
	}
	return "ies"
}
