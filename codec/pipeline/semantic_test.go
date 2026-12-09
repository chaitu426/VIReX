package pipeline_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"virex/codec/container"
	"virex/codec/decoder"
	"virex/codec/pipeline"
	"virex/cost"
	"virex/semantic/mltest"
	"virex/svir/schema"
)

func makeClip(t *testing.T, dir string) string { return mltest.MakeClip(t, dir) }

func readBack(t *testing.T, virex string) (*schema.SVIRDocument, pipeline.Metadata, *container.Reader) {
	t.Helper()
	f, err := os.Open(virex)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	st, _ := f.Stat()
	rd, err := container.NewReader(f, st.Size())
	if err != nil {
		t.Fatal(err)
	}
	if err := rd.VerifyAll(); err != nil {
		t.Fatal(err)
	}
	doc, err := decoder.ReadSVIR(rd)
	if err != nil {
		t.Fatal(err)
	}
	me, _ := rd.FindType(container.SectionMetadata)
	mb, _ := rd.ReadSection(me)
	var meta pipeline.Metadata
	if err := json.Unmarshal(mb, &meta); err != nil {
		t.Fatal(err)
	}
	return doc, meta, rd
}

func mlConfig(addr string) pipeline.Config {
	cfg := pipeline.DefaultConfig()
	cfg.Semantic = pipeline.SemanticML
	cfg.Sampler.MaxGapSeconds = 1
	cfg.ML.DetectAddr, cfg.ML.OCRAddr = addr, addr
	cfg.ML.BackoffMS = 5
	cfg.ML.ConnectTimeoutSeconds = 2
	return cfg
}

func TestEncodeWithML(t *testing.T) {
	dir := t.TempDir()
	clip := makeClip(t, dir)
	srv := mltest.Start(t)
	out := filepath.Join(dir, "clip.virex")
	var costBuf strings.Builder
	rep, err := pipeline.Encode(context.Background(), clip, out, mlConfig(srv.Addr), cost.New(&costBuf, "test"))
	if err != nil {
		t.Fatal(err)
	}
	if rep.Semantic == nil || rep.Sampled < 10 {
		t.Fatalf("report: %+v", rep)
	}
	for _, w := range rep.Warnings {
		t.Logf("warning: %s", w)
	}

	doc, meta, _ := readBack(t, out)
	if err := schema.Validate(doc, true); err != nil {
		t.Fatal(err)
	}

	// A person in the clip is ONE entity with a lifetime, not one detection per frame.
	var people, phones int
	var person *schema.Entity
	for _, e := range doc.Entities {
		switch e.Type {
		case "person":
			people++
			person = e
		case "cell phone":
			phones++
		}
	}
	if people != 1 || phones != 1 {
		t.Fatalf("entities: %d people, %d phones: %+v", people, phones, doc.Entities)
	}
	first, last := float64(person.FirstSeen), float64(person.LastSeen)
	scale := float64(rep.Timescale)
	if first/scale < 2.5 || first/scale > 3.6 || last/scale < 9 || last/scale > 10.2 {
		t.Fatalf("person lifetime %.2fs..%.2fs, want about 3..10", first/scale, last/scale)
	}
	if n := len(doc.Objects); n > 40 {
		t.Fatalf("%d object blocks: tracking did not collapse detections", n)
	}

	types := map[string]int{}
	for _, e := range doc.Events {
		types[e.Type]++
	}
	for _, want := range []string{"person_entered", "scene_changed", "text_appeared"} {
		if types[want] == 0 {
			t.Errorf("missing %s; events: %v", want, types)
		}
	}
	if len(types) < 3 {
		t.Fatalf("event types: %v", types)
	}
	var holding bool
	for _, r := range doc.Relations {
		if r.Relation == "holding" {
			holding = true
		}
	}
	if !holding {
		t.Errorf("no holding relation: %+v", doc.Relations)
	}
	if len(doc.Texts) == 0 || doc.Texts[0].Content != "FAKE TEXT" {
		t.Fatalf("texts: %+v", doc.Texts)
	}

	// Every block has a layer (C3) and a pixel_ref (C4): Validate enforces it; check the
	// frame ids point at sampled frames.
	sampled := map[int64]bool{}
	for _, s := range meta.Samples {
		sampled[int64(s.FrameID)] = true
	}
	for _, e := range doc.Entities {
		if e.PixelRef.FrameId == nil || !sampled[*e.PixelRef.FrameId] {
			t.Fatalf("entity %d pixel_ref frame %v is not a sampled frame", e.Id, e.PixelRef.FrameId)
		}
	}

	// Metadata names the models, and the cost log has one record per ML call (C1).
	if len(meta.Models) != 2 || meta.Models[0].Role != "detector" || meta.Models[0].Name != "fake-detector" {
		t.Fatalf("models: %+v", meta.Models)
	}
	if meta.Semantic == nil || meta.Semantic.DetectCalls != rep.Sampled {
		t.Fatalf("semantic meta: %+v (sampled %d)", meta.Semantic, rep.Sampled)
	}
	var detect, ocrCalls, reused int
	for _, line := range strings.Split(strings.TrimSpace(costBuf.String()), "\n") {
		var r cost.Record
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatal(err)
		}
		switch {
		case r.Stage == "ml_detect" && r.ModelCalls == 1 && r.Model != "":
			detect++
		case r.Stage == "ml_ocr" && r.ModelCalls == 1:
			ocrCalls++
		case r.Stage == "ml_ocr" && r.ModelCalls == 0:
			reused++
		}
	}
	if detect != rep.Sampled || ocrCalls+reused != rep.Sampled {
		t.Fatalf("cost log: %d detect, %d ocr, %d reused records for %d sampled frames", detect, ocrCalls, reused, rep.Sampled)
	}
	if int64(srv.DetectCalls.Load()) != int64(detect) || int(srv.ReadCalls.Load()) != ocrCalls {
		t.Fatalf("server saw %d detect / %d read calls", srv.DetectCalls.Load(), srv.ReadCalls.Load())
	}
	if reused == 0 {
		t.Errorf("a static slide for 8 s should have reused OCR at least once")
	}
}

