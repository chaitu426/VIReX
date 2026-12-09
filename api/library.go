package api

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"virex/codec/container"
	"virex/codec/decoder"
	"virex/index"
)

// ErrNoVideo is returned for an id that names no video.
var ErrNoVideo = errors.New("api: no such video")

// Library is where the API finds videos. A video is a .virex file named by an id.
type Library interface {
	// List returns the ids of the available videos, sorted.
	List() ([]string, error)
	// Open returns the video with the given id, with only the given layers opened
	// (nil = all layers). The result may be shared between calls and must stay valid.
	Open(id string, layers []container.Layer) (*decoder.UnifiedVideo, error)
}

var validID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// DirLibrary serves every *.virex file in a directory; the id is the file name without
// the extension. Files are opened on first use and stay open until Close.
type DirLibrary struct {
	dir string

	mu    sync.Mutex
	files map[string]*openFile
}

type openFile struct {
	f      *os.File
	rd     *container.Reader
	videos map[string]*decoder.UnifiedVideo // by layer set
}

// NewDirLibrary serves the .virex files in dir.
func NewDirLibrary(dir string) *DirLibrary {
	return &DirLibrary{dir: dir, files: map[string]*openFile{}}
}

// List implements Library.
func (l *DirLibrary) List() ([]string, error) {
	ents, err := os.ReadDir(l.dir)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, e := range ents {
		if name, ok := strings.CutSuffix(e.Name(), ".virex"); ok && !e.IsDir() && validID.MatchString(name) {
			ids = append(ids, name)
		}
	}
	sort.Strings(ids)
	return ids, nil
}

// Open implements Library.
func (l *DirLibrary) Open(id string, layers []container.Layer) (*decoder.UnifiedVideo, error) {
	if !validID.MatchString(id) { // also rules out path separators and ".."
		return nil, fmt.Errorf("%w: %q", ErrNoVideo, id)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	of := l.files[id]
	if of == nil {
		path := filepath.Join(l.dir, id+".virex")
		f, err := os.Open(path)
		if err != nil {
			if os.IsNotExist(err) {
				return nil, fmt.Errorf("%w: %q", ErrNoVideo, id)
			}
			return nil, err
		}
		st, err := f.Stat()
		if err != nil {
			f.Close()
			return nil, err
		}
		rd, err := container.NewReader(f, st.Size())
		if err != nil {
			f.Close()
			return nil, fmt.Errorf("%s: %w", id, err)
		}
		of = &openFile{f: f, rd: rd, videos: map[string]*decoder.UnifiedVideo{}}
		l.files[id] = of
	}
	key := layerKey(layers)
	if v := of.videos[key]; v != nil {
		return v, nil
	}
	v, err := decoder.Open(of.rd, layers...)
	if err != nil {
		return nil, err
	}
	of.videos[key] = v
	return v, nil
}

// Close closes every open file.
func (l *DirLibrary) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	var first error
	for id, of := range l.files {
		if err := of.f.Close(); err != nil && first == nil {
			first = err
		}
		delete(l.files, id)
	}
	return first
}

func layerKey(layers []container.Layer) string {
	ls := append([]container.Layer(nil), layers...)
	sort.Slice(ls, func(i, j int) bool { return ls[i] < ls[j] })
	var sb strings.Builder
	for _, x := range ls {
		sb.WriteString(index.LayerName(index.Layer(x)))
		sb.WriteByte(',')
	}
	return sb.String()
}
