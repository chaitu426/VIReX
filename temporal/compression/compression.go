package compression

import (
	"bytes"
	"compress/flate"
	"errors"
	"fmt"
	"io"
	"math"

	"virex/internal/wire"
	"virex/svir/schema"
)

// Stream header: "SVC", a version byte, a flags byte; the payload follows.
const (
	magic         = "SVC"
	streamVersion = 1
	headerSize    = 5

	flagDeflate = 1 << 0

	// maxPayload bounds what Decode will inflate, so a corrupt or hostile stream
	// cannot exhaust memory.
	maxPayload = 1 << 30
)

// ErrCorrupt is returned for streams that are not valid compact semantic streams.
var ErrCorrupt = errors.New("compression: corrupt semantic stream")

// Options choose the optional steps.
type Options struct {
	// Deflate runs DEFLATE over the payload. It is kept only when it makes the stream smaller.
	Deflate bool
}

// DefaultOptions are what the encoder uses unless configured otherwise.
func DefaultOptions() Options { return Options{Deflate: true} }

// Stats say what an encode produced. All sizes are bytes.
type Stats struct {
	Blocks        int // number of blocks (entities, objects, texts, ...)
	ProtoBytes    int // the same document as Protobuf (the Phase 1/2 format)
	PayloadBytes  int // compact payload before DEFLATE
	StreamBytes   int // what is stored, header included
	DictBytes     int // the string dictionary, part of the payload
	PixelRefBytes int // all pixel_ref fields together: the cost of grounding (C4)
}

// Encode compresses d. It does not change d.
func Encode(d *schema.SVIRDocument, opt Options) ([]byte, Stats, error) {
	var st Stats
	proto, err := schema.Marshal(d)
	if err != nil {
		return nil, st, err
	}
	st.ProtoBytes = len(proto)

	c := &coder{enc: true, w: &wire.Writer{}, st: &st, strIdx: map[string]uint64{"": 0}, strs: []string{""}}
	c.perBlockLayer = mixedLayers(d)
	c.body(d)

	var head wire.Writer
	head.Uvarint(uint64(d.SchemaMajor))
	head.Uvarint(uint64(d.SchemaMinor))
	head.Uvarint(uint64(d.Layer))
	head.Varint(d.TStart)
	head.Varint(d.TEnd)
	if c.perBlockLayer {
		head.Byte(1)
	} else {
		head.Byte(0)
	}
	head.Uvarint(uint64(len(c.strs) - 1))
	for _, s := range c.strs[1:] {
		head.String(s)
	}
	st.DictBytes = head.Len()
	payload := append(head.B, c.w.B...)
	st.PayloadBytes = len(payload)

	flags := byte(0)
	if opt.Deflate {
		var buf bytes.Buffer
		fw, _ := flate.NewWriter(&buf, flate.BestCompression)
		fw.Write(payload)
		fw.Close()
		if buf.Len() < len(payload) {
			payload, flags = buf.Bytes(), flagDeflate
		}
	}
	out := make([]byte, 0, headerSize+len(payload))
	out = append(out, magic...)
	out = append(out, streamVersion, flags)
	out = append(out, payload...)
	st.StreamBytes = len(out)
	return out, st, nil
}

