// Package semstream is the write side of the semantic codec: it turns one SVIR document
// into the stored form, a set of compact segments and an AI index.
//
//	SVIR document
//	  -> one document per layer (C3: a layer can be read on its own)
//	  -> each layer cut into time windows (a time-range query reads only the windows it needs)
//	  -> temporal/compression per segment, with its own dictionary and delta state
//	  -> index/bundle over all segments (entity, text and vector indexes)
//
// A block belongs to the window its start time falls in. A segment's stored time range
// runs from its earliest block start to its latest block end, so a long event that began
// in an earlier window still makes that window match a later query.
//
// codec/pipeline writes the result into the container; codec/decoder reads it back.
package semstream

import (
	"fmt"
	"sort"

	"virex/codec/container"
	"virex/cost"
	"virex/index"
	"virex/index/bundle"
	"virex/svir/schema"
	"virex/temporal/compression"
)

// DefaultSegmentSeconds is the window length when none is configured.
const DefaultSegmentSeconds = 60

// Options configure Build.
type Options struct {
	// SegmentSeconds is the window length. 0 means DefaultSegmentSeconds.
	SegmentSeconds float64
	// Timescale is the container's ticks per second, to turn SegmentSeconds into ticks.
	Timescale uint32
	// Compress configures the per-segment compression.
	Compress compression.Options
}

// Segment is one SEMANTIC section to store.
type Segment struct {
	Layer      container.Layer
	Start, End int64 // ticks, for the section table
	Data       []byte
	Stats      compression.Stats
}

// LayerStats sums the segments of one layer: the rate points of the rate table (C3).
type LayerStats struct {
	Layer         container.Layer `json:"layer"`
	Segments      int             `json:"segments"`
	Blocks        int             `json:"blocks"`
	ProtoBytes    int             `json:"protobuf_bytes"`
	StreamBytes   int             `json:"compact_bytes"`
	PixelRefBytes int             `json:"pixel_ref_bytes"`
}

// Result is everything to store.
type Result struct {
	// Segments are in the order they must be written. Within a layer they are in time
	// order; the position among a layer's segments is the segment number the index uses.
	Segments   []Segment
	Layers     []LayerStats
	Index      []byte // the AI_INDEX section
	IndexBytes int
}

// Totals adds up every layer.
func (r *Result) Totals() LayerStats {
	var t LayerStats
	for _, l := range r.Layers {
		t.Segments += l.Segments
		t.Blocks += l.Blocks
		t.ProtoBytes += l.ProtoBytes
		t.StreamBytes += l.StreamBytes
		t.PixelRefBytes += l.PixelRefBytes
	}
	return t
}

// Build compresses and indexes d. d must be normalised (every block has its layer).
// log may be nil.
func Build(d *schema.SVIRDocument, opt Options, log *cost.Logger) (*Result, error) {
	if opt.Timescale == 0 {
		return nil, fmt.Errorf("semstream: timescale must not be 0")
	}
	secs := opt.SegmentSeconds
	if secs <= 0 {
		secs = DefaultSegmentSeconds
	}
	window := int64(secs * float64(opt.Timescale))
	if window < 1 {
		window = 1
	}

	res := &Result{}
	var srcs []index.Source

	sp := log.Stage("semantic_compress")
	parts := schema.SplitByLayer(d)
	var layers []int
	for l := range parts {
		layers = append(layers, int(l))
	}
	sort.Ints(layers)
	if len(layers) == 0 { // an empty document still gets one segment, so the file says so
		empty := schema.NewDocument()
		empty.SchemaMajor, empty.SchemaMinor, empty.TStart, empty.TEnd = d.SchemaMajor, d.SchemaMinor, d.TStart, d.TEnd
		b, st, err := compression.Encode(empty, opt.Compress)
		if err != nil {
			return nil, err
		}
		res.Segments = append(res.Segments, Segment{Layer: container.LayerAll, Data: b, Stats: st})
		res.Layers = append(res.Layers, LayerStats{Layer: container.LayerAll, Segments: 1, ProtoBytes: st.ProtoBytes, StreamBytes: st.StreamBytes})
	}
	var in, out int64
	for _, l := range layers {
		ls := LayerStats{Layer: container.Layer(l)}
		for i, w := range windows(parts[schema.Layer(l)], window) {
			b, st, err := compression.Encode(w.doc, opt.Compress)
			if err != nil {
				return nil, err
			}
			res.Segments = append(res.Segments, Segment{Layer: ls.Layer, Start: w.start, End: w.end, Data: b, Stats: st})
			srcs = append(srcs, index.Source{SegRef: index.SegRef{Layer: index.Layer(l), Seg: uint32(i)}, Doc: w.doc})
			ls.Segments++
			ls.Blocks += st.Blocks
			ls.ProtoBytes += st.ProtoBytes
			ls.StreamBytes += st.StreamBytes
			ls.PixelRefBytes += st.PixelRefBytes
		}
		res.Layers = append(res.Layers, ls)
		in += int64(ls.ProtoBytes)
		out += int64(ls.StreamBytes)
	}
	sp.Bytes(in, out)
	sp.Note(fmt.Sprintf("%d segments of %.0f s", len(res.Segments), secs))
	sp.End()

	sp = log.Stage("index_build")
	res.Index = bundle.Build(srcs).Marshal()
	res.IndexBytes = len(res.Index)
	sp.Bytes(0, int64(res.IndexBytes))
	sp.End()
	return res, nil
}

