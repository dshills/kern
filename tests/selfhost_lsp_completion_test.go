package tests

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/lsp"
)

func TestSelfhostLSPCompletion(t *testing.T) {
	const lib = `module lib
thread_local Hidden: u8 = 0u8
struct Point { X: u64; hidden: u64 }
impl Point {
    func Sum(view self) -> u64 { return self.X + self.hidden }
    func Origin() -> Point { return Point { X: 0u64, hidden: 0u64 } }
}
func Make() -> Point { return Point.Origin() }
func helper() {}
`
	src := `module app
import "lib"
import "std/map"
union Shape { Circle; Square }
interface Named {
    func hash(view self, seed: u64) -> u64
    func label(view self) -> u64
}
func read[T: map.Hashable + Named](x: view[T]) -> u64 { return x.label() }
struct Pair[T] { a: T }
impl Pair[T] {
    func code(view self) -> u64 where T: map.Hashable { return self.a.hash() }
}
func marker[T: Copy](x: T) -> T { return x }
func main() -> i32 {
    p := lib.Make()
    q := lib.Point.Origin()
    s := Shape.Square
    print_str("🔥"); total := p.Sum()
    print_u64(total.hash())
    xs := [1u64, 2u64]
    for outer in xs {
        for inner in xs { total = total + inner }
        total = total + outer
    }
    v := Vec[u64].new(); v.push(1u64)
    with borrowed := v.get(0usize) { total = total + borrowed }
    o := Some(4u64)
    match o {
        Some(bound) => { total = total + bound }
        None => {}
    }
    print_u64(total)
    later := 1u64
    return 0i32
}
`
	dir := t.TempDir()
	path := filepath.Join(dir, "lib", "lib.kern")
	if err := os.Mkdir(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(lib), 0600); err != nil {
		t.Fatal(err)
	}
	uri := lsp.URIOf(filepath.Join(dir, "app.kern"))
	c := startNativeLSP(t, dir)
	c.write(lspFrame(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`))
	var init struct {
		Capabilities struct {
			CompletionProvider struct{ TriggerCharacters []string }
		}
	}
	c.response("1", 0, &init)
	if got := init.Capabilities.CompletionProvider.TriggerCharacters; !slices.Equal(got, []string{"."}) {
		t.Errorf("completion triggers %q", got)
	}
	c.write(lspFrame(`{"jsonrpc":"2.0","method":"initialized","params":{}}`),
		lspFrame(fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":%q,"version":1,"languageId":"kern","text":%q}}}`, uri, src)))
	for _, doc := range []string{uri, lsp.URIOf(path)} {
		if ds := c.publication(doc, 0); len(ds) != 0 {
			t.Fatalf("unexpected diagnostics for %s: %+v", doc, ds)
		}
	}

	complete := func(marker string, only ...string) map[string]lsp.CompletionItem {
		t.Helper()
		left, right, ok := strings.Cut(marker, "|")
		if !ok || strings.Count(src, left+right) != 1 {
			t.Fatalf("ambiguous cursor marker %q", marker)
		}
		pos := lsp.ToPosition([]byte(src), strings.Index(src, left+right)+len(left), lsp.UTF16)
		var got lsp.CompletionList
		c.navigate("completion", lsp.Location{URI: uri, Range: lsp.Range{Start: pos}}, false, &got)
		if got.IsIncomplete || got.Items == nil {
			t.Fatalf("incomplete or null items at %q", marker)
		}
		items := map[string]lsp.CompletionItem{}
		var labels []string
		for i, it := range got.Items {
			if i > 0 {
				prev := got.Items[i-1]
				if prev.Label > it.Label || prev.Label == it.Label && prev.Kind >= it.Kind {
					t.Fatalf("unsorted or duplicate items at %q: %+v, %+v", marker, prev, it)
				}
			}
			items[it.Label] = it
			labels = append(labels, it.Label)
		}
		if only != nil && !slices.Equal(labels, only) {
			t.Errorf("completion at %q = %q, want %q", marker, labels, only)
		}
		return items
	}
	complete("p.S|um()", "Sum")
	complete("lib.Point.Or|igin", "Origin")
	complete("Shape.|Square", "Circle", "Square")
	complete("print_u64(to|tal)", "total")
	complete("print_u|64(total)", "print_u64")
	complete("total.|hash()", "eq", "hash")
	one := complete("self.a.|hash()", "eq", "hash")
	two := complete("x.|label()", "eq", "hash", "label")
	if one["hash"].Detail == "" || one["hash"].Detail != two["hash"].Detail {
		t.Errorf("first constraint should supply hash: %+v vs %+v", one, two)
	}
	complete("total + inn|er", "inner")
	complete("total + out|er", "out", "outer")
	if _, ok := complete("total + |outer")["inner"]; ok {
		t.Error("inner variable escaped its loop")
	}
	complete("total + bor|rowed", "borrowed")
	complete("total + bou|nd", "bound")
	scope := complete("|print_u64(total)")
	for name, kind := range map[string]int{"while": 14, "lib": 9, "main": 3, "Shape": 13, "total": 6} {
		if scope[name].Kind != kind {
			t.Errorf("%q = %+v, want kind %d", name, scope[name], kind)
		}
	}
	for _, name := range []string{"outer", "inner", "borrowed", "bound", "later"} {
		if _, ok := scope[name]; ok {
			t.Errorf("unexpected out-of-scope local %q", name)
		}
	}

	// Each dot must remain separate even after earlier synthetic names
	// shift the offset, and dots in comments, strings and ranges stay put.
	src = strings.Replace(src, "return x }", "return x.\n}", 1)
	src = strings.Replace(src, "    later :=", "    print_u64(to)\n    print_u\n    p.\n    lib. // .\n    r := 0usize..2usize\n    print_str(\"🔥.\"); p.\n    later :=", 1)
	c.changeNavigation(uri, src)
	c.publication(lsp.URIOf(path), 0)
	if got := complete("return x.|\n}"); len(got) != 0 {
		t.Errorf("marker-only constraint offered members: %+v", got)
	}
	complete("print_u64(to|)", "total")
	complete("print_u|\n", "print_u64")
	first := complete("p.|\n    lib.", "Sum", "X")
	exports := complete("lib.| //")
	if exports["Make"].Kind != 3 || exports["Point"].Kind != 22 || exports["Hidden"].Kind != 0 || exports["helper"].Kind != 0 || exports["X"].Kind != 0 {
		t.Errorf("unexpected module exports: %+v", exports)
	}
	last := complete("🔥.\"); p.|", "Sum", "X")
	if first["X"].Kind != 5 || first["X"].Detail != "u64" || first["Sum"].Kind != 2 || first["X"] != last["X"] {
		t.Errorf("member details: %+v vs %+v", first, last)
	}
	var empty lsp.CompletionList
	c.navigate("completion", lsp.Location{URI: "untitled:1"}, false, &empty)
	if empty.Items == nil || len(empty.Items) != 0 {
		t.Errorf("non-Kern document: %+v", empty)
	}
	c.stopNavigation()
}