// Decode rebuilds the document from a stream made by Encode.
func Decode(b []byte) (*schema.SVIRDocument, error) {
	if len(b) < headerSize || string(b[:3]) != magic {
		return nil, fmt.Errorf("%w: bad magic", ErrCorrupt)
	}
	if b[3] != streamVersion {
		return nil, fmt.Errorf("%w: stream version %d is not supported", ErrCorrupt, b[3])
	}
	payload := b[headerSize:]
	if b[4]&flagDeflate != 0 {
		raw, err := io.ReadAll(io.LimitReader(flate.NewReader(bytes.NewReader(payload)), maxPayload+1))
		if err != nil || len(raw) > maxPayload {
			return nil, fmt.Errorf("%w: bad deflate data", ErrCorrupt)
		}
		payload = raw
	}
	r := wire.NewReader(payload)
	d := &schema.SVIRDocument{}
	d.SchemaMajor = uint32(r.Uvarint())
	d.SchemaMinor = uint32(r.Uvarint())
	d.Layer = schema.Layer(r.Uvarint())
	d.TStart = r.Varint()
	d.TEnd = r.Varint()
	perBlock := r.Byte() == 1
	n := r.Count()
	strs := make([]string, 1, n+1)
	for i := 0; i < n; i++ {
		strs = append(strs, r.String())
	}
	if r.Err() != nil {
		return nil, fmt.Errorf("%w: %v", ErrCorrupt, r.Err())
	}
	c := &coder{r: r, strs: strs, perBlockLayer: perBlock, docLayer: d.Layer}
	c.body(d)
	if err := r.Err(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	if r.Left() != 0 {
		return nil, fmt.Errorf("%w: %d trailing bytes", ErrCorrupt, r.Left())
	}
	return d, nil
}

// mixedLayers reports whether blocks carry layers that differ from the document's, in
// which case the layer is stored per block instead of once.
func mixedLayers(d *schema.SVIRDocument) bool {
	for _, l := range allLayers(d) {
		if l != d.Layer {
			return true
		}
	}
	return false
}

// ---- quantisation ----------------------------------------------------------------

const (
	boxScale  = 65535 // box coordinates are stored as uint16 fractions of the frame
	confSteps = 254   // confidence is stored as 1..255; 0 means "absent"
)

type qbox [4]int64

func quantBox(b *schema.BBox) qbox {
	q := func(v float32) int64 {
		f := float64(v)
		if math.IsNaN(f) || f < 0 {
			f = 0
		} else if f > 1 {
			f = 1
		}
		return int64(math.Round(f * boxScale))
	}
	return qbox{q(b.X), q(b.Y), q(b.W), q(b.H)}
}

func (q qbox) box() *schema.BBox {
	f := func(v int64) float32 { return float32(float64(v) / boxScale) }
	return &schema.BBox{X: f(q[0]), Y: f(q[1]), W: f(q[2]), H: f(q[3])}
}

func quantConf(c float32) byte {
	f := float64(c)
	if math.IsNaN(f) || f < 0 {
		f = 0
	} else if f > 1 {
		f = 1
	}
	return byte(1 + math.Round(f*confSteps))
}

func unquantConf(q byte) float32 { return float32(float64(q-1) / confSteps) }

// Quantize returns a copy of d with boxes and confidences snapped to the stored
// precision. Decode(Encode(d)) is proto.Equal to Quantize(d).
func Quantize(d *schema.SVIRDocument) *schema.SVIRDocument {
	out := schema.Merge(d) // copies the block slices; blocks are cloned below
	out.SchemaMajor, out.SchemaMinor, out.Layer, out.TStart, out.TEnd = d.SchemaMajor, d.SchemaMinor, d.Layer, d.TStart, d.TEnd
	snapBox := func(p **schema.BBox) {
		if *p != nil {
			*p = quantBox(*p).box()
		}
	}
	snapConf := func(p **float32) {
		if *p != nil {
			v := unquantConf(quantConf(**p))
			*p = &v
		}
	}
	snapRef := func(p **schema.PixelRef) {
		if o := *p; o != nil {
			n := &schema.PixelRef{TStart: o.TStart, TEnd: o.TEnd, FrameId: o.FrameId, Bbox: o.Bbox}
			snapBox(&n.Bbox)
			*p = n
		}
	}
	for i, b := range out.Entities {
		cp := &schema.Entity{Id: b.Id, Type: b.Type, FirstSeen: b.FirstSeen, LastSeen: b.LastSeen, Layer: b.Layer, PixelRef: b.PixelRef}
		snapRef(&cp.PixelRef)
		out.Entities[i] = cp
	}
	for i, b := range out.Objects {
		cp := &schema.ObjectBlock{EntityId: b.EntityId, Class: b.Class, Bbox: b.Bbox, Confidence: b.Confidence, Timestamp: b.Timestamp, Layer: b.Layer, PixelRef: b.PixelRef}
		snapBox(&cp.Bbox)
		snapConf(&cp.Confidence)
		snapRef(&cp.PixelRef)
		out.Objects[i] = cp
	}
	for i, b := range out.Texts {
		cp := &schema.TextBlock{Content: b.Content, Bbox: b.Bbox, Confidence: b.Confidence, Timestamp: b.Timestamp, Layer: b.Layer, PixelRef: b.PixelRef}
		snapBox(&cp.Bbox)
		snapConf(&cp.Confidence)
		snapRef(&cp.PixelRef)
		out.Texts[i] = cp
	}
	for i, b := range out.Actions {
		cp := &schema.ActionBlock{SubjectId: b.SubjectId, Action: b.Action, Start: b.Start, End: b.End, Confidence: b.Confidence, Layer: b.Layer, PixelRef: b.PixelRef}
		snapConf(&cp.Confidence)
		snapRef(&cp.PixelRef)
		out.Actions[i] = cp
	}
	for i, b := range out.Events {
		cp := &schema.EventBlock{Type: b.Type, Start: b.Start, End: b.End, EntityIds: b.EntityIds, Region: b.Region, Confidence: b.Confidence, Layer: b.Layer, PixelRef: b.PixelRef}
		snapBox(&cp.Region)
		snapConf(&cp.Confidence)
		snapRef(&cp.PixelRef)
		out.Events[i] = cp
	}
	for i, b := range out.Relations {
		cp := &schema.RelationBlock{SubjectId: b.SubjectId, Relation: b.Relation, ObjectId: b.ObjectId, Start: b.Start, End: b.End, Confidence: b.Confidence, Id: b.Id, Layer: b.Layer, PixelRef: b.PixelRef}
		snapConf(&cp.Confidence)
		snapRef(&cp.PixelRef)
		out.Relations[i] = cp
	}
	for i, b := range out.Attributes {
		cp := &schema.AttributeBlock{EntityId: b.EntityId, Key: b.Key, Value: b.Value, Start: b.Start, End: b.End, Confidence: b.Confidence, Layer: b.Layer, PixelRef: b.PixelRef}
		snapConf(&cp.Confidence)
		snapRef(&cp.PixelRef)
		out.Attributes[i] = cp
	}
	for i, b := range out.Scenes {
		cp := &schema.SceneBlock{Label: b.Label, Context: b.Context, Start: b.Start, End: b.End, Layer: b.Layer, PixelRef: b.PixelRef}
		snapRef(&cp.PixelRef)
		out.Scenes[i] = cp
	}
	for i, b := range out.Temporals {
		cp := &schema.TemporalBlock{Kind: b.Kind, TStart: b.TStart, TEnd: b.TEnd, BaseT: b.BaseT,
			ActiveEntityIds: b.ActiveEntityIds, AddedEntityIds: b.AddedEntityIds, RemovedEntityIds: b.RemovedEntityIds,
			ActiveRelationIds: b.ActiveRelationIds, AddedRelationIds: b.AddedRelationIds, RemovedRelationIds: b.RemovedRelationIds,
			Layer: b.Layer, PixelRef: b.PixelRef}
		snapRef(&cp.PixelRef)
		out.Temporals[i] = cp
	}
	for i, b := range out.Embeddings {
		cp := &schema.EmbeddingBlock{Model: b.Model, Vector: b.Vector, Caption: b.Caption, Timestamp: b.Timestamp, Layer: b.Layer, PixelRef: b.PixelRef}
		snapRef(&cp.PixelRef)
		out.Embeddings[i] = cp
	}
	return out
}

func allLayers(d *schema.SVIRDocument) []schema.Layer {
	var out []schema.Layer
	for _, b := range d.Entities {
		out = append(out, b.Layer)
	}
	for _, b := range d.Objects {
		out = append(out, b.Layer)
	}
	for _, b := range d.Texts {
		out = append(out, b.Layer)
	}
	for _, b := range d.Actions {
		out = append(out, b.Layer)
	}
	for _, b := range d.Events {
		out = append(out, b.Layer)
	}
	for _, b := range d.Relations {
		out = append(out, b.Layer)
	}
	for _, b := range d.Scenes {
		out = append(out, b.Layer)
	}
	for _, b := range d.Temporals {
		out = append(out, b.Layer)
	}
	for _, b := range d.Embeddings {
		out = append(out, b.Layer)
	}
	for _, b := range d.Attributes {
		out = append(out, b.Layer)
	}
	return out
}
