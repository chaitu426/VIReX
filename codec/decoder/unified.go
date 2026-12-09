package decoder

import (
	"context"
	"fmt"
	"math"
	"sort"
	"sync"

	"virex/codec/container"
	"virex/index"
	"virex/index/text"
	"virex/svir/schema"
)

// UnifiedVideo is the Unified Video Object: one handle on an open .virex file that
// answers questions about pixels and meaning together. It exposes frames, objects,
// text, actions, events, relations, scenes and the timeline, and keeps them
// synchronised: every method takes a time and every answer is about that time.
//
// Only what a call needs is read. A time-range query decodes the segments that overlap
// the range; a frame decodes one GOP. Open with a subset of layers to read less (C3).
//
// A UnifiedVideo is safe for concurrent use.
type UnifiedVideo struct {
	rd  *container.Reader
	sem *Semantic
	cv  converter

	px      container.SectionEntry
	fi      *container.FrameIndex // nil if the file has no pixel stream
	display func() ([]int64, error)
}

// Open prepares the file. With layers given, only those semantic layers are opened.
func Open(rd *container.Reader, layers ...container.Layer) (*UnifiedVideo, error) {
	if rd.Header.Timescale == 0 {
		return nil, fmt.Errorf("decoder: file has timescale 0")
	}
	sem, err := OpenSemantic(rd, layers...)
	if err != nil {
		return nil, err
	}
	v := &UnifiedVideo{rd: rd, sem: sem, cv: converter{float64(rd.Header.Timescale)}}
	px, okP := rd.FindType(container.SectionPixel)
	ix, okI := rd.FindType(container.SectionTemporalIndex)
	if okP && okI {
		if v.fi, err = rd.OpenFrameIndex(ix); err != nil {
			return nil, err
		}
		v.px = px
	}
	v.display = sync.OnceValues(func() ([]int64, error) { return displayOrder(v.fi) })
	return v, nil
}

// Semantic exposes the lazy semantic reader (for tools that need segments directly).
func (v *UnifiedVideo) Semantic() *Semantic { return v.sem }

// VideoInfo describes the file.
type VideoInfo struct {
	Width       int            `json:"width"`
	Height      int            `json:"height"`
	FPS         float64        `json:"fps"`
	Duration    float64        `json:"duration"`
	Timescale   uint32         `json:"timescale"`
	Frames      int            `json:"frames"`
	Format      string         `json:"format"`
	Schema      string         `json:"schema"`
	Layers      []string       `json:"layers"`
	Segments    map[string]int `json:"segments"`
	HasPixels   bool           `json:"has_pixels"`
	HasAIIndex  bool           `json:"has_ai_index"`
	CompactSems bool           `json:"compact_semantics"`
}

// Info reports the header facts and what is available.
func (v *UnifiedVideo) Info() VideoInfo {
	h := v.rd.Header
	in := VideoInfo{
		Width: int(h.Width), Height: int(h.Height), Duration: float64(h.Duration) / float64(h.Timescale),
		Timescale: h.Timescale, Format: fmt.Sprintf("%d.%d", h.FormatMajor, h.FormatMinor),
		Schema: fmt.Sprintf("%d.%d", h.SchemaMajor, h.SchemaMinor), Segments: map[string]int{},
		HasPixels: v.fi != nil,
	}
	if h.FPSDen > 0 {
		in.FPS = float64(h.FPSNum) / float64(h.FPSDen)
	}
	if v.fi != nil {
		in.Frames = v.fi.Count
	}
	for _, l := range v.sem.Layers() {
		name := index.LayerName(index.Layer(l))
		in.Layers = append(in.Layers, name)
		in.Segments[name] = v.sem.NumSegments(l)
	}
	_, in.HasAIIndex = v.rd.FindType(container.SectionAIIndex)
	for _, e := range v.rd.Sections {
		if e.Type == container.SectionSemantic && e.Flags&container.FlagCompact != 0 {
			in.CompactSems = true
		}
	}
	return in
}

// Stats reports the semantic work done so far: segments decoded and bytes read.
func (v *UnifiedVideo) Stats() SemanticStats { return v.sem.Stats() }

func (v *UnifiedVideo) ticks(sec float64) int64 {
	return int64(math.Round(sec * float64(v.rd.Header.Timescale)))
}

