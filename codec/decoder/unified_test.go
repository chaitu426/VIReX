package decoder_test

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"os"
	"sort"
	"sync"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"virex/codec/container"
	"virex/codec/decoder"
	"virex/svir/schema"
	"virex/temporal/compression"
	"virex/tests/fixture"
)

// The fixture is the 14 s synthetic clip of semantic/mltest (a red "person" walking in at
// t=3 and standing from t=7 to t=10, a blue "phone" at t=5..9, green "text" at t=0..8,
// the background turning grey at t=7), encoded through the fake ML server.

var (
	fixDir   string
	fixOnce  sync.Once
	fixFiles fixture.Files
)

func TestMain(m *testing.M) {
	var err error
	if fixDir, err = os.MkdirTemp("", "virex-decoder-test-"); err != nil {
		panic(err)
	}
	code := m.Run()
	os.RemoveAll(fixDir)
	os.Exit(code)
}

func encodeFixture(t *testing.T) (compact, protobuf string) {
	t.Helper()
	fixOnce.Do(func() { fixFiles = fixture.Build(t, fixDir, 3) })
	if fixFiles.Compact == "" {
		t.Skip("fixture could not be built")
	}
	return fixFiles.Compact, fixFiles.Protobuf
}

type countingReaderAt struct {
	r *os.File
	n int64
}

func (c *countingReaderAt) ReadAt(p []byte, off int64) (int, error) {
	n, err := c.r.ReadAt(p, off)
	c.n += int64(n)
	return n, err
}

func open(t *testing.T, path string) (*container.Reader, *countingReaderAt) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	st, _ := f.Stat()
	c := &countingReaderAt{r: f}
	rd, err := container.NewReader(c, st.Size())
	if err != nil {
		t.Fatal(err)
	}
	return rd, c
}

func video(t *testing.T, path string, layers ...container.Layer) (*decoder.UnifiedVideo, *countingReaderAt) {
	t.Helper()
	rd, c := open(t, path)
	v, err := decoder.Open(rd, layers...)
	if err != nil {
		t.Fatal(err)
	}
	return v, c
}

// canonical lists every block of a document as sorted JSON strings, per kind, so two
// documents can be compared regardless of block order.
func canonical(d *schema.SVIRDocument) map[string][]string {
	out := map[string][]string{}
	add := func(kind string, m proto.Message) {
		b, _ := protojson.MarshalOptions{UseProtoNames: true}.Marshal(m)
		out[kind] = append(out[kind], string(b))
	}
	for _, b := range d.Entities {
		add("entity", b)
	}
	for _, b := range d.Objects {
		add("object", b)
	}
	for _, b := range d.Texts {
		add("text", b)
	}
	for _, b := range d.Actions {
		add("action", b)
	}
	for _, b := range d.Events {
		add("event", b)
	}
	for _, b := range d.Relations {
		add("relation", b)
	}
	for _, b := range d.Scenes {
		add("scene", b)
	}
	for _, b := range d.Temporals {
		add("temporal", b)
	}
	for _, b := range d.Attributes {
		add("attribute", b)
	}
	for k := range out {
		sort.Strings(out[k])
	}
	return out
}

