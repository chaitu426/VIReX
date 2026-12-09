package decoder

import (
	"encoding/json"
	"time"

	"virex/codec/container"
	"virex/index"
)

// LayerRate is what one semantic layer costs in the file.
type LayerRate struct {
	Layer         string `json:"layer"`
	Segments      int    `json:"segments"`
	StoredBytes   int64  `json:"stored_bytes"`             // the sections as stored (compact, DEFLATE)
	Blocks        int    `json:"blocks,omitempty"`         // from the metadata, if present
	ProtobufBytes int64  `json:"protobuf_bytes,omitempty"` // the same data as plain Protobuf
	PixelRefBytes int64  `json:"pixel_ref_bytes,omitempty"`
}

// SetRate is one point of the rate table: the layers opened together, the bytes they
// take, and what it cost to decode them all (C3). Phase 4 adds the accuracy column.
type SetRate struct {
	Layers      []string `json:"layers"`
	StoredBytes int64    `json:"stored_bytes"`
	BytesRead   int64    `json:"bytes_read"`
	Segments    int      `json:"segments"`
	DecodeMS    float64  `json:"decode_ms"`
}

// RateTable is the size breakdown of a file's semantic data.
type RateTable struct {
	PerLayer []LayerRate `json:"per_layer"`
	// Cumulative opens L0, then L0+L1, and so on through every layer present.
	Cumulative []SetRate `json:"cumulative"`
	IndexBytes int64     `json:"index_bytes"`
	PixelBytes int64     `json:"pixel_bytes"`
	// GroundingBytes is what every pixel_ref costs (C4); 0 when the file does not say.
	GroundingBytes int64 `json:"grounding_bytes"`
	// SemanticBytes is every SEMANTIC section plus the index.
	SemanticBytes int64 `json:"semantic_bytes"`
}

// metaCompression is the part of the METADATA section that Rates reads.
type metaCompression struct {
	Compression *struct {
		Layers []struct {
			Layer         uint8 `json:"layer"`
			Blocks        int   `json:"blocks"`
			ProtobufBytes int64 `json:"protobuf_bytes"`
			PixelRefBytes int64 `json:"pixel_ref_bytes"`
		} `json:"layers"`
	} `json:"compression"`
}

// Rates builds the rate table of a file, decoding each layer set once to time it.
func Rates(rd *container.Reader) (*RateTable, error) {
	rt := &RateTable{}
	perLayer := map[index.Layer]*LayerRate{}
	var order []index.Layer
	for _, e := range rd.Sections {
		switch e.Type {
		case container.SectionSemantic:
			l := index.Layer(e.Layer)
			lr := perLayer[l]
			if lr == nil {
				lr = &LayerRate{Layer: index.LayerName(l)}
				perLayer[l] = lr
				order = append(order, l)
			}
			lr.Segments++
			lr.StoredBytes += int64(e.Length)
			rt.SemanticBytes += int64(e.Length)
		case container.SectionAIIndex:
			rt.IndexBytes += int64(e.Length)
			rt.SemanticBytes += int64(e.Length)
		case container.SectionPixel:
			rt.PixelBytes += int64(e.Length)
		}
	}
	if e, ok := rd.FindType(container.SectionMetadata); ok {
		if raw, err := rd.ReadSection(e); err == nil {
			var m metaCompression
			if json.Unmarshal(raw, &m) == nil && m.Compression != nil {
				for _, l := range m.Compression.Layers {
					if lr := perLayer[index.Layer(l.Layer)]; lr != nil {
						lr.Blocks, lr.ProtobufBytes, lr.PixelRefBytes = l.Blocks, l.ProtobufBytes, l.PixelRefBytes
						rt.GroundingBytes += l.PixelRefBytes
					}
				}
			}
		}
	}
	for _, l := range order {
		rt.PerLayer = append(rt.PerLayer, *perLayer[l])
	}

	var open []container.Layer
	var names []string
	var stored int64
	for _, l := range order {
		if l == index.LayerAll { // a mixed Phase 1/2 section cannot be opened by layer
			continue
		}
		open = append(open, container.Layer(l))
		names = append(names, index.LayerName(l))
		stored += perLayer[l].StoredBytes
		s, err := OpenSemantic(rd, open...)
		if err != nil {
			return nil, err
		}
		t0 := time.Now()
		if _, err := s.AllDocs(); err != nil {
			return nil, err
		}
		st := s.Stats()
		rt.Cumulative = append(rt.Cumulative, SetRate{
			Layers: append([]string(nil), names...), StoredBytes: stored, BytesRead: st.BytesRead,
			Segments: st.SegmentsLoaded, DecodeMS: float64(time.Since(t0)) / float64(time.Millisecond),
		})
	}
	return rt, nil
}
