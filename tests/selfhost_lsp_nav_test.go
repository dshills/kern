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

func openNavigation(t *testing.T, dir, uri, src string) *nativeLSP {
	t.Helper()
	c := startNativeLSP(t, dir)
	c.write(lspFrame(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`))
	var init struct {
		Capabilities struct{ DefinitionProvider, ReferencesProvider, HoverProvider bool }
	}
	c.response("1", 0, &init)
	p := init.Capabilities
	if !p.DefinitionProvider || !p.ReferencesProvider || !p.HoverProvider {
		t.Errorf("missing navigation capabilities %+v", p)
	}
	c.write(lspFrame(`{"jsonrpc":"2.0","method":"initialized","params":{}}`),
		lspFrame(fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":%q,"version":1,"languageId":"kern","text":%q}}}`, uri, src)))
	if ds := c.publication(uri, 1); len(ds) != 0 {
		t.Fatalf("unexpected diagnostics %+v", ds)
	}
	return c
}

func (c *nativeLSP) stopNavigation() {
	c.t.Helper()
	c.write(lspFrame(`{"jsonrpc":"2.0","id":3,"method":"shutdown"}`))
	c.response("3", 0, nil)
	c.write(lspFrame(`{"jsonrpc":"2.0","method":"exit"}`))
	c.wait(0)
}

