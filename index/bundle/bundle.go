// Package bundle packs the entity, text and vector indexes into the one AI_INDEX
// section of a .virex file, and reads them back.
//
// Layout: "VIDX", a version byte, then three length-prefixed blobs (entity, text,
// vector). An empty vector blob means the file has no embeddings.
package bundle

import (
	"errors"
	"fmt"

	"virex/index"
	"virex/index/entity"
	"virex/index/text"
	"virex/index/vector"
	"virex/internal/wire"
)

const (
	magic   = "VIDX"
	version = 1
)

// ErrCorrupt is returned for data that is not an AI_INDEX section.
var ErrCorrupt = errors.New("bundle: corrupt AI index")

// Bundle is every index stored in the file.
type Bundle struct {
	Entity *entity.Index
	Text   *text.Index
	Vector *vector.Index
}

// Build builds all indexes from the segment documents.
func Build(srcs []index.Source) *Bundle {
	return &Bundle{Entity: entity.Build(srcs), Text: text.Build(srcs), Vector: vector.Build(srcs)}
}

// Marshal serialises the bundle.
func (b *Bundle) Marshal() []byte {
	var w wire.Writer
	w.Bytes([]byte(magic))
	w.Byte(version)
	w.Blob(b.Entity.Marshal())
	w.Blob(b.Text.Marshal())
	if b.Vector != nil && b.Vector.Len() > 0 {
		w.Blob(b.Vector.Marshal())
	} else {
		w.Blob(nil)
	}
	return w.B
}

// Unmarshal parses the output of Marshal.
func Unmarshal(data []byte) (*Bundle, error) {
	if len(data) < len(magic)+1 || string(data[:len(magic)]) != magic {
		return nil, fmt.Errorf("%w: bad magic", ErrCorrupt)
	}
	if data[len(magic)] != version {
		return nil, fmt.Errorf("%w: version %d is not supported", ErrCorrupt, data[len(magic)])
	}
	r := wire.NewReader(data[len(magic)+1:])
	eb, tb, vb := r.Blob(), r.Blob(), r.Blob()
	if err := r.Err(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	var (
		b   = &Bundle{}
		err error
	)
	if b.Entity, err = entity.Unmarshal(eb); err != nil {
		return nil, err
	}
	if b.Text, err = text.Unmarshal(tb); err != nil {
		return nil, err
	}
	if len(vb) > 0 {
		if b.Vector, err = vector.Unmarshal(vb); err != nil {
			return nil, err
		}
	}
	return b, nil
}
