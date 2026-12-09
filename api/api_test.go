package api_test

import (
	"bytes"
	"encoding/json"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"virex/api"
	"virex/tests/fixture"
)

var (
	dir     string
	once    sync.Once
	built   fixture.Files
	library *api.DirLibrary
)

func TestMain(m *testing.M) {
	var err error
	if dir, err = os.MkdirTemp("", "virex-api-test-"); err != nil {
		panic(err)
	}
	code := m.Run()
	if library != nil {
		library.Close()
	}
	os.RemoveAll(dir)
	os.Exit(code)
}

// server serves the fixture as video "compact", plus the Phase 2 encoding as "legacy".
func server(t *testing.T) *httptest.Server {
	t.Helper()
	once.Do(func() {
		built = fixture.Build(t, dir, 3)
		os.Rename(built.Compact, filepath.Join(dir, "compact.virex"))
		os.Rename(built.Protobuf, filepath.Join(dir, "legacy.virex"))
		os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("not a video"), 0o644)
		os.WriteFile(filepath.Join(dir, "broken.virex"), []byte("this is not a virex file"), 0o644)
		library = api.NewDirLibrary(dir)
	})
	if library == nil {
		t.Skip("fixture could not be built")
	}
	var logs []string
	s := httptest.NewServer(api.New(library, api.WithLogger(func(f string, a ...any) { logs = append(logs, f) })).Handler())
	t.Cleanup(s.Close)
	return s
}

func get(t *testing.T, s *httptest.Server, path string) (int, http.Header, []byte) {
	t.Helper()
	resp, err := http.Get(s.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, b
}

func getJSON(t *testing.T, s *httptest.Server, path string, want int) map[string]any {
	t.Helper()
	code, hdr, body := get(t, s, path)
	if code != want {
		t.Fatalf("GET %s: status %d, want %d: %s", path, code, want, body)
	}
	if !strings.HasPrefix(hdr.Get("Content-Type"), "application/json") {
		t.Fatalf("GET %s: content type %q", path, hdr.Get("Content-Type"))
	}
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("GET %s: not JSON: %v: %s", path, err, body)
	}
	return m
}

func list(m map[string]any, key string) []any {
	l, _ := m[key].([]any)
	return l
}

func TestListAndInfo(t *testing.T) {
	s := server(t)
	ids := list(getJSON(t, s, "/videos", 200), "videos")
	if len(ids) != 3 || ids[0] != "broken" || ids[1] != "compact" || ids[2] != "legacy" {
		t.Fatalf("videos: %v (notes.txt must not be listed)", ids)
	}
	info := getJSON(t, s, "/video/compact", 200)
	if info["has_pixels"] != true || info["has_ai_index"] != true || info["compact_semantics"] != true || info["duration"].(float64) < 13 {
		t.Fatalf("info: %v", info)
	}
	if legacy := getJSON(t, s, "/video/legacy", 200); legacy["compact_semantics"] != false || legacy["has_ai_index"] != false {
		t.Fatalf("legacy info: %v", legacy)
	}
	if h := getJSON(t, s, "/healthz", 200); h["status"] != "ok" {
		t.Fatal(h)
	}
}

func TestFrame(t *testing.T) {
	s := server(t)
	code, hdr, body := get(t, s, "/video/compact/frame?t=5.0")
	if code != 200 || hdr.Get("Content-Type") != "image/jpeg" || hdr.Get("X-Frame-Time") == "" {
		t.Fatalf("frame: %d %v", code, hdr)
	}
	img, err := jpeg.Decode(bytes.NewReader(body))
	if err != nil || img.Bounds().Dx() != 320 || img.Bounds().Dy() != 180 {
		t.Fatalf("frame is not a 320x180 JPEG: %v", err)
	}
}

func TestSemanticReads(t *testing.T) {
	s := server(t)
	at := getJSON(t, s, "/video/compact/at?t=8.5", 200)
	if len(list(at, "entities")) == 0 || len(list(at, "objects")) == 0 || at["scene"] == nil {
		t.Fatalf("at: %v", at)
	}
	if objs := list(getJSON(t, s, "/video/compact/objects?t=8.5", 200), "objects"); len(objs) == 0 {
		t.Fatal("no objects at 8.5")
	}
	txt := list(getJSON(t, s, "/video/compact/text?t=4", 200), "texts")
	if len(txt) != 1 || txt[0].(map[string]any)["content"] != "FAKE TEXT" {
		t.Fatalf("text: %v", txt)
	}
	if ev := list(getJSON(t, s, "/video/compact/events?start=0&end=14", 200), "events"); len(ev) < 3 {
		t.Fatalf("events: %v", ev)
	}
	tl := getJSON(t, s, "/video/compact/timeline", 200)
	if len(list(tl, "entities")) == 0 || len(list(tl, "scenes")) == 0 {
		t.Fatalf("timeline: %v", tl)
	}
	// The same questions on a Phase 2 file.
	if txt := list(getJSON(t, s, "/video/legacy/text?t=4", 200), "texts"); len(txt) != 1 {
		t.Fatalf("legacy text: %v", txt)
	}
}

