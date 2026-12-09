// Package api serves the Semantic Video API over HTTP: the functions of
// decoder.UnifiedVideo (frames, objects, text, events, timeline, entities, keyword search,
// evidence) as JSON and JPEG endpoints. The contract is api/openapi.yaml, which the
// server also serves at /openapi.yaml.
//
// The package only translates HTTP to UnifiedVideo calls and back; it holds no video
// logic. Videos come from a Library, so the same handlers serve a directory today and an
// upload store later (Phase 4).
package api

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"virex/codec/container"
	"virex/codec/decoder"
	"virex/index"
)

//go:embed openapi.yaml
var openAPISpec []byte

// maxFrameJobs bounds concurrent ffmpeg decodes, so a burst of frame requests cannot
// start dozens of processes.
const maxFrameJobs = 4

// maxSearchLimit caps the number of search hits one request may ask for.
const maxSearchLimit = 200

// Server is the HTTP handler of the Semantic Video API.
type Server struct {
	lib    Library
	frames chan struct{}
	logf   func(format string, args ...any)
}

// Option configures a Server.
type Option func(*Server)

// WithLogger sends request errors to logf (default: the standard logger).
func WithLogger(logf func(format string, args ...any)) Option {
	return func(s *Server) { s.logf = logf }
}

// New returns a Server over lib.
func New(lib Library, opts ...Option) *Server {
	s := &Server{lib: lib, frames: make(chan struct{}, maxFrameJobs), logf: log.Printf}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Routes lists every route as "METHOD /pattern". The OpenAPI file must describe each one;
// a test checks that.
var Routes = []string{
	"GET /healthz",
	"GET /openapi.yaml",
	"GET /videos",
	"GET /video/{id}",
	"GET /video/{id}/frame",
	"GET /video/{id}/at",
	"GET /video/{id}/objects",
	"GET /video/{id}/text",
	"GET /video/{id}/events",
	"GET /video/{id}/timeline",
	"GET /video/{id}/entities/{eid}",
	"GET /video/{id}/search",
	"GET /video/{id}/evidence/{block}",
	"GET /video/{id}/evidence/{block}/{part}",
	"GET /video/{id}/query",
	"POST /video/{id}/query",
}

// Handler returns the routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	h := map[string]http.HandlerFunc{
		"GET /healthz":                            func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]string{"status": "ok"}) },
		"GET /openapi.yaml":                       s.openapi,
		"GET /videos":                             s.list,
		"GET /video/{id}":                         s.video(s.info),
		"GET /video/{id}/frame":                   s.video(s.frame),
		"GET /video/{id}/at":                      s.video(s.at),
		"GET /video/{id}/objects":                 s.video(s.objects),
		"GET /video/{id}/text":                    s.video(s.text),
		"GET /video/{id}/events":                  s.video(s.events),
		"GET /video/{id}/timeline":                s.video(s.timeline),
		"GET /video/{id}/entities/{eid}":          s.video(s.entity),
		"GET /video/{id}/search":                  s.video(s.search),
		"GET /video/{id}/evidence/{block}":        s.video(s.evidence),
		"GET /video/{id}/evidence/{block}/{part}": s.video(s.evidencePart),
		"GET /video/{id}/query":                   s.video(s.query),
		"POST /video/{id}/query":                  s.video(s.query),
	}
	for _, route := range Routes {
		fn, ok := h[route]
		if !ok {
			panic("api: no handler for " + route)
		}
		mux.HandleFunc(route, fn)
	}
	return s.recoverPanics(mux)
}

