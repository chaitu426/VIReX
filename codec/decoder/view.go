package decoder

import (
	"fmt"

	"virex/index"
	"virex/svir/schema"
)

// The types below are what UnifiedVideo returns and the API serves as JSON. They differ
// from the SVIR messages in three ways: times are seconds, every block carries the id
// that GetEvidence accepts, and boxes and confidences are plain numbers.

// Box is a region in normalised coordinates (0..1, origin top-left).
type Box struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// Grounding says which pixels a fact came from (C4).
type Grounding struct {
	Start float64 `json:"start"` // seconds
	End   float64 `json:"end"`
	Frame *int64  `json:"frame,omitempty"` // display-order frame index
	Box   *Box    `json:"box,omitempty"`
}

// Object is an entity as detected at one moment.
type Object struct {
	Block      string     `json:"block"`
	Layer      string     `json:"layer"`
	Entity     uint64     `json:"entity"`
	Class      string     `json:"class"`
	T          float64    `json:"t"`
	Box        *Box       `json:"box,omitempty"`
	Confidence *float64   `json:"confidence,omitempty"`
	Ref        *Grounding `json:"pixel_ref,omitempty"`
}

// Text is a piece of text read from the picture, visible from From to To.
type Text struct {
	Block      string     `json:"block"`
	Layer      string     `json:"layer"`
	Content    string     `json:"content"`
	From       float64    `json:"from"`
	To         float64    `json:"to"`
	Box        *Box       `json:"box,omitempty"`
	Confidence *float64   `json:"confidence,omitempty"`
	Ref        *Grounding `json:"pixel_ref,omitempty"`
}

// Action is an entity doing something over an interval.
type Action struct {
	Block      string     `json:"block"`
	Layer      string     `json:"layer"`
	Subject    uint64     `json:"subject"`
	Action     string     `json:"action"`
	Start      float64    `json:"start"`
	End        float64    `json:"end"`
	Confidence *float64   `json:"confidence,omitempty"`
	Ref        *Grounding `json:"pixel_ref,omitempty"`
}

// Event is something that happened.
type Event struct {
	Block      string     `json:"block"`
	Layer      string     `json:"layer"`
	Type       string     `json:"type"`
	Start      float64    `json:"start"`
	End        float64    `json:"end"`
	Entities   []uint64   `json:"entities,omitempty"`
	Region     *Box       `json:"region,omitempty"`
	Confidence *float64   `json:"confidence,omitempty"`
	Ref        *Grounding `json:"pixel_ref,omitempty"`
}

// Relation is subject --relation--> object over an interval.
type Relation struct {
	Block      string     `json:"block"`
	Layer      string     `json:"layer"`
	Subject    uint64     `json:"subject"`
	Relation   string     `json:"relation"`
	Object     uint64     `json:"object"`
	Start      float64    `json:"start"`
	End        float64    `json:"end"`
	Confidence *float64   `json:"confidence,omitempty"`
	Ref        *Grounding `json:"pixel_ref,omitempty"`
}

// Scene is a labelled stretch of video.
type Scene struct {
	Block   string     `json:"block"`
	Layer   string     `json:"layer"`
	Label   string     `json:"label"`
	Context string     `json:"context,omitempty"`
	Start   float64    `json:"start"`
	End     float64    `json:"end"`
	Ref     *Grounding `json:"pixel_ref,omitempty"`
}

// Entity is a tracked thing with a lifetime.
type Entity struct {
	Block string  `json:"block,omitempty"`
	ID    uint64  `json:"id"`
	Type  string  `json:"type"`
	First float64 `json:"first_seen"`
	Last  float64 `json:"last_seen"`
}

// Attribute is a property of an entity over an interval.
type Attribute struct {
	Block string  `json:"block"`
	Layer string  `json:"layer"`
	ID    uint64  `json:"entity"`
	Key   string  `json:"key"`
	Value string  `json:"value"`
	Start float64 `json:"start"`
	End   float64 `json:"end"`
}

// ---- conversion ------------------------------------------------------------------

type converter struct{ timescale float64 }

func (c converter) sec(t int64) float64 { return float64(t) / c.timescale }

