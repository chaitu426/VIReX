// Package text is the inverted index over the words in the semantic data: OCR text,
// event, action and relation names, entity types, scene labels, attribute values and
// captions. A term maps to the blocks that contain it, with their start times.
//
// Words are lower-cased, split on anything that is not a letter or digit (so
// "person_entered" gives "person" and "enter"), and reduced to a crude stem, so that
// "writing", "writes" and "write" meet. This is keyword search: Phase 4 adds search by
// meaning over embeddings.
package text

import (
	"fmt"
	"sort"
	"strings"
	"unicode"

	"virex/index"
	"virex/internal/wire"
	"virex/svir/schema"
)

// Hit is one place a term occurs.
type Hit struct {
	Ref index.BlockRef
	T   int64 // start time of the block, ticks
}

// Index is the inverted index. Postings are sorted by time.
type Index struct {
	terms []string // sorted
	posts [][]Hit
}

var stopwords = map[string]bool{}

func init() {
	for _, w := range strings.Fields("a an the on in of at to is are was were with and or who what when where which did does do there any for by from it its this that be been has have had show find me") {
		stopwords[w] = true
	}
}

// Terms splits s into stems, in order, without stopwords and without duplicates.
func Terms(s string) []string {
	var out []string
	seen := map[string]bool{}
	for _, f := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if stopwords[f] {
			continue
		}
		st := stem(f)
		if st != "" && !seen[st] {
			seen[st] = true
			out = append(out, st)
		}
	}
	return out
}

func stem(w string) string {
	switch {
	case strings.HasSuffix(w, "ies") && len(w) > 4:
		w = w[:len(w)-3] + "y"
	case strings.HasSuffix(w, "ing") && len(w) > 5:
		w = w[:len(w)-3]
	case strings.HasSuffix(w, "ed") && len(w) > 4:
		w = w[:len(w)-2]
	case strings.HasSuffix(w, "es") && len(w) > 4:
		w = w[:len(w)-2]
	case strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") && len(w) > 3:
		w = w[:len(w)-1]
	}
	if strings.HasSuffix(w, "e") && len(w) > 3 {
		w = w[:len(w)-1]
	}
	return w
}

// words lists the strings of a block that the index should cover.
func words(b any) []string {
	switch x := b.(type) {
	case *schema.Entity:
		return []string{x.Type}
	case *schema.TextBlock:
		return []string{x.Content}
	case *schema.ActionBlock:
		return []string{x.Action}
	case *schema.EventBlock:
		return []string{x.Type}
	case *schema.RelationBlock:
		return []string{x.Relation}
	case *schema.SceneBlock:
		return []string{x.Label, x.Context}
	case *schema.AttributeBlock:
		return []string{x.Key, x.Value}
	case *schema.EmbeddingBlock:
		return []string{x.Caption}
	}
	return nil // ObjectBlocks are covered by their Entity; temporal blocks hold only ids
}

// Build indexes the sources.
func Build(srcs []index.Source) *Index {
	m := map[string][]Hit{}
	for _, src := range srcs {
		src.Each(func(ref index.BlockRef, b any) {
			seen := map[string]bool{}
			for _, w := range words(b) {
				for _, t := range Terms(w) {
					if !seen[t] {
						seen[t] = true
						m[t] = append(m[t], Hit{ref, index.Time(b)})
					}
				}
			}
		})
	}
	x := &Index{}
	for t := range m {
		x.terms = append(x.terms, t)
	}
	sort.Strings(x.terms)
	for _, t := range x.terms {
		h := m[t]
		sort.SliceStable(h, func(i, j int) bool { return h[i].T < h[j].T })
		x.posts = append(x.posts, h)
	}
	return x
}

// NumTerms is the number of distinct terms.
func (x *Index) NumTerms() int { return len(x.terms) }