func (s *Server) recoverPanics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				s.logf("api: panic serving %s %s: %v", r.Method, r.URL.Path, v)
				writeError(w, http.StatusInternalServerError, "internal error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// ---- plumbing --------------------------------------------------------------------

type apiError struct {
	status int
	msg    string
}

func (e *apiError) Error() string { return e.msg }

func badRequest(format string, args ...any) error {
	return &apiError{http.StatusBadRequest, fmt.Sprintf(format, args...)}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not encode the response")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(append(b, '\n'))
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// fail maps an error to a status code and writes it.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	var ae *apiError
	switch {
	case errors.As(err, &ae):
		writeError(w, ae.status, ae.msg)
	case errors.Is(err, ErrNoVideo), errors.Is(err, decoder.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, context.Canceled):
		// the client went away; nothing to send
	default:
		s.logf("api: %s %s: %v", r.Method, r.URL.Path, err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

type videoHandler func(w http.ResponseWriter, r *http.Request, v *decoder.UnifiedVideo) error

// video opens the video named in the path (with the layers of ?layers=) and runs fn.
func (s *Server) video(fn videoHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		layers, err := parseLayers(r.URL.Query().Get("layers"))
		if err == nil {
			var v *decoder.UnifiedVideo
			if v, err = s.lib.Open(r.PathValue("id"), layers); err == nil {
				err = fn(w, r, v)
			}
		}
		if err != nil {
			s.fail(w, r, err)
		}
	}
}

// parseLayers reads "L0,L1" (empty = all layers). Unknown names are an error.
func parseLayers(s string) ([]container.Layer, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	var out []container.Layer
	for _, p := range strings.Split(s, ",") {
		l, ok := index.ParseLayer(p)
		if !ok || l == index.LayerAll {
			return nil, badRequest("layers: %q is not a layer (use L0, L1, L2 or L3, comma separated)", p)
		}
		out = append(out, container.Layer(l))
	}
	return out, nil
}

// floatParam reads a required, finite, non-negative number of seconds.
func floatParam(r *http.Request, name string) (float64, error) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return 0, badRequest("missing query parameter %q (seconds)", name)
	}
	f, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
		return 0, badRequest("%s: %q is not a valid time in seconds", name, raw)
	}
	return f, nil
}

// ---- handlers --------------------------------------------------------------------

func (s *Server) openapi(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/yaml")
	w.Write(openAPISpec)
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	ids, err := s.lib.List()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if ids == nil {
		ids = []string{}
	}
	writeJSON(w, 200, map[string]any{"videos": ids})
}

func (s *Server) info(w http.ResponseWriter, r *http.Request, v *decoder.UnifiedVideo) error {
	writeJSON(w, 200, v.Info())
	return nil
}

// frame answers GET /video/{id}/frame?t=: the JPEG shown at t.
func (s *Server) frame(w http.ResponseWriter, r *http.Request, v *decoder.UnifiedVideo) error {
	t, err := floatParam(r, "t")
	if err != nil {
		return err
	}
	release, err := s.acquireFrameSlot(r.Context())
	if err != nil {
		return err
	}
	defer release()
	f, err := v.GetFrame(r.Context(), t)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("X-Frame-Time", strconv.FormatFloat(f.Time, 'f', 6, 64))
	w.Write(f.JPEG)
	return nil
}

func (s *Server) acquireFrameSlot(ctx context.Context) (func(), error) {
	select {
	case s.frames <- struct{}{}:
		return func() { <-s.frames }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *Server) at(w http.ResponseWriter, r *http.Request, v *decoder.UnifiedVideo) error {
	t, err := floatParam(r, "t")
	if err != nil {
		return err
	}
	snap, err := v.At(t)
	if err != nil {
		return err
	}
	writeJSON(w, 200, snap)
	return nil
}

func (s *Server) objects(w http.ResponseWriter, r *http.Request, v *decoder.UnifiedVideo) error {
	t, err := floatParam(r, "t")
	if err != nil {
		return err
	}
	out, err := v.GetObjects(t)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"t": t, "objects": out})
	return nil
}

func (s *Server) text(w http.ResponseWriter, r *http.Request, v *decoder.UnifiedVideo) error {
	t, err := floatParam(r, "t")
	if err != nil {
		return err
	}
	out, err := v.GetText(t)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"t": t, "texts": out})
	return nil
}

func (s *Server) events(w http.ResponseWriter, r *http.Request, v *decoder.UnifiedVideo) error {
	start, err := floatParam(r, "start")
	if err != nil {
		return err
	}
	end, err := floatParam(r, "end")
	if err != nil {
		return err
	}
	if end < start {
		return badRequest("end (%v) is before start (%v)", end, start)
	}
	out, err := v.GetEvents(start, end)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"start": start, "end": end, "events": out})
	return nil
}

