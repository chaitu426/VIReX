// Package wire holds the byte-level helpers shared by the compact semantic stream and
// the indexes: unsigned and zigzag varints, length-prefixed strings and a reader that
// remembers its first error, so decoding code stays free of error checks until the end.
package wire

import (
	"encoding/binary"
	"errors"
	"math"
)

// ErrShort is reported when the input ends in the middle of a value.
var ErrShort = errors.New("wire: input ended early")

// ErrBad is reported when a value is out of range (for example a length past the input).
var ErrBad = errors.New("wire: malformed value")

// Writer appends values to a byte slice.
type Writer struct{ B []byte }

// Len is the number of bytes written so far.
func (w *Writer) Len() int { return len(w.B) }

// Byte appends one byte.
func (w *Writer) Byte(v byte) { w.B = append(w.B, v) }

// Uvarint appends an unsigned varint.
func (w *Writer) Uvarint(v uint64) { w.B = binary.AppendUvarint(w.B, v) }

// Varint appends a signed value as a zigzag varint, so small negatives stay small.
func (w *Writer) Varint(v int64) { w.B = binary.AppendUvarint(w.B, uint64(v<<1)^uint64(v>>63)) }

// Float32 appends the IEEE bits, little endian.
func (w *Writer) Float32(v float32) { w.B = binary.LittleEndian.AppendUint32(w.B, math.Float32bits(v)) }

// Bytes appends raw bytes.
func (w *Writer) Bytes(b []byte) { w.B = append(w.B, b...) }

// String appends a length-prefixed string.
func (w *Writer) String(s string) { w.Uvarint(uint64(len(s))); w.B = append(w.B, s...) }

// Blob appends a length-prefixed byte slice.
func (w *Writer) Blob(b []byte) { w.Uvarint(uint64(len(b))); w.B = append(w.B, b...) }

// Reader reads what Writer wrote. After the first failure every read returns zero
// values and Err keeps the cause.
type Reader struct {
	b   []byte
	pos int
	err error
}

// NewReader reads from b.
func NewReader(b []byte) *Reader { return &Reader{b: b} }

// Err is the first error met, or nil.
func (r *Reader) Err() error { return r.err }

// Left is the number of unread bytes.
func (r *Reader) Left() int { return len(r.b) - r.pos }

// Fail records err as the reader's error unless one is already set. Callers use it
// to report their own range checks (for example a dictionary index out of range).
func (r *Reader) Fail(err error) { r.fail(err) }

func (r *Reader) fail(err error) {
	if r.err == nil {
		r.err = err
	}
}

// Byte reads one byte.
func (r *Reader) Byte() byte {
	if r.err != nil || r.pos >= len(r.b) {
		r.fail(ErrShort)
		return 0
	}
	v := r.b[r.pos]
	r.pos++
	return v
}

// Uvarint reads an unsigned varint.
func (r *Reader) Uvarint() uint64 {
	if r.err != nil {
		return 0
	}
	v, n := binary.Uvarint(r.b[r.pos:])
	if n <= 0 {
		r.fail(ErrShort)
		return 0
	}
	r.pos += n
	return v
}

// Varint reads a zigzag varint.
func (r *Reader) Varint() int64 {
	u := r.Uvarint()
	return int64(u>>1) ^ -int64(u&1)
}

// Count reads a length or element count and rejects values that cannot fit in the
// remaining input (each element takes at least one byte), so a corrupt count never
// triggers a huge allocation.
func (r *Reader) Count() int {
	n := r.Uvarint()
	if r.err == nil && n > uint64(r.Left()) {
		r.fail(ErrBad)
		return 0
	}
	return int(n)
}

// Float32 reads IEEE bits, little endian.
func (r *Reader) Float32() float32 {
	if r.err != nil || r.Left() < 4 {
		r.fail(ErrShort)
		return 0
	}
	v := binary.LittleEndian.Uint32(r.b[r.pos:])
	r.pos += 4
	return math.Float32frombits(v)
}

// Bytes reads n raw bytes (a view into the input, not a copy).
func (r *Reader) Bytes(n int) []byte {
	if r.err != nil || n < 0 || r.Left() < n {
		r.fail(ErrShort)
		return nil
	}
	v := r.b[r.pos : r.pos+n]
	r.pos += n
	return v
}

// String reads a length-prefixed string.
func (r *Reader) String() string { return string(r.Bytes(r.Count())) }

// Blob reads a length-prefixed byte slice (a view into the input).
func (r *Reader) Blob() []byte { return r.Bytes(r.Count()) }