func TestCompactFileHoldsTheSameSemanticsAsProtobuf(t *testing.T) {
	compact, protobuf := encodeFixture(t)
	rdC, _ := open(t, compact)
	rdP, _ := open(t, protobuf)
	if err := rdC.VerifyAll(); err != nil {
		t.Fatal(err)
	}
	if _, ok := rdC.FindType(container.SectionAIIndex); !ok {
		t.Fatal("compact file has no AI_INDEX section")
	}
	if _, ok := rdP.FindType(container.SectionAIIndex); ok {
		t.Fatal("protobuf file should have no AI_INDEX section")
	}
	docC, err := decoder.ReadSVIR(rdC)
	if err != nil {
		t.Fatal(err)
	}
	docP, err := decoder.ReadSVIR(rdP)
	if err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate(docC, true); err != nil {
		t.Fatalf("decoded compact document is invalid: %v", err)
	}
	want, got := canonical(compression.Quantize(docP)), canonical(docC)
	for kind := range want {
		if len(want[kind]) == 0 {
			continue
		}
		if len(got[kind]) != len(want[kind]) {
			t.Fatalf("%s: %d blocks, want %d", kind, len(got[kind]), len(want[kind]))
		}
		for i := range want[kind] {
			if got[kind][i] != want[kind][i] {
				t.Fatalf("%s #%d differs\n got: %s\nwant: %s", kind, i, got[kind][i], want[kind][i])
			}
		}
	}
	for _, kind := range []string{"entity", "object", "text", "event"} {
		if len(want[kind]) == 0 {
			t.Fatalf("fixture has no %s blocks; the comparison proves nothing", kind)
		}
	}
	// Segmented per layer, and smaller than the Protobuf stream it replaces.
	var segs, cBytes, pBytes int
	layers := map[container.Layer]int{}
	for _, e := range rdC.Sections {
		if e.Type == container.SectionSemantic {
			segs++
			cBytes += int(e.Length)
			layers[e.Layer]++
			if e.Flags&container.FlagCompact == 0 {
				t.Fatal("semantic section without the compact flag")
			}
		}
	}
	for _, e := range rdP.Sections {
		if e.Type == container.SectionSemantic {
			pBytes += int(e.Length)
		}
	}
	t.Logf("semantic section: protobuf %d B, compact %d B in %d segments (+ index); layers %v", pBytes, cBytes, segs, layers)
	if layers[container.LayerEntity] < 2 || layers[container.LayerEvent] < 1 || layers[container.LayerText] < 1 {
		t.Fatalf("expected several segments per layer, got %v", layers)
	}
	if cBytes >= pBytes {
		t.Fatalf("compact (%d B) is not smaller than protobuf (%d B)", cBytes, pBytes)
	}
}

