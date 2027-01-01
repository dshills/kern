package check_test

import (
	"strings"
	"testing"
)

// A scope joins its workers in creation order and destroys each abandoned
// result after that worker's join (Rule 5.5.3). The loans that can still be
// live then are those of workers started later and those of outer scopes.
func TestScopedResultDrops(t *testing.T) {
	const pre = callGlobals + `
struct Res nocopy { v: u8 }
impl Res { destructor(edit self) { touch() } }
struct Cell[T] { v: T }
struct Lent nocopy { s: Scope }
func make() -> Res { return Res { v: 0u8 } }
func wrap[T: Send](x: own T) -> T { return x }
func keep(j: own Join[Res]) -> Join[Res] { return j }
func discard(j: own Join[Res]) {}
func fail() -> Result[u8, SpawnErr] { return Ok(1u8) }
func helper(s: view[Scope]) -> Result[(), SpawnErr] { a := s.spawn(make)?; return Ok(()) }
func start[T: Send](s: view[Scope], x: own T) -> Result[(), SpawnErr] { a := s.spawn(wrap[T], x)?; return Ok(()) }
func scan_scope(s: view[Scope]) {}
func restart(s: edit[Scope]) { s = thread.scope() }
func same(s: view[Scope]) -> view[Scope] { return s }
func inside() -> Result[(), SpawnErr] { with q := thread.scope() { a := q.spawn(make)? }; return Ok(()) }
func handed() -> Result[Join[Res], SpawnErr] { with q := thread.scope() { a := q.spawn(make)?; return Ok(a) } }
func generic[T: Send](x: own T) -> Result[(), SpawnErr] { with q := thread.scope() { a := q.spawn(wrap[T], x)? }; return Ok(()) }
`
	// LOAN and OUT lend n to a worker of the same and of an outer scope,
	// MAKE starts one whose handle is dropped at once.
	expand := strings.NewReplacer(
		"LOAN", "c := s.spawn(look, n)?",
		"OUT", "c := o.spawn(look, n)?",
		"MAKE", "{ a := s.spawn(make)? }",
	)
	for _, tc := range []struct {
		name, body string
		bad        bool
	}{
		// one scope: the order of the spawns decides
		{"later loan", "a := s.spawn(make)?; LOAN", true},
		{"earlier loan", "LOAN; a := s.spawn(make)?", false},
		{"later loan, early drop", "MAKE; LOAN", true},
		{"earlier loan, early drop", "LOAN; MAKE", false},
		{"explicit drop", "LOAN; a := s.spawn(make)?; drop(a)", false},
		{"explicit drop before loan", "a := s.spawn(make)?; drop(a); LOAN", true},
		{"discarded", "LOAN; s.spawn(make)?", false},
		{"discarded before loan", "s.spawn(make)?; LOAN", true},
		{"whole result", "LOAN; a := s.spawn(make)", false},
		{"whole result before loan", "a := s.spawn(make); LOAN", true},
		{"wildcard", "LOAN; match s.spawn(make) { _ => {} }", false},
		{"wildcard before loan", "match s.spawn(make) { _ => {} }; LOAN", true},
		{"between loans", "k := s.spawn(add, other)?; a := s.spawn(make)?; LOAN", true},
		{"unrelated loan", "a := s.spawn(make)?; c := s.spawn(add, other)?", false},
		{"no destructor", "a := s.spawn(peek)?; LOAN", false},
		{"edit", "a := s.spawn(make)?; c := s.spawn(add, n)?", true},
		{"renamed", "LOAN; a := s.spawn(make)?; z := move a", false},
		{"nested scope between", "LOAN; a := s.spawn(make)?; with q := thread.scope() { z := q.spawn(peek)? }", false},

		// the handle is asked for the result
		{"get", "a := s.spawn(make)?; LOAN; r = a.get()", false},
		{"get at once", "r = s.spawn(make)?.get(); LOAN", false},
		{"get in an arm", "match s.spawn(make) { Ok(a) => { r = a.get() }; Err(e) => return Err(e) }; LOAN", false},
		{"got result dropped", "a := s.spawn(make)?; LOAN; x := a.get()", true},
		{"get on one path", "a := s.spawn(make)?; if b { x := a.get() } else { drop(a) }; LOAN", true},

		// containers and callees
		{"container", "LOAN; v := Vec[Join[Res]].new(); v.push(s.spawn(make)?)", false},
		{"container before loan", "v := Vec[Join[Res]].new(); v.push(s.spawn(make)?); LOAN", true},
		{"field", "LOAN; x := Cell[Join[Res]] { v: s.spawn(make)? }", false},
		{"field before loan", "x := Cell[Join[Res]] { v: s.spawn(make)? }; LOAN", true},
		{"callee before loan", "discard(s.spawn(make)?); LOAN", true},
		{"stored in a result", "a := s.spawn(make)?; d := s.spawn(keep, move a)?; LOAN", true},
		{"foreign handle", "x := handed()?; LOAN", true},
		{"foreign handle dropped first", "x := handed()?; drop(x); LOAN", false},

		// exits
		{"return", "MAKE; LOAN; return Ok(())", true},
		{"return, earlier loan", "LOAN; MAKE; return Ok(())", false},
		{"return on one path", "MAKE; if b { LOAN; return Ok(()) }", true},
		{"return before the loan", "a := s.spawn(make)?; if b { return Ok(()) }; r = a.get(); LOAN", false},
		{"error", "a := s.spawn(make)?; LOAN; k := fail()?; r = a.get()", true},
		{"error before the loan", "a := s.spawn(make)?; k := fail()?; r = a.get(); LOAN", false},
		{"failed spawn has no loan", "a := s.spawn(make)?; LOAN; r = a.get()", false},
		{"failed spawn in an arm", "a := s.spawn(make)?; match s.spawn(add, n) { Ok(c) => {}; Err(e) => return Err(e) }; r = a.get()", false},
		{"break", "MAKE; while true { LOAN; break }", true},

		// loops
		{"loop, loan last", "while b { MAKE; LOAN }", true},
		{"loop, loan first", "while b { LOAN; MAKE }", true}, // the next loan follows this result
		{"loop of results", "LOAN; while b { MAKE }", false},
		{"loan after a loop", "while b { MAKE }; LOAN", true},
		{"loan on a later break", "while true { if b { LOAN; break }; MAKE }", true},
		{"loan on a later return", "while true { if b { LOAN; return Ok(()) }; MAKE }", true},
		{"return in a loop, earlier loan", "LOAN; while true { if b { return Ok(()) }; MAKE }", false},
		{"get in a loop", "while b { a := s.spawn(peek)?; k := a.get() }; LOAN", false},
		{"scope in a loop", "while b { with q := thread.scope() { a := q.spawn(make)? } }; LOAN", false},
		{"scope in a loop after the loan", "LOAN; while b { with q := thread.scope() { a := q.spawn(make)? } }", true},
		{"handles of an earlier iteration", "v := Cell[Option[Join[Res]]] { v: None }; while b { with q := thread.scope() { k := q.spawn(look, n)?; v.v = None; v.v = Some(q.spawn(make)?) } }", true},

		// scopes reached otherwise
		{"lent scope", "helper(s)?; LOAN", true},
		{"lent scope, earlier loan", "LOAN; helper(s)?", false},
		{"lent scope, generic", "start(s, make())?; LOAN", true},
		{"lent scope, no result", "scan_scope(s); LOAN", false},
		{"ended by a callee", "LOAN; restart(s); a := s.spawn(make)?", true},
		{"alias", "with q := same(s) { a := q.spawn(make)? }; LOAN", true},
		{"alias, earlier loan", "LOAN; with q := same(s) { a := q.spawn(make)? }", false},
		{"owned scope", "LOAN; q := thread.scope(); a := q.spawn(make)?", true},
		{"stored scope", "LOAN; x := Lent { s: thread.scope() }; a := x.s.spawn(make)?", true},
		{"closure", "run(|| { a := s.spawn(make) }); LOAN", true},
		{"closure, earlier loan", "LOAN; run(|| { a := s.spawn(make) })", false},
		{"closure lends", "MAKE; run(|| { c := s.spawn(look, n) })", true},

		// the effects of a callee include the scopes it ends
		{"callee's scope", "LOAN; inside()?", true},
		{"callee's scope before loan", "inside()?; LOAN", false},
		{"generic callee's scope", "LOAN; generic(make())?", true},
		{"generic callee's scope, other type", "LOAN; generic(1u8)?", false},
		{"callee hands over its handle", "LOAN; h = handed()?", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := pre + "func main() {}\nfunc f(b: bool) -> Result[(), SpawnErr] { var r: Res; var h: Join[Res]; " +
				"with s := thread.scope() { BODY }; return Ok(()) }\n"
			body := expand.Replace(tc.body)
			src = strings.Replace(src, "BODY", body, 1)
			if !strings.Contains(body, "r = ") {
				src = strings.Replace(src, "var r: Res; ", "", 1)
			}
			if !strings.Contains(body, "h = ") {
				src = strings.Replace(src, "var h: Join[Res]; ", "", 1)
			}
			verifyDrop(t, src, tc.bad, len(pre))
		})
	}
	for _, tc := range []struct {
		name, body string
		bad        bool
	}{
		{"loan after the drop", "with s := thread.scope() { MAKE; OUT }", true},
		{"loan before the scope", "OUT; with s := thread.scope() { MAKE }", true},
		{"scope ends first", "with s := thread.scope() { MAKE }; OUT", false},
		{"live handle", "OUT; with s := thread.scope() { a := s.spawn(make)? }", true},
		{"unrelated loan", "c := o.spawn(add, other)?; with s := thread.scope() { MAKE }", false},
		{"get", "OUT; with s := thread.scope() { a := s.spawn(make)?; r = a.get() }", false},
		{"return", "with s := thread.scope() { MAKE; OUT; return Ok(()) }", true},
		{"error", "with s := thread.scope() { MAKE; OUT; k := fail()? }", true},
		{"return on one path", "with s := thread.scope() { MAKE; if b { OUT; return Ok(()) } }", true},
		{"break", "while true { with s := thread.scope() { MAKE; OUT; break } }", true},
		{"loan on a later return", "with s := thread.scope() { MAKE; while true { if b { return Ok(()) }; OUT } }", true},
		{"result on a later return", "OUT; with s := thread.scope() { while true { if b { return Ok(()) }; MAKE } }", true},
		{"loan of an earlier iteration", "while b { with s := thread.scope() { MAKE }; OUT }", true},
		{"handle outlives the scope", "OUT; with s := thread.scope() { h = s.spawn(make)? }; r = h.get()", false},
		{"late handle dropped beside a loan", "OUT; with s := thread.scope() { h = s.spawn(make)? }; drop(h)", true},
		{"late handle dropped before the loan", "with s := thread.scope() { h = s.spawn(make)? }; drop(h); OUT", false},
		{"late handle in a container", "v := Cell[Option[Join[Res]]] { v: None }; with s := thread.scope() { v.v = Some(s.spawn(make)?) }; OUT", true},
		{"closure", "run(|| { c := o.spawn(look, n) }); with s := thread.scope() { MAKE }", true},
		{"scope in a closure", "OUT; run(|| { with s := thread.scope() { a := s.spawn(make) } })", true},
		{"loan and scope in a closure", "run(|| { c := o.spawn(look, n); with s := thread.scope() { a := s.spawn(make) } })", true},
	} {
		t.Run("outer/"+tc.name, func(t *testing.T) {
			body := expand.Replace(tc.body)
			decls := ""
			if strings.Contains(body, "r = ") {
				decls += "var r: Res; "
			}
			if strings.Contains(body, "h = ") {
				decls += "var h: Join[Res]; "
			}
			verifyDrop(t, pre+"func main() {}\nfunc f(b: bool) -> Result[(), SpawnErr] { "+decls+"with o := thread.scope() { "+body+" }; return Ok(()) }\n", tc.bad, len(pre))
		})
	}
}

