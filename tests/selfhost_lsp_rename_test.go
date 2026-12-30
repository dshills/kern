package tests

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/lsp"
)

// A rename is a proposal. Check every range against the original documents,
// including uses that follow an earlier replacement of a different length.
func (c *nativeLSP) renameAt(at lsp.Location, name string, refuse bool, sites ...lsp.Location) {
	c.t.Helper()
	p := at.Range.Start
	c.write(lspFrame(fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"textDocument/rename","params":{"textDocument":{"uri":%q},"position":{"line":%d,"character":%d},"newName":%q}}`, at.URI, p.Line, p.Character, name)))
	if refuse {
		c.response("2", -32803, nil) // RequestFailed, with no partial edit
		return
	}
	var got lsp.WorkspaceEdit
	c.response("2", 0, &got)
	want := map[string][]lsp.TextEdit{}
	for _, site := range sites {
		want[site.URI] = append(want[site.URI], lsp.TextEdit{Range: site.Range, NewText: name})
	}
	if !reflect.DeepEqual(got.Changes, want) {
		c.t.Fatalf("rename at %+v to %q: got %+v, want %+v", at, name, got.Changes, want)
	}
}

func TestSelfhostLSPRename(t *testing.T) {
	const src = `module app
thread_local counter: u64 = 0u64
struct Point { X: u64; Y: u64 }
impl Point { func Read(view self) -> u64 { return self.X } }
struct Other { X: u64 }
impl Other { func Read(view self) -> u64 { return self.X } }
func main() -> i32 {
    p := Point { X: 3u64, Y: 2u64 }
    q := Other { X: 4u64 }
    print_str("🔥"); total := p.X + p.Read()
    if true { total := q.X; print_u64(total) }
    if true { inner := q.Read(); print_u64(total + inner) }
    print_u64(total + counter)
    xs := [1u64, 2u64]
    for i, value in xs { print_u64(u64(i) + value) }
    return 0i32
}
`
	dir := t.TempDir()
	uri := lsp.URIOf(filepath.Join(dir, "app.kern"))
	c := openNavigation(t, dir, uri, src)
	at := func(context, token string) lsp.Location {
		t.Helper()
		return navToken(t, uri, src, context, token)
	}
	x := at("p.X", "X")
	var prepared struct {
		Range       lsp.Range
		Placeholder string
	}
	c.navigate("prepareRename", x, false, &prepared)
	if prepared.Placeholder != "X" || prepared.Range != x.Range {
		t.Fatalf("prepareRename after UTF-16 surrogate pair: %+v, want X over %+v", prepared, x.Range)
	}
	prelude := at("print_u64(total)", "print_u64")
	c.navigate("prepareRename", prelude, false, nil)
	c.renameAt(prelude, "show", true)
	c.renameAt(x, "Width", false,
		at("struct Point { X", "X"), at("impl Point { func Read(view self) -> u64 { return self.X", "X"),
		at("Point { X: 3", "X"), x)
	c.renameAt(x, "Y", true)
	method := at("p.Read", "Read")
	c.renameAt(method, "Get", false, at("impl Point { func Read", "Read"), method)
	total := at("total := p", "total")
	c.renameAt(total, "total", false)
	for _, invalid := range []string{"", "_", "func", "0sum", "a.b", "bad name"} {
		c.renameAt(total, invalid, true)
	}
	// Both proposals type-check. One captures a renamed reference and the
	// other silently changes an unedited use of the thread-local counter.
	c.renameAt(total, "inner", true)
	c.renameAt(total, "counter", true)
	c.renameAt(total, "s", false, total, at("total + inner", "total"), at("total + counter", "total"))
	// The two loop variables share a syntax node, but are distinct targets.
	index, elem := at("for i,", "i"), at("value in", "value")
	c.renameAt(index, "position", false, index, at("u64(i)", "i"))
	c.renameAt(elem, "item", false, elem, at("+ value", "value"))
	c.stopNavigation()
}

func TestSelfhostLSPRenameWorkspace(t *testing.T) {
	const lib = `module lib
func Make(x: u64) -> u64 { return x + Helper() }
func Helper() -> u64 { return 1u64 }
`
	const app = `module main
import "lib"
func main() -> i32 {
    print_u64(lib.Make(1u64))
    return 0i32
}
`
	// This entry loads the library but has no main function.
	const service = "module service\nimport \"lib\"\nfunc run() -> u64 { return lib.Make(1u64) }\n"
	dir := t.TempDir()
	files := map[string]string{
		"kern.mod":           `{"entry":"service/run.kern"}`,
		"service/run.kern":   service,
		"lib/lib.kern":       lib,
		"a/main.kern":        app,
		"b/main.kern":        app,
		"c/main.kern":        "module main\nfunc Make() -> i32 { return 0i32 }\nfunc main() -> i32 { return Make() }\n",
		"d/main.kern":        "module main\nimport \"missing\"\nfunc main() -> i32 { return 0i32 }\n",
		"testdata/main.kern": app,
	}
	for path, src := range files {
		full := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	uri := func(path string) string { return lsp.URIOf(filepath.Join(dir, path)) }
	a, b, library := uri("a/main.kern"), uri("b/main.kern"), uri("lib/lib.kern")
	decl := navToken(t, library, lib, "func Make", "Make")
	first := navToken(t, a, app, "lib.Make", "Make")
	other := navToken(t, b, app, "lib.Make", "Make")
	manifest := navToken(t, uri("service/run.kern"), service, "lib.Make", "Make")
	open := func(doc, src string) *nativeLSP {
		t.Helper()
		c := startNativeLSP(t, dir)
		c.write(lspFrame(fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"rootUri":%q,"capabilities":{}}}`, lsp.URIOf(dir))))
		var init struct {
			Capabilities struct {
				RenameProvider struct{ PrepareProvider bool }
			}
		}
		c.response("1", 0, &init)
		if !init.Capabilities.RenameProvider.PrepareProvider {
			t.Fatal("missing renameProvider.prepareProvider")
		}
		c.write(lspFrame(`{"jsonrpc":"2.0","method":"initialized","params":{}}`),
			lspFrame(fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":%q,"version":1,"languageId":"kern","text":%q}}}`, doc, src)))
		if ds := c.publication(doc, 1); len(ds) != 0 {
			t.Fatal(ds)
		}
		return c
	}

	c := open(a, app)
	if ds := c.publication(library, 0); len(ds) != 0 {
		t.Fatal(ds)
	}
	c.renameAt(first, "Build", false, first, other, decl, manifest)
	changed := strings.Replace(app, "return 0i32", "print_str(\"🔥\"); print_u64(lib.Make(2u64))\n    return 0i32", 1)
	if ds := c.changeNavigation(a, changed); len(ds) != 0 {
		t.Fatal(ds)
	}
	if ds := c.publication(library, 0); len(ds) != 0 {
		t.Fatal(ds)
	}
	extra := navToken(t, a, changed, "lib.Make(2u64)", "Make")
	c.renameAt(extra, "Helper", true)
	c.renameAt(extra, "Build", false, first, extra, other, decl, manifest)
	c.stopNavigation()

	// Privatizing the function is valid in the library alone. An importer
	// would fail to resolve, so the workspace request must refuse all edits.
	c = open(library, lib)
	c.renameAt(decl, "make", true)
	c.renameAt(decl, "Build", false, first, other, decl, manifest)
	c.stopNavigation()
	c = openNavigation(t, dir, library, lib)
	c.renameAt(decl, "make", false, decl)
	c.stopNavigation()
	for path, src := range files {
		if got, err := os.ReadFile(filepath.Join(dir, path)); err != nil || string(got) != src {
			t.Fatalf("rename changed %s on disk: %q, %v", path, got, err)
		}
	}
}

