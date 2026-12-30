package project

import (
	"bytes"
	"os"
	"reflect"

	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/parser"
	"github.com/dshills/kern/compiler/source"
)

// Watcher discovers the current project on demand. The zero value is ready
// for use. Calls are sequential and returned snapshots must be treated as
// read-only. The cache keeps only the current discovery plus a reusable
// scratch buffer sized for the largest file seen.
type Watcher struct {
	last snapshot
	buf  bytes.Buffer
}

// Tokens returns the read-only token cache for the most recent poll.
func (w *Watcher) Tokens() parser.TokenCache { return w.last.tokens }

type snapshot struct {
	tokens        parser.TokenCache
	cwd           string
	result        Result
	files         map[string]*source.File
	pros          map[*source.File]prologueCache
	manifestPath  string
	manifestBytes []byte
	manifestDiags []diag.Diagnostic
}

// Poll returns the same project as LoadTests. The first call reports a
// change, as do changes in project root, manifest bytes, discovered file
// names or contents, and discovery errors (including recovery).
func (w *Watcher) Poll(cwd string, named []string) (Result, bool) {
	return w.poll(cwd, named, true)
}

// PollBuild is Poll for production sources, following Load instead of LoadTests.
func (w *Watcher) PollBuild(cwd string, named []string) (Result, bool) {
	return w.poll(cwd, named, false)
}

func (w *Watcher) poll(cwd string, named []string, tests bool) (Result, bool) {
	// Repeat normal discovery, including directory listings and failed
	// imports. A previously irrelevant file can join the project just by
	// changing its module header.
	next := snapshot{
		tokens: make(parser.TokenCache),
		cwd:    cwd,
		files:  make(map[string]*source.File),
		pros:   make(map[*source.File]prologueCache),
	}
	next.result = load(cwd, named, loader{
		Options: Options{Discover: true, Tests: tests},
		pros:    next.pros,
		watch:   w,
		next:    &next,
	})
	prev := &w.last
	changed := prev.files == nil || cwd != prev.cwd ||
		!bytes.Equal(prev.manifestBytes, next.manifestBytes) ||
		!reflect.DeepEqual(prev.result, next.result)
	w.last = next
	return next.result, changed
}

// readWatched compares actual contents so edits survive coarse timestamps,
// restored mtimes and atomic replacements. ParsePrologue lexes the entire
// file, so reuse both the immutable source and its prologue on a match.
func (o loader) readWatched(cwd, name string) (*source.File, error) {
	f, err := os.Open(onDisk(cwd, name))
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	buf := &o.watch.buf
	buf.Reset()
	if _, err := buf.ReadFrom(f); err != nil {
		return nil, err
	}
	prev := &o.watch.last
	src := prev.files[name]
	if src == nil || !bytes.Equal(src.Bytes, buf.Bytes()) {
		src = &source.File{Name: name, Bytes: bytes.Clone(buf.Bytes())}
	} else if pro, ok := prev.pros[src]; ok {
		o.pros[src] = pro
		if lex, ok := prev.tokens[src]; ok {
			o.next.tokens[src] = lex
		}
	}
	o.next.files[name] = src
	return src, nil
}

func (o loader) parseWatchedManifest(path string, b []byte) (*Manifest, []diag.Diagnostic) {
	prev := &o.watch.last
	o.next.manifestPath = path
	o.next.manifestBytes = b
	if path == prev.manifestPath && bytes.Equal(b, prev.manifestBytes) {
		o.next.manifestDiags = prev.manifestDiags
		return prev.result.Manifest, prev.manifestDiags
	}
	m, ds := ParseManifest(path, b)
	o.next.manifestDiags = ds
	return m, ds
}