func toBox(b *schema.BBox) *Box {
	if b == nil {
		return nil
	}
	return &Box{float64(b.X), float64(b.Y), float64(b.W), float64(b.H)}
}

func conf(f *float32) *float64 {
	if f == nil {
		return nil
	}
	v := float64(*f)
	return &v
}

func (c converter) ref(r *schema.PixelRef) *Grounding {
	if r == nil {
		return nil
	}
	return &Grounding{Start: c.sec(r.TStart), End: c.sec(r.TEnd), Frame: r.FrameId, Box: toBox(r.Bbox)}
}

// view converts a block to its API type. ok is false for blocks that have none (temporal
// and embedding blocks are internal).
func (c converter) view(ref index.BlockRef, b any) (v any, ok bool) {
	id, layer := ref.String(), index.LayerName(ref.Layer)
	switch x := b.(type) {
	case *schema.Entity:
		return Entity{Block: id, ID: x.Id, Type: x.Type, First: c.sec(x.FirstSeen), Last: c.sec(x.LastSeen)}, true
	case *schema.ObjectBlock:
		return Object{Block: id, Layer: layer, Entity: x.EntityId, Class: x.Class, T: c.sec(x.Timestamp), Box: toBox(x.Bbox), Confidence: conf(x.Confidence), Ref: c.ref(x.PixelRef)}, true
	case *schema.TextBlock:
		t := Text{Block: id, Layer: layer, Content: x.Content, From: c.sec(x.Timestamp), To: c.sec(x.Timestamp), Box: toBox(x.Bbox), Confidence: conf(x.Confidence), Ref: c.ref(x.PixelRef)}
		if x.PixelRef != nil && x.PixelRef.TEnd > x.Timestamp {
			t.To = c.sec(x.PixelRef.TEnd) // the block lives until its last reading
		}
		return t, true
	case *schema.ActionBlock:
		return Action{Block: id, Layer: layer, Subject: x.SubjectId, Action: x.Action, Start: c.sec(x.Start), End: c.sec(x.End), Confidence: conf(x.Confidence), Ref: c.ref(x.PixelRef)}, true
	case *schema.EventBlock:
		return Event{Block: id, Layer: layer, Type: x.Type, Start: c.sec(x.Start), End: c.sec(x.End), Entities: x.EntityIds, Region: toBox(x.Region), Confidence: conf(x.Confidence), Ref: c.ref(x.PixelRef)}, true
	case *schema.RelationBlock:
		return Relation{Block: id, Layer: layer, Subject: x.SubjectId, Relation: x.Relation, Object: x.ObjectId, Start: c.sec(x.Start), End: c.sec(x.End), Confidence: conf(x.Confidence), Ref: c.ref(x.PixelRef)}, true
	case *schema.SceneBlock:
		return Scene{Block: id, Layer: layer, Label: x.Label, Context: x.Context, Start: c.sec(x.Start), End: c.sec(x.End), Ref: c.ref(x.PixelRef)}, true
	case *schema.AttributeBlock:
		return Attribute{Block: id, Layer: layer, ID: x.EntityId, Key: x.Key, Value: x.Value, Start: c.sec(x.Start), End: c.sec(x.End)}, true
	}
	return nil, false
}

// describe is a one-line summary of a block for search results.
func (c converter) describe(v any) string {
	switch x := v.(type) {
	case Entity:
		return fmt.Sprintf("%s #%d", x.Type, x.ID)
	case Object:
		return fmt.Sprintf("%s #%d detected", x.Class, x.Entity)
	case Text:
		return fmt.Sprintf("text %q", x.Content)
	case Action:
		return fmt.Sprintf("#%d %s", x.Subject, x.Action)
	case Event:
		return fmt.Sprintf("event %s", x.Type)
	case Relation:
		return fmt.Sprintf("#%d %s #%d", x.Subject, x.Relation, x.Object)
	case Scene:
		if x.Context != "" {
			return fmt.Sprintf("scene %s: %s", x.Label, x.Context)
		}
		return "scene " + x.Label
	case Attribute:
		return fmt.Sprintf("#%d %s=%s", x.ID, x.Key, x.Value)
	}
	return ""
}
