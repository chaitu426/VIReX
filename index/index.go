// Package index holds what the indexes under it share: the way a hit names a semantic
// block, and the input they are built from.
//
// The semantic stream is cut into segments (one SEMANTIC section per layer and time
// window, see codec/pipeline). A BlockRef therefore says which layer, which segment of
// that layer, which kind of block and which position inside the segment's document. A
// reader resolves a hit by decoding that one segment, never the whole stream.
//
// Sub-packages: temporal (time -> segments), entity, text (inverted index) and vector
// (embedding search). index/bundle stores the last three in the AI_INDEX section.
package index

import (
	"fmt"
	"strconv"
	"strings"

	"virex/svir/schema"
)

// Kind is the type of a semantic block.
type Kind uint8

const (
	KindEntity Kind = iota + 1
	KindObject
	KindText
	KindAction
	KindEvent
	KindRelation
	KindScene
	KindTemporal
	KindEmbedding
	KindAttribute
)

var kindNames = [...]string{"", "entity", "object", "text", "action", "event", "relation", "scene", "temporal", "embedding", "attribute"}

func (k Kind) String() string {
	if int(k) < len(kindNames) && k != 0 {
		return kindNames[k]
	}
	return fmt.Sprintf("kind(%d)", uint8(k))
}

// ParseKind is the inverse of Kind.String.
func ParseKind(s string) (Kind, bool) {
	for i := 1; i < len(kindNames); i++ {
		if kindNames[i] == s {
			return Kind(i), true
		}
	}
	return 0, false
}

// Layer is a layer id as stored in the section table (1..4, equal to schema.Layer).
type Layer = uint8

// LayerName gives the paper's name for a layer id: 1 is L0, 2 is L1, and so on.
// A section that mixes every layer (Phase 1 and 2 files, layer id 255) is named "all".
func LayerName(l Layer) string {
	if l == LayerAll {
		return "all"
	}
	return "L" + strconv.Itoa(int(l)-1)
}

// LayerAll is the id of a section that holds every layer.
const LayerAll Layer = 255

// ParseLayer reads "L0".."L3" or "all" (any case).
func ParseLayer(s string) (Layer, bool) {
	s = strings.ToUpper(strings.TrimSpace(s))
	if s == "ALL" {
		return LayerAll, true
	}
	if len(s) != 2 || s[0] != 'L' || s[1] < '0' || s[1] > '3' {
		return 0, false
	}
	return Layer(s[1]-'0') + 1, true
}

// SegRef names one segment: the layer and its position among that layer's SEMANTIC
// sections in the section table.
type SegRef struct {
	Layer Layer
	Seg   uint32
}

// BlockRef names one block.
type BlockRef struct {
	Layer Layer
	Seg   uint32
	Kind  Kind
	Ord   uint32 // position in the segment document's list for this kind
}

// Segment is the segment the block lives in.
func (r BlockRef) Segment() SegRef { return SegRef{r.Layer, r.Seg} }

// String is the public block id used by the API, for example "L1.3.event.12".
func (r BlockRef) String() string {
	return fmt.Sprintf("%s.%d.%s.%d", LayerName(r.Layer), r.Seg, r.Kind, r.Ord)
}

// ParseBlockRef reads the output of BlockRef.String.
func ParseBlockRef(s string) (BlockRef, error) {
	p := strings.Split(s, ".")
	if len(p) == 4 {
		l, ok1 := ParseLayer(p[0])
		seg, err1 := strconv.ParseUint(p[1], 10, 32)
		k, ok2 := ParseKind(p[2])
		ord, err2 := strconv.ParseUint(p[3], 10, 32)
		if ok1 && ok2 && err1 == nil && err2 == nil {
			return BlockRef{l, uint32(seg), k, uint32(ord)}, nil
		}
	}
	return BlockRef{}, fmt.Errorf("index: %q is not a block id (want e.g. L1.3.event.12)", s)
}