func TestSelfhostLSPRenameAnnotations(t *testing.T) {
	const lib = `module lib
interface Shape { func Area(view self) -> u64 }
struct Sq { Side: u64 }
impl Shape for Sq { func Area(view self) -> u64 { return self.Side * self.Side } }
`
	const app = `module app
import "lib"
func measure[T: lib.Shape](x: view[T]) -> u64 { return x.Area() }
func keep(v: view[Vec[lib.Sq]]) -> lib.Sq { return lib.Sq { Side: u64(v.len()) } }
`
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "lib"), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "lib", "lib.kern")
	if err := os.WriteFile(path, []byte(lib), 0600); err != nil {
		t.Fatal(err)
	}
	uri := lsp.URIOf(filepath.Join(dir, "app.kern"))
	c := openNavigation(t, dir, uri, app)
	if ds := c.publication(lsp.URIOf(path), 0); len(ds) != 0 {
		t.Fatal(ds)
	}
	here := func(context, word string) lsp.Location { return navToken(t, uri, app, context, word) }
	there := func(context, word string) lsp.Location { return navToken(t, lsp.URIOf(path), lib, context, word) }
	bound := here("T: lib.Shape", "Shape")
	c.renameAt(bound, "Figure", false, bound, there("interface Shape", "Shape"), there("impl Shape", "Shape"))
	result := here("-> lib.Sq", "Sq")
	c.renameAt(result, "Square", false, here("Vec[lib.Sq]", "Sq"), result, here("return lib.Sq", "Sq"),
		there("struct Sq", "Sq"), there("for Sq", "Sq"))
	c.stopNavigation()
}

