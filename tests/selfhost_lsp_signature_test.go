package tests

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/lsp"
)

func TestSelfhostLSPExplicitMethods(t *testing.T) {
	const src = `module app
struct Table { pick: [1]func(u64) -> u64 }
impl Table { func pick[T: Copy](view self, value: T) -> T { return value } }
impl Table { func make[T: Copy](value: T) -> T { return value } }
func twice(n: u64) -> u64 { return n + n }
func main() {
    tab := Table { pick: [twice] }
    x := tab.pick[u32](70001u32)
    y := tab.pick[0usize](21u64)
    f := Table.make[u16]
    print_u64(u64(x) + y + u64(f(1u16)))
}
`
	dir := t.TempDir()
	uri := lsp.URIOf(filepath.Join(dir, "app.kern"))
	c := openNavigation(t, dir, uri, src)
	for _, tc := range []struct{ use, decl, token string }{
		{"tab.pick[u32]", "func pick[T", "pick"},
		{"tab.pick[0usize]", "struct Table { pick:", "pick"},
		{"Table.make[u16]", "func make[T", "make"},
	} {
		var got lsp.Location
		c.navigate("definition", navToken(t, uri, src, tc.use, tc.token), false, &got)
		if want := navToken(t, uri, src, tc.decl, tc.token); got != want {
			t.Fatalf("definition of %s = %+v, want %+v", tc.use, got, want)
		}
	}
	check := func(text, context, token string) {
		t.Helper()
		var got lsp.SignatureHelp
		c.navigate("signatureHelp", navToken(t, uri, text, context, token), false, &got)
		if len(got.Signatures) != 1 || got.Signatures[0].Label != "pick(value: u32) -> u32" {
			t.Fatalf("signature at %q = %+v", context, got)
		}
	}
	check(src, "pick[u32](70001u32)", "70001u32")
	// Recover an explicit specialization inside an unfinished outer call.
	edited := strings.Replace(src, "tab.pick[u32](70001u32)", "twice(tab.pick[u32](", 1)
	if ds := c.changeNavigation(uri, edited); len(ds) == 0 {
		t.Fatal("expected incomplete call diagnostic")
	}
	check(edited, "pick[u32](\n", "\n")
	c.stopNavigation()
}