func (v *UnifiedVideo) checkTime(t float64) error {
	if math.IsNaN(t) || math.IsInf(t, 0) || t < 0 {
		return fmt.Errorf("decoder: time %v is not a valid position", t)
	}
	return nil
}

// ---- pixels ----------------------------------------------------------------------

// FrameAt is a decoded picture and the time it is shown at.
type FrameAt struct {
	JPEG []byte  `json:"-"`
	Time float64 `json:"time"` // presentation time of the frame returned (<= the time asked)
}

// GetFrame returns the picture being shown at time t (seconds).
func (v *UnifiedVideo) GetFrame(ctx context.Context, t float64) (*FrameAt, error) {
	if err := v.checkTime(t); err != nil {
		return nil, err
	}
	return v.frameAtTicks(ctx, v.ticks(t))
}

func (v *UnifiedVideo) frameAtTicks(ctx context.Context, pts int64) (*FrameAt, error) {
	if v.fi == nil {
		return nil, fmt.Errorf("decoder: file has no pixel stream")
	}
	f, err := extractFrame(ctx, v.rd, v.fi, v.px, pts)
	if err != nil {
		return nil, err
	}
	return &FrameAt{JPEG: f.JPEG, Time: v.cv.sec(f.PTS)}, nil
}

// ---- semantics at a time ---------------------------------------------------------

// Snapshot is everything the file knows about one instant.
type Snapshot struct {
	T         float64    `json:"t"`
	Scene     *Scene     `json:"scene,omitempty"`
	Entities  []Entity   `json:"entities"`
	Objects   []Object   `json:"objects"`
	Texts     []Text     `json:"texts"`
	Actions   []Action   `json:"actions"`
	Events    []Event    `json:"events"`
	Relations []Relation `json:"relations"`
}

// At returns the semantics at time t: the entities alive, each with its latest box, the
// text on screen, the actions, events and relations in progress and the current scene.
// Instant events are included only when they fall exactly on t; use GetEvents for a range.
func (v *UnifiedVideo) At(t float64) (*Snapshot, error) {
	if err := v.checkTime(t); err != nil {
		return nil, err
	}
	T := v.ticks(t)
	docs, err := v.sem.Docs(T, T)
	if err != nil {
		return nil, err
	}
	s := &Snapshot{T: t, Entities: []Entity{}, Objects: []Object{}, Texts: []Text{}, Actions: []Action{}, Events: []Event{}, Relations: []Relation{}}
	var alive []uint64
	for _, d := range docs {
		index.Source{SegRef: d.Ref, Doc: d.Doc}.Each(func(ref index.BlockRef, b any) {
			switch x := b.(type) {
			case *schema.Entity:
				if x.FirstSeen <= T && T <= x.LastSeen {
					e, _ := v.cv.view(ref, b)
					s.Entities = append(s.Entities, e.(Entity))
					alive = append(alive, x.Id)
				}
			case *schema.TextBlock:
				end := x.Timestamp
				if x.PixelRef != nil {
					end = max(end, x.PixelRef.TEnd)
				}
				if x.Timestamp <= T && T <= end {
					tv, _ := v.cv.view(ref, b)
					s.Texts = append(s.Texts, tv.(Text))
				}
			case *schema.ActionBlock:
				if x.Start <= T && T <= x.End {
					a, _ := v.cv.view(ref, b)
					s.Actions = append(s.Actions, a.(Action))
				}
			case *schema.EventBlock:
				if x.Start <= T && T <= x.End {
					e, _ := v.cv.view(ref, b)
					s.Events = append(s.Events, e.(Event))
				}
			case *schema.RelationBlock:
				if x.Start <= T && T <= x.End {
					r, _ := v.cv.view(ref, b)
					s.Relations = append(s.Relations, r.(Relation))
				}
			case *schema.SceneBlock:
				if x.Start <= T && T <= x.End && s.Scene == nil {
					sc, _ := v.cv.view(ref, b)
					c := sc.(Scene)
					s.Scene = &c
				}
			}
		})
	}
	sort.Slice(s.Entities, func(i, j int) bool { return s.Entities[i].ID < s.Entities[j].ID })
	if s.Objects, err = v.objectsOf(alive, T); err != nil {
		return nil, err
	}
	return s, nil
}

