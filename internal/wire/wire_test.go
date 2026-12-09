package wire

import (
	"math"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	var w Writer
	ints := []int64{0, 1, -1, 63, -64, 1 << 40, -(1 << 40), math.MaxInt64, math.MinInt64}
	for _, v := range ints {
		w.Varint(v)
	}
	w.Uvarint(math.MaxUint64)
	w.String("héllo")
	w.Float32(0.25)
	w.Blob([]byte{1, 2, 3})

	r := NewReader(w.B)
	for _, want := range ints {
		if got := r.Varint(); got != want {
			t.Fatalf("varint %d != %d", got, want)
		}
	}
	if r.Uvarint() != math.MaxUint64 || r.String() != "héllo" || r.Float32() != 0.25 || len(r.Blob()) != 3 {
		t.Fatal("values differ")
	}
	if r.Err() != nil || r.Left() != 0 {
		t.Fatalf("err=%v left=%d", r.Err(), r.Left())
	}
}

func TestSmallNumbersAreSmall(t *testing.T) {
	var w Writer
	w.Varint(-1)
	w.Varint(2)
	if w.Len() != 2 {
		t.Fatalf("want 2 bytes, got %d", w.Len())
	}
}

func TestTruncatedInputFailsOnce(t *testing.T) {
	var w Writer
	w.String("abcdef")
	r := NewReader(w.B[:3])
	if r.String() != "" || r.Err() == nil {
		t.Fatal("expected an error")
	}
	if r.Uvarint() != 0 || r.Byte() != 0 {
		t.Fatal("reads after a failure must return zero values")
	}
}

func TestHugeCountIsRejected(t *testing.T) {
	var w Writer
	w.Uvarint(1 << 40)
	r := NewReader(w.B)
	if r.Count() != 0 || r.Err() != ErrBad {
		t.Fatalf("err=%v", r.Err())
	}
}
