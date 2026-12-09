// Package entity is the entity index: entity id -> type, lifetime, the entity block and
// every segment holding a block that mentions the entity. GetEntity decodes only those
// segments.
package entity

import (
	"fmt"
	"sort"

	"virex/index"
	"virex/internal/wire"
	"virex/svir/schema"
)

// Entry is one entity.
type Entry struct {
	ID          uint64
	Type        string
	First, Last int64           // lifetime, ticks
	Block       *index.BlockRef // the Entity block, nil if the file has none for this id
	Where       []index.SegRef  // segments with objects, actions or attributes of the entity
}

// Index is the entity index, sorted by id.
type Index struct{ entries []Entry }

// Build indexes every entity mentioned in the sources.
func Build(srcs []index.Source) *Index {
	byID := map[uint64]*Entry{}
	seen := map[uint64]map[index.SegRef]bool{}
	get := func(id uint64) *Entry {
		e := byID[id]
		if e == nil {
			e = &Entry{ID: id}
			byID[id] = e
			seen[id] = map[index.SegRef]bool{}
		}
		return e
	}
	mention := func(id uint64, ref index.BlockRef) {
		e := get(id)
		if s := ref.Segment(); !seen[id][s] {
			seen[id][s] = true
			e.Where = append(e.Where, s)
		}
	}
	for _, src := range srcs {
		src.Each(func(ref index.BlockRef, b any) {
			switch x := b.(type) {
			case *schema.Entity:
				e := get(x.Id)
				r := ref
				e.Block, e.Type, e.First, e.Last = &r, x.Type, x.FirstSeen, x.LastSeen
			case *schema.ObjectBlock:
				mention(x.EntityId, ref)
			case *schema.ActionBlock:
				mention(x.SubjectId, ref)
			case *schema.AttributeBlock:
				mention(x.EntityId, ref)
			}
		})
	}
	ix := &Index{entries: make([]Entry, 0, len(byID))}
	for _, e := range byID {
		sort.Slice(e.Where, func(i, j int) bool {
			a, b := e.Where[i], e.Where[j]
			return a.Layer < b.Layer || (a.Layer == b.Layer && a.Seg < b.Seg)
		})
		ix.entries = append(ix.entries, *e)
	}
	sort.Slice(ix.entries, func(i, j int) bool { return ix.entries[i].ID < ix.entries[j].ID })
	return ix
}

// Len is the number of entities.
func (x *Index) Len() int { return len(x.entries) }

// Lookup finds an entity by id.
func (x *Index) Lookup(id uint64) (Entry, bool) {
	i := sort.Search(len(x.entries), func(i int) bool { return x.entries[i].ID >= id })
	if i < len(x.entries) && x.entries[i].ID == id {
		return x.entries[i], true
	}
	return Entry{}, false
}

// All returns every entity in id order.
func (x *Index) All() []Entry { return append([]Entry(nil), x.entries...) }

// Alive returns the entities whose lifetime includes any instant of [start, end].
func (x *Index) Alive(start, end int64) []Entry {
	var out []Entry
	for _, e := range x.entries {
		if e.Block != nil && e.First <= end && e.Last >= start {
			out = append(out, e)
		}
	}
	return out
}

// Marshal serialises the index.
func (x *Index) Marshal() []byte {
	var w wire.Writer
	w.Uvarint(uint64(len(x.entries)))
	var prevID uint64
	for _, e := range x.entries {
		w.Uvarint(e.ID - prevID)
		prevID = e.ID
		w.String(e.Type)
		w.Varint(e.First)
		w.Varint(e.Last - e.First)
		if e.Block == nil {
			w.Byte(0)
		} else {
			w.Byte(1)
			putRef(&w, *e.Block)
		}
		w.Uvarint(uint64(len(e.Where)))
		for _, s := range e.Where {
			w.Byte(s.Layer)
			w.Uvarint(uint64(s.Seg))
		}
	}
	return w.B
}

// Unmarshal parses the output of Marshal.
func Unmarshal(b []byte) (*Index, error) {
	r := wire.NewReader(b)
	n := r.Count()
	x := &Index{entries: make([]Entry, 0, n)}
	var prevID uint64
	for i := 0; i < n && r.Err() == nil; i++ {
		var e Entry
		prevID += r.Uvarint()
		e.ID = prevID
		e.Type = r.String()
		e.First = r.Varint()
		e.Last = e.First + r.Varint()
		if r.Byte() == 1 {
			ref := getRef(r)
			e.Block = &ref
		}
		for k := r.Count(); k > 0 && r.Err() == nil; k-- {
			e.Where = append(e.Where, index.SegRef{Layer: r.Byte(), Seg: uint32(r.Uvarint())})
		}
		x.entries = append(x.entries, e)
	}
	if err := r.Err(); err != nil {
		return nil, fmt.Errorf("entity index: %w", err)
	}
	return x, nil
}

func putRef(w *wire.Writer, r index.BlockRef) {
	w.Byte(r.Layer)
	w.Uvarint(uint64(r.Seg))
	w.Byte(byte(r.Kind))
	w.Uvarint(uint64(r.Ord))
}

func getRef(r *wire.Reader) index.BlockRef {
	return index.BlockRef{Layer: r.Byte(), Seg: uint32(r.Uvarint()), Kind: index.Kind(r.Byte()), Ord: uint32(r.Uvarint())}
}