type window struct {
	doc        *schema.SVIRDocument
	start, end int64
}

// windows cuts a one-layer document into time windows, in time order. Block order inside
// each window is the order in the input.
func windows(d *schema.SVIRDocument, size int64) []window {
	byKey := map[int64]*schema.SVIRDocument{}
	get := func(t int64) *schema.SVIRDocument {
		k := floorDiv(t, size)
		w := byKey[k]
		if w == nil {
			w = &schema.SVIRDocument{SchemaMajor: d.SchemaMajor, SchemaMinor: d.SchemaMinor, Layer: d.Layer}
			byKey[k] = w
		}
		return w
	}
	for _, b := range d.Entities {
		w := get(index.Time(b))
		w.Entities = append(w.Entities, b)
	}
	for _, b := range d.Objects {
		w := get(index.Time(b))
		w.Objects = append(w.Objects, b)
	}
	for _, b := range d.Texts {
		w := get(index.Time(b))
		w.Texts = append(w.Texts, b)
	}
	for _, b := range d.Actions {
		w := get(index.Time(b))
		w.Actions = append(w.Actions, b)
	}
	for _, b := range d.Events {
		w := get(index.Time(b))
		w.Events = append(w.Events, b)
	}
	for _, b := range d.Relations {
		w := get(index.Time(b))
		w.Relations = append(w.Relations, b)
	}
	for _, b := range d.Scenes {
		w := get(index.Time(b))
		w.Scenes = append(w.Scenes, b)
	}
	for _, b := range d.Temporals {
		w := get(index.Time(b))
		w.Temporals = append(w.Temporals, b)
	}
	for _, b := range d.Embeddings {
		w := get(index.Time(b))
		w.Embeddings = append(w.Embeddings, b)
	}
	for _, b := range d.Attributes {
		w := get(index.Time(b))
		w.Attributes = append(w.Attributes, b)
	}
	keys := make([]int64, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })

	out := make([]window, 0, len(keys))
	for _, k := range keys {
		w := byKey[k]
		first := true
		var lo, hi int64
		index.Source{Doc: w}.Each(func(_ index.BlockRef, b any) {
			s, e := coverage(b)
			if first || s < lo {
				lo = s
			}
			if first || e > hi {
				hi = e
			}
			first = false
		})
		w.TStart, w.TEnd = lo, hi
		out = append(out, window{w, lo, hi})
	}
	return out
}

// coverage is the time a block can be asked about: its own span, widened to the time
// range of its pixel_ref (a text block, for instance, starts at its first reading but its
// pixel_ref runs to its last).
func coverage(b any) (int64, int64) {
	s, e := index.Span(b)
	if r, ok := b.(interface{ GetPixelRef() *schema.PixelRef }); ok {
		if pr := r.GetPixelRef(); pr != nil {
			s, e = min(s, pr.TStart), max(e, pr.TEnd)
		}
	}
	return s, e
}

func floorDiv(a, b int64) int64 {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}
