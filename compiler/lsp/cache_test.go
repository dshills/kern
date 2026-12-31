package lsp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/incremental"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
	"github.com/dshills/kern/compiler/target"
)

// Only kern.mod changes. The editor accepts a source module without Wasm
// exports and must use its target for diagnostics and ownership hover.
func TestManifestWordWidth(t *testing.T) {
	const src = ownProgram + "const large: usize = 4294967296usize\n"
	for _, mode := range []string{"cached", "fallback"} {
		t.Run(mode, func(t *testing.T) {
			dir := writeTree(t, map[string]string{"app.kern": src, "blocker": "file"})
			uri := URIOf(filepath.Join(dir, "app.kern"))
			stats := &statLog{got: map[string][]incremental.Stats{}}
			opts := Options{CacheStats: stats.add}
			if mode == "fallback" {
				opts.CacheDir = filepath.Join(dir, "blocker", "sub")
			}
			c := start(t, opts)
			c.initialize(nil, true)
			defer c.stop()
			for i, arch := range []string{"wasm64", target.Wasm64, "wasm32", target.Wasm32, "wasm64"} {
				writeTarget(t, dir, arch)
				if i == 0 {
					c.open(uri, src)
				} else {
					c.change(uri, i+1, src)
				}
				p := c.publication(uri)
				narrow := target.Canonical(arch) == target.Wasm32
				want := ""
				if narrow {
					want = "TYPE_MISMATCH"
				}
				if got := codesOf(p.Diagnostics); got != want {
					t.Fatalf("%s: got %v, want %q", arch, p.Diagnostics, want)
				}
				if mode == "cached" {
					st, count := stats.last(uri)
					// The canonical spelling must reuse the successful alias
					// check. The first narrow check must miss that entry.
					if count != i+1 || (i == 1 && st.Hits != 1) || (i == 2 && st.Hits != 0) {
						t.Fatalf("%s: check %d, stats %+v", arch, count, st)
					}
				}
				h, err := c.hoverAt(uri, at(src, "v.push", 0, 0))
				if err != nil || h == nil || strings.Contains(h.Contents.Value, "state: owned") != !narrow {
					t.Fatalf("%s: hover %+v, err %+v", arch, h, err)
				}
			}
		})
	}
}

func writeTarget(t *testing.T, dir, arch string) {
	t.Helper()
	src := `{"entry":"app.kern","target":"` + arch + `"}`
	if err := os.WriteFile(filepath.Join(dir, "kern.mod"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestNavigationManifestTarget(t *testing.T) {
	dir := writeTree(t, map[string]string{"app.kern": ownProgram})
	s, d := benchServer(benchDoc{path: filepath.Join(dir, "app.kern"), text: []byte(ownProgram)}, Options{})
	var prev *navIndex
	for _, arch := range []string{"wasm32", target.Wasm32, "wasm64"} {
		writeTarget(t, dir, arch)
		idx, _, ok := s.navTarget(d.uri, at(ownProgram, "v.push", 0, 0))
		if !ok || s.rcache[0].prog.Target != target.Canonical(arch) {
			t.Fatalf("%s: navigation resolved the wrong target", arch)
		}
		if prev != nil && (prev == idx) != (arch == target.Wasm32) {
			t.Fatalf("%s: unexpected navigation cache reuse", arch)
		}
		prev = idx
	}
}

// TestResolveCache verifies that consecutive interactive requests on an
// unchanged program reuse one resolution, and that editing the open
// document or an imported file on disk invalidates the cache immediately.
func TestResolveCache(t *testing.T) {
	libText := "module lib\nfunc Double(x: u64) -> u64 { return x * 2u64 }\n"
	appText := "module app\nimport \"lib\"\nfunc main() -> i32 {\n    val := lib.Double(21u64)\n    if val == 0u64 { return 1i32 }\n    return 0i32\n}\n"
	dir := writeTree(t, map[string]string{
		"kern.mod":     `{"entry": "app.kern"}`,
		"lib/lib.kern": libText,
		"app.kern":     appText,
	})
	appPath := filepath.Join(dir, "app.kern")
	libPath := filepath.Join(dir, "lib", "lib.kern")
	uri := URIOf(appPath)

	resolves := 0
	c := start(t, Options{
		Resolve: func(fs []*source.File) *resolve.Program {
			resolves++
			return resolve.Resolve(fs)
		},
	})
	c.initialize(nil, true)
	c.open(uri, appText)

	valPos := Position{Line: 3, Character: 5}
	var h Hover
	if e := c.call("textDocument/hover", map[string]any{"textDocument": map[string]any{"uri": uri}, "position": valPos}, &h); e != nil {
		t.Fatalf("hover 1: %+v", e)
	}
	var syms []DocumentSymbol
	if e := c.call("textDocument/documentSymbol", map[string]any{"textDocument": map[string]any{"uri": uri}}, &syms); e != nil || len(syms) == 0 {
		t.Fatalf("documentSymbol: %+v (%d)", e, len(syms))
	}
	var loc Location
	if e := c.call("textDocument/definition", map[string]any{"textDocument": map[string]any{"uri": uri}, "position": Position{Line: 3, Character: 16}}, &loc); e != nil || loc.URI == "" {
		t.Fatalf("definition: %+v %+v", e, loc)
	}
	var refs []Location
	if e := c.call("textDocument/references", map[string]any{"textDocument": map[string]any{"uri": uri}, "position": valPos, "context": map[string]any{"includeDeclaration": true}}, &refs); e != nil || len(refs) < 2 {
		t.Fatalf("references: %+v %+v", e, refs)
	}
	var comp CompletionList
	if e := c.call("textDocument/completion", map[string]any{"textDocument": map[string]any{"uri": uri}, "position": Position{Line: 3, Character: 17}}, &comp); e != nil || len(comp.Items) == 0 {
		t.Fatalf("completion: %+v %+v", e, comp)
	}
	if resolves != 1 {
		t.Fatalf("five unchanged requests resolved %d times, want 1", resolves)
	}

	// editing the open document invalidates the cache
	edited := strings.Replace(appText, "21u64", "22u64", 1)
	c.notify("textDocument/didChange", map[string]any{
		"textDocument":   map[string]any{"uri": uri, "version": 2},
		"contentChanges": []any{map[string]any{"text": edited}},
	})
	if e := c.call("textDocument/hover", map[string]any{"textDocument": map[string]any{"uri": uri}, "position": valPos}, &h); e != nil {
		t.Fatalf("hover after edit: %+v", e)
	}
	if resolves != 2 {
		t.Fatalf("after didChange resolves=%d, want 2", resolves)
	}

	// modifying an imported file on disk invalidates the cache too
	updatedLib := strings.Replace(libText, "Double", "Triple", 1)
	if err := os.WriteFile(libPath, []byte(updatedLib), 0o644); err != nil {
		t.Fatal(err)
	}
	if e := c.call("textDocument/hover", map[string]any{"textDocument": map[string]any{"uri": uri}, "position": valPos}, &h); e != nil {
		t.Fatalf("hover after disk edit: %+v", e)
	}
	if resolves != 3 {
		t.Fatalf("after imported file edit on disk resolves=%d, want 3", resolves)
	}
	if s := c.stop(); s != 0 {
		t.Errorf("status %d", s)
	}
}
