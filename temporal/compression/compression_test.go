package compression

import (
	"fmt"
	"math/rand"
	"testing"

	"google.golang.org/protobuf/proto"

	"virex/svir/schema"
)

func roundTrip(t *testing.T, d *schema.SVIRDocument, opt Options) Stats {
	t.Helper()
	b, st, err := Encode(d, opt)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	want := Quantize(d)
	if !proto.Equal(got, want) {
		gj, _ := schema.ToJSON(got)
		wj, _ := schema.ToJSON(want)
		t.Fatalf("round trip differs\n got: %s\nwant: %s", gj, wj)
	}
	if st.StreamBytes != len(b) {
		t.Fatalf("StreamBytes %d != %d", st.StreamBytes, len(b))
	}
	return st
}

func TestRoundTripExample(t *testing.T) {
	d := schema.Example(90000, 20)
	schema.Normalize(d)
	for _, opt := range []Options{{Deflate: false}, {Deflate: true}} {
		roundTrip(t, d, opt)
	}
}

func TestEmptyDocument(t *testing.T) {
	d := schema.NewDocument()
	d.TEnd = 12345
	roundTrip(t, d, DefaultOptions())
}

func TestQuantizeIsIdempotentAndBounded(t *testing.T) {
	d := randomDoc(rand.New(rand.NewSource(1)), 200, schema.Layer_LAYER_UNSPECIFIED)
	q := Quantize(d)
	if !proto.Equal(Quantize(q), q) {
		t.Fatal("Quantize is not idempotent")
	}
	for i, o := range d.Objects {
		if o.Confidence == nil || o.Bbox == nil {
			continue
		}
		if diff := *o.Confidence - *q.Objects[i].Confidence; diff > 1.0/508+1e-6 || diff < -1.0/508-1e-6 {
			t.Fatalf("confidence moved by %v", diff)
		}
		if diff := o.Bbox.X - q.Objects[i].Bbox.X; diff > 1e-5 || diff < -1e-5 {
			t.Fatalf("box moved by %v", diff)
		}
	}
}

func TestRandomDocumentsRoundTrip(t *testing.T) {
	for seed := int64(0); seed < 40; seed++ {
		rng := rand.New(rand.NewSource(seed))
		layer := schema.Layer(seed % 5) // includes UNSPECIFIED = mixed
		d := randomDoc(rng, 1+rng.Intn(120), layer)
		roundTrip(t, d, Options{Deflate: seed%2 == 0})
	}
}

func TestMixedLayersStoredPerBlock(t *testing.T) {
	d := randomDoc(rand.New(rand.NewSource(7)), 60, schema.Layer_LAYER_UNSPECIFIED)
	d.Layer = schema.Layer_L0_ENTITY // document says L0 but blocks differ
	roundTrip(t, d, DefaultOptions())
}

func TestEncodeDoesNotChangeInput(t *testing.T) {
	d := randomDoc(rand.New(rand.NewSource(3)), 50, schema.Layer_L1_EVENT)
	before := proto.Clone(d)
	Encode(d, DefaultOptions())
	if !proto.Equal(before, d) {
		t.Fatal("Encode modified its input")
	}
}

func TestSmallerThanProtobuf(t *testing.T) {
	// A long, stable scene: a few entities that move a little, much repeated text.
	d := schema.NewDocument()
	rng := rand.New(rand.NewSource(11))
	f := func(v float32) *float32 { return &v }
	for e := uint64(1); e <= 5; e++ {
		d.Entities = append(d.Entities, &schema.Entity{Id: e, Type: "person", FirstSeen: 0, LastSeen: 90000 * 600,
			PixelRef: &schema.PixelRef{TStart: 0, TEnd: 90000 * 600}})
	}
	for i := 0; i < 2000; i++ {
		ts := int64(i) * 90000 / 4
		for e := uint64(1); e <= 2; e++ {
			b := &schema.BBox{X: 0.2 + float32(i%50)/1000, Y: 0.3, W: 0.2, H: 0.5 + float32(rng.Intn(3))/1000}
			fid := int64(i * 6)
			d.Objects = append(d.Objects, &schema.ObjectBlock{EntityId: e, Class: "person", Bbox: b, Confidence: f(0.9),
				Timestamp: ts, PixelRef: &schema.PixelRef{TStart: ts, TEnd: ts, FrameId: &fid, Bbox: b}})
		}
	}
	schema.Normalize(d)
	st := roundTrip(t, d, DefaultOptions())
	ratio := float64(st.ProtoBytes) / float64(st.StreamBytes)
	t.Logf("proto %d B, payload %d B, stream %d B (%.1fx), pixel_ref %d B, dict %d B",
		st.ProtoBytes, st.PayloadBytes, st.StreamBytes, ratio, st.PixelRefBytes, st.DictBytes)
	if ratio < 3 {
		t.Fatalf("expected at least 3x smaller than Protobuf, got %.1fx", ratio)
	}
	if st.PixelRefBytes <= 0 || st.PixelRefBytes >= st.PayloadBytes {
		t.Fatalf("pixel_ref accounting is off: %d of %d", st.PixelRefBytes, st.PayloadBytes)
	}
}