func (c *nativeLSP) changeNavigation(uri, src string) []lsp.Diagnostic {
	c.t.Helper()
	c.write(lspFrame(fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":%q,"version":2},"contentChanges":[{"text":%q}]}}`, uri, src)))
	return c.publication(uri, 2)
}

func (c *nativeLSP) navigate(method string, at lsp.Location, include bool, result any) {
	c.t.Helper()
	context := ""
	if method == "references" {
		context = fmt.Sprintf(`,"context":{"includeDeclaration":%t}`, include)
	}
	p := at.Range.Start
	c.write(lspFrame(fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"textDocument/%s","params":{"textDocument":{"uri":%q},"position":{"line":%d,"character":%d}%s}}`, method, at.URI, p.Line, p.Character, context)))
	c.response("2", 0, result)
}

// Identify a token by its unique surrounding text, including after unsaved edits.
func navToken(t *testing.T, uri, src, context, name string) lsp.Location {
	t.Helper()
	if strings.Count(src, context) != 1 || strings.Count(context, name) != 1 {
		t.Fatalf("ambiguous or missing %q in %q", name, context)
	}
	i := strings.Index(src, context) + strings.Index(context, name)
	return lsp.Location{URI: uri, Range: lsp.Range{
		Start: lsp.ToPosition([]byte(src), i, lsp.UTF16),
		End:   lsp.ToPosition([]byte(src), i+len(name), lsp.UTF16),
	}}
}

func TestSelfhostLSPNavigation(t *testing.T) {
	t.Run("bindingIdentity", checkNavigationBindings)
	lib := `module lib
const Limit: u64 = 10u64
struct Point { X: u64; Y: u64 }
impl Point {
    func Sum(view self) -> u64 { return self.X + self.Y }
}
func Make(x: u64) -> Point { return Point { X: x, Y: 2u64 } }
`
	app := `module app
import "lib"
func value(p: view[lib.Point]) -> u64 { return p.X }
func main() -> i32 {
    print_str("🔥"); p := lib.Make(3u64)
    total := p.Sum() + p.X + lib.Limit
    if true { total := 3u64; print_u64(total) }
    print_u64(total + value(p))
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
	uri, imported := lsp.URIOf(filepath.Join(dir, "app.kern")), lsp.URIOf(path)
	c := openNavigation(t, dir, uri, app)
	if ds := c.publication(imported, 0); len(ds) != 0 {
		t.Fatalf("library diagnostics %+v", ds)
	}
	appAt := func(context, name string) lsp.Location {
		t.Helper()
		return navToken(t, uri, app, context, name)
	}
	libAt := func(context, name string) lsp.Location {
		t.Helper()
		return navToken(t, imported, lib, context, name)
	}
	definition := func(at, want lsp.Location) {
		t.Helper()
		var got lsp.Location
		c.navigate("definition", at, false, &got)
		if got != want {
			t.Errorf("definition at %+v = %+v, want %+v", at, got, want)
		}
	}
	refs := func(at lsp.Location, include bool, want ...lsp.Location) {
		t.Helper()
		var got []lsp.Location
		c.navigate("references", at, include, &got)
		if got == nil || !slices.Equal(got, want) {
			t.Errorf("references at %+v (declaration %t) = %+v, want %+v", at, include, got, want)
		}
	}
	definition(appAt("p.Sum", "p"), appAt("p :=", "p"))
	definition(appAt("lib.Make", "Make"), libAt("func Make", "Make"))
	definition(appAt("lib.Limit", "Limit"), libAt("const Limit", "Limit"))
	method := appAt("p.Sum", "Sum")
	definition(method, libAt("func Sum", "Sum"))
	refs(method, true, method, libAt("func Sum", "Sum"))

	// The app sorts before the library, so the declaration falls between uses.
	field, first := appAt("+ p.X", "X"), appAt("return p.X", "X")
	decl, access, key := libAt("X: u64", "X"), libAt("self.X", "X"), libAt("X: x", "X")
	definition(field, decl)
	refs(field, true, first, field, decl, access, key)
	refs(field, false, first, field, access, key)
	typ := appAt("lib.Point", "Point")
	definition(typ, libAt("struct Point", "Point"))
	refs(typ, true, typ, libAt("struct Point", "Point"), libAt("impl Point", "Point"), libAt("-> Point", "Point"), libAt("return Point", "Point"))

	inner, outer := appAt("total)", "total"), appAt("total +", "total")
	definition(inner, appAt("total := 3", "total"))
	definition(outer, appAt("total := p", "total"))
	refs(appAt("total := p", "total"), true, appAt("total := p", "total"), outer)
	refs(inner, false, inner)
	prelude := appAt("print_u64(total)", "print_u64")
	c.navigate("definition", prelude, false, nil)
	refs(prelude, true)

	// Removing the inner binding makes its use refer to the outer declaration.
	app = strings.Replace(app, "total := 3u64; ", "", 1)
	if ds := c.changeNavigation(uri, app); len(ds) != 0 {
		t.Fatalf("edit diagnostics %+v", ds)
	}
	if ds := c.publication(imported, 0); len(ds) != 0 {
		t.Fatalf("library diagnostics %+v", ds)
	}
	use := appAt("total)", "total")
	definition(use, appAt("total := p", "total"))
	refs(use, false, use, outer)

	// No notification on the requesting document. A warm index must
	// still reload imports before returning a stale location.
	lib = strings.Replace(lib, "func Make", "\nfunc Make", 1)
	if err := os.WriteFile(path, []byte(lib), 0600); err != nil {
		t.Fatal(err)
	}
	definition(appAt("lib.Make", "Make"), libAt("func Make", "Make"))
	c.stopNavigation()
}

// A pair of loop bindings shares one syntax node. A method on a
// constrained receiver and its concrete implementation share one name.
// Neither should make the reference sets overlap.
func checkNavigationBindings(t *testing.T) {
	const src = `module app
import "std/map"
interface Tick {
    func now(view self) -> u64
}
struct Fixed { x: u64 }
impl Tick for Fixed {
    func now(view self) -> u64 { return self.x }
}
func read[T: Tick](tick: view[T]) -> u64 { return tick.now() }
func count(m: view[map.Map[u64, u64]], f: view[Fixed]) -> u64 {
    sum := f.now()
    for key, value in m { sum = sum + key + value }
    return sum
}
`
	dir := t.TempDir()
	uri := lsp.URIOf(filepath.Join(dir, "app.kern"))
	c := openNavigation(t, dir, uri, src)
	for _, pair := range []struct{ name, decl, use string }{
		{"key", "for key", "+ key"},
		{"value", "value in", "+ value"},
		{"now", "func now(view self) -> u64\n", "tick.now"},
		{"now", "func now(view self) -> u64 {", "f.now"},
	} {
		decl := navToken(t, uri, src, pair.decl, pair.name)
		use := navToken(t, uri, src, pair.use, pair.name)
		var got lsp.Location
		c.navigate("definition", use, false, &got)
		if got != decl {
			t.Errorf("definition of %q = %+v, want %+v", pair.use, got, decl)
		}
		var refs []lsp.Location
		c.navigate("references", decl, false, &refs)
		if !slices.Equal(refs, []lsp.Location{use}) {
			t.Errorf("references of %q = %+v, want %+v", pair.decl, refs, use)
		}
	}
	c.stopNavigation()
}

func TestSelfhostLSPHover(t *testing.T) {
	src := `module app
contract { requires "at least one item" }
func total(v: own Vec[u64]) -> u64 {
    return v.get(0usize)
}
func main() -> i32 {
    v := Vec[u64].new()
    v.push(1u64)
    n := total(move v)
    print_u64(n)
    return 0i32
}
`
	dir := t.TempDir()
	uri := lsp.URIOf(filepath.Join(dir, "app.kern"))
	c := openNavigation(t, dir, uri, src)
	hover := func(context, name string, fragments ...string) string {
		t.Helper()
		at := navToken(t, uri, src, context, name)
		var got lsp.Hover
		c.navigate("hover", at, false, &got)
		if got.Range != at.Range || got.Contents.Kind != "markdown" {
			t.Errorf("hover on %q = %+v, want markdown at %+v", context, got, at.Range)
		}
		for _, part := range fragments {
			if !strings.Contains(got.Contents.Value, part) {
				t.Errorf("hover on %q missing %q in %q", context, part, got.Contents.Value)
			}
		}
		return got.Contents.Value
	}
	first := hover("v.push", "v", "Vec[u64]", "state: owned", "consume")
	hover("v.get", "v", "Vec[u64]", "state: owned", "dropped", "requires at least one item")
	hover("total(move", "total", "total", "own", "u64")
	hover("Vec[u64].new", "Vec", "type Vec")
	hover("v: own Vec[u64]", "v: own Vec[u64]", "param own v", "dropped")
	c.navigate("hover", navToken(t, uri, src, "func main", "func"), false, nil)

	if again := hover("v.push", "v", "consume"); again != first {
		t.Errorf("hover changed after visiting a second v: %q vs %q", first, again)
	}
	// An edit after the declaration changes its lifetime. The same
	// offset and type now describe a local with a drop, not a move.
	src = strings.Replace(src, "total(move v)", "v.get(0usize)", 1)
	if ds := c.changeNavigation(uri, src); len(ds) != 0 {
		t.Fatalf("unexpected diagnostics after edit: %+v", ds)
	}
	if text := hover("v.push", "v", "Vec[u64]", "state: owned", "dropped"); strings.Contains(text, "consume") {
		t.Errorf("hover kept a stale move: %q", text)
	}
	// Keep type information during a broken edit, but discard stale ownership facts.
	c.write(lspFrame(fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":%q,"version":3},"contentChanges":[{"text":%q}]}}`, uri, src+"func bad() -> u64 { return nope }\n")))
	if ds := c.publication(uri, 3); len(ds) == 0 {
		t.Fatal("expected a diagnostic for the unresolved name")
	}
	if text := hover("v.push", "v", "Vec[u64]"); strings.Contains(text, "state:") || strings.Contains(text, "consume") {
		t.Errorf("ownership information survived a failed check: %q", text)
	}
	c.stopNavigation()
}
