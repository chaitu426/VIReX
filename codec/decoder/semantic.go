package decoder

import (
	"fmt"
	"sort"
	"sync"
	"time"

	"virex/codec/container"
	"virex/index"
	"virex/index/bundle"
	itemporal "virex/index/temporal"
	"virex/svir/schema"
	"virex/temporal/compression"
)

// maxCached bounds how many decoded segments Semantic keeps.
const maxCached = 64

// SemanticStats count the work done to answer queries so far: the "bytes read per layer
// set" and "decode time" figures of the rate table (C3).
type SemanticStats struct {
	SegmentsLoaded int
	BytesRead      int64 // stored (compressed) bytes of the semantic sections and index read
	DecodeTime     time.Duration
}

// SegDoc is one decoded segment.
type SegDoc struct {
	Ref index.SegRef
	Doc *schema.SVIRDocument
}

// Semantic gives lazy access to the semantic data of an open file. Nothing is read until
// a query needs it, and then only the segments the query touches. It works on every
// format the encoder has written: compact segments with an AI index (Phase 3), and plain
// Protobuf sections (Phase 1 and 2), for which the index is built in memory on first use.
//
// A Semantic is safe for concurrent use.
type Semantic struct {
	rd    *container.Reader
	want  map[index.Layer]bool // nil = every layer
	segs  map[index.Layer][]container.SectionEntry
	times map[index.Layer]*itemporal.Segments

	mu     sync.Mutex
	cache  map[index.SegRef]*schema.SVIRDocument
	order  []index.SegRef
	bundle *bundle.Bundle
	built  bool // bundle was built in memory because the file has no AI index
	stats  SemanticStats
}

// OpenSemantic prepares the semantic sections of rd. With layers given, only those
// layers are opened (C3): the others are never read, and queries answer from the opened
// layers alone. With no layers, every layer is opened.
func OpenSemantic(rd *container.Reader, layers ...container.Layer) (*Semantic, error) {
	s := &Semantic{
		rd: rd, segs: map[index.Layer][]container.SectionEntry{},
		times: map[index.Layer]*itemporal.Segments{}, cache: map[index.SegRef]*schema.SVIRDocument{},
	}
	if len(layers) > 0 {
		s.want = map[index.Layer]bool{}
		for _, l := range layers {
			s.want[index.Layer(l)] = true
		}
	}
	for _, e := range rd.Sections {
		if l := index.Layer(e.Layer); e.Type == container.SectionSemantic && s.opens(l) {
			s.segs[l] = append(s.segs[l], e)
		}
	}
	for l, list := range s.segs {
		ts := make([]itemporal.Segment, len(list))
		for i, e := range list {
			ts[i] = itemporal.Segment{Seg: uint32(i), Start: e.Start, End: e.End}
		}
		s.times[l] = itemporal.New(ts)
	}
	return s, nil
}

// opens reports whether a section of this layer is read. A section holding every layer
// (a Phase 1 or 2 file) is always read, and its blocks are filtered afterwards.
func (s *Semantic) opens(l index.Layer) bool {
	return s.want == nil || s.want[l] || l == index.LayerAll
}

// Wants reports whether blocks of layer l may be returned: whether the layer was opened.
func (s *Semantic) Wants(l index.Layer) bool { return s.opens(l) }

