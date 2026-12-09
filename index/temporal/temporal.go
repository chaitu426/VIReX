// Package temporal answers "which segments hold anything that overlaps this time range"
// in O(log n + k), where k is the number of segments returned.
//
// A segment's range runs from its earliest block start to its latest block end, so
// ranges of neighbouring segments can overlap (a long event starts early and ends late).
// Segments are sorted by start; a running maximum of the ends tells the binary search
// where the first possible overlap is.
package temporal

import (
	"math"
	"sort"
)

// Segment is one stored segment and the time range it covers, in ticks (inclusive).
type Segment struct {
	Seg        uint32 // position among the layer's sections in the section table
	Start, End int64
}

// Segments is an immutable lookup over the segments of one layer.
type Segments struct {
	segs   []Segment // sorted by Start, then Seg
	maxEnd []int64   // maxEnd[i] = largest End among segs[0..i]
}

// New sorts a copy of segs and builds the lookup. A range of 0,0 means "the whole
// stream" in the section table and is widened to cover every time.
func New(segs []Segment) *Segments {
	s := &Segments{segs: append([]Segment(nil), segs...)}
	for i := range s.segs {
		if s.segs[i].Start == 0 && s.segs[i].End == 0 {
			s.segs[i].End = math.MaxInt64
		}
	}
	sort.SliceStable(s.segs, func(i, j int) bool {
		if s.segs[i].Start != s.segs[j].Start {
			return s.segs[i].Start < s.segs[j].Start
		}
		return s.segs[i].Seg < s.segs[j].Seg
	})
	s.maxEnd = make([]int64, len(s.segs))
	m := int64(math.MinInt64)
	for i, g := range s.segs {
		m = max(m, g.End)
		s.maxEnd[i] = m
	}
	return s
}

// Len is the number of segments.
func (s *Segments) Len() int { return len(s.segs) }

// All returns every segment in time order.
func (s *Segments) All() []Segment { return append([]Segment(nil), s.segs...) }

// Overlapping returns, in time order, the segments whose range intersects [start, end].
func (s *Segments) Overlapping(start, end int64) []Segment {
	if end < start {
		return nil
	}
	lo := sort.Search(len(s.segs), func(i int) bool { return s.maxEnd[i] >= start })
	hi := sort.Search(len(s.segs), func(i int) bool { return s.segs[i].Start > end })
	var out []Segment
	for i := lo; i < hi; i++ {
		if s.segs[i].End >= start {
			out = append(out, s.segs[i])
		}
	}
	return out
}

// At returns the segments that contain the instant t.
func (s *Segments) At(t int64) []Segment { return s.Overlapping(t, t) }
