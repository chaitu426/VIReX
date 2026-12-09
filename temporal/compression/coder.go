package compression

import (
	"virex/internal/wire"
	"virex/svir/schema"
)

// coder walks a document once and either writes it (enc) or reads it (!enc). Using one
// walk for both directions keeps the encoder and decoder from drifting apart: every
// field is described exactly once.
type coder struct {
	enc bool
	w   *wire.Writer // enc
	r   *wire.Reader // dec
	st  *Stats       // enc

	strIdx map[string]uint64 // enc: string -> dictionary index
	strs   []string          // dictionary; index 0 is ""

	perBlockLayer bool
	docLayer      schema.Layer // dec

	// delta state
	prevFrame int64
	objBox    map[uint64]qbox // previous box of each entity
	textBox   qbox
	eventBox  qbox
}

func (c *coder) count(n int) int {
	if c.enc {
		c.w.Uvarint(uint64(n))
		c.st.Blocks += n
		return n
	}
	return c.r.Count()
}

func (c *coder) uvar(p *uint64) {
	if c.enc {
		c.w.Uvarint(*p)
	} else {
		*p = c.r.Uvarint()
	}
}

func (c *coder) ivar(p *int64) {
	if c.enc {
		c.w.Varint(*p)
	} else {
		*p = c.r.Varint()
	}
}

// delta codes *p as the difference from *prev, then moves *prev to *p.
func (c *coder) delta(p, prev *int64) {
	if c.enc {
		c.w.Varint(*p - *prev)
	} else {
		*p = *prev + c.r.Varint()
	}
	*prev = *p
}

// span codes *end as its distance from start.
func (c *coder) span(start int64, end *int64) {
	if c.enc {
		c.w.Varint(*end - start)
	} else {
		*end = start + c.r.Varint()
	}
}

// str codes a string as a dictionary index.
func (c *coder) str(p *string) {
	if c.enc {
		i, ok := c.strIdx[*p]
		if !ok {
			i = uint64(len(c.strs))
			c.strIdx[*p] = i
			c.strs = append(c.strs, *p)
		}
		c.w.Uvarint(i)
		return
	}
	i := c.r.Uvarint()
	if c.r.Err() != nil {
		return
	}
	if i >= uint64(len(c.strs)) {
		c.r.Fail(wire.ErrBad)
		return
	}
	*p = c.strs[i]
}

func (c *coder) conf(p **float32) {
	if c.enc {
		if *p == nil {
			c.w.Byte(0)
		} else {
			c.w.Byte(quantConf(**p))
		}
		return
	}
	if q := c.r.Byte(); q != 0 {
		v := unquantConf(q)
		*p = &v
	}
}

func (c *coder) layer(p *schema.Layer) {
	switch {
	case c.perBlockLayer && c.enc:
		c.w.Byte(byte(*p))
	case c.perBlockLayer:
		*p = schema.Layer(c.r.Byte())
	case !c.enc:
		*p = c.docLayer
	}
}

// box codes an optional box as deltas from *prev (the previous box of the same
// source, in quantised units), then moves *prev to it.
func (c *coder) box(p **schema.BBox, prev *qbox) {
	if c.enc {
		if *p == nil {
			c.w.Byte(0)
			return
		}
		c.w.Byte(1)
		q := quantBox(*p)
		for i := range q {
			c.w.Varint(q[i] - prev[i])
		}
		*prev = q
		return
	}
	if c.r.Byte() != 1 {
		return
	}
	var q qbox
	for i := range q {
		q[i] = prev[i] + c.r.Varint()
	}
	*prev = q
	*p = q.box()
}

// pixel_ref flag bits.
const (
	refAbsent    = 1 << 0
	refStartDiff = 1 << 1 // t_start differs from the block's own time
	refEndDiff   = 1 << 2 // t_end differs from t_start
	refFrame     = 1 << 3
	refBox       = 1 << 4
	refBoxSame   = 1 << 5 // the box is the block's own box
)