// verifyDrop allows several conflicts, as a value and the scope that made it
// can both be dropped beside the loan. The loans are views, which conflict
// with nothing but a destructor.
func verifyDrop(t *testing.T, src string, conflict bool, start int) {
	t.Helper()
	ds := checkProgram(t, src)
	if !conflict && len(ds) != 0 {
		t.Fatal(diagSummary(ds))
	}
	if conflict && len(ds) == 0 {
		t.Fatal("no conflict")
	}
	for _, d := range ds {
		if d.Code != "ACC_CONFLICT" || d.Span.Start < start {
			t.Fatalf("want only conflicts in the added code, got %s", diagSummary(ds))
		}
	}
}

// The conflict is reported at the spawn whose result is destroyed, and
// names the scope that destroys it.
func TestScopedResultMessage(t *testing.T) {
	const src = `module t
thread_local n: u8 = 0u8
struct Res nocopy { v: u8 }
impl Res { destructor(edit self) { n = 1u8 } }
func make() -> Res { return Res { v: 0u8 } }
func add(x: edit[u8]) {}
func f() -> Result[(), SpawnErr] {
    with outer := thread.scope() {
        with inner := thread.scope() {
            { a := inner.spawn(make)? }
            c := outer.spawn(add, n)?
        }
    }
    return Ok(())
}
func main() {}
`
	ds := checkProgram(t, src)
	if len(ds) != 1 || ds[0].Message != "call to destructor edits n by name, which conflicts with a live edit access to n" {
		t.Fatalf("got %s", diagSummary(ds))
	}
	if at := src[ds[0].Span.Start:]; !strings.HasPrefix(at, "inner.spawn(make)") {
		t.Errorf("reported at %.20q", at)
	}
	if r := ds[0].Related; len(r) != 1 || !strings.Contains(r[0].Label, "the end of scope inner") {
		t.Errorf("related: %+v", r)
	}
}