// Source is one segment document handed to an index builder.
type Source struct {
	SegRef
	Doc *schema.SVIRDocument
}

// Each calls fn for every block of every kind in the source, in a fixed order, with the
// block's reference. b is the block's concrete type (*schema.EventBlock and so on).
func (s Source) Each(fn func(ref BlockRef, b any)) {
	at := func(k Kind, i int) BlockRef { return BlockRef{s.Layer, s.Seg, k, uint32(i)} }
	d := s.Doc
	for i, b := range d.Entities {
		fn(at(KindEntity, i), b)
	}
	for i, b := range d.Objects {
		fn(at(KindObject, i), b)
	}
	for i, b := range d.Texts {
		fn(at(KindText, i), b)
	}
	for i, b := range d.Actions {
		fn(at(KindAction, i), b)
	}
	for i, b := range d.Events {
		fn(at(KindEvent, i), b)
	}
	for i, b := range d.Relations {
		fn(at(KindRelation, i), b)
	}
	for i, b := range d.Scenes {
		fn(at(KindScene, i), b)
	}
	for i, b := range d.Temporals {
		fn(at(KindTemporal, i), b)
	}
	for i, b := range d.Embeddings {
		fn(at(KindEmbedding, i), b)
	}
	for i, b := range d.Attributes {
		fn(at(KindAttribute, i), b)
	}
}

// Block returns the block ref names inside d, or nil if it is out of range.
func Block(d *schema.SVIRDocument, ref BlockRef) any {
	i := int(ref.Ord)
	switch ref.Kind {
	case KindEntity:
		if i < len(d.Entities) {
			return d.Entities[i]
		}
	case KindObject:
		if i < len(d.Objects) {
			return d.Objects[i]
		}
	case KindText:
		if i < len(d.Texts) {
			return d.Texts[i]
		}
	case KindAction:
		if i < len(d.Actions) {
			return d.Actions[i]
		}
	case KindEvent:
		if i < len(d.Events) {
			return d.Events[i]
		}
	case KindRelation:
		if i < len(d.Relations) {
			return d.Relations[i]
		}
	case KindScene:
		if i < len(d.Scenes) {
			return d.Scenes[i]
		}
	case KindTemporal:
		if i < len(d.Temporals) {
			return d.Temporals[i]
		}
	case KindEmbedding:
		if i < len(d.Embeddings) {
			return d.Embeddings[i]
		}
	case KindAttribute:
		if i < len(d.Attributes) {
			return d.Attributes[i]
		}
	}
	return nil
}

// Time is the instant a block starts at, in ticks.
func Time(b any) int64 {
	switch x := b.(type) {
	case *schema.Entity:
		return x.FirstSeen
	case *schema.ObjectBlock:
		return x.Timestamp
	case *schema.TextBlock:
		return x.Timestamp
	case *schema.ActionBlock:
		return x.Start
	case *schema.EventBlock:
		return x.Start
	case *schema.RelationBlock:
		return x.Start
	case *schema.SceneBlock:
		return x.Start
	case *schema.TemporalBlock:
		return x.TStart
	case *schema.EmbeddingBlock:
		return x.Timestamp
	case *schema.AttributeBlock:
		return x.Start
	}
	return 0
}

// Span is the time range [start, end] a block covers, in ticks.
func Span(b any) (int64, int64) {
	switch x := b.(type) {
	case *schema.Entity:
		return x.FirstSeen, x.LastSeen
	case *schema.ActionBlock:
		return x.Start, x.End
	case *schema.EventBlock:
		return x.Start, x.End
	case *schema.RelationBlock:
		return x.Start, x.End
	case *schema.SceneBlock:
		return x.Start, x.End
	case *schema.TemporalBlock:
		return x.TStart, x.TEnd
	case *schema.AttributeBlock:
		return x.Start, x.End
	}
	t := Time(b)
	return t, t
}