// ref codes a block's pixel_ref relative to the block itself: anchor is the block's
// time and anchorBox its box, if it has one. Most refs then cost one or two bytes.
func (c *coder) ref(p **schema.PixelRef, anchor int64, anchorBox *schema.BBox) {
	var mark int
	if c.enc {
		mark = c.w.Len()
		defer func() { c.st.PixelRefBytes += c.w.Len() - mark }()
	}
	var base qbox
	if anchorBox != nil {
		base = quantBox(anchorBox)
	}
	if c.enc {
		pr := *p
		if pr == nil {
			c.w.Byte(refAbsent)
			return
		}
		var f byte
		if pr.TStart != anchor {
			f |= refStartDiff
		}
		if pr.TEnd != pr.TStart {
			f |= refEndDiff
		}
		if pr.FrameId != nil {
			f |= refFrame
		}
		if pr.Bbox != nil {
			f |= refBox
			if anchorBox != nil && quantBox(pr.Bbox) == base {
				f |= refBoxSame
			}
		}
		c.w.Byte(f)
		if f&refStartDiff != 0 {
			c.w.Varint(pr.TStart - anchor)
		}
		if f&refEndDiff != 0 {
			c.w.Varint(pr.TEnd - pr.TStart)
		}
		if f&refFrame != 0 {
			c.w.Varint(*pr.FrameId - c.prevFrame)
			c.prevFrame = *pr.FrameId
		}
		if f&refBox != 0 && f&refBoxSame == 0 {
			q := quantBox(pr.Bbox)
			for i := range q {
				c.w.Varint(q[i] - base[i])
			}
		}
		return
	}
	f := c.r.Byte()
	if f&refAbsent != 0 {
		return
	}
	pr := &schema.PixelRef{TStart: anchor}
	if f&refStartDiff != 0 {
		pr.TStart = anchor + c.r.Varint()
	}
	pr.TEnd = pr.TStart
	if f&refEndDiff != 0 {
		pr.TEnd = pr.TStart + c.r.Varint()
	}
	if f&refFrame != 0 {
		c.prevFrame += c.r.Varint()
		v := c.prevFrame
		pr.FrameId = &v
	}
	if f&refBox != 0 {
		q := base
		if f&refBoxSame == 0 {
			for i := range q {
				q[i] = base[i] + c.r.Varint()
			}
		}
		pr.Bbox = q.box()
	}
	*p = pr
}

// ids codes a list of ids as deltas from the previous id in the list.
func (c *coder) ids(p *[]uint64) {
	n := c.count(len(*p))
	if !c.enc && n > 0 {
		*p = make([]uint64, n)
	}
	var prev int64
	for i := 0; i < n; i++ {
		if c.enc {
			c.w.Varint(int64((*p)[i]) - prev)
			prev = int64((*p)[i])
		} else {
			prev += c.r.Varint()
			(*p)[i] = uint64(prev)
		}
	}
}

// each codes a list of blocks: the count, then fn on every block.
func each[T any](c *coder, s *[]*T, fn func(*T)) {
	n := c.count(len(*s))
	if !c.enc {
		*s = make([]*T, n)
		for i := range *s {
			(*s)[i] = new(T)
		}
	}
	for _, b := range *s {
		if c.r != nil && c.r.Err() != nil {
			return
		}
		fn(b)
	}
}

