package temporal

import (
	"math"
	"math/rand"
	"testing"
)

func TestOverlappingMatchesBruteForce(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for round := 0; round < 200; round++ {
		var segs []Segment
		for i := rng.Intn(40); i > 0; i-- {
			a := rng.Int63n(1000) + 1
			segs = append(segs, Segment{Seg: uint32(len(segs)), Start: a, End: a + rng.Int63n(300)})
		}
		idx := New(segs)
		for q := 0; q < 30; q++ {
			a := rng.Int63n(1300)
			b := a + rng.Int63n(200)
			want := map[uint32]bool{}
			for _, s := range segs {
				if s.Start <= b && s.End >= a {
					want[s.Seg] = true
				}
			}
			got := idx.Overlapping(a, b)
			if len(got) != len(want) {
				t.Fatalf("[%d,%d]: got %d segments, want %d", a, b, len(got), len(want))
			}
			for i, g := range got {
				if !want[g.Seg] || (i > 0 && got[i-1].Start > g.Start) {
					t.Fatalf("[%d,%d]: bad or unordered result %v", a, b, got)
				}
			}
		}
	}
}

func TestWholeStreamSegmentMatchesEverything(t *testing.T) {
	idx := New([]Segment{{Seg: 0, Start: 0, End: 0}, {Seg: 1, Start: 500, End: 600}})
	if got := idx.At(math.MaxInt32); len(got) != 1 || got[0].Seg != 0 {
		t.Fatalf("got %v", got)
	}
	if got := idx.At(550); len(got) != 2 {
		t.Fatalf("got %v", got)
	}
}

func TestEmptyAndReversed(t *testing.T) {
	if New(nil).Overlapping(0, 10) != nil || New([]Segment{{0, 1, 2}}).Overlapping(5, 1) != nil {
		t.Fatal("expected nil")
	}
}