func TestSemanticsAtATime(t *testing.T) {
	compact, _ := encodeFixture(t)
	v, _ := video(t, compact)

	at := func(sec float64) *decoder.Snapshot {
		s, err := v.At(sec)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	hasEntity := func(s *decoder.Snapshot, typ string) bool {
		for _, e := range s.Entities {
			if e.Type == typ {
				return true
			}
		}
		return false
	}
	s := at(8.5) // person standing, phone held, grey background, text gone at t=8
	if !hasEntity(s, "person") {
		t.Fatalf("no person at 8.5 s: %+v", s.Entities)
	}
	var person *decoder.Object
	for i, o := range s.Objects {
		if o.Class == "person" {
			person = &s.Objects[i]
		}
	}
	if person == nil || person.Box == nil {
		t.Fatalf("no person object at 8.5 s: %+v", s.Objects)
	}
	// The box where the person stands: x=120 of 320, y=50 of 180, 40x80.
	if d := person.Box.X - 120.0/320; d > 0.03 || d < -0.03 {
		t.Fatalf("person box x=%.3f, want about %.3f", person.Box.X, 120.0/320)
	}
	if person.T > 8.5 {
		t.Fatalf("object from the future: t=%.2f", person.T)
	}
	if s.Scene == nil {
		t.Fatal("no scene at 8.5 s")
	}

	if txt, _ := v.GetText(4); len(txt) != 1 || txt[0].Content != "FAKE TEXT" {
		t.Fatalf("text at 4 s: %+v", txt)
	}
	if txt, _ := v.GetText(11); len(txt) != 0 {
		t.Fatalf("text at 11 s (it left at 8): %+v", txt)
	}
	if hasEntity(at(12), "person") {
		t.Fatal("person still alive at 12 s")
	}
	if objs, _ := v.GetObjects(1); len(objs) != 0 {
		t.Fatalf("objects at 1 s: %+v", objs)
	}

	ev, err := v.GetEvents(0, 14)
	if err != nil || len(ev) < 3 {
		t.Fatalf("events: %v %v", ev, err)
	}
	for i := 1; i < len(ev); i++ {
		if ev[i].Start < ev[i-1].Start {
			t.Fatal("events are not in time order")
		}
	}
	if _, err := v.GetEvents(5, 4); err == nil {
		t.Fatal("reversed range accepted")
	}
	if _, err := v.At(-1); err == nil {
		t.Fatal("negative time accepted")
	}
}

func TestTimeRangeQueryDoesNotReadTheWholeStream(t *testing.T) {
	compact, _ := encodeFixture(t)
	rd, _ := open(t, compact)
	var total int64
	nSeg := 0
	for _, e := range rd.Sections {
		if e.Type == container.SectionSemantic {
			total += int64(e.Length)
			nSeg++
		}
	}
	v, err := decoder.Open(rd)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.GetEvents(11, 12); err != nil {
		t.Fatal(err)
	}
	st := v.Stats()
	t.Logf("GetEvents(11,12): %d of %d segments, %d of %d semantic bytes", st.SegmentsLoaded, nSeg, st.BytesRead, total)
	if st.SegmentsLoaded == 0 || st.SegmentsLoaded >= nSeg || st.BytesRead >= total {
		t.Fatalf("a 1 s query read %d of %d segments", st.SegmentsLoaded, nSeg)
	}
}

func TestLayerSelectiveOpen(t *testing.T) {
	compact, _ := encodeFixture(t)
	full, _ := video(t, compact)
	sub, _ := video(t, compact, container.LayerEntity, container.LayerEvent) // L0 + L1: no text

	if got := sub.Info().Layers; len(got) != 2 || got[0] != "L0" || got[1] != "L1" {
		t.Fatalf("layers: %v", got)
	}
	if s, err := sub.At(4); err != nil || len(s.Texts) != 0 || len(s.Entities) == 0 {
		t.Fatalf("L0+L1 view at 4 s: %v %+v", err, s)
	}
	if txt, _ := full.GetText(4); len(txt) != 1 {
		t.Fatal("the full view must see the text")
	}
	// A search for the text finds it with L2 open and not without.
	if h, _ := full.Search("fake", 5); len(h) == 0 || h[0].Kind != "text" {
		t.Fatalf("full search: %+v", h)
	}
	if h, _ := sub.Search("fake", 5); len(h) != 0 {
		t.Fatalf("L0+L1 search found text: %+v", h)
	}
	// Reading the whole of both: the subset reads fewer bytes.
	if _, err := full.GetTimeline(); err != nil {
		t.Fatal(err)
	}
	if _, err := sub.GetTimeline(); err != nil {
		t.Fatal(err)
	}
	if sub.Stats().BytesRead >= full.Stats().BytesRead {
		t.Fatalf("subset read %d B, full %d B", sub.Stats().BytesRead, full.Stats().BytesRead)
	}
	// Evidence for a block of a closed layer is refused.
	if _, err := sub.GetEvidence(context.Background(), "L2.0.text.0", false); err == nil {
		t.Fatal("evidence from a closed layer returned")
	}
}

func TestSearch(t *testing.T) {
	compact, _ := encodeFixture(t)
	v, _ := video(t, compact)
	h, err := v.Search("person entered", 10)
	if err != nil || len(h) == 0 {
		t.Fatalf("search: %v %v", h, err)
	}
	if h[0].Kind != "event" || h[0].Summary == "" || h[0].Ref == nil {
		t.Fatalf("top hit: %+v", h[0])
	}
	if h, _ := v.Search("the of", 5); len(h) != 0 {
		t.Fatalf("stopword query matched: %+v", h)
	}
}

func TestGetEntity(t *testing.T) {
	compact, _ := encodeFixture(t)
	v, _ := video(t, compact)
	tl, err := v.GetTimeline()
	if err != nil || len(tl.Entities) == 0 || len(tl.Events) == 0 || len(tl.Scenes) == 0 || tl.Texts == 0 {
		t.Fatalf("timeline: %v %+v", err, tl)
	}
	var pid uint64
	for _, e := range tl.Entities {
		if e.Type == "person" {
			pid = e.ID
		}
	}
	d, err := v.GetEntity(pid)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Objects) < 2 || len(d.Attributes) == 0 || len(d.Events) == 0 {
		t.Fatalf("person detail: %d objects, %d attributes, %d events", len(d.Objects), len(d.Attributes), len(d.Events))
	}
	if _, err := v.GetEntity(9999); err == nil {
		t.Fatal("unknown entity found")
	}
}