func TestEncodeWithMLSplitLayers(t *testing.T) {
	dir := t.TempDir()
	clip := makeClip(t, dir)
	srv := mltest.Start(t)
	cfg := mlConfig(srv.Addr)
	out := filepath.Join(dir, "split.virex")
	if _, err := pipeline.Encode(context.Background(), clip, out, cfg, nil); err != nil {
		t.Fatal(err)
	}
	f, _ := os.Open(out)
	defer f.Close()
	st, _ := f.Stat()
	rd, err := container.NewReader(f, st.Size())
	if err != nil {
		t.Fatal(err)
	}
	sem, err := decoder.OpenSemantic(rd)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(sem.Layers()); n < 3 {
		t.Fatalf("%d layers stored, want L0, L1 and L2", n)
	}
	docs, err := sem.AllDocs()
	if err != nil {
		t.Fatal(err)
	}
	var parts []*schema.SVIRDocument
	for _, d := range docs {
		parts = append(parts, d.Doc)
	}
	if err := schema.Validate(schema.Merge(parts...), true); err != nil {
		t.Fatalf("merged layers: %v", err)
	}
}

func TestEncodeFailsFastWhenMLIsDown(t *testing.T) {
	dir := t.TempDir()
	clip := makeClip(t, dir)
	cfg := mlConfig("127.0.0.1:1")
	cfg.ML.ConnectTimeoutSeconds = 1
	start := time.Now()
	out := filepath.Join(dir, "x.virex")
	_, err := pipeline.Encode(context.Background(), clip, out, cfg, nil)
	if err == nil {
		t.Fatal("want an error")
	}
	if time.Since(start) > 15*time.Second {
		t.Fatalf("took %v to notice the container is down", time.Since(start))
	}
	if !strings.Contains(err.Error(), "unreachable") && !strings.Contains(err.Error(), "not ready") {
		t.Fatalf("unhelpful error: %v", err)
	}
	if _, statErr := os.Stat(out); statErr == nil {
		t.Fatal("a failed encode left an output file")
	}
}

func TestEncodeWaitsForModelToLoad(t *testing.T) {
	dir := t.TempDir()
	clip := makeClip(t, dir)
	srv := mltest.Start(t)
	srv.SetReady(false)
	go func() { time.Sleep(1500 * time.Millisecond); srv.SetReady(true) }()
	out := filepath.Join(dir, "late.virex")
	if _, err := pipeline.Encode(context.Background(), clip, out, mlConfig(srv.Addr), nil); err != nil {
		t.Fatal(err)
	}
}

func TestMLRejectsSkipSampling(t *testing.T) {
	dir := t.TempDir()
	clip := makeClip(t, dir)
	cfg := mlConfig("127.0.0.1:1")
	cfg.SkipSampling = true
	if _, err := pipeline.Encode(context.Background(), clip, filepath.Join(dir, "x.virex"), cfg, nil); err == nil {
		t.Fatal("want error")
	}
}

func TestSparseSamplingWarns(t *testing.T) {
	dir := t.TempDir()
	clip := makeClip(t, dir)
	srv := mltest.Start(t)
	cfg := mlConfig(srv.Addr)
	cfg.Sampler.MaxGapSeconds = 10
	rep, err := pipeline.Encode(context.Background(), clip, filepath.Join(dir, "w.virex"), cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	var warned bool
	for _, w := range rep.Warnings {
		if strings.Contains(w, "split into several entities") {
			warned = true
		}
	}
	if !warned {
		t.Fatalf("no sampling warning in %v", rep.Warnings)
	}
}
