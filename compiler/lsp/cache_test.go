package lsp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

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