// Postings returns the hits for one stem.
func (x *Index) Postings(term string) []Hit {
	i := sort.SearchStrings(x.terms, term)
	if i < len(x.terms) && x.terms[i] == term {
		return x.posts[i]
	}
	return nil
}

// Options narrow a search.
type Options struct {
	Layers     []index.Layer // nil = all layers
	Start, End int64         // restrict to blocks starting in [Start, End]; both 0 = no limit
	Limit      int           // 0 = 20
}

// Result is one matching block.
type Result struct {
	Ref   index.BlockRef
	T     int64
	Score float64  // sum of term weights; a block matching more query terms scores higher
	Terms []string // the query stems this block matched
}

// Search finds the blocks matching the words of q, best first. A block matches when it
// contains at least one query stem; rarer stems weigh more, and every extra matched
// stem adds to the score, so "person writing" ranks blocks with both above either alone.
func (x *Index) Search(q string, opt Options) []Result {
	limit := opt.Limit
	if limit <= 0 {
		limit = 20
	}
	layerOK := func(l index.Layer) bool {
		if len(opt.Layers) == 0 {
			return true
		}
		for _, o := range opt.Layers {
			if o == l {
				return true
			}
		}
		return false
	}
	total := 0
	for _, p := range x.posts {
		total += len(p)
	}
	byRef := map[index.BlockRef]*Result{}
	for _, t := range Terms(q) {
		post := x.Postings(t)
		if len(post) == 0 {
			continue
		}
		w := 1 + float64(total)/float64(len(post)*len(x.terms)+1) // rarer term, bigger weight
		for _, h := range post {
			if !layerOK(h.Ref.Layer) || (opt.Start != 0 || opt.End != 0) && (h.T < opt.Start || h.T > opt.End) {
				continue
			}
			r := byRef[h.Ref]
			if r == nil {
				r = &Result{Ref: h.Ref, T: h.T}
				byRef[h.Ref] = r
			}
			r.Score += w
			r.Terms = append(r.Terms, t)
		}
	}
	out := make([]Result, 0, len(byRef))
	for _, r := range byRef {
		// matching several terms is worth more than the sum of its parts
		r.Score *= float64(len(r.Terms))
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		if out[i].T != out[j].T {
			return out[i].T < out[j].T
		}
		return out[i].Ref.String() < out[j].Ref.String()
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// Marshal serialises the index.
func (x *Index) Marshal() []byte {
	var w wire.Writer
	w.Uvarint(uint64(len(x.terms)))
	for i, t := range x.terms {
		w.String(t)
		w.Uvarint(uint64(len(x.posts[i])))
		var prevT int64
		for _, h := range x.posts[i] {
			w.Varint(h.T - prevT)
			prevT = h.T
			w.Byte(h.Ref.Layer)
			w.Uvarint(uint64(h.Ref.Seg))
			w.Byte(byte(h.Ref.Kind))
			w.Uvarint(uint64(h.Ref.Ord))
		}
	}
	return w.B
}

// Unmarshal parses the output of Marshal.
func Unmarshal(b []byte) (*Index, error) {
	r := wire.NewReader(b)
	n := r.Count()
	x := &Index{}
	for i := 0; i < n && r.Err() == nil; i++ {
		x.terms = append(x.terms, r.String())
		k := r.Count()
		hits := make([]Hit, 0, k)
		var t int64
		for j := 0; j < k && r.Err() == nil; j++ {
			t += r.Varint()
			hits = append(hits, Hit{index.BlockRef{Layer: r.Byte(), Seg: uint32(r.Uvarint()), Kind: index.Kind(r.Byte()), Ord: uint32(r.Uvarint())}, t})
		}
		x.posts = append(x.posts, hits)
	}
	if err := r.Err(); err != nil {
		return nil, fmt.Errorf("text index: %w", err)
	}
	if !sort.StringsAreSorted(x.terms) {
		return nil, fmt.Errorf("text index: terms are not sorted")
	}
	return x, nil
}
