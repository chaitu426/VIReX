package bundle

import (
	"math/rand"
	"testing"

	"virex/index"
	"virex/index/text"
	"virex/svir/schema"
)

// sources builds two segments: segment 0 of L0 (entities, objects) and segment 0 of L1
// (events, actions) and L2 (text), loosely modelled on a lecture.
func sources() []index.Source {
	f := func(v float32) *float32 { return &v }
	pr := &schema.PixelRef{}
	l0 := &schema.SVIRDocument{Layer: schema.Layer_L0_ENTITY,
		Entities: []*schema.Entity{
			{Id: 1, Type: "person", FirstSeen: 10, LastSeen: 500, Layer: 1, PixelRef: pr},
			{Id: 2, Type: "whiteboard", FirstSeen: 0, LastSeen: 900, Layer: 1, PixelRef: pr},
		},
		Objects: []*schema.ObjectBlock{
			{EntityId: 1, Class: "person", Timestamp: 10, Confidence: f(.9), Layer: 1, PixelRef: pr},
			{EntityId: 1, Class: "person", Timestamp: 200, Layer: 1, PixelRef: pr},
		}}
	l1 := &schema.SVIRDocument{Layer: schema.Layer_L1_EVENT,
		Events:  []*schema.EventBlock{{Type: "person_entered", Start: 10, End: 10, EntityIds: []uint64{1}, Layer: 2, PixelRef: pr}},
		Actions: []*schema.ActionBlock{{SubjectId: 1, Action: "writing", Start: 100, End: 400, Layer: 2, PixelRef: pr}},
		Scenes:  []*schema.SceneBlock{{Label: "lecture hall", Context: "A speaker writes on a whiteboard.", Start: 0, End: 900, Layer: 2, PixelRef: pr}}}
	l1b := &schema.SVIRDocument{Layer: schema.Layer_L1_EVENT,
		Events: []*schema.EventBlock{{Type: "text_changed", Start: 700, End: 700, Layer: 2, PixelRef: pr}}}
	l2 := &schema.SVIRDocument{Layer: schema.Layer_L2_TEXT,
		Texts: []*schema.TextBlock{{Content: "Huffman Coding", Timestamp: 120, Layer: 3, PixelRef: pr}, {Content: "Intro", Timestamp: 5, Layer: 3, PixelRef: pr}}}
	l3 := &schema.SVIRDocument{Layer: schema.Layer_L3_EMBEDDING,
		Embeddings: []*schema.EmbeddingBlock{
			{Model: "m", Vector: []float32{1, 0, 0}, Caption: "a person at a board", Timestamp: 50, Layer: 4, PixelRef: pr},
			{Model: "m", Vector: []float32{0, 1, 0}, Caption: "an empty room", Timestamp: 800, Layer: 4, PixelRef: pr}}}
	return []index.Source{
		{SegRef: index.SegRef{Layer: 1, Seg: 0}, Doc: l0}, {SegRef: index.SegRef{Layer: 2, Seg: 0}, Doc: l1},
		{SegRef: index.SegRef{Layer: 2, Seg: 1}, Doc: l1b}, {SegRef: index.SegRef{Layer: 3, Seg: 0}, Doc: l2},
		{SegRef: index.SegRef{Layer: 4, Seg: 0}, Doc: l3},
	}
}

func TestMarshalRoundTrip(t *testing.T) {
	b := Build(sources())
	got, err := Unmarshal(b.Marshal())
	if err != nil {
		t.Fatal(err)
	}
	if got.Entity.Len() != 2 || got.Text.NumTerms() != b.Text.NumTerms() || got.Vector.Len() != 2 || got.Vector.Dim() != 3 {
		t.Fatalf("sizes differ: %d entities, %d terms, %d vectors", got.Entity.Len(), got.Text.NumTerms(), got.Vector.Len())
	}
	// Same answers before and after.
	for _, q := range []string{"person writing", "huffman", "whiteboard", "entered", "nothing here"} {
		a, c := b.Text.Search(q, text.Options{}), got.Text.Search(q, text.Options{})
		if len(a) != len(c) {
			t.Fatalf("%q: %d results before, %d after", q, len(a), len(c))
		}
		for i := range a {
			if a[i].Ref != c[i].Ref || a[i].T != c[i].T || a[i].Score != c[i].Score {
				t.Fatalf("%q result %d differs: %+v vs %+v", q, i, a[i], c[i])
			}
		}
	}
}