// The helpers std/sync keeps to itself (spec/types.md §1) are not offered.
func TestSelfhostLSPCompletionSyncInternals(t *testing.T) {
	const src = `module app
import "std/sync"
func f(ch: view[sync.Channel[u64]], lock: view[sync.RwLock[u64]]) {
    ch.close()
    with r := lock.read() { print_u64(r) }
}
`
	dir := t.TempDir()
	uri := lsp.URIOf(filepath.Join(dir, "app.kern"))
	c := openNavigation(t, dir, uri, src)
	for _, tc := range []struct {
		text, end string
		want, not []string
	}{
		{"ch.close", "close", []string{"send", "recv", "close"}, []string{"put", "pop", "acquire", "unlock", "room"}},
		{"lock.read", "read", []string{"read", "write"}, []string{"read_unlock", "write_unlock", "changed", "sleep"}},
	} {
		var list lsp.CompletionList
		c.navigate("completion", navToken(t, uri, src, tc.text, tc.end), false, &list)
		var got []string
		for _, item := range list.Items {
			got = append(got, item.Label)
		}
		for _, name := range tc.want {
			if !slices.Contains(got, name) {
				t.Errorf("%s: missing %s in %q", tc.text, name, got)
			}
		}
		for _, name := range tc.not {
			if slices.Contains(got, name) {
				t.Errorf("%s: %s should not be offered", tc.text, name)
			}
		}
	}
	c.stopNavigation()
}

func TestSelfhostLSPCompletionRechecksImports(t *testing.T) {
	const lib = `module lib
struct Pair { Left: u64 }
struct Item { Code: u64 }
func Make() -> Pair { return Pair { Left: 1u64 } }
func Next() -> Item { return Item { Code: 2u64 } }
`
	const app = `module app
import "lib"
func main() -> i32 {
    p := lib.Make()
    print_u64(p.Left)
    return 0i32
}
`
	dir := t.TempDir()
	path := filepath.Join(dir, "lib", "lib.kern")
	if err := os.Mkdir(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	writeLib := func(text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeLib(lib)
	uri, imported := lsp.URIOf(filepath.Join(dir, "app.kern")), lsp.URIOf(path)
	c := openNavigation(t, dir, uri, app)
	c.publication(imported, 0)

	// First request after opening the document, before any navigation.
	src := strings.Replace(app, "p.Left", "p.", 1)
	if ds := c.changeNavigation(uri, src); len(ds) == 0 {
		t.Fatal("unfinished selector should have a diagnostic")
	}
	c.publication(imported, 0)
	check := func(want ...string) {
		t.Helper()
		cursor := navToken(t, uri, src, "p.)", ")")
		var list lsp.CompletionList
		c.navigate("completion", cursor, false, &list)
		var got []string
		for _, item := range list.Items {
			got = append(got, item.Label)
		}
		if list.Items == nil || !slices.Equal(got, want) {
			t.Fatalf("completion got %+v, want %q", list, want)
		}
	}
	check("Left")
	// Same request and offsets. Only the on-disk dependency changes.
	writeLib(strings.ReplaceAll(lib, "Left", "Size"))
	check("Size")
	writeLib("module lib\nstruct Pair {\n")
	check()
	writeLib(lib)
	check("Left")

	change := func(version int, text string) []lsp.Diagnostic {
		t.Helper()
		c.write(lspFrame(fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":%q,"version":%d},"contentChanges":[{"text":%q}]}}`, uri, version, text)))
		return c.publication(uri, version)
	}
	src = strings.Replace(src, "lib.Make()", "lib.Next()", 1)
	if ds := change(3, src); len(ds) == 0 {
		t.Fatal("lost diagnostic after receiver change")
	}
	check("Code")
	if ds := change(4, app); len(ds) != 0 {
		t.Fatalf("diagnostics after repair %+v", ds)
	}
	c.publication(imported, 0)
	var got lsp.Location
	c.navigate("definition", navToken(t, uri, app, "lib.Make", "Make"), false, &got)
	if want := navToken(t, imported, lib, "func Make", "Make"); got != want {
		t.Errorf("definition after repair %+v, want %+v", got, want)
	}
	c.stopNavigation()
}