// GetObjects returns, for every entity alive at t, its latest detection at or before t.
func (v *UnifiedVideo) GetObjects(t float64) ([]Object, error) {
	s, err := v.At(t)
	if err != nil {
		return nil, err
	}
	return s.Objects, nil
}

// GetText returns the text visible at t.
func (v *UnifiedVideo) GetText(t float64) ([]Text, error) {
	s, err := v.At(t)
	if err != nil {
		return nil, err
	}
	return s.Texts, nil
}

// objectsOf finds the latest ObjectBlock at or before T for each entity id. It uses the
// entity index to read only the L0 segments that hold the entity's objects, newest first.
func (v *UnifiedVideo) objectsOf(ids []uint64, T int64) ([]Object, error) {
	out := []Object{}
	if len(ids) == 0 {
		return out, nil
	}
	idx, err := v.sem.Index()
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		e, ok := idx.Entity.Lookup(id)
		if !ok {
			continue
		}
		var cands []index.SegRef
		for _, w := range e.Where {
			if w.Layer == index.Layer(container.LayerEntity) || w.Layer == index.LayerAll {
				if start, _, ok := v.sem.SegmentRange(w); ok && (start <= T) {
					cands = append(cands, w)
				}
			}
		}
		sort.Slice(cands, func(i, j int) bool {
			a, _, _ := v.sem.SegmentRange(cands[i])
			b, _, _ := v.sem.SegmentRange(cands[j])
			return a > b
		})
		for _, c := range cands {
			d, err := v.sem.Segment(c)
			if err != nil {
				return nil, err
			}
			best, bestT := -1, int64(math.MinInt64)
			for i, o := range d.Objects {
				if o.EntityId == id && o.Timestamp <= T && o.Timestamp >= bestT {
					best, bestT = i, o.Timestamp
				}
			}
			if best >= 0 {
				ov, _ := v.cv.view(index.BlockRef{Layer: c.Layer, Seg: c.Seg, Kind: index.KindObject, Ord: uint32(best)}, d.Objects[best])
				out = append(out, ov.(Object))
				break
			}
		}
	}
	return out, nil
}

