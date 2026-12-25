# mp4_inquire

A small, dependency-free Go library (plus CLI) that is smart about MP4 files:

1. **Probe** — walks the ISO BMFF container metadata and tells you the codec of
   every track: is it **H.264** (AVC) or **H.265** (HEVC)?
2. **Tag** — if the file is HEVC but tagged `hev1`, it rewrites the sample entry
   to **`hvc1`** in place — the tag Apple platforms (QuickTime, Safari, iOS)
   require for HEVC playback.

No media data is ever decoded, and tagging flips exactly the four bytes of the
fourcc, so the file size and all media payloads stay untouched.

## Install

**Prebuilt CLI** — download a binary for your platform from
[Releases](https://github.com/cubesolutionsgit/mp4_inquire/releases)
(macOS arm64/Intel, Linux amd64, Windows amd64).

**Build from source** (requires Go 1.24+):

```sh
git clone https://github.com/cubesolutionsgit/mp4_inquire.git
cd mp4_inquire
go build -o mp4_inquire ./cmd/mp4_inquire
```

or install directly:

```sh
go install github.com/cubesolutionsgit/mp4_inquire/cmd/mp4_inquire@latest
```

**As a library:**

```sh
go get github.com/cubesolutionsgit/mp4_inquire
```

**For conversion** (`-convert` / `ConvertToHEVC`) you also need
[ffmpeg](https://ffmpeg.org) with libx265 in `$PATH`
(`brew install ffmpeg` on macOS). Probing and tagging work without it.

## Library usage

The core API works against interfaces, not paths — bring any stream that
satisfies them:

```go
// Source is anything the library can read: *os.File, bytes.Reader, ...
type Source interface{ io.ReadSeeker }

// MutableSource additionally supports in-place writes (needed for tagging).
type MutableSource interface {
    Source
    io.WriterAt
}
```

```go
import mp4inquire "github.com/cubesolutionsgit/mp4_inquire"

// 1. Probe the codec type from any Source.
rep, err := mp4inquire.Inspect(src, size)
if err != nil { /* ... */ }
for _, t := range rep.Tracks {
    fmt.Println(t.ID, t.Kind, t.Codec, t.Family) // e.g. 1 vide hev1 HEVC
}
if rep.HEVC { /* it's h265 */ }

// 2. If it's h265 with "hev1" entries, tag them hvc1 — in place, on any
//    MutableSource (*os.File, network-backed buffer, test fake, ...).
res, err := mp4inquire.Tag(src, size, false /* dryRun */)
if err != nil { /* ... */ }
if res.Changed() {
    fmt.Printf("rewrote %d sample entries to hvc1\n", len(res.Fixed))
}
```

Path-based convenience wrappers are provided when the data lives on disk:
`ProbeFile(path)` and `TagFile(path, dryRun)`.

### Convert AVC (H.264) to HEVC (H.265)

```go
// Probe decides; an Encoder does the heavy lifting. FFmpeg is built in,
// any Encoder implementation can be injected (hardware, remote, fake…).
res, err := mp4inquire.ConvertToHEVC(ctx, "in.mp4", "out.mp4",
    mp4inquire.FFmpeg{}, mp4inquire.DefaultEncodeOptions())
if errors.Is(err, mp4inquire.ErrNoAVCVideo) { /* not an H.264 file */ }
switch {
case res.Converted:
    fmt.Println("converted:", res.SrcCodec, "->", res.DstCodec)
default:
    fmt.Println("skipped:", res.Reason) // e.g. "already HEVC"
}
```

`ConvertToHEVC` probes the source first: HEVC input is reported as skipped
(never re-encoded), non-AVC/non-HEVC input returns `ErrNoAVCVideo`. After
encoding it re-probes the output and normalizes `hev1` tags to `hvc1`.
Encoding uses libx265; options: `CRF` (default 28; 30-34 usually beats the
source size on transcodes), `Preset`, `CopyAudio`, `TagHVC1`.
Requires `ffmpeg` in `$PATH` (or set `FFmpeg.Path`).

### Source-bitrate guard

Probing also reads `mvhd`, so `Report` carries `Duration` and the overall
`BitrateKbps`. The conversion guard uses it: when the source is already
below `MinSrcBitrateKbps` (default **1500**), `ConvertToHEVC` skips —
transcoding such a file cannot win on size and only adds generation loss.
Files with unknown duration are never guarded; set the option to `0` to
disable the guard entirely (CLI: `-min-src-kbps -1`).

## CLI

```sh
go build -o mp4_inquire ./cmd/mp4_inquire

mp4_inquire movie.mp4                 # probe, human-readable
mp4_inquire -json movie.mp4           # probe, JSON
mp4_inquire -tag movie.mp4            # probe + rewrite hev1 -> hvc1
mp4_inquire -tag -dry-run movie.mp4   # show what -tag would do
mp4_inquire -convert movie.mp4        # transcode avc1 -> HEVC (movie.hevc.mp4)
mp4_inquire -convert -crf 32 movie.mp4  # higher CRF = smaller output
mp4_inquire -convert -min-src-kbps -1 movie.mp4  # disable the bitrate guard
mp4_inquire -convert -o out.mp4 movie.mp4
mp4_inquire -quiet movie.mp4          # exit code only (script-friendly)
```

### Exit codes

| Code | Meaning                              |
|------|--------------------------------------|
| `0`  | At least one input has HEVC video    |
| `1`  | No HEVC video found                  |
| `2`  | An error occurred (unreadable file…) |

## Detected codec families

| FourCCs                          | Family |
|----------------------------------|--------|
| `hvc1`, `hev1`, `hvc2`, `hev2`   | HEVC   |
| `avc1`, `avc2`, `avc3`, `avc4`   | AVC    |
| `av01`                           | AV1    |
| `vp09`                           | VP9    |
| `mp4a`                           | AAC    |
| anything else                    | other  |

## Project layout

```
box.go                  ISO BMFF box reader (headers, container walk)
probe.go                track/codec discovery and classification (library API)
tag.go                  in-place hev1 -> hvc1 tagging (library API)
convert.go              avc1 -> HEVC transcoding via pluggable Encoder (ffmpeg)
cmd/mp4_inquire/        CLI built on the library
*_test.go               tests over synthetic in-memory MP4 files
```

## Tests

```sh
go test ./...
```

## Note on `hev1` → `hvc1`

The rewrite assumes the stream keeps its parameter sets out-of-band in the
`hvcC` configuration box (the common case for files produced by x265/ffmpeg).
Tagging does not move in-band parameter sets; if a file truly relies on
`hev1`-style in-band parameters, remux it with `-tag:v hvc1` in ffmpeg instead.