func TestCorruptStreamsFailCleanly(t *testing.T) {
	d := randomDoc(rand.New(rand.NewSource(5)), 80, schema.Layer_L0_ENTITY)
	for _, opt := range []Options{{Deflate: false}, {Deflate: true}} {
		b, _, _ := Encode(d, opt)
		for n := 0; n < len(b); n += 1 + len(b)/60 { // every truncation must be an error, never a panic
			if _, err := Decode(b[:n]); err == nil {
				t.Fatalf("truncation to %d bytes was accepted", n)
			}
		}
		rng := rand.New(rand.NewSource(9))
		for i := 0; i < 300; i++ { // random damage must not panic or hang
			c := append([]byte(nil), b...)
			c[rng.Intn(len(c))] ^= byte(1 + rng.Intn(255))
			Decode(c)
		}
	}
	if _, err := Decode([]byte("nope")); err == nil {
		t.Fatal("bad magic accepted")
	}
}

// randomDoc builds a valid-looking document. layer UNSPECIFIED gives blocks mixed layers.
func randomDoc(rng *rand.Rand, n int, layer schema.Layer) *schema.SVIRDocument {
	d := schema.NewDocument()
	d.Layer = layer
	d.TStart, d.TEnd = 0, 1<<30
	words := []string{"person", "slide", "writing", "holding", "Intro to Compression", "", "héllo wörld", "x"}
	word := func() string { return words[rng.Intn(len(words))] }
	box := func() *schema.BBox {
		if rng.Intn(4) == 0 {
			return nil
		}
		return &schema.BBox{X: rng.Float32() * 0.5, Y: rng.Float32() * 0.5, W: rng.Float32() * 0.5, H: rng.Float32() * 0.5}
	}
	conf := func() *float32 {
		if rng.Intn(4) == 0 {
			return nil
		}
		v := rng.Float32()
		return &v
	}
	lay := func(def schema.Layer) schema.Layer {
		if layer != schema.Layer_LAYER_UNSPECIFIED {
			return layer
		}
		return schema.Layer(rng.Intn(5))
	}
	ref := func() *schema.PixelRef {
		if rng.Intn(10) == 0 {
			return nil
		}
		t0 := rng.Int63n(1 << 30)
		r := &schema.PixelRef{TStart: t0, TEnd: t0 + rng.Int63n(3)*rng.Int63n(1000), Bbox: box()}
		if rng.Intn(2) == 0 {
			f := rng.Int63n(100000)
			r.FrameId = &f
		}
		return r
	}
	ids := func() []uint64 {
		var out []uint64
		for i := rng.Intn(4); i > 0; i-- {
			out = append(out, uint64(rng.Intn(50)))
		}
		return out
	}
	for i := 0; i < n; i++ {
		t0 := rng.Int63n(1 << 30)
		t1 := t0 + rng.Int63n(5000)
		switch rng.Intn(10) {
		case 0:
			d.Entities = append(d.Entities, &schema.Entity{Id: uint64(rng.Intn(50)), Type: word(), FirstSeen: t0, LastSeen: t1, Layer: lay(1), PixelRef: ref()})
		case 1, 2:
			d.Objects = append(d.Objects, &schema.ObjectBlock{EntityId: uint64(rng.Intn(5)), Class: word(), Bbox: box(), Confidence: conf(), Timestamp: t0, Layer: lay(1), PixelRef: ref()})
		case 3:
			d.Texts = append(d.Texts, &schema.TextBlock{Content: word(), Bbox: box(), Confidence: conf(), Timestamp: t0, Layer: lay(3), PixelRef: ref()})
		case 4:
			d.Actions = append(d.Actions, &schema.ActionBlock{SubjectId: uint64(rng.Intn(9)), Action: word(), Start: t0, End: t1, Confidence: conf(), Layer: lay(2), PixelRef: ref()})
		case 5:
			d.Events = append(d.Events, &schema.EventBlock{Type: word(), Start: t0, End: t1, EntityIds: ids(), Region: box(), Confidence: conf(), Layer: lay(2), PixelRef: ref()})
		case 6:
			d.Relations = append(d.Relations, &schema.RelationBlock{SubjectId: 1, Relation: word(), ObjectId: 2, Start: t0, End: t1, Confidence: conf(), Id: uint64(i), Layer: lay(2), PixelRef: ref()})
		case 7:
			d.Scenes = append(d.Scenes, &schema.SceneBlock{Label: word(), Context: word(), Start: t0, End: t1, Layer: lay(2), PixelRef: ref()})
		case 8:
			d.Temporals = append(d.Temporals, &schema.TemporalBlock{Kind: schema.TemporalKind(1 + rng.Intn(2)), TStart: t0, TEnd: t1, BaseT: t0 - rng.Int63n(100),
				ActiveEntityIds: ids(), AddedEntityIds: ids(), RemovedEntityIds: ids(), ActiveRelationIds: ids(), AddedRelationIds: ids(), RemovedRelationIds: ids(),
				Layer: lay(2), PixelRef: ref()})
		default:
			if rng.Intn(2) == 0 {
				vec := make([]float32, rng.Intn(6))
				for j := range vec {
					vec[j] = rng.Float32() - 0.5
				}
				d.Embeddings = append(d.Embeddings, &schema.EmbeddingBlock{Model: word(), Vector: vec, Caption: word(), Timestamp: t0, Layer: lay(4), PixelRef: ref()})
			} else {
				d.Attributes = append(d.Attributes, &schema.AttributeBlock{EntityId: uint64(rng.Intn(5)), Key: word(), Value: word(), Start: t0, End: t1, Confidence: conf(), Layer: lay(1), PixelRef: ref()})
			}
		}
	}
	return d
}

var _ = fmt.Sprint