// The workspace folder takes priority over rootUri. Missing manifest entries
// count toward the discovery limit but have no loaded program to rename.
func TestSelfhostLSPRenameLimit(t *testing.T) {
	dir := t.TempDir()
	const lib = "module lib\nfunc Make() -> u64 { return 1u64 }\n"
	const app = "module app\nimport \"lib\"\nfunc main() -> i32 { return i32(lib.Make()) }\n"
	write := func(path, src string) string {
		t.Helper()
		full := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
		return lsp.URIOf(full)
	}
	uri := write("lib/lib.kern", lib)
	first := write("y/main.kern", app)
	write("z/main.kern", app)
	for _, sub := range []string{".git", ".claude", "testdata", "std"} {
		write(sub+"/main.kern", app)
	}
	entries := []string{"z/main.kern", "y/main.kern"}
	for i := range 199 {
		entries = append(entries, fmt.Sprintf("missing/%d.kern", i))
	}
	data, err := json.Marshal(map[string][]string{"entry": entries})
	if err != nil {
		t.Fatal(err)
	}
	write("kern.mod", string(data))
	c := startNativeLSP(t, dir)
	c.write(lspFrame(fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"rootUri":%q,"workspaceFolders":[{"uri":%q,"name":"test"}]}}`, lsp.URIOf(t.TempDir()), lsp.URIOf(dir))))
	var init map[string]any
	c.response("1", 0, &init)
	c.write(lspFrame(`{"jsonrpc":"2.0","method":"initialized","params":{}}`),
		lspFrame(fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":%q,"version":1,"languageId":"kern","text":%q}}}`, uri, lib)))
	if ds := c.publication(uri, 1); len(ds) != 0 {
		t.Fatal(ds)
	}
	c.write(lspFrame(fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"textDocument/rename","params":{"textDocument":{"uri":%q},"position":{"line":1,"character":6},"newName":"Build"}}`, uri)))
	m := c.read()
	var warning struct {
		Type    int
		Message string
	}
	if m.Method != "window/logMessage" || json.Unmarshal(m.Params, &warning) != nil || warning.Type != 2 || !strings.Contains(warning.Message, "201 programs") || !strings.Contains(warning.Message, "first 200") {
		t.Fatalf("expected a workspace limit warning, got %+v %s", m, m.Params)
	}
	var got lsp.WorkspaceEdit
	c.response("2", 0, &got)
	if len(got.Changes) != 2 || len(got.Changes[uri]) != 1 || len(got.Changes[first]) != 1 {
		t.Fatalf("wrong capped rename: %+v", got)
	}
	c.stopNavigation()
}