func decodeJPEG(t *testing.T, b []byte) image.Image {
	t.Helper()
	img, err := jpeg.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// lum is the luminance (0..255) of one pixel.
func lum(img image.Image, x, y int) float64 {
	r, g, b, _ := img.At(x, y).RGBA()
	return (0.299*float64(r) + 0.587*float64(g) + 0.114*float64(b)) / 256
}

func TestGetFrameIsAccurateAcrossGOPs(t *testing.T) {
	compact, _ := encodeFixture(t)
	v, _ := video(t, compact)
	ctx := context.Background()
	// The background (top-left corner) is white until t=7.0 and grey after it.
	for _, c := range []struct {
		t    float64
		grey bool
	}{{0, false}, {0.5, false}, {3.33, false}, {6.8, false}, {6.9, false}, {7.0, true}, {7.1, true}, {9.99, true}, {13.9, true}} {
		f, err := v.GetFrame(ctx, c.t)
		if err != nil {
			t.Fatalf("t=%v: %v", c.t, err)
		}
		if f.Time > c.t+1e-6 || c.t-f.Time > 0.11 {
			t.Fatalf("t=%v: frame shown at %v", c.t, f.Time)
		}
		l := lum(decodeJPEG(t, f.JPEG), 5, 5)
		if c.grey && (l < 100 || l > 160) || !c.grey && l < 230 {
			t.Fatalf("t=%v: corner luminance %.0f, want %s", c.t, l, map[bool]string{true: "grey", false: "white"}[c.grey])
		}
	}
}

func TestEvidenceShowsThePixelsAFactCameFrom(t *testing.T) {
	compact, _ := encodeFixture(t)
	v, _ := video(t, compact)
	ctx := context.Background()

	h, _ := v.Search("fake", 3)
	if len(h) == 0 {
		t.Fatal("no text hit")
	}
	ev, err := v.GetEvidence(ctx, h[0].Block, true)
	if err != nil {
		t.Fatal(err)
	}
	if ev.Kind != "text" || ev.Ref == nil || ev.Ref.Box == nil || len(ev.Frame) == 0 || len(ev.Crop) == 0 {
		t.Fatalf("evidence: %+v", ev)
	}
	// The region of a text block is the green rectangle of the clip.
	crop := decodeJPEG(t, ev.Crop)
	frame := decodeJPEG(t, ev.Frame)
	if crop.Bounds().Dx() >= frame.Bounds().Dx() {
		t.Fatal("the crop is not smaller than the frame")
	}
	r, g, b, _ := crop.At(crop.Bounds().Dx()/2, crop.Bounds().Dy()/2).RGBA()
	if !(g > r+0x2000 && g > b+0x2000) {
		t.Fatalf("centre of the text region is not green: %d %d %d", r>>8, g>>8, b>>8)
	}

	// A person's evidence is the red rectangle.
	tl, _ := v.GetTimeline()
	var person string
	for _, e := range tl.Entities {
		if e.Type == "person" {
			person = e.Block
		}
	}
	ev, err = v.GetEvidence(ctx, person, true)
	if err != nil {
		t.Fatal(err)
	}
	pc := decodeJPEG(t, ev.Crop)
	r, g, b, _ = pc.At(pc.Bounds().Dx()/2, pc.Bounds().Dy()/2).RGBA()
	if !(r > g+0x2000 && r > b+0x2000) {
		t.Fatalf("centre of the person region is not red: %d %d %d", r>>8, g>>8, b>>8)
	}

	for _, bad := range []string{"nonsense", "L1.99.event.0", "L1.0.event.9999"} {
		if _, err := v.GetEvidence(ctx, bad, false); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
}

func TestSyncUsesTheTimeOfTheFrameShown(t *testing.T) {
	compact, _ := encodeFixture(t)
	v, _ := video(t, compact)
	s, err := v.Sync(context.Background(), 5.04)
	if err != nil {
		t.Fatal(err)
	}
	if s.Snapshot.T != s.Frame.Time || len(s.Frame.JPEG) == 0 {
		t.Fatalf("frame at %v, semantics at %v", s.Frame.Time, s.Snapshot.T)
	}
}

func TestProtobufFilesStillWork(t *testing.T) {
	_, protobuf := encodeFixture(t)
	v, _ := video(t, protobuf)
	in := v.Info()
	if in.CompactSems || in.HasAIIndex || len(in.Layers) == 0 {
		t.Fatalf("info: %+v", in)
	}
	if txt, err := v.GetText(4); err != nil || len(txt) != 1 {
		t.Fatalf("text: %v %v", txt, err)
	}
	if h, err := v.Search("person", 5); err != nil || len(h) == 0 {
		t.Fatalf("search: %v %v", h, err)
	}
	if !v.Semantic().IndexBuiltInMemory() {
		t.Fatal("a file without an AI index should get one built in memory")
	}
	if _, err := v.GetEvidence(context.Background(), "all.0.entity.0", true); err != nil {
		t.Fatalf("evidence on a protobuf file: %v", err)
	}
	// A layer subset works on a mixed section too.
	sub, _ := video(t, protobuf, container.LayerEntity)
	if s, err := sub.At(4); err != nil || len(s.Texts) != 0 || len(s.Entities) == 0 {
		t.Fatalf("L0 view of a mixed section: %v %+v", err, s)
	}
}

func TestFileWithoutSemanticDataOrPixels(t *testing.T) {
	compact, _ := encodeFixture(t)
	v, _ := video(t, compact)
	if in := v.Info(); !in.HasPixels || in.Frames < 100 || in.Duration < 13 || !in.CompactSems || !in.HasAIIndex {
		t.Fatalf("info: %+v", in)
	}
}

func TestRateTable(t *testing.T) {
	compact, protobuf := encodeFixture(t)
	rd, _ := open(t, compact)
	rt, err := decoder.Rates(rd)
	if err != nil {
		t.Fatal(err)
	}
	if len(rt.PerLayer) < 3 || len(rt.Cumulative) != len(rt.PerLayer) || rt.IndexBytes == 0 || rt.GroundingBytes == 0 || rt.PixelBytes == 0 {
		t.Fatalf("rate table: %+v", rt)
	}
	var sum int64
	for _, l := range rt.PerLayer {
		sum += l.StoredBytes
		if l.ProtobufBytes == 0 || l.Blocks == 0 {
			t.Fatalf("layer %s lacks metadata figures: %+v", l.Layer, l)
		}
	}
	// Each step adds layers, so bytes grow; reading a set reads exactly its sections.
	for i, c := range rt.Cumulative {
		if i > 0 && c.StoredBytes <= rt.Cumulative[i-1].StoredBytes {
			t.Fatalf("cumulative sizes do not grow: %+v", rt.Cumulative)
		}
		if c.BytesRead != c.StoredBytes {
			t.Fatalf("set %v: stored %d but read %d", c.Layers, c.StoredBytes, c.BytesRead)
		}
	}
	if last := rt.Cumulative[len(rt.Cumulative)-1]; last.StoredBytes != sum || rt.SemanticBytes != sum+rt.IndexBytes {
		t.Fatalf("totals: %+v, per-layer sum %d", rt, sum)
	}
	t.Logf("%+v", rt.Cumulative)

	// A Phase 2 file has one mixed section: the table still builds.
	rdP, _ := open(t, protobuf)
	if rtp, err := decoder.Rates(rdP); err != nil || len(rtp.PerLayer) != 1 || rtp.PerLayer[0].Layer != "all" {
		t.Fatalf("protobuf rate table: %v %+v", err, rtp)
	}
}