func TestEntity(t *testing.T) {
	s := server(t)
	tl := getJSON(t, s, "/video/compact/timeline", 200)
	var pid float64 = -1
	for _, e := range list(tl, "entities") {
		if e.(map[string]any)["type"] == "person" {
			pid = e.(map[string]any)["id"].(float64)
		}
	}
	d := getJSON(t, s, "/video/compact/entities/"+itoa(pid), 200)
	if len(list(d, "objects")) < 2 {
		t.Fatalf("entity: %v", d)
	}
	getJSON(t, s, "/video/compact/entities/99999", 404)
	getJSON(t, s, "/video/compact/entities/abc", 400)
}

func itoa(f float64) string {
	return strings.TrimSuffix(strings.TrimSuffix(jsonNumber(f), ".0"), ".00")
}
func jsonNumber(f float64) string {
	b, _ := json.Marshal(f)
	return string(b)
}

func TestSearchAndEvidence(t *testing.T) {
	s := server(t)
	res := getJSON(t, s, "/video/compact/search?q="+url.QueryEscape("fake")+"&limit=3", 200)
	hits := list(res, "hits")
	if len(hits) == 0 {
		t.Fatalf("search: %v", res)
	}
	block := hits[0].(map[string]any)["block"].(string)

	ev := getJSON(t, s, "/video/compact/evidence/"+block, 200)
	if ev["kind"] != "text" || ev["pixel_ref"] == nil || ev["frame_url"] == nil || ev["crop_url"] == nil {
		t.Fatalf("evidence: %v", ev)
	}
	for _, part := range []string{"frame", "crop"} {
		code, hdr, body := get(t, s, "/video/compact/evidence/"+block+"/"+part)
		if code != 200 || hdr.Get("Content-Type") != "image/jpeg" {
			t.Fatalf("%s: %d %v", part, code, hdr)
		}
		if _, err := jpeg.Decode(bytes.NewReader(body)); err != nil {
			t.Fatalf("%s is not a JPEG: %v", part, err)
		}
	}
	code, _, _ := get(t, s, "/video/compact/evidence/"+block+"/thumbnail")
	if code != 404 {
		t.Fatalf("unknown part: %d", code)
	}
	getJSON(t, s, "/video/compact/evidence/not-a-block", 400)
	getJSON(t, s, "/video/compact/evidence/L1.99.event.0", 404)
	getJSON(t, s, "/video/compact/search?q=", 400)
	getJSON(t, s, "/video/compact/search?q=person&limit=0", 400)
	getJSON(t, s, "/video/compact/search?q=person&limit=100000", 400)
}

func TestLayerSelection(t *testing.T) {
	s := server(t)
	if txt := list(getJSON(t, s, "/video/compact/text?t=4&layers=L0,L1", 200), "texts"); len(txt) != 0 {
		t.Fatalf("text visible with L2 closed: %v", txt)
	}
	if txt := list(getJSON(t, s, "/video/compact/text?t=4&layers=L2", 200), "texts"); len(txt) != 1 {
		t.Fatalf("text with only L2 open: %v", txt)
	}
	info := getJSON(t, s, "/video/compact?layers=L0", 200)
	if l := list(info, "layers"); len(l) != 1 || l[0] != "L0" {
		t.Fatalf("layers: %v", l)
	}
	getJSON(t, s, "/video/compact/at?t=1&layers=L9", 400)
	getJSON(t, s, "/video/compact/at?t=1&layers=all", 400)
	// A search with layers returns links that keep the layer selection.
	hits := list(getJSON(t, s, "/video/compact/search?q=person&layers=L0,L1", 200), "hits")
	if len(hits) == 0 {
		t.Fatal("no hits")
	}
	ev := getJSON(t, s, "/video/compact/evidence/"+hits[0].(map[string]any)["block"].(string)+"?layers=L0,L1", 200)
	if u, _ := ev["frame_url"].(string); !strings.Contains(u, "layers=") {
		t.Fatalf("frame_url lost the layer selection: %v", ev["frame_url"])
	}
}

