package main

import (
	"bytes"
	"encoding/json"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"virex/tests/fixture"
)

var (
	dir   string
	once  sync.Once
	files fixture.Files
)

func TestMain(m *testing.M) {
	var err error
	if dir, err = os.MkdirTemp("", "virex-query-test-"); err != nil {
		panic(err)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func virex(t *testing.T) string {
	t.Helper()
	once.Do(func() { files = fixture.Build(t, dir, 3) })
	if files.Compact == "" {
		t.Skip("fixture could not be built")
	}
	return files.Compact
}

// query runs the command and returns stdout, stderr and the exit code.
func query(args ...string) (string, string, int) {
	var out, errb bytes.Buffer
	code := run(args, &out, &errb)
	return out.String(), errb.String(), code
}

func queryJSON(t *testing.T, args ...string) any {
	t.Helper()
	out, errs, code := query(args...)
	if code != 0 {
		t.Fatalf("%v: exit %d: %s", args, code, errs)
	}
	var v any
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("%v: not JSON: %v: %s", args, err, out)
	}
	return v
}

func TestCommands(t *testing.T) {
	f := virex(t)
	if info := queryJSON(t, f, "info").(map[string]any); info["has_ai_index"] != true {
		t.Fatalf("info: %v", info)
	}
	if at := queryJSON(t, f, "at", "-t", "8.5").(map[string]any); len(at["entities"].([]any)) == 0 {
		t.Fatalf("at: %v", at)
	}
	if txt := queryJSON(t, f, "text", "-t", "4").([]any); len(txt) != 1 {
		t.Fatalf("text: %v", txt)
	}
	if o := queryJSON(t, f, "objects", "-t", "8.5").([]any); len(o) == 0 {
		t.Fatalf("objects: %v", o)
	}
	if ev := queryJSON(t, f, "events", "-start", "0", "-end", "14").([]any); len(ev) < 3 {
		t.Fatalf("events: %v", ev)
	}
	if tl := queryJSON(t, f, "timeline").(map[string]any); len(tl["entities"].([]any)) == 0 {
		t.Fatalf("timeline: %v", tl)
	}
	if rt := queryJSON(t, f, "rates").(map[string]any); len(rt["cumulative"].([]any)) < 3 {
		t.Fatalf("rates: %v", rt)
	}
	// Flags may come before or after the positional words.
	hits := queryJSON(t, f, "search", "fake", "-limit", "2").([]any)
	if len(hits) == 0 || len(queryJSON(t, f, "search", "-limit", "2", "fake").([]any)) != len(hits) {
		t.Fatalf("search: %v", hits)
	}
}

func TestFrameAndEvidenceWriteFiles(t *testing.T) {
	f := virex(t)
	out := filepath.Join(t.TempDir(), "f.jpg")
	queryJSON(t, f, "frame", "-t", "5", "-o", out)
	if b, err := os.ReadFile(out); err != nil {
		t.Fatal(err)
	} else if _, err := jpeg.Decode(bytes.NewReader(b)); err != nil {
		t.Fatalf("frame file is not a JPEG: %v", err)
	}

	hit := queryJSON(t, f, "search", "fake").([]any)[0].(map[string]any)["block"].(string)
	frame, crop := filepath.Join(t.TempDir(), "e.jpg"), filepath.Join(t.TempDir(), "c.jpg")
	queryJSON(t, f, "evidence", hit, "-frame", frame, "-crop", crop)
	fi, err1 := os.Stat(frame)
	ci, err2 := os.Stat(crop)
	if err1 != nil || err2 != nil || ci.Size() >= fi.Size() {
		t.Fatalf("evidence files: %v %v", err1, err2)
	}
}

func TestLayersAndStats(t *testing.T) {
	f := virex(t)
	if txt := queryJSON(t, f, "text", "-t", "4", "-layers", "L0,L1").([]any); len(txt) != 0 {
		t.Fatalf("text with L2 closed: %v", txt)
	}
	_, errs, code := query(f, "events", "-start", "11", "-end", "12", "-stats")
	if code != 0 || !strings.Contains(errs, "read 1 segments") {
		t.Fatalf("stats: %d %q", code, errs)
	}
}

func TestUsageErrors(t *testing.T) {
	f := virex(t)
	for _, args := range [][]string{
		{}, {f}, {f, "nonsense"}, {f, "frame", "-t", "1"}, {f, "frame", "-o", "x.jpg"}, {f, "at"}, {f, "events", "-start", "1"},
		{f, "entity"}, {f, "entity", "abc"}, {f, "search"}, {f, "evidence"}, {f, "at", "-t", "1", "-layers", "L7"},
	} {
		if _, _, code := query(args...); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
	for _, args := range [][]string{
		{filepath.Join(dir, "missing.virex"), "info"}, {f, "entity", "99999"}, {f, "evidence", "L1.99.event.0"},
	} {
		if _, _, code := query(args...); code != 1 {
			t.Errorf("%v: exit %d, want 1", args, code)
		}
	}
	if _, _, code := query(filepath.Join(dir, "missing.virex"), "info"); code != 1 {
		t.Error("missing file must exit 1")
	}
}
