// Package vector is the optional embedding index: brute-force cosine search over the
// EmbeddingBlocks of the file. It is exact and needs no build step beyond normalising
// the vectors; an approximate index (HNSW) is only worth adding when a file holds
// hundreds of thousands of vectors, which a lecture does not.
package vector

import (
	"container/heap"
	"fmt"
	"math"
	"sort"

	"virex/index"
	"virex/internal/wire"
	"virex/svir/schema"
)

// Entry is one stored vector. Vec is unit length.
type Entry struct {
	Ref index.BlockRef
	T   int64
	Vec []float32
}

// Index holds the vectors that share the first vector's length; others are skipped.
type Index struct {
	dim     int
	entries []Entry
}

// Build collects every non-empty EmbeddingBlock vector.
func Build(srcs []index.Source) *Index {
	x := &Index{}
	for _, src := range srcs {
		src.Each(func(ref index.BlockRef, b any) {
			e, ok := b.(*schema.EmbeddingBlock)
			if !ok || len(e.Vector) == 0 {
				return
			}
			if x.dim == 0 {
				x.dim = len(e.Vector)
			}
			if len(e.Vector) != x.dim {
				return
			}
			if v, ok := normalize(e.Vector); ok {
				x.entries = append(x.entries, Entry{ref, e.Timestamp, v})
			}
		})
	}
	return x
}

func normalize(v []float32) ([]float32, bool) {
	var s float64
	for _, f := range v {
		s += float64(f) * float64(f)
	}
	if s == 0 || math.IsNaN(s) || math.IsInf(s, 0) {
		return nil, false
	}
	n := float32(1 / math.Sqrt(s))
	out := make([]float32, len(v))
	for i, f := range v {
		out[i] = f * n
	}
	return out, true
}

// Len is the number of vectors; Dim their length.
func (x *Index) Len() int { return len(x.entries) }
func (x *Index) Dim() int { return x.dim }

// Match is one search result.
type Match struct {
	Ref   index.BlockRef
	T     int64
	Score float64 // cosine similarity, -1..1
}

type minHeap []Match

func (h minHeap) Len() int           { return len(h) }
func (h minHeap) Less(i, j int) bool { return h[i].Score < h[j].Score }
func (h minHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *minHeap) Push(v any)        { *h = append(*h, v.(Match)) }
func (h *minHeap) Pop() any          { o := *h; v := o[len(o)-1]; *h = o[:len(o)-1]; return v }

// Search returns the k vectors most similar to q, best first. A query of the wrong
// length returns nothing. layers limits the search (nil = all).
func (x *Index) Search(q []float32, k int, layers []index.Layer) []Match {
	if k <= 0 || len(q) != x.dim || x.dim == 0 {
		return nil
	}
	qn, ok := normalize(q)
	if !ok {
		return nil
	}
	h := &minHeap{}
	for _, e := range x.entries {
		if len(layers) > 0 && !has(layers, e.Ref.Layer) {
			continue
		}
		var dot float64
		for i, f := range e.Vec {
			dot += float64(f) * float64(qn[i])
		}
		if h.Len() < k {
			heap.Push(h, Match{e.Ref, e.T, dot})
		} else if dot > (*h)[0].Score {
			(*h)[0] = Match{e.Ref, e.T, dot}
			heap.Fix(h, 0)
		}
	}
	out := append([]Match(nil), *h...)
	sort.Slice(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	return out
}

func has(ls []index.Layer, l index.Layer) bool {
	for _, x := range ls {
		if x == l {
			return true
		}
	}
	return false
}

// Marshal serialises the index (vectors are stored normalised).
func (x *Index) Marshal() []byte {
	var w wire.Writer
	w.Uvarint(uint64(x.dim))
	w.Uvarint(uint64(len(x.entries)))
	for _, e := range x.entries {
		w.Byte(e.Ref.Layer)
		w.Uvarint(uint64(e.Ref.Seg))
		w.Byte(byte(e.Ref.Kind))
		w.Uvarint(uint64(e.Ref.Ord))
		w.Varint(e.T)
		for _, f := range e.Vec {
			w.Float32(f)
		}
	}
	return w.B
}

// Unmarshal parses the output of Marshal.
func Unmarshal(b []byte) (*Index, error) {
	r := wire.NewReader(b)
	x := &Index{dim: int(r.Uvarint())}
	n := r.Count()
	if x.dim < 0 || x.dim > 1<<16 {
		return nil, fmt.Errorf("vector index: bad dimension %d", x.dim)
	}
	for i := 0; i < n && r.Err() == nil; i++ {
		e := Entry{Ref: index.BlockRef{Layer: r.Byte(), Seg: uint32(r.Uvarint()), Kind: index.Kind(r.Byte()), Ord: uint32(r.Uvarint())}}
		e.T = r.Varint()
		e.Vec = make([]float32, x.dim)
		for j := range e.Vec {
			e.Vec[j] = r.Float32()
		}
		x.entries = append(x.entries, e)
	}
	if err := r.Err(); err != nil {
		return nil, fmt.Errorf("vector index: %w", err)
	}
	return x, nil
}
