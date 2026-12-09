// virex-query asks questions of a .virex file from the terminal. It calls the same
// decoder.UnifiedVideo functions as the HTTP API and prints their answers as JSON.
//
//	virex-query clip.virex info
//	virex-query clip.virex frame -t 10.5 -o frame.jpg
//	virex-query clip.virex at -t 10.5
//	virex-query clip.virex objects -t 10.5
//	virex-query clip.virex text -t 10.5
//	virex-query clip.virex events -start 30 -end 60
//	virex-query clip.virex timeline
//	virex-query clip.virex entity 3
//	virex-query clip.virex search "person writing on whiteboard"
//	virex-query clip.virex evidence L1.3.event.12 -frame f.jpg -crop c.jpg
//	virex-query clip.virex rates
//
// -layers L0,L1 opens only those semantic layers; -stats reports what was read.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"

	"virex/codec/container"
	"virex/codec/decoder"
	"virex/index"
)

const usage = `usage: virex-query file.virex <command> [arguments] [flags]

commands:
  info                         header, layers and segments
  frame     -t SEC -o out.jpg  the picture shown at SEC
  at        -t SEC             everything known at SEC
  objects   -t SEC             each entity alive at SEC with its latest box
  text      -t SEC             text visible at SEC
  events    -start S -end E    events overlapping the range
  timeline                     scenes, events and entity lifetimes
  entity    ID                 one entity with its track, actions and events
  search    WORDS...           keyword search [-limit N]
  evidence  BLOCK              pixels behind a block [-frame f.jpg] [-crop c.jpg]
  rates                        size per layer and per layer set (rate table)

flags (any command):
  -layers L0,L1                open only these layers
  -stats                       print segments decoded and bytes read to stderr`

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) < 2 {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	path, cmd, rest := args[0], args[1], args[2:]

	fs := flag.NewFlagSet("virex-query "+cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		layersFlag = fs.String("layers", "", "open only these layers, for example L0,L1")
		stats      = fs.Bool("stats", false, "print what was read to stderr")
		t          = fs.Float64("t", -1, "time in seconds")
		out        = fs.String("o", "", "frame: output file")
		start      = fs.Float64("start", -1, "events: range start in seconds")
		end        = fs.Float64("end", -1, "events: range end in seconds")
		limit      = fs.Int("limit", 10, "search: number of hits")
		frameOut   = fs.String("frame", "", "evidence: write the frame here")
		cropOut    = fs.String("crop", "", "evidence: write the cropped region here")
	)
	words, err := parseInterspersed(fs, rest)
	if err != nil {
		return 2
	}

	layers, err := parseLayers(*layersFlag)
	if err != nil {
		fmt.Fprintln(stderr, "virex-query:", err)
		return 2
	}
	f, err := os.Open(path)
	if err != nil {
		fmt.Fprintln(stderr, "virex-query:", err)
		return 1
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		fmt.Fprintln(stderr, "virex-query:", err)
		return 1
	}
	rd, err := container.NewReader(f, st.Size())
	if err != nil {
		fmt.Fprintln(stderr, "virex-query:", err)
		return 1
	}
	v, err := decoder.Open(rd, layers...)
	if err != nil {
		fmt.Fprintln(stderr, "virex-query:", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	need := func(name string, val float64) bool {
		if val < 0 {
			fmt.Fprintf(stderr, "virex-query %s: -%s is required (seconds)\n", cmd, name)
			return false
		}
		return true
	}
	var result any
	switch cmd {
	case "info":
		result = v.Info()
	case "frame":
		if !need("t", *t) {
			return 2
		}
		if *out == "" {
			fmt.Fprintln(stderr, "virex-query frame: -o is required")
			return 2
		}
		var fr *decoder.FrameAt
		if fr, err = v.GetFrame(ctx, *t); err == nil {
			if err = os.WriteFile(*out, fr.JPEG, 0o644); err == nil {
				result = map[string]any{"file": *out, "time": fr.Time, "bytes": len(fr.JPEG)}
			}
		}
	case "at":
		if !need("t", *t) {
			return 2
		}
		result, err = v.At(*t)
	case "objects":
		if !need("t", *t) {
			return 2
		}
		result, err = v.GetObjects(*t)
	case "text":
		if !need("t", *t) {
			return 2
		}
		result, err = v.GetText(*t)
	case "events":
		if !need("start", *start) || !need("end", *end) {
			return 2
		}
		result, err = v.GetEvents(*start, *end)
	case "timeline":
		result, err = v.GetTimeline()
	case "entity":
		if len(words) != 1 {
			fmt.Fprintln(stderr, "virex-query entity: give one entity id")
			return 2
		}
		var id uint64
		if id, err = strconv.ParseUint(words[0], 10, 64); err != nil {
			fmt.Fprintf(stderr, "virex-query entity: %q is not an id\n", words[0])
			return 2
		}
		result, err = v.GetEntity(id)
	case "search":
		if len(words) == 0 {
			fmt.Fprintln(stderr, "virex-query search: give some words")
			return 2
		}
		result, err = v.Search(strings.Join(words, " "), *limit)
	case "evidence":
		if len(words) != 1 {
			fmt.Fprintln(stderr, "virex-query evidence: give one block id (for example L1.3.event.12)")
			return 2
		}
		var ev *decoder.Evidence
		if ev, err = v.GetEvidence(ctx, words[0], *cropOut != ""); err == nil {
			if err = writeIf(*frameOut, ev.Frame, "frame"); err == nil {
				err = writeIf(*cropOut, ev.Crop, "crop")
			}
			result = ev
		}
	case "rates":
		result, err = decoder.Rates(rd)
	default:
		fmt.Fprintf(stderr, "virex-query: unknown command %q\n\n%s\n", cmd, usage)
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, "virex-query:", err)
		return 1
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(result); err != nil {
		fmt.Fprintln(stderr, "virex-query:", err)
		return 1
	}
	if *stats {
		s := v.Stats()
		fmt.Fprintf(stderr, "read %d segments, %d bytes of semantic data, decode time %s\n", s.SegmentsLoaded, s.BytesRead, s.DecodeTime)
	}
	return 0
}

func writeIf(path string, data []byte, what string) error {
	if path == "" {
		return nil
	}
	if len(data) == 0 {
		return fmt.Errorf("this block has no %s to write", what)
	}
	return os.WriteFile(path, data, 0o644)
}

// parseInterspersed parses flags that may come before, between or after the positional
// arguments, and returns the positional ones.
func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			return pos, nil
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
}

func parseLayers(s string) ([]container.Layer, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	var out []container.Layer
	for _, p := range strings.Split(s, ",") {
		l, ok := index.ParseLayer(p)
		if !ok || l == index.LayerAll {
			return nil, fmt.Errorf("-layers: %q is not a layer (use L0, L1, L2 or L3, comma separated)", p)
		}
		out = append(out, container.Layer(l))
	}
	return out, nil
}