func (s *Server) timeline(w http.ResponseWriter, r *http.Request, v *decoder.UnifiedVideo) error {
	tl, err := v.GetTimeline()
	if err != nil {
		return err
	}
	writeJSON(w, 200, tl)
	return nil
}

func (s *Server) entity(w http.ResponseWriter, r *http.Request, v *decoder.UnifiedVideo) error {
	id, err := strconv.ParseUint(r.PathValue("eid"), 10, 64)
	if err != nil {
		return badRequest("entity id %q is not a number", r.PathValue("eid"))
	}
	d, err := v.GetEntity(id)
	if err != nil {
		return err
	}
	writeJSON(w, 200, d)
	return nil
}

func (s *Server) search(w http.ResponseWriter, r *http.Request, v *decoder.UnifiedVideo) error {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		return badRequest("missing query parameter \"q\"")
	}
	limit := 20
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxSearchLimit {
			return badRequest("limit must be a number from 1 to %d", maxSearchLimit)
		}
		limit = n
	}
	hits, err := v.Search(q, limit)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"q": q, "hits": hits})
	return nil
}

// evidence answers GET /video/{id}/evidence/{block}: the block, its pixel_ref and where
// to fetch the frame and the crop.
func (s *Server) evidence(w http.ResponseWriter, r *http.Request, v *decoder.UnifiedVideo) error {
	release, err := s.acquireFrameSlot(r.Context())
	if err != nil {
		return err
	}
	defer release()
	ev, err := v.GetEvidence(r.Context(), r.PathValue("block"), false)
	if err != nil {
		return s.evidenceError(err)
	}
	base := "/video/" + r.PathValue("id") + "/evidence/" + ev.Block
	suffix := ""
	if l := r.URL.Query().Get("layers"); l != "" {
		suffix = "?layers=" + url.QueryEscape(l)
	}
	resp := map[string]any{
		"block": ev.Block, "kind": ev.Kind, "layer": ev.Layer, "data": ev.Data,
		"pixel_ref": ev.Ref, "frame_time": ev.FrameTime,
	}
	if len(ev.Frame) > 0 {
		resp["frame_url"] = base + "/frame" + suffix
		if ev.Ref != nil && ev.Ref.Box != nil {
			resp["crop_url"] = base + "/crop" + suffix
		}
	}
	writeJSON(w, 200, resp)
	return nil
}

// evidencePart serves the picture: part is "frame" (the whole frame) or "crop" (the region).
func (s *Server) evidencePart(w http.ResponseWriter, r *http.Request, v *decoder.UnifiedVideo) error {
	part := r.PathValue("part")
	if part != "frame" && part != "crop" {
		return &apiError{http.StatusNotFound, "unknown evidence part " + part + " (use frame or crop)"}
	}
	release, err := s.acquireFrameSlot(r.Context())
	if err != nil {
		return err
	}
	defer release()
	ev, err := v.GetEvidence(r.Context(), r.PathValue("block"), part == "crop")
	if err != nil {
		return s.evidenceError(err)
	}
	pic := ev.Frame
	if part == "crop" {
		pic = ev.Crop
	}
	if len(pic) == 0 {
		return &apiError{http.StatusNotFound, "this block has no " + part}
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("X-Frame-Time", strconv.FormatFloat(ev.FrameTime, 'f', 6, 64))
	w.Write(pic)
	return nil
}

// evidenceError turns "not a block id" into 400 and leaves the rest alone.
func (s *Server) evidenceError(err error) error {
	if errors.Is(err, decoder.ErrNotFound) {
		return err
	}
	if strings.Contains(err.Error(), "is not a block id") {
		return badRequest("%v", err)
	}
	return err
}

// query is the Phase 4 entry point (QueryVideo). It exists now so clients can code
// against the final route.
func (s *Server) query(w http.ResponseWriter, r *http.Request, v *decoder.UnifiedVideo) error {
	writeJSON(w, http.StatusNotImplemented, map[string]string{
		"error": "QueryVideo (answering a question in natural language) arrives in Phase 4; use /search for keyword search",
	})
	return nil
}