func TestSelfhostLSPSignature(t *testing.T) {
	const program = `module app
struct Point { x: u64 }
impl Point {
    func area(view self) -> u64 { return self.x * self.x }
}
func scale(p: view[Point], k: u64) -> u64 { return p.x * k }
func pair(a: u64, b: u64) -> u64 { return a + b }
func ident[T: Copy](x: T) -> T { return x }
func log(msg: view[]u8, x: u64, y: u64, z: u64) { print_str(msg) }
func main() -> i32 {
    p := Point { x: 2u64 }
    print_str("🔥"); s := pair(scale(p, 2u64), p.area())
    f := pair
    g := f(1u64, 2u64)
    y := ident[u64](g)
    log  ("a,b", pair(g, y), s, 7u64)
    return 0i32
}
`
	dir := t.TempDir()
	uri := lsp.URIOf(filepath.Join(dir, "app.kern"))
	c := startNativeLSP(t, dir)
	c.write(lspFrame(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`))
	var init struct {
		Capabilities struct {
			SignatureHelpProvider struct{ TriggerCharacters []string }
		}
	}
	c.response("1", 0, &init)
	if got := init.Capabilities.SignatureHelpProvider.TriggerCharacters; !slices.Equal(got, []string{"(", ","}) {
		t.Errorf("signature help triggers %q", got)
	}
	c.write(lspFrame(`{"jsonrpc":"2.0","method":"initialized","params":{}}`),
		lspFrame(fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":%q,"version":1,"languageId":"kern","text":%q}}}`, uri, program)))
	if ds := c.publication(uri, 1); len(ds) != 0 {
		t.Fatalf("unexpected diagnostics %+v", ds)
	}

	src := program
	check := func(context, token, label string, active int, params ...string) {
		t.Helper()
		at := navToken(t, uri, src, context, token)
		var got lsp.SignatureHelp
		c.navigate("signatureHelp", at, false, &got)
		if len(got.Signatures) != 1 || got.ActiveSignature != 0 || got.ActiveParameter != active {
			t.Fatalf("signature at %q = %+v, want %q active %d", context, got, label, active)
		}
		sig := got.Signatures[0]
		if sig.Label != label || sig.Parameters == nil || len(sig.Parameters) != len(params) {
			t.Fatalf("signature at %q = %+v, want %q with %q", context, sig, label, params)
		}
		// The signature labels in this fixture are ASCII, even when the cursor follows an emoji.
		for i, text := range params {
			start := strings.Index(label, text)
			if want := [2]int{start, start + len(text)}; sig.Parameters[i].Label != want {
				t.Errorf("parameter %q at %q = %v, want %v", text, context, sig.Parameters[i].Label, want)
			}
		}
	}
	const pair = "pair(a: u64, b: u64) -> u64"
	const scale = "scale(p: view[Point], k: u64) -> u64"
	check("pair(scale", "scale", pair, 0, "a: u64", "b: u64")
	check(", p.area()", " p", pair, 1, "a: u64", "b: u64")
	check("2u64), p.area", "2u64", scale, 1, "p: view[Point]", "k: u64")
	check("area()", ")", "area() -> u64", 0)
	check("ident[u64](g)", "g", "ident(x: u64) -> u64", 0, "x: u64")
	check("pair(g, y), s", "s", "log(msg: view[]u8, x: u64, y: u64, z: u64)", 2, "msg: view[]u8", "x: u64", "y: u64", "z: u64")
	c.navigate("signatureHelp", navToken(t, uri, src, "p := Point", "p"), false, nil)
	c.navigate("signatureHelp", navToken(t, uri, src, "f(1u64", "1u64"), false, nil)

	src = strings.Replace(program, "pair(scale(p, 2u64), p.area())", "pair(scale(", 1)
	if ds := c.changeNavigation(uri, src); len(ds) == 0 {
		t.Fatal("expected an incomplete call diagnostic")
	}
	check("pair(scale(\n", "\n", scale, 0, "p: view[Point]", "k: u64")
	// Inserting the missing arguments and closing parentheses must repair
	// the actual buffer. Any synthetic closers left behind break parsing.
	p := navToken(t, uri, src, "pair(scale(\n", "\n").Range.Start
	point := fmt.Sprintf(`{"line":%d,"character":%d}`, p.Line, p.Character)
	c.write(lspFrame(fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":%q,"version":3},"contentChanges":[{"range":{"start":%s,"end":%s},"text":"p, 2u64), p.area())"}]}}`, uri, point, point)))
	if ds := c.publication(uri, 3); len(ds) != 0 {
		t.Fatalf("signature repair leaked into the document: %+v", ds)
	}
	src = program
	check(", p.area()", " p", pair, 1, "a: u64", "b: u64")
	// Even with no arguments yet, explicit type arguments and a
	// specialized receiver determine the parameter types.
	for i, tc := range []struct{ call, label, param string }{
		{"ident[u64](", "ident(x: u64) -> u64", "x: u64"},
		{"xs.push(", "push(v: own u64)", "v: own u64"},
		{"pair(xs.get(", "get(i: usize) -> view[u64]", "i: usize"},
	} {
		src = strings.Replace(program, "    return 0i32", "    xs := Vec[u64].new()\n    "+tc.call+"\n    return 0i32", 1)
		c.write(lspFrame(fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":%q,"version":%d},"contentChanges":[{"text":%q}]}}`, uri, 4+i, src)))
		if ds := c.publication(uri, 4+i); len(ds) == 0 {
			t.Fatal("expected incomplete argument list diagnostic")
		}
		check(tc.call+"\n", "\n", tc.label, 0, tc.param)
	}
	src = "module app\nfunc fill(v: edit[Vec[u64]]) { v.push(missing) }\n"
	c.write(lspFrame(fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":%q,"version":7},"contentChanges":[{"text":%q}]}}`, uri, src)))
	if ds := c.publication(uri, 7); len(ds) == 0 {
		t.Fatal("expected unresolved argument diagnostic")
	}
	check("push(missing", "missing", "push(v: own u64)", 0, "v: own u64")
	// While the second argument is missing, the first already determines T.
	src = "module app\nfunc first[T: Copy](a: T, b: T) -> T { return a }\nfunc demo() { x := first(42u16) }\n"
	c.write(lspFrame(fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":%q,"version":8},"contentChanges":[{"text":%q}]}}`, uri, src)))
	if ds := c.publication(uri, 8); len(ds) != 1 {
		t.Fatalf("expected one arity diagnostic, got %+v", ds)
	}
	check("first(42u16)", ")", "first(a: u16, b: u16) -> u16", 0, "a: u16", "b: u16")
	c.stopNavigation()
}