// GetEvents returns the events that overlap [start, end] seconds, in time order. Only the
// segments overlapping the range are read.
func (v *UnifiedVideo) GetEvents(start, end float64) ([]Event, error) {
	if err := v.checkTime(start); err != nil {
		return nil, err
	}
	if err := v.checkTime(end); err != nil || end < start {
		return nil, fmt.Errorf("decoder: end must not be before start")
	}
	S, E := v.ticks(start), v.ticks(end)
	docs, err := v.sem.Docs(S, E)
	if err != nil {
		return nil, err
	}
	out := []Event{}
	for _, d := range docs {
		index.Source{SegRef: d.Ref, Doc: d.Doc}.Each(func(ref index.BlockRef, b any) {
			if x, ok := b.(*schema.EventBlock); ok && x.Start <= E && x.End >= S {
				e, _ := v.cv.view(ref, b)
				out = append(out, e.(Event))
			}
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	return out, nil
}

// Timeline summarises the whole video: scenes, events and entity lifetimes.
type Timeline struct {
	Duration float64  `json:"duration"`
	Layers   []string `json:"layers"`
	Scenes   []Scene  `json:"scenes"`
	Events   []Event  `json:"events"`
	Entities []Entity `json:"entities"`
	Texts    int      `json:"text_blocks"`
}

// GetTimeline returns the timeline. It reads every opened segment once.
func (v *UnifiedVideo) GetTimeline() (*Timeline, error) {
	docs, err := v.sem.AllDocs()
	if err != nil {
		return nil, err
	}
	tl := &Timeline{Duration: v.Info().Duration, Layers: v.Info().Layers, Scenes: []Scene{}, Events: []Event{}, Entities: []Entity{}}
	for _, d := range docs {
		index.Source{SegRef: d.Ref, Doc: d.Doc}.Each(func(ref index.BlockRef, b any) {
			switch b.(type) {
			case *schema.SceneBlock:
				s, _ := v.cv.view(ref, b)
				tl.Scenes = append(tl.Scenes, s.(Scene))
			case *schema.EventBlock:
				e, _ := v.cv.view(ref, b)
				tl.Events = append(tl.Events, e.(Event))
			case *schema.Entity:
				e, _ := v.cv.view(ref, b)
				tl.Entities = append(tl.Entities, e.(Entity))
			case *schema.TextBlock:
				tl.Texts++
			}
		})
	}
	sort.SliceStable(tl.Scenes, func(i, j int) bool { return tl.Scenes[i].Start < tl.Scenes[j].Start })
	sort.SliceStable(tl.Events, func(i, j int) bool { return tl.Events[i].Start < tl.Events[j].Start })
	sort.SliceStable(tl.Entities, func(i, j int) bool { return tl.Entities[i].ID < tl.Entities[j].ID })
	return tl, nil
}

// EntityDetail is one entity with everything that mentions it.
type EntityDetail struct {
	Entity     Entity      `json:"entity"`
	Objects    []Object    `json:"objects"`
	Actions    []Action    `json:"actions"`
	Events     []Event     `json:"events"`
	Relations  []Relation  `json:"relations"`
	Attributes []Attribute `json:"attributes"`
}

// ErrNotFound is returned when an id names nothing in the file.
var ErrNotFound = fmt.Errorf("decoder: not found")

// GetEntity returns an entity's lifetime, its track (every detection), its actions,
// attributes, relations and the events it took part in. Only the segments overlapping
// its lifetime are read.
func (v *UnifiedVideo) GetEntity(id uint64) (*EntityDetail, error) {
	idx, err := v.sem.Index()
	if err != nil {
		return nil, err
	}
	e, ok := idx.Entity.Lookup(id)
	if !ok || e.Block == nil {
		return nil, fmt.Errorf("%w: entity %d", ErrNotFound, id)
	}
	det := &EntityDetail{
		Entity:  Entity{Block: e.Block.String(), ID: id, Type: e.Type, First: v.cv.sec(e.First), Last: v.cv.sec(e.Last)},
		Objects: []Object{}, Actions: []Action{}, Events: []Event{}, Relations: []Relation{}, Attributes: []Attribute{},
	}
	docs, err := v.sem.Docs(e.First, e.Last)
	if err != nil {
		return nil, err
	}
	for _, d := range docs {
		index.Source{SegRef: d.Ref, Doc: d.Doc}.Each(func(ref index.BlockRef, b any) {
			switch x := b.(type) {
			case *schema.ObjectBlock:
				if x.EntityId == id {
					o, _ := v.cv.view(ref, b)
					det.Objects = append(det.Objects, o.(Object))
				}
			case *schema.ActionBlock:
				if x.SubjectId == id {
					o, _ := v.cv.view(ref, b)
					det.Actions = append(det.Actions, o.(Action))
				}
			case *schema.AttributeBlock:
				if x.EntityId == id {
					o, _ := v.cv.view(ref, b)
					det.Attributes = append(det.Attributes, o.(Attribute))
				}
			case *schema.RelationBlock:
				if x.SubjectId == id || x.ObjectId == id {
					o, _ := v.cv.view(ref, b)
					det.Relations = append(det.Relations, o.(Relation))
				}
			case *schema.EventBlock:
				for _, eid := range x.EntityIds {
					if eid == id {
						o, _ := v.cv.view(ref, b)
						det.Events = append(det.Events, o.(Event))
						break
					}
				}
			}
		})
	}
	sort.SliceStable(det.Objects, func(i, j int) bool { return det.Objects[i].T < det.Objects[j].T })
	sort.SliceStable(det.Actions, func(i, j int) bool { return det.Actions[i].Start < det.Actions[j].Start })
	sort.SliceStable(det.Events, func(i, j int) bool { return det.Events[i].Start < det.Events[j].Start })
	return det, nil
}

// ---- search ----------------------------------------------------------------------

// SearchHit is one block matching a keyword search.
type SearchHit struct {
	Block   string     `json:"block"`
	Layer   string     `json:"layer"`
	Kind    string     `json:"kind"`
	T       float64    `json:"t"`
	Score   float64    `json:"score"`
	Matched []string   `json:"matched"`
	Summary string     `json:"summary"`
	Ref     *Grounding `json:"pixel_ref,omitempty"`
}

// Search finds the blocks that match the words of q (keyword search over text, events,
// actions, relations, scenes, entity types and attributes). The index says which blocks
// match; only the segments of the best limit blocks are decoded, to describe them.
func (v *UnifiedVideo) Search(q string, limit int) ([]SearchHit, error) {
	idx, err := v.sem.Index()
	if err != nil {
		return nil, err
	}
	opt := text.Options{Limit: limit}
	if v.sem.want != nil { // a layer subset is open: search only those layers
		for _, l := range v.sem.Layers() {
			opt.Layers = append(opt.Layers, index.Layer(l))
		}
	}
	hits := []SearchHit{}
	for _, r := range idx.Text.Search(q, opt) {
		if !v.sem.Wants(r.Ref.Layer) {
			continue
		}
		b, _, err := v.sem.Block(r.Ref)
		if err != nil {
			return nil, err
		}
		view, ok := v.cv.view(r.Ref, b)
		if !ok {
			continue
		}
		h := SearchHit{Block: r.Ref.String(), Layer: index.LayerName(r.Ref.Layer), Kind: r.Ref.Kind.String(),
			T: v.cv.sec(r.T), Score: r.Score, Matched: r.Terms, Summary: v.cv.describe(view)}
		if pr, ok := b.(interface{ GetPixelRef() *schema.PixelRef }); ok {
			h.Ref = v.cv.ref(pr.GetPixelRef())
		}
		hits = append(hits, h)
	}
	return hits, nil
}

// ---- evidence --------------------------------------------------------------------

// Evidence lets any fact be checked against pixels (C4).
type Evidence struct {
	Block     string     `json:"block"`
	Kind      string     `json:"kind"`
	Layer     string     `json:"layer"`
	Data      any        `json:"data"`
	Ref       *Grounding `json:"pixel_ref"`
	FrameTime float64    `json:"frame_time"`
	Frame     []byte     `json:"-"` // the picture the fact came from (JPEG)
	Crop      []byte     `json:"-"` // the region inside it, when the block has one (JPEG)
}

// GetEvidence resolves a block id (as returned by every query) to its pixel_ref, the
// frame it points at and, with crop set and a region known, the cropped region. A
// block without pixels to show (no pixel stream in the file) returns the reference only.
func (v *UnifiedVideo) GetEvidence(ctx context.Context, id string, crop bool) (*Evidence, error) {
	ref, err := index.ParseBlockRef(id)
	if err != nil {
		return nil, err
	}
	if !v.sem.Wants(ref.Layer) {
		return nil, fmt.Errorf("%w: layer %s is not open", ErrNotFound, index.LayerName(ref.Layer))
	}
	b, _, err := v.sem.Block(ref)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotFound, err)
	}
	view, _ := v.cv.view(ref, b)
	ev := &Evidence{Block: id, Kind: ref.Kind.String(), Layer: index.LayerName(ref.Layer), Data: view}
	pr, ok := b.(interface{ GetPixelRef() *schema.PixelRef })
	if !ok || pr.GetPixelRef() == nil {
		return ev, nil
	}
	p := pr.GetPixelRef()
	ev.Ref = v.cv.ref(p)
	if v.fi == nil {
		return ev, nil
	}
	pts := p.TStart
	if p.FrameId != nil { // the exact frame, which may be later than t_start (a text's best reading)
		order, err := v.display()
		if err != nil {
			return nil, err
		}
		if f := *p.FrameId; f >= 0 && f < int64(len(order)) {
			pts = order[f]
		}
	}
	fr, err := v.frameAtTicks(ctx, pts)
	if err != nil {
		return nil, err
	}
	ev.Frame, ev.FrameTime = fr.JPEG, fr.Time
	if crop && p.Bbox != nil {
		if ev.Crop, err = CropJPEG(fr.JPEG, float64(p.Bbox.X), float64(p.Bbox.Y), float64(p.Bbox.W), float64(p.Bbox.H)); err != nil {
			return nil, err
		}
	}
	return ev, nil
}

// ---- synchroniser ----------------------------------------------------------------

// Synced is a frame together with the semantics for the same instant.
type Synced struct {
	Frame    *FrameAt  `json:"frame"`
	Snapshot *Snapshot `json:"semantics"`
}

// Sync returns the picture at t and the semantics at t: GetFrame and At in one call, so
// the two always describe the same moment (the semantics use the time of the frame that
// was actually shown).
func (v *UnifiedVideo) Sync(ctx context.Context, t float64) (*Synced, error) {
	f, err := v.GetFrame(ctx, t)
	if err != nil {
		return nil, err
	}
	s, err := v.At(f.Time)
	if err != nil {
		return nil, err
	}
	return &Synced{Frame: f, Snapshot: s}, nil
}