// Layers lists the opened layers that the file has, in order.
func (s *Semantic) Layers() []container.Layer {
	out := make([]container.Layer, 0, len(s.segs))
	for l := range s.segs {
		out = append(out, container.Layer(l))
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// NumSegments is the number of stored segments of a layer.
func (s *Semantic) NumSegments(l container.Layer) int { return len(s.segs[index.Layer(l)]) }

// Stats returns the work done so far.
func (s *Semantic) Stats() SemanticStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats
}

// SegmentRange is the time range, in ticks, that a stored segment covers. Both 0 means the
// whole stream.
func (s *Semantic) SegmentRange(ref index.SegRef) (start, end int64, ok bool) {
	list := s.segs[ref.Layer]
	if int(ref.Seg) >= len(list) {
		return 0, 0, false
	}
	return list[ref.Seg].Start, list[ref.Seg].End, true
}

// Segment decodes one segment (cached).
func (s *Semantic) Segment(ref index.SegRef) (*schema.SVIRDocument, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.segmentLocked(ref)
}

func (s *Semantic) segmentLocked(ref index.SegRef) (*schema.SVIRDocument, error) {
	if d, ok := s.cache[ref]; ok {
		return d, nil
	}
	list := s.segs[ref.Layer]
	if int(ref.Seg) >= len(list) {
		return nil, fmt.Errorf("decoder: no segment %d in layer %s", ref.Seg, index.LayerName(ref.Layer))
	}
	e := list[ref.Seg]
	t0 := time.Now()
	b, err := s.rd.ReadSection(e)
	if err != nil {
		return nil, err
	}
	var d *schema.SVIRDocument
	if e.Flags&container.FlagCompact != 0 {
		d, err = compression.Decode(b)
	} else {
		d, err = schema.Unmarshal(b)
	}
	if err != nil {
		return nil, err
	}
	if ref.Layer == index.LayerAll && s.want != nil {
		d = s.filterLayers(d)
	}
	s.stats.SegmentsLoaded++
	s.stats.BytesRead += int64(e.Length)
	s.stats.DecodeTime += time.Since(t0)
	if len(s.order) >= maxCached {
		delete(s.cache, s.order[0])
		s.order = s.order[1:]
	}
	s.cache[ref] = d
	s.order = append(s.order, ref)
	return d, nil
}

// filterLayers keeps only the blocks of wanted layers (for sections that mix layers).
func (s *Semantic) filterLayers(d *schema.SVIRDocument) *schema.SVIRDocument {
	var keep []*schema.SVIRDocument
	for l, part := range schema.SplitByLayer(d) {
		if s.want[index.Layer(l)] {
			keep = append(keep, part)
		}
	}
	out := schema.Merge(keep...)
	out.TStart, out.TEnd = d.TStart, d.TEnd
	return out
}

// Docs decodes every segment, of the opened layers, that overlaps [start, end] ticks, in
// layer then time order. Only those segments are read from the file.
func (s *Semantic) Docs(start, end int64) ([]SegDoc, error) {
	var out []SegDoc
	for _, cl := range s.Layers() {
		l := index.Layer(cl)
		for _, seg := range s.times[l].Overlapping(start, end) {
			ref := index.SegRef{Layer: l, Seg: seg.Seg}
			d, err := s.Segment(ref)
			if err != nil {
				return nil, err
			}
			out = append(out, SegDoc{ref, d})
		}
	}
	return out, nil
}

// AllDocs decodes every segment of the opened layers.
func (s *Semantic) AllDocs() ([]SegDoc, error) {
	var out []SegDoc
	for _, cl := range s.Layers() {
		l := index.Layer(cl)
		for i := range s.segs[l] {
			ref := index.SegRef{Layer: l, Seg: uint32(i)}
			d, err := s.Segment(ref)
			if err != nil {
				return nil, err
			}
			out = append(out, SegDoc{ref, d})
		}
	}
	return out, nil
}

// Block returns the block ref names, and the segment document that holds it.
func (s *Semantic) Block(ref index.BlockRef) (any, *schema.SVIRDocument, error) {
	d, err := s.Segment(ref.Segment())
	if err != nil {
		return nil, nil, err
	}
	b := index.Block(d, ref)
	if b == nil {
		return nil, nil, fmt.Errorf("decoder: block %s does not exist", ref)
	}
	return b, d, nil
}

// Index returns the AI index. Files without one (Phase 1 and 2) get an index built in
// memory from all opened segments, which reads them all once; Built reports that.
func (s *Semantic) Index() (*bundle.Bundle, error) {
	s.mu.Lock()
	if s.bundle != nil {
		defer s.mu.Unlock()
		return s.bundle, nil
	}
	s.mu.Unlock()

	var b *bundle.Bundle
	built := false
	if e, ok := s.rd.FindType(container.SectionAIIndex); ok {
		raw, err := s.rd.ReadSection(e)
		if err != nil {
			return nil, err
		}
		if b, err = bundle.Unmarshal(raw); err != nil {
			return nil, err
		}
		s.mu.Lock()
		s.stats.BytesRead += int64(e.Length)
		s.mu.Unlock()
	} else {
		docs, err := s.AllDocs()
		if err != nil {
			return nil, err
		}
		srcs := make([]index.Source, len(docs))
		for i, d := range docs {
			srcs[i] = index.Source{SegRef: d.Ref, Doc: d.Doc}
		}
		b, built = bundle.Build(srcs), true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bundle, s.built = b, built
	return b, nil
}

// IndexBuiltInMemory reports whether Index had to build the index because the file has none.
func (s *Semantic) IndexBuiltInMemory() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.built
}

// ReadSVIR returns all semantic data of a file as one document, whatever its format.
// One section gives that section's document unchanged; several are merged.
func ReadSVIR(rd *container.Reader) (*schema.SVIRDocument, error) {
	s, err := OpenSemantic(rd)
	if err != nil {
		return nil, err
	}
	docs, err := s.AllDocs()
	if err != nil {
		return nil, err
	}
	switch len(docs) {
	case 0:
		return nil, fmt.Errorf("decoder: file has no SEMANTIC section")
	case 1:
		return docs[0].Doc, nil
	}
	parts := make([]*schema.SVIRDocument, len(docs))
	for i, d := range docs {
		parts[i] = d.Doc
	}
	m := schema.Merge(parts...)
	m.TStart, m.TEnd = docs[0].Doc.TStart, 0
	for _, d := range docs {
		m.TEnd = max(m.TEnd, d.Doc.TEnd)
	}
	return m, nil
}
