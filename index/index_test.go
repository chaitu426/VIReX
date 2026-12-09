package index

import (
	"testing"

	"virex/svir/schema"
)

func TestBlockRefRoundTrip(t *testing.T) {
	for _, r := range []BlockRef{{1, 0, KindEntity, 0}, {2, 14, KindEvent, 99}, {4, 1, KindEmbedding, 7}} {
		got, err := ParseBlockRef(r.String())
		if err != nil || got != r {
			t.Fatalf("%v -> %q -> %v, %v", r, r.String(), got, err)
		}
	}
	if (BlockRef{2, 3, KindEvent, 12}).String() != "L1.3.event.12" {
		t.Fatal("unexpected id format")
	}
	for _, bad := range []string{"", "L1.3.event", "L9.0.event.1", "L1.x.event.1", "L1.0.thing.1", "L1.0.event.-1"} {
		if _, err := ParseBlockRef(bad); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
}

func TestLayerNamesMatchSchema(t *testing.T) {
	for l, want := range map[schema.Layer]string{schema.Layer_L0_ENTITY: "L0", schema.Layer_L1_EVENT: "L1", schema.Layer_L2_TEXT: "L2", schema.Layer_L3_EMBEDDING: "L3"} {
		if got := LayerName(Layer(l)); got != want {
			t.Fatalf("layer %v: %s != %s", l, got, want)
		}
		if p, ok := ParseLayer(want); !ok || p != Layer(l) {
			t.Fatalf("ParseLayer(%s)", want)
		}
	}
}

func TestEachAndBlockAgree(t *testing.T) {
	d := schema.Example(90000, 10)
	n := 0
	Source{SegRef{1, 0}, d}.Each(func(ref BlockRef, b any) {
		n++
		if Block(d, ref) != b {
			t.Fatalf("Block(%v) is not the block Each gave", ref)
		}
		s, e := Span(b)
		if s > e {
			t.Fatalf("%v: span %d > %d", ref, s, e)
		}
	})
	if n == 0 {
		t.Fatal("no blocks")
	}
	if Block(d, BlockRef{1, 0, KindEntity, 999}) != nil {
		t.Fatal("out of range should be nil")
	}
}
