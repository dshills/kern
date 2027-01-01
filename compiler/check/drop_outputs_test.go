package check_test

import (
	"testing"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

const outPre = callGlobals + `
struct Owner { x: u8 }
impl Owner { destructor(edit self) { touch() } }
struct Two { a: Owner; b: u8 }
union Problem { Bad }
func make_owner() -> Owner { return Owner { x: 1u8 } }
func set_two(o: out Two) { o = Two { a: make_owner(), b: 0u8 } }
func status() -> Result[(), Problem] { return Err(Problem.Bad) }
`

func TestFailedOutputGlobalAccess(t *testing.T) {
	const caller = `
func f() -> Result[Two, Problem] {
    with s := thread.scope() {
        j := s.spawn(add,n)
        var item: Two
        match init(out item,true) {
            Ok(u) => return Ok(item)
            Err(e) => return Err(e)
        }
    }
}
func main() { r := f() }
`
	for _, tc := range []struct {
		body     string
		conflict bool
	}{
		{"set_two(out o); return Err(Problem.Bad)", true},
		{"o.a = make_owner(); return Err(Problem.Bad)", true},
		{"o.b = 1u8; return Err(Problem.Bad)", false},
		{"if c { o.a = make_owner() }; return Err(Problem.Bad)", true},
		{"if c { set_two(out o) }; return Err(Problem.Bad)", true},
		{"o.a = make_owner(); status()?; o.b = 1u8; return Ok(())", true},
		{"set_two(out o); return status()", true},
		{"set_two(out o); return Ok(())", false},
		{"return Err(Problem.Bad)", false},
	} {
		t.Run(tc.body, func(t *testing.T) {
			verifyCall(t, outPre+"func init(o: out Two, c: bool) -> Result[(), Problem] { "+tc.body+" }\n"+caller, tc.conflict, len(outPre))
		})
	}
}

func TestForwardOutputGlobalAccess(t *testing.T) {
	for _, tc := range []struct {
		body     string
		conflict bool
	}{
		{"o.a = make_owner(); with s := thread.scope() { j := s.spawn(add,n); set_two(out o) }", true},
		{"o.a = make_owner(); with s := thread.scope() { j := s.spawn(add,other); set_two(out o) }", false},
		{"o.b = 1u8; with s := thread.scope() { j := s.spawn(add,n); set_two(out o) }", false},
		{"if c { o.a = make_owner() }; with s := thread.scope() { j := s.spawn(add,n); set_two(out o) }", true},
		{"o.a = make_owner(); with s := thread.scope() { j := s.spawn(add,n); o = Two { a: make_owner(), b: 1u8 } }", true},
		{"with s := thread.scope() { j := s.spawn(add,n); set_two(out o) }", false},
	} {
		t.Run(tc.body, func(t *testing.T) {
			verifyCall(t, outPre+"func fill_out(o: out Two, c: bool) { "+tc.body+" }\nfunc main() { var x: Two; fill_out(out x,true) }\n", tc.conflict, len(outPre))
		})
	}
}

func TestOutputPathDestructor(t *testing.T) {
	const pre = outPre + `
struct Three { a: u8; b: u8; c: u8 }
impl Three { destructor(edit self) { touch() } }
`
	const caller = `
func call() -> Result[Three,Problem] {
    with s := thread.scope() {
        j := s.spawn(add,n)
        var x: Three
        match build(out x,true) {
            Ok(u) => return Ok(x)
            Err(e) => return Err(e)
        }
    }
}
func main() { r:=call() }
`
	for _, tc := range []struct {
		body     string
		conflict bool
	}{
		{"if f { o.a=1u8 } else {o.b=1u8}; o.c=1u8", false},
		{"if f { o.a=1u8; o.b=1u8 }; o.c=1u8", true},
		{"if f { o.a=1u8 } else {o.b=1u8}; o.c=1u8; o.b=1u8", true},
	} {
		t.Run(tc.body, func(t *testing.T) {
			verifyCall(t, pre+"func build(o: out Three, f: bool) -> Result[(),Problem] { "+tc.body+"; return Err(Problem.Bad) }\n"+caller, tc.conflict, len(pre))
		})
	}
}

func TestConditionalOutputAssignDrop(t *testing.T) {
	for _, tc := range []struct {
		body     string
		definite bool
	}{
		{"if c { o.a = make_owner() }", false},
		{"o.a = make_owner()", true},
	} {
		src := outPre + "func replace_out(o: out Two, c: bool) { " + tc.body + "; o.a = make_owner(); o.b = 1u8 }\nfunc main() {}"
		p := resolve.Resolve([]*source.File{{Name: "t.kern", Bytes: []byte(src)}})
		if len(p.Diags) != 0 {
			t.Fatal(p.Diags)
		}
		if ds := check.Check(p); len(ds) != 0 {
			t.Fatal(ds)
		}
		assign := p.Main.Funcs["replace_out"].AST.Body.Stmts[1].(*ast.Assign)
		if p.Info.AssignDrop[assign] != tc.definite {
			t.Errorf("%s: AssignDrop = %v", tc.body, p.Info.AssignDrop[assign])
		}
	}
}