func TestEntityIndex(t *testing.T) {
	b := Build(sources())
	e, ok := b.Entity.Lookup(1)
	if !ok || e.Type != "person" || e.First != 10 || e.Last != 500 || e.Block == nil || e.Block.Kind != index.KindEntity {
		t.Fatalf("entity 1: %+v %v", e, ok)
	}
	// Person 1 has objects in L0 seg 0 and an action in L1 seg 0.
	if len(e.Where) != 2 || e.Where[0] != (index.SegRef{Layer: 1, Seg: 0}) || e.Where[1] != (index.SegRef{Layer: 2, Seg: 0}) {
		t.Fatalf("where: %+v", e.Where)
	}
	if _, ok := b.Entity.Lookup(99); ok {
		t.Fatal("unknown id found")
	}
	if got := b.Entity.Alive(600, 650); len(got) != 1 || got[0].ID != 2 {
		t.Fatalf("alive: %+v", got)
	}
}

func TestTextSearch(t *testing.T) {
	b := Build(sources())
	top := func(q string, opt text.Options) text.Result {
		r := b.Text.Search(q, opt)
		if len(r) == 0 {
			t.Fatalf("%q: no results", q)
		}
		return r[0]
	}
	if r := top("huffman", text.Options{}); r.Ref.Kind != index.KindText || r.T != 120 {
		t.Fatalf("huffman: %+v", r)
	}
	// "write", "writes" and "writing" meet: the action and the scene context both match.
	r := b.Text.Search("who is writing", text.Options{})
	if len(r) < 2 {
		t.Fatalf("writing: %+v", r)
	}
	// Two terms beat one: the scene mentions "speaker writes whiteboard".
	if r := top("writing whiteboard", text.Options{}); r.Ref.Kind != index.KindScene {
		t.Fatalf("expected the scene first, got %+v", r)
	}
	if r := top("person entered", text.Options{}); r.Ref.Kind != index.KindEvent {
		t.Fatalf("person entered: %+v", r)
	}
	// Layer filter.
	for _, res := range b.Text.Search("person", text.Options{Layers: []index.Layer{2}}) {
		if res.Ref.Layer != 2 {
			t.Fatalf("layer filter leaked %v", res.Ref)
		}
	}
	// Time filter.
	for _, res := range b.Text.Search("change", text.Options{Start: 600, End: 900}) {
		if res.T < 600 {
			t.Fatalf("time filter leaked %v", res)
		}
	}
	if len(b.Text.Search("the of and", text.Options{})) != 0 {
		t.Fatal("stopwords must not match")
	}
	if len(b.Text.Search("person", text.Options{Limit: 1})) != 1 {
		t.Fatal("limit ignored")
	}
}

func TestTerms(t *testing.T) {
	cases := map[string][]string{
		"person_entered":         {"person", "enter"},
		"Writing on the Board":   {"writ", "board"},
		"write writes writing":   {"writ"},
		"Slides":                 {"slid"},
		"change changed changes": {"chang"},
	}
	for in, want := range cases {
		got := text.Terms(in)
		if len(got) != len(want) {
			t.Fatalf("%q: %v want %v", in, got, want)
		}
		for i := range got {
			if got[i] != want[i] {
				t.Fatalf("%q: %v want %v", in, got, want)
			}
		}
	}
}

func TestVectorSearch(t *testing.T) {
	b := Build(sources())
	m := b.Vector.Search([]float32{0.9, 0.1, 0}, 2, nil)
	if len(m) != 2 || m[0].T != 50 || m[0].Score < m[1].Score {
		t.Fatalf("matches: %+v", m)
	}
	if b.Vector.Search([]float32{1, 0}, 1, nil) != nil {
		t.Fatal("wrong dimension must return nothing")
	}
	if len(b.Vector.Search([]float32{1, 0, 0}, 5, []index.Layer{1})) != 0 {
		t.Fatal("layer filter ignored")
	}
}

func TestNoEmbeddingsMeansNoVectorIndex(t *testing.T) {
	b := Build(sources()[:4])
	got, err := Unmarshal(b.Marshal())
	if err != nil || got.Vector != nil {
		t.Fatalf("vector index should be absent: %v %v", got.Vector, err)
	}
}

func TestCorruptDataIsRejected(t *testing.T) {
	data := Build(sources()).Marshal()
	for n := 0; n < len(data); n++ {
		if _, err := Unmarshal(data[:n]); err == nil {
			t.Fatalf("truncation to %d accepted", n)
		}
	}
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 500; i++ { // must never panic
		c := append([]byte(nil), data...)
		c[rng.Intn(len(c))] ^= byte(1 + rng.Intn(255))
		Unmarshal(c)
	}
}