// body codes every block list, in a fixed order.
func (c *coder) body(d *schema.SVIRDocument) {
	c.objBox = map[uint64]qbox{}

	var prevID, prevT int64
	each(c, &d.Entities, func(e *schema.Entity) {
		id := int64(e.Id)
		c.delta(&id, &prevID)
		e.Id = uint64(id)
		c.str(&e.Type)
		c.delta(&e.FirstSeen, &prevT)
		c.span(e.FirstSeen, &e.LastSeen)
		c.layer(&e.Layer)
		c.ref(&e.PixelRef, e.FirstSeen, nil)
	})

	prevT = 0
	each(c, &d.Objects, func(o *schema.ObjectBlock) {
		c.uvar(&o.EntityId)
		c.str(&o.Class)
		prev := c.objBox[o.EntityId]
		c.box(&o.Bbox, &prev)
		c.objBox[o.EntityId] = prev
		c.conf(&o.Confidence)
		c.delta(&o.Timestamp, &prevT)
		c.layer(&o.Layer)
		c.ref(&o.PixelRef, o.Timestamp, o.Bbox)
	})

	prevT = 0
	each(c, &d.Texts, func(t *schema.TextBlock) {
		c.str(&t.Content)
		c.box(&t.Bbox, &c.textBox)
		c.conf(&t.Confidence)
		c.delta(&t.Timestamp, &prevT)
		c.layer(&t.Layer)
		c.ref(&t.PixelRef, t.Timestamp, t.Bbox)
	})

	prevT = 0
	each(c, &d.Actions, func(a *schema.ActionBlock) {
		c.uvar(&a.SubjectId)
		c.str(&a.Action)
		c.delta(&a.Start, &prevT)
		c.span(a.Start, &a.End)
		c.conf(&a.Confidence)
		c.layer(&a.Layer)
		c.ref(&a.PixelRef, a.Start, nil)
	})

	prevT = 0
	each(c, &d.Events, func(e *schema.EventBlock) {
		c.str(&e.Type)
		c.delta(&e.Start, &prevT)
		c.span(e.Start, &e.End)
		c.ids(&e.EntityIds)
		c.box(&e.Region, &c.eventBox)
		c.conf(&e.Confidence)
		c.layer(&e.Layer)
		c.ref(&e.PixelRef, e.Start, e.Region)
	})

	prevT = 0
	each(c, &d.Relations, func(r *schema.RelationBlock) {
		c.uvar(&r.SubjectId)
		c.str(&r.Relation)
		c.uvar(&r.ObjectId)
		c.delta(&r.Start, &prevT)
		c.span(r.Start, &r.End)
		c.conf(&r.Confidence)
		c.uvar(&r.Id)
		c.layer(&r.Layer)
		c.ref(&r.PixelRef, r.Start, nil)
	})

	prevT = 0
	each(c, &d.Scenes, func(s *schema.SceneBlock) {
		c.str(&s.Label)
		c.str(&s.Context)
		c.delta(&s.Start, &prevT)
		c.span(s.Start, &s.End)
		c.layer(&s.Layer)
		c.ref(&s.PixelRef, s.Start, nil)
	})

	prevT = 0
	each(c, &d.Temporals, func(t *schema.TemporalBlock) {
		kind := uint64(t.Kind)
		c.uvar(&kind)
		t.Kind = schema.TemporalKind(kind)
		c.delta(&t.TStart, &prevT)
		c.span(t.TStart, &t.TEnd)
		c.span(t.TStart, &t.BaseT)
		c.ids(&t.ActiveEntityIds)
		c.ids(&t.AddedEntityIds)
		c.ids(&t.RemovedEntityIds)
		c.ids(&t.ActiveRelationIds)
		c.ids(&t.AddedRelationIds)
		c.ids(&t.RemovedRelationIds)
		c.layer(&t.Layer)
		c.ref(&t.PixelRef, t.TStart, nil)
	})

	prevT = 0
	each(c, &d.Embeddings, func(e *schema.EmbeddingBlock) {
		c.str(&e.Model)
		c.vector(&e.Vector)
		c.str(&e.Caption)
		c.delta(&e.Timestamp, &prevT)
		c.layer(&e.Layer)
		c.ref(&e.PixelRef, e.Timestamp, nil)
	})

	prevT = 0
	each(c, &d.Attributes, func(a *schema.AttributeBlock) {
		c.uvar(&a.EntityId)
		c.str(&a.Key)
		c.str(&a.Value)
		c.delta(&a.Start, &prevT)
		c.span(a.Start, &a.End)
		c.conf(&a.Confidence)
		c.layer(&a.Layer)
		c.ref(&a.PixelRef, a.Start, nil)
	})
}

// vector codes an embedding as raw float32 (embeddings are not delta coded).
func (c *coder) vector(p *[]float32) {
	n := c.count(len(*p))
	if c.enc {
		for _, v := range *p {
			c.w.Float32(v)
		}
		return
	}
	if n > 0 {
		*p = make([]float32, n)
	}
	for i := 0; i < n && c.r.Err() == nil; i++ {
		(*p)[i] = c.r.Float32()
	}
}
