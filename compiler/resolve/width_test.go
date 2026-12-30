package resolve

import (
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/parser"
	"github.com/dshills/kern/compiler/source"
	"github.com/dshills/kern/compiler/target"
)

func TestTargetIntegerLimits(t *testing.T) {
	const good = `const max: usize = 4294967295usize
const lo: isize = -2147483648
const hi: isize = 2147483647isize
const fixed: u64 = 18446744073709551615u64
const signed: i64 = -9223372036854775808i64
struct A { a: [4294967295]u8 }
func f[T: Copy](x: T) -> usize { return 4294967295 }
`
	for _, tc := range []struct{ decl, code string }{
		{good, ""},
		{"const c: usize = 4294967296", "TYPE_MISMATCH"},
		{"const a: [1]usize = [4294967296usize]", "TYPE_MISMATCH"},
		{"const c: isize = 2147483648isize", "TYPE_MISMATCH"},
		{"const c: isize = -2147483649isize", "TYPE_MISMATCH"},
		{"func f[T: Copy](x: T) -> usize { return 4294967296usize }", "TYPE_MISMATCH"},
		{"func f(x: view[]u8) -> u8 { return x[4294967296] }", "TYPE_MISMATCH"},
		{"thread_local c: usize = 4294967296usize", "TLS_INVALID_DECL"},
		{"struct A { a: [4294967296]() }", "WASM_ABI"},
	} {
		files := []*source.File{{Name: "test.kern", Bytes: []byte("module m\n" + tc.decl + "\n")}}
		tokens := make(parser.TokenCache)
		if _, ds := tokens.Prologue(files[0]); len(ds) != 0 {
			t.Fatal(ds)
		}
		for _, triple := range []string{"", "wasm32", "wasm64", target.Wasm32} {
			p := ResolveWithTokensForTarget(files, false, tokens, triple)
			if p.Target != target.Canonical(triple) {
				t.Fatal(p.Target)
			}
			if p.Target == target.Wasm32 && tc.code != "" {
				if len(p.Diags) != 1 || string(p.Diags[0].Code) != tc.code {
					t.Errorf("%q on %q: want %s, got %s", tc.decl, triple, tc.code, codes(p))
				}
			} else if len(p.Diags) > 0 {
				t.Errorf("%q on %q: %s", tc.decl, triple, codes(p))
			}
		}
	}
}

func TestLiteralFixAndEditsUseTargetWidth(t *testing.T) {
	src := &source.File{Name: "test.kern", Bytes: []byte("module m\nfunc f() -> usize { return 4294967296u64 }\n")}
	for _, triple := range []string{"wasm32", "wasm64"} {
		p := ResolveForTarget([]*source.File{src}, false, triple)
		if len(p.Diags) != 1 || (p.Diags[0].Fix != nil) != (triple == "wasm64") {
			t.Errorf("%s: invalid literal fix %+v", triple, p.Diags)
		}
	}
	files := []*source.File{{Name: "test.kern", Bytes: []byte("module m\nconst k: usize = 1usize\nfunc f() -> usize { return 4294967295 }\n")}}
	p := ResolveForTarget(files, false, "wasm32")
	if len(p.Diags) > 0 {
		t.Fatal(codes(p))
	}
	span := p.Main.Funcs["f"].AST.Body.Pos
	edited := []*source.File{{Name: "test.kern", Bytes: []byte(strings.ReplaceAll(string(files[0].Bytes), "4294967295", "4294967296"))}}
	focused, fn := ResolveBodyForTarget(edited, nil, files[0].Name, span, p.Target)
	if fn == nil || len(focused.Diags) != 1 || focused.Diags[0].Code != "TYPE_MISMATCH" {
		t.Fatalf("lost width in focused check: %s", codes(focused))
	}
	k := p.Main.Consts["k"]
	value := &ast.IntLit{Value: 1 << 32}
	edit := Initializer{File: files[0].Name, Const: k, Value: value}
	if got := RecheckBodies(p, files, nil, []Initializer{edit}); got != nil {
		t.Fatal("accepted out-of-range initializer edit")
	}
	for _, triple := range []string{"wasm32", "wasm64"} {
		folder := NewConstFolderForTarget(triple)
		folder.Overrides = map[string]Initializer{"m.k": edit}
		_, ok := folder.Fold(p.Main, k)
		if ok != (triple == "wasm64") {
			t.Errorf("fold 4294967296usize for %s: %v", triple, ok)
		}
	}
}

// All declarations are checked before the later Wasm reachability gate.
// Even unused hosted helpers must type-check with the selected size types.
func TestTargetStandardLibrary(t *testing.T) {
	src := "module app\n"
	for _, name := range StdModules {
		src += "import \"std/" + name + "\"\n"
	}
	for _, triple := range []string{"wasm32", "wasm64"} {
		for _, release := range []bool{false, true} {
			p := ResolveForTarget([]*source.File{{Name: "test.kern", Bytes: []byte(src)}}, release, triple)
			if len(p.Diags) > 0 {
				t.Errorf("%s release=%v: %s", triple, release, codes(p))
			}
		}
	}
}
