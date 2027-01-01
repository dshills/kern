package check_test

import (
	"strings"
	"testing"
)

// A caller is charged with the results that the callees it names can leave
// to its scope, and with the handles they can drop. Results left elsewhere
// in the program, here by many of the helpers, do not count.
func TestScopedResultHelpers(t *testing.T) {
	const pre = callGlobals + `
struct Res nocopy { v: u8 }
impl Res { destructor(edit self) { touch() } }
struct Quiet nocopy { v: u8 }
impl Quiet { destructor(edit self) { other = 1u8 } }
struct Duo nocopy { a: Scope; b: Scope }
func poke(q: edit[Scope]) { k := num() }
func reset(q: edit[Scope]) { q = thread.scope() }
func forward_reset(q: edit[Scope]) { reset(q) }
struct Lent nocopy { s: Scope }
func make() -> Res { return Res { v: 0u8 } }
func hush() -> Quiet { return Quiet { v: 0u8 } }
func num() -> u8 { return 1u8 }
func fail() -> Result[u8, SpawnErr] { return Ok(1u8) }
func wrap[T: Send](x: own T) -> T { return x }
func pass(j: own Join[Res]) -> Join[Res] { return j }
func finish(j: own Join[Res]) -> u8 { x := j.get(); return 1u8 }
func give(j: own Join[Res]) {}
func maybe(j: own Join[Res], b: bool) -> Result[Join[Res], SpawnErr] { k := fail()?; return Ok(j) }
func discard[T](x: own T) {}
func identity[T](x: own T) -> T { return x }
func relay[T](x: own T) { discard(x) }
func helper(s: view[Scope]) { a := s.spawn(make) }
func hushed(s: view[Scope]) { a := s.spawn(hush) }
func counted(s: view[Scope]) { a := s.spawn(num) }
func start[T: Send](s: view[Scope], f: func() -> T) { j := s.spawn(f) }
func both(s: view[Scope], q: view[Scope]) { helper(q) }
func around(s: view[Scope], f: closure(view[Scope])) { f(s) }
func local(s: view[Scope]) { with t := thread.scope() { around(t, |q: view[Scope]| { a := q.spawn(make) }) } }
func local_helper(s: view[Scope]) { with t := thread.scope() { helper(t) } }
func borrowed(s: view[Scope]) { around(s, |q: view[Scope]| { a := q.spawn(make) }) }
func captured(s: view[Scope]) { with t := thread.scope() { around(t, |q: view[Scope]| { a := s.spawn(make) }) } }
func mixed(s: view[Scope]) { with t := thread.scope() { both(t, s) } }
func two(s: view[Scope], f: closure(view[Scope]), g: closure()) { f(s); g() }
func own_wrap(f: closure(view[Scope])) { with q := thread.scope() { around(q, |p: view[Scope]| { f(p) }) } }
func calls(s: view[Scope], f: func(view[Scope])) { f(s) }
func deep(s: view[Scope], k: u8) { if k > 0u8 { deep(s, k - 1u8) } else { helper(s) } }
func fill_handles(s: view[Scope], v: edit[Vec[Join[Res]]]) -> Result[(), SpawnErr] { v.push(s.spawn(make)?); return Ok(()) }
func drain(v: edit[Vec[Join[Res]]]) { v.clear() }
func emptied(v: edit[Vec[Join[Res]]]) -> bool { v.clear(); return v.len() == 0usize }
func count(v: view[Vec[Join[Res]]]) -> usize { return v.len() }
func own_scope(o: view[Scope]) { q := thread.scope(); { a := q.spawn(make) } }
func finish_generic[T](j: own Join[T]) -> u8 { x := j.get(); return 1u8 }
func sometimes(j: own Join[Res], b: bool) -> u8 { if b { return 0u8 }; x := j.get(); return 1u8 }
func stash(m: view[Mutex[Vec[Join[Res]]]], j: own Join[Res]) { with g := m.lock() { g.push(j) } }
func quiet_scope() { q := thread.scope(); a := q.spawn(hush) }
func loud_scope() { q := thread.scope(); a := q.spawn(make) }
func quiet_helper() { with q := thread.scope() { hushed(q) } }
func loud_helper() { with q := thread.scope() { helper(q) } }
func lent_field() { x := Lent { s: thread.scope() }; helper(x.s) }
func open() -> Scope { q := thread.scope(); { a := q.spawn(make) }; return q }
func open_quiet() -> Scope { q := thread.scope(); { a := q.spawn(hush) }; return q }
func close(q: own Scope) {}
func own_result() -> Result[u8, SpawnErr] { var r: Res; with q := thread.scope() { a := q.spawn(make)?; r = a.get() }; k := r.v; return Ok(k) }
func taken_result() -> Result[Res, SpawnErr] { with q := thread.scope() { a := q.spawn(make)?; return Ok(a.get()) } }
func main() {}
`
	expand := strings.NewReplacer(
		"LOAN", "c := s.spawn(look, n)?",
		"OUT", "c := o.spawn(look, n)?",
		"SCOPE", "with s := thread.scope()",
		"VEC", "v := Vec[Join[Res]].new()",
		"DUO", "w := Duo { a: thread.scope(), b: thread.scope() }; j := w.a.spawn(make)?",
		"KEEP", "q := thread.scope(); j := q.spawn(make)?",
		"DROP", "with s := thread.scope() { c := s.spawn(look, n)?; drop(j) }",
		"PICK", "var k: Join[Res]; if b { k = s.spawn(make)? } else { k = s.spawn(make)? }",
		"MTX", "m := Mutex[Vec[Join[Res]]].new(Vec[Join[Res]].new())",
	)
	for _, tc := range []struct {
		name, body string
		bad        bool
	}{
		// what a helper leaves to the scope it was lent
		{"helper", "SCOPE { helper(s); LOAN }", true},
		{"other result", "SCOPE { hushed(s); LOAN }", false},
		{"plain result", "SCOPE { counted(s); LOAN }", false},
		{"function value", "SCOPE { start(s, make); LOAN }", true},
		{"function value, other result", "SCOPE { start(s, hush); LOAN }", false},
		{"function value, plain result", "SCOPE { start(s, num); LOAN }", false},
		{"second scope", "with o := thread.scope() { SCOPE { both(s, o); OUT } }", true},
		{"second scope, its own loan", "with o := thread.scope() { SCOPE { both(o, s); LOAN } }", true},
		{"recursion", "SCOPE { deep(s, 3u8); LOAN }", true},
		{"closure", "SCOPE { around(s, |q: view[Scope]| { a := q.spawn(make) }); LOAN }", true},
		{"closure, other result", "SCOPE { around(s, |q: view[Scope]| { a := q.spawn(hush) }); LOAN }", false},
		{"callback", "SCOPE { calls(s, helper); LOAN }", true},
		{"callback, other result", "SCOPE { calls(s, hushed); LOAN }", false},
		{"worker", "with s := thread.scope() { with q := thread.scope() { w := q.spawn(helper, s)? }; LOAN }", true},
		{"worker, other result", "with s := thread.scope() { with q := thread.scope() { w := q.spawn(hushed, s)? }; LOAN }", false},

		// A closure can start a borrower after another callback, or after
		// an earlier invocation of itself, has left a result to this scope.
		{"loan in callback", "SCOPE { around(s, |q: view[Scope]| { a := q.spawn(make); match s.spawn(look, n) { Ok(c) => {}; Err(e) => {} } }) }", true},
		{"loan in second callback", "SCOPE { two(s, |q: view[Scope]| { a := q.spawn(make) }, || { match s.spawn(look, n) { Ok(c) => {}; Err(e) => {} } }) }", true},
		{"loan before callbacks", "SCOPE { LOAN; two(s, |q: view[Scope]| { a := q.spawn(make) }, || {}) }", false},
		{"captured callback", "SCOPE { LOAN; own_wrap(|q: view[Scope]| { a := q.spawn(make) }) }", true},
		{"captured callback, other result", "SCOPE { LOAN; own_wrap(|q: view[Scope]| { a := q.spawn(hush) }) }", false},
		{"worker callback", "SCOPE { with q := thread.scope() { w := q.spawn(calls, s, helper)? }; LOAN }", true},
		{"worker callback, other result", "SCOPE { with q := thread.scope() { w := q.spawn(calls, s, hushed)? }; LOAN }", false},

		// what a helper does to scopes of its own
		{"inner scope before loan", "SCOPE { local(s); LOAN }", false},
		{"inner scope during loan", "SCOPE { LOAN; local(s) }", true},
		{"local helper", "SCOPE { local_helper(s); LOAN }", false},
		{"local helper during loan", "SCOPE { LOAN; local_helper(s) }", true},
		{"borrowed scope", "SCOPE { borrowed(s); LOAN }", true},
		{"borrowed scope after loan", "SCOPE { LOAN; borrowed(s) }", false},
		{"captured outer scope", "SCOPE { captured(s); LOAN }", true},
		{"mixed local and borrowed", "SCOPE { mixed(s); LOAN }", true},
		{"private before loan", "SCOPE { own_scope(s); LOAN }", false},
		{"private during loan", "SCOPE { LOAN; own_scope(s) }", true},
		{"scope kept past loan", "var kept: Scope; SCOPE { LOAN; kept = open() }", false},
		{"scope dropped during loan", "SCOPE { LOAN; kept := open() }", true},
		{"handle handed to later worker can drop on failure", "SCOPE { a := s.spawn(make)?; LOAN; k := s.spawn(pass, a)? }", true},
		{"helper's helper, other result", "SCOPE { LOAN; quiet_helper() }", false},
		{"helper's helper", "SCOPE { LOAN; loud_helper() }", true},
		{"unbound scope, other result", "SCOPE { LOAN; quiet_scope() }", false},
		{"unbound scope", "SCOPE { LOAN; loud_scope() }", true},
		{"scope in a field", "SCOPE { LOAN; lent_field() }", true},
		{"returned scope", "with o := thread.scope() { with s := open() { OUT } }", true},
		{"returned scope, other result", "with o := thread.scope() { with s := open_quiet() { OUT } }", false},
		{"moved and refilled", "KEEP; t := q; q = thread.scope(); DROP", false},
		{"move chain", "KEEP; t := move q; q = thread.scope(); var v: Scope; v = t; DROP", false},
		{"moved then closed", "KEEP; t := q; q = thread.scope(); close(t); DROP", true},
		{"conditional close", "KEEP; if b { close(q); q = thread.scope() }; DROP", true},
		{"same move on both paths", "KEEP; var t: Scope; if b { t = q } else { t = move q }; q = thread.scope(); DROP", false},
		{"different owners", "KEEP; var t: Scope; if b { t = q } else { close(q); t = thread.scope() }; q = thread.scope(); DROP", true},
		{"replaced same field", "DUO; w.a = thread.scope(); DROP", true},
		{"replaced other field", "DUO; w.b = thread.scope(); DROP", false},
		{"field replaced one path", "DUO; if b { w.b = thread.scope() } else { w.a = thread.scope() }; DROP", true},
		{"field after move", "DUO; t := w; t.b = thread.scope(); DROP", false},
		{"field after replacement", "DUO; t := w; t.a = thread.scope(); DROP", true},
		{"edited same field", "DUO; reset(w.a); DROP", true},
		{"edited other field", "DUO; reset(w.b); DROP", false},
		{"unused edit", "KEEP; poke(q); DROP", false},
		{"real edit", "KEEP; reset(q); DROP", true},
		{"forwarded edit", "KEEP; forward_reset(q); DROP", true},
		{"closure edit", "KEEP; run(|| { reset(q) }); DROP", true},
		{"closed on a loop path", "KEEP; while b { close(q); q = thread.scope() }; DROP", true},
		{"drop during outer loan", "KEEP; t := q; q = thread.scope(); SCOPE { LOAN; drop(j); drop(t) }", true},
		{"consumed scope", "SCOPE { q := thread.scope(); { a := q.spawn(make) }; LOAN; close(move q) }", true},
		{"replaced scope", "with o := thread.scope() { with s := thread.scope() { q := thread.scope(); { a := q.spawn(make)? }; s = move q; OUT } }", true},
		{"replaced scope, other result", "with o := thread.scope() { with s := thread.scope() { q := thread.scope(); { a := q.spawn(hush)? }; s = move q; OUT } }", false},
		{"returns its result", "SCOPE { LOAN; r = taken_result()? }", false},

		// what a helper does to a handle it is given
		{"joined before clear", "VEC; SCOPE { a := s.spawn(make)?; k := finish(a); v.clear(); LOAN }", false},
		{"generic joined before clear", "VEC; SCOPE { a := s.spawn(make)?; k := finish_generic(a); v.clear(); LOAN }", false},
		{"conditional join", "VEC; SCOPE { a := s.spawn(make)?; k := sometimes(a,b); v.clear(); LOAN }", true},
		{"forwarded before clear", "VEC; SCOPE { a := s.spawn(make)?; v.push(pass(a)); v.clear(); LOAN }", true},
		{"joined during loan", "VEC; SCOPE { a := s.spawn(make)?; LOAN; k := finish(a); v.clear() }", true},
		{"finished", "SCOPE { a := s.spawn(make)?; k := finish(a); LOAN }", false},
		{"dropped", "SCOPE { a := s.spawn(make)?; give(a); LOAN }", true},
		{"dropped on failure", "SCOPE { a := s.spawn(make)?; match maybe(a, b) { Ok(j) => { r = j.get() }; Err(e) => return Err(e) }; LOAN }", true},
		{"identity", "SCOPE { a := s.spawn(make)?; q := identity(a); LOAN; r = q.get() }", false},
		{"generic drop", "SCOPE { a := s.spawn(make)?; relay(a); LOAN }", true},
		{"worker finishes", "SCOPE { { a := s.spawn(make)?; q := s.spawn(finish, a)? }; LOAN }", false},
		{"worker drops", "SCOPE { { a := s.spawn(make)?; q := s.spawn(give, a)? }; LOAN }", true},
		{"failed worker drops", "SCOPE { { a := s.spawn(make)?; q := s.spawn(finish, a) }; LOAN }", true},
		{"failed worker in an arm", "SCOPE { a := s.spawn(make)?; match s.spawn(finish, a) { Ok(q) => {}; Err(e) => {} }; LOAN }", true},
		{"failed worker in a wildcard", "SCOPE { a := s.spawn(make)?; match s.spawn(finish, a) { _ => {} }; LOAN }", true},
		{"failed worker leaves", "SCOPE { a := s.spawn(make)?; match s.spawn(finish, a) { Ok(q) => {}; Err(e) => return Err(e) }; LOAN }", false},
		{"worker passes back after the loan", "SCOPE { LOAN; { a := s.spawn(make)?; q := s.spawn(pass, a)? } }", false},
		{"worker passes back", "SCOPE { { a := s.spawn(make)?; q := s.spawn(pass, a)? }; LOAN }", true},
		{"handle held here", "SCOPE { a := s.spawn(make)?; { w := Vec[Join[Res]].new(); drain(w) }; k := finish(a); LOAN }", false},

		{"handle held over a loop", "VEC; SCOPE { a := s.spawn(make)?; while b { v.clear() }; LOAN; r = a.get() }", false},
		{"handle in a kept result", "with o := thread.scope() { a := o.spawn(make)?; var h: Join[Join[Res]]; SCOPE { h = s.spawn(pass, a)? }; drop(h); OUT }", true},
		{"handle in a kept result, earlier loan", "with o := thread.scope() { OUT; a := o.spawn(make)?; var h: Join[Join[Res]]; SCOPE { h = s.spawn(pass, a)? }; r = h.get().get() }", false},

		// Different spawns can initialize the same local on disjoint paths.
		{"branch held", "VEC; SCOPE { PICK; v.clear(); LOAN; r = k.get() }", false},
		{"branch abandoned", "VEC; SCOPE { PICK; v.clear(); LOAN }", true},
		{"branch explicit drop", "VEC; SCOPE { PICK; drop(k); v.clear(); LOAN }", true},
		{"branch partially joined", "VEC; SCOPE { PICK; if b { x := k.get() } else { v.push(k) }; v.clear(); LOAN }", true},
		{"branch both joined", "VEC; SCOPE { PICK; if b { x := k.get() } else { y := k.get() }; v.clear(); LOAN }", false},
		{"branch moved then refilled", "VEC; SCOPE { PICK; if b { v.push(k); k = s.spawn(make)? }; v.clear(); LOAN; r = k.get() }", true},
		{"branch get leaves other", "VEC; SCOPE { PICK; if b { v.push(k); k = s.spawn(make)? }; x := k.get(); v.clear(); LOAN }", true},
		{"branch joined and refilled", "VEC; SCOPE { PICK; if b { x := k.get(); k = s.spawn(make)? }; v.clear(); LOAN; r = k.get() }", false},
		{"branch alias", "VEC; SCOPE { var k: Join[Res]; j := s.spawn(make)?; if b { k = j } else { v.push(j); k = s.spawn(make)? }; v.clear(); LOAN; r = k.get() }", true},
		{"branch replace", "VEC; SCOPE { PICK; v.push(replace(k, s.spawn(make)?)); v.clear(); LOAN; r = k.get() }", true},
		{"branch overwrite", "VEC; SCOPE { PICK; k = s.spawn(make)?; v.clear(); LOAN; r = k.get() }", true},
		{"branch closure", "VEC; SCOPE { PICK; run(|| { match s.spawn(make) { Ok(j) => { v.push(replace(k, j)) }; Err(e) => {} } }); v.clear(); LOAN; r = k.get() }", true},
		{"branch loop", "VEC; SCOPE { PICK; while b { v.clear(); v.push(k); k = s.spawn(make)? }; LOAN; r = k.get() }", true},
		{"branch loop fresh", "VEC; SCOPE { while b { PICK; v.clear(); v.push(k) }; LOAN }", true},
		// containers
		{"kept", "VEC; SCOPE { v.push(s.spawn(make)?); LOAN }", false},
		{"kept by a helper", "VEC; SCOPE { fill_handles(s, v)?; LOAN }", false},
		{"inspected", "VEC; SCOPE { v.push(s.spawn(make)?); k := count(v); LOAN }", false},
		{"cleared", "VEC; SCOPE { v.push(s.spawn(make)?); v.clear(); LOAN }", true},
		{"cleared by a helper", "VEC; SCOPE { fill_handles(s, v)?; drain(v); LOAN }", true},
		{"cleared by the next iteration", "VEC; SCOPE { while b { v.clear(); v.push(s.spawn(make)?) }; LOAN }", true},
		{"cleared by the next condition", "VEC; SCOPE { while emptied(v) { v.push(s.spawn(make)?) }; LOAN }", true},
		{"cleared before a later exit", "VEC; with o := thread.scope() { SCOPE { v.push(s.spawn(make)?); OUT; while true { if b { return Ok(()) }; v.clear() } } }", true},
		{"cleared before a loan on a later exit", "VEC; SCOPE { v.push(s.spawn(make)?); while true { if b { LOAN; return Ok(()) }; v.clear() } }", true},
		{"cleared in a closure", "VEC; SCOPE { v.push(s.spawn(make)?); run(|| { v.clear() }); LOAN }", true},
		{"kept over a loop", "VEC; SCOPE { while b { v.push(s.spawn(make)?) }; LOAN }", false},
		{"stored in a closure", "VEC; SCOPE { run(|| { match s.spawn(make) { Ok(a) => v.push(a); Err(e) => {} } }); LOAN }", false},
		{"stored in a closure and cleared", "VEC; SCOPE { run(|| { match s.spawn(make) { Ok(a) => v.push(a); Err(e) => {} } }); v.clear(); LOAN }", true},
		// A worker can take ownership only after startup succeeds.
		{"worker gets handle", "VEC; SCOPE { a := s.spawn(make)?; w := s.spawn(finish, a)?; v.clear(); LOAN }", false},
		{"worker startup fails", "SCOPE { a := s.spawn(make)?; LOAN; w := s.spawn(finish, a)? }", true},
		{"wildcard success", "SCOPE { a := s.spawn(make)?; match s.spawn(finish, a) { Err(e) => return Err(e); _ => {} }; LOAN }", false},
		{"wildcard failure", "SCOPE { a := s.spawn(make)?; match s.spawn(finish, a) { Ok(w) => return Ok(()); _ => {} }; LOAN }", true},
		// Unrelated mutex operations cannot expose a local handle.
		{"unreachable stash", "VEC; SCOPE { v.push(s.spawn(make)?); LOAN }", false},
		{"other mutex payload", "m := Mutex[Vec[Join[Quiet]]].new(Vec[Join[Quiet]].new()); VEC; SCOPE { v.push(s.spawn(make)?); LOAN }", false},
		{"mutex but still held", "MTX; var k: Join[Res]; SCOPE { k = s.spawn(make)?; LOAN }", false},
		{"mutex helper", "MTX; SCOPE { a := s.spawn(make)?; stash(m, a); LOAN }", true},
		{"mutex callback", "MTX; SCOPE { around(s, |q: view[Scope]| { match q.spawn(make) { Ok(a) => stash(m, a); Err(e) => {} } }); LOAN }", true},
		// another thread can take a handle out of a mutex at any time
		{"mutex", "m := Mutex[Vec[Join[Res]]].new(Vec[Join[Res]].new()); SCOPE { a := s.spawn(make)?; with g := m.lock() { g.push(a) }; LOAN }", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := expand.Replace(tc.body)
			decl := ""
			if strings.Contains(body, "r = ") {
				decl = "var r: Res; "
			}
			verifyDrop(t, pre+"func f(b: bool) -> Result[(), SpawnErr] { "+decl+body+"; return Ok(()) }\n", tc.bad, len(pre))
		})
	}
}