func TestBadRequests(t *testing.T) {
	s := server(t)
	for _, p := range []string{
		"/video/compact/frame", "/video/compact/frame?t=abc", "/video/compact/frame?t=-1", "/video/compact/frame?t=NaN", "/video/compact/frame?t=Inf",
		"/video/compact/at", "/video/compact/events?start=5&end=1", "/video/compact/events?start=1", "/video/compact/objects?t=",
	} {
		if m := getJSON(t, s, p, 400); m["error"] == nil {
			t.Fatalf("%s: no error message", p)
		}
	}
	// A time after the end is not an error: nothing is there.
	if m := getJSON(t, s, "/video/compact/at?t=9999", 200); len(list(m, "entities")) != 0 {
		t.Fatalf("entities after the end: %v", m)
	}
	getJSON(t, s, "/video/nope", 404)
	getJSON(t, s, "/video/nope/timeline", 404)
	if code, _, _ := get(t, s, "/video/compact/frame?t=1000"); code != 200 { // clamps to the last frame
		t.Fatalf("frame past the end: %d", code)
	}
}

func TestVideoIDsCannotEscapeTheDirectory(t *testing.T) {
	s := server(t)
	secret := filepath.Join(filepath.Dir(dir), "outside.virex")
	os.WriteFile(secret, []byte("x"), 0o644)
	defer os.Remove(secret)
	for _, id := range []string{"..%2Foutside", "%2e%2e%2foutside", "..", ".", "a%5Cb", "compact%00", "%2Fetc%2Fpasswd"} {
		if code, _, _ := get(t, s, "/video/"+id); code != 404 && code != 400 {
			t.Fatalf("id %q: status %d", id, code)
		}
	}
}

func TestBrokenFileIsNotAServerCrash(t *testing.T) {
	s := server(t)
	code, _, body := get(t, s, "/video/broken")
	if code != 500 || strings.Contains(string(body), dir) {
		t.Fatalf("broken file: %d %s (must be a clean 500 without the server path)", code, body)
	}
	getJSON(t, s, "/video/compact", 200) // and the server carries on
}

func TestQueryVideoIsAStub(t *testing.T) {
	s := server(t)
	if m := getJSON(t, s, "/video/compact/query?question=who", 501); !strings.Contains(m["error"].(string), "Phase 4") {
		t.Fatalf("query: %v", m)
	}
	resp, err := http.Post(s.URL+"/video/compact/query", "application/json", strings.NewReader(`{"question":"who"}`))
	if err != nil || resp.StatusCode != 501 {
		t.Fatalf("POST query: %v %v", err, resp)
	}
	resp.Body.Close()
	resp, _ = http.Post(s.URL+"/video/compact/timeline", "application/json", nil)
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST on a GET route: %d", resp.StatusCode)
	}
	resp.Body.Close()
}

// Every route the server registers is described in api/openapi.yaml, and the spec
// describes no route the server lacks.
func TestOpenAPIMatchesRoutes(t *testing.T) {
	s := server(t)
	code, hdr, body := get(t, s, "/openapi.yaml")
	if code != 200 || !strings.Contains(hdr.Get("Content-Type"), "yaml") {
		t.Fatalf("openapi: %d %v", code, hdr)
	}
	spec := string(body)
	paths := map[string]map[string]bool{} // path -> methods
	var cur string
	inPaths := false
	for _, line := range strings.Split(spec, "\n") {
		switch {
		case line == "paths:":
			inPaths = true
		case line == "components:":
			inPaths = false
		case inPaths && strings.HasPrefix(line, "  /"):
			cur = strings.TrimSuffix(strings.TrimSpace(line), ":")
			paths[cur] = map[string]bool{}
		case inPaths && (line == "    get:" || line == "    post:"):
			paths[cur][strings.ToUpper(strings.TrimSuffix(strings.TrimSpace(line), ":"))] = true
		}
	}
	registered := map[string]bool{}
	for _, r := range api.Routes {
		method, path, _ := strings.Cut(r, " ")
		registered[r] = true
		if !paths[path][method] {
			t.Errorf("route %q is not in openapi.yaml", r)
		}
	}
	for p, ms := range paths {
		for m := range ms {
			if !registered[m+" "+p] {
				t.Errorf("openapi.yaml describes %s %s, which the server does not serve", m, p)
			}
		}
	}
}
