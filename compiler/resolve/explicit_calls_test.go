package resolve

import (
	"testing"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/source"
)

// A method and an array field can share a name. Only the method takes an
// implicit receiver. Neither form should lose its original source span.
func TestIndexedCallSelector(t *testing.T) {
	const src = `module app
const first: usize = 0usize
struct Table { op: [2]func(u64) -> u64 }
impl Table { func op[T: Copy](view self, x: T) -> T { return x } }
func run(t: view[Table], i: usize, indices: view[]usize) {
    a := t.op[u32](3u32)
    b := t.op[i](4u64)
    c := t.op[indices[i]](5u64)
    d := t.op[first](6u64)
}
`
	p := resolveSrc(t, src)
	if len(p.Diags) != 0 {
		t.Fatal(codes(p))
	}
	want := map[string]bool{"t.op[u32]": true, "t.op[i]": false, "t.op[indices[i]]": false, "t.op[first]": false}
	ast.Walk(p.Main.Files[0], func(node any) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return false
		}
		pos := call.Fn.Span()
		name := src[pos.Start:pos.End]
		method, found := want[name]
		info := p.Info.Calls[call]
		if !found || info == nil || info.Method != method || (info.Fn != nil) != method {
			t.Fatalf("unexpected call %q: %+v", name, info)
		}
		if method && (call.Selector() == nil || call.Selector().Name != "op" || len(info.Params) != 2 ||
			info.Params[0].Conv != ast.ConvView || !Identical(info.TypeArgs["T"], &Prim{Name: "u32"})) {
			t.Fatalf("method binding %q: %+v", name, info)
		}
		delete(want, name)
		return false
	})
	if len(want) != 0 {
		t.Fatalf("missing calls %v", want)
	}
}

func TestQualifiedExplicitCalls(t *testing.T) {
	const lib = `module lib
struct Pair[T] { Value: T }
impl Pair[X] {
    func make[U](value: own X) -> Pair[X] { return Pair[X] { Value: value } }
    func width[U](view self) -> usize { return size_of[U]() }
}
func Width[T]() -> usize { return size_of[T]() }
`
	const app = `module app
import "lib"
func run() -> usize {
    a := lib.Pair.make[u16](3u8)
    b := lib.Pair[u64].make[u32](4u64)
    return a.width[lib.Pair[u32]]() + b.width[[2]u8]() + lib.Width[lib.Pair[u16]]() + b.width[RawPtr[u8]]() + b.width[()]()
}
`
	resolveModules(t, "lib/lib.kern", lib, "app.kern", app)
}

func TestUnknownMemberTypeArgument(t *testing.T) {
	const src = `module app
struct Item { n: u32 }
impl Item { func use[T](view self) {} }
func run(item: view[Item]) { item.use[Missing]() }
`
	p := resolveSrc(t, src)
	if len(p.Diags) != 1 || p.Diags[0].Code != "NAME_UNRESOLVED" {
		t.Fatalf("expected one unresolved name, got %s", codes(p))
	}
	if s := p.Diags[0].Span; src[s.Start:s.End] != "Missing" {
		t.Fatalf("wrong argument span: %+v", s)
	}
}

func TestQualifiedCallbacks(t *testing.T) {
	const lib = `module lib
struct Item[T] { N: T }
impl Item[X] {
    func Make(v: own X) -> Item[X] { return Item[X] { N: v } }
    func Load[U: Copy](v: own X) -> Item[X] where X: Copy { return Item[X] { N: v } }
}
func Identity[T](x: own T) -> T { return x }
func private[T]() {}
`
	const app = `module app
import "lib"
func run() -> u64 {
    apply := lib.Identity[u64]
    make := lib.Item[u64].Make
    load := lib.Item[u64].Load[u8]
    return apply(make(3u64).N) + load(7u64).N
}
`
	resolveModules(t, "lib/lib.kern", lib, "app.kern", app)
	for _, tc := range []struct{ expr, code string }{
		{"lib.private[u8]", "NAME_PRIVATE"},
		{"lib.Item[Vec[u8]].Load[u8]", "CONSTRAINT_UNSATISFIED"},
		{"lib.Item[u32].Load[Vec[u8]]", "CONSTRAINT_UNSATISFIED"},
	} {
		src := "module app\nimport \"lib\"\nfunc run() { cb := " + tc.expr + " }\n"
		p := Resolve([]*source.File{
			{Name: "lib/lib.kern", Bytes: []byte(lib)},
			{Name: "app.kern", Bytes: []byte(src)},
		})
		if len(p.Diags) != 1 || string(p.Diags[0].Code) != tc.code {
			t.Errorf("%s: expected %s, got %s", tc.expr, tc.code, codes(p))
		}
	}
}