func TestScopedResultBoundCalls(t *testing.T) {
	const pre = `module t
thread_local n: u8 = 0u8
func add(x: edit[u8]) { x = 1u8 }
func touch() { n = 2u8 }
struct Item nocopy { v: u8 }
impl Item { destructor(edit self) { touch() } }
struct Wrap[T] nocopy { v: T }
func make() -> Item { return Item { v: 1u8 } }
func num() -> u8 { return 1u8 }
func wrap[T: Send](f: func() -> T) -> Wrap[T] { return Wrap[T] { v: f() } }
interface Spawn { func go(view self, s: view[Scope]) }
struct Maker[U: Send] { f: func() -> U }
impl[U: Send] Spawn for Maker[U] {
    func go(view self, s: view[Scope]) { j := s.spawn(self.f) }
}
struct Wrapped[U: Send] { f: func() -> U }
impl[U: Send] Spawn for Wrapped[U] {
    func go(view self, s: view[Scope]) { j := s.spawn(wrap[U], self.f) }
}
interface Runner { func go[U: Send](view self, s: view[Scope], f: func() -> U) }
struct Run {}
impl Runner for Run {
    func go[V: Send](view self, s: view[Scope], f: func() -> V) { j := s.spawn(f) }
}
impl Runner for u32 {
    func go[V: Send](view self, s: view[Scope], f: func() -> V) { j := s.spawn(f) }
}
`
	const helpers = `
func use[T: Spawn](x: view[T]) -> Result[(), SpawnErr] {
    with s := thread.scope() { x.go(s); l := s.spawn(add, n)? }
    return Ok(())
}
func relay[T: Spawn](x: view[T]) { e := use(x) }
func unrelated[T: Spawn](x: view[T]) {}
func run_it[R: Runner](r: view[R]) -> Result[(), SpawnErr] {
    with s := thread.scope() { r.go(s, make); l := s.spawn(add, n)? }
    return Ok(())
}
`
	for _, tc := range []struct {
		name, body string
		bad        bool
	}{
		{"owner", "g := Maker[Item] { f: make }; e := use(g)", true},
		{"wrapped", "g := Wrapped[Item] { f: make }; e := use(g)", true},
		{"method", "r := Run {}; e := run_it(r)", true},
		{"primitive", "r := 1u32; e := run_it(r)", true},
		{"forwarded", "g := Maker[Item] { f: make }; relay(g)", true},
		{"plain", "g := Wrapped[u8] { f: num }; e := use(g)", false},
		{"distinct bounds", "g := Maker[Item] { f: make }; unrelated(g); x := Maker[u8] { f: num }; relay(x)", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			verifyDrop(t, pre+helpers+"func main() { "+tc.body+" }\n", tc.bad, len(pre))
		})
	}
}
