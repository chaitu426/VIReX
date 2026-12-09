// Package fixture encodes the synthetic 14 s clip of semantic/mltest through the real
// pipeline and the fake ML server, so decoder and API tests have a real .virex file with
// real (if simple) semantics: a red "person" walking in at t=3 and standing from t=7 to
// t=10, a blue "phone" at t=5..9, green "text" at t=0..8, the background turning grey at
// t=7. It needs ffmpeg and skips the test when it is missing.
package fixture

import (
	"context"
	"path/filepath"
	"testing"

	"virex/codec/pipeline"
	"virex/semantic/mltest"
)

// Files are the two encodings of the same clip.
type Files struct {
	Compact  string // Phase 3 format: compact segments and an AI index
	Protobuf string // Phase 1/2 format: one Protobuf document
}

// Build encodes the clip into dir, with segSeconds-long semantic segments (small values
// give many segments, so range queries have something to skip). The first test to call
// it owns the fake ML server's lifetime, so call Build only from a sync.Once.
func Build(t *testing.T, dir string, segSeconds float64) Files {
	t.Helper()
	clip := mltest.MakeClip(t, dir) // skips the test if ffmpeg is missing
	srv := mltest.Start(t)

	cfg := pipeline.DefaultConfig()
	cfg.Semantic = pipeline.SemanticML
	cfg.Sampler.MaxGapSeconds = 1
	cfg.ML.DetectAddr, cfg.ML.OCRAddr = srv.Addr, srv.Addr
	cfg.ML.BackoffMS = 5
	cfg.ML.ConnectTimeoutSeconds = 2
	cfg.SegmentSeconds = segSeconds

	var f Files
	f.Compact = filepath.Join(dir, "compact.virex")
	if _, err := pipeline.Encode(context.Background(), clip, f.Compact, cfg, nil); err != nil {
		t.Fatal(err)
	}
	cfg.SemanticFormat = pipeline.FormatProtobuf
	f.Protobuf = filepath.Join(dir, "protobuf.virex")
	if _, err := pipeline.Encode(context.Background(), clip, f.Protobuf, cfg, nil); err != nil {
		t.Fatal(err)
	}
	return f
}
