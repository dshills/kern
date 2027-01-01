package tests

import (
	"strings"
	"testing"
)

// A scope can be lent to a closure or to a worker, and a callee can lend
// its own. Handles can sit in storage that other threads reach, stay in a
// variable, or die with a spawn that failed. Each case follows one result
// to the join that destroys it, or shows that none does. As in
// TestSelfhostAbandonedResults, each case edits only touch. The rejected
// programs race: check them, never run them.
func TestSelfhostLentScopes(t *testing.T) {
	const header = `module app
thread_local n: u8 = 0u8
thread_local other: u8 = 0u8
func look(x: view[u8]) {}
func run(f: closure()) { f() }
struct Res nocopy { v: u8 }
impl Res { destructor(edit self) { touch() } }
struct Quiet nocopy { v: u8 }
impl Quiet { destructor(edit self) { other = 1u8 } }
func make() -> Res { return Res { v: 0u8 } }
func hush() -> Quiet { return Quiet { v: 0u8 } }
func num() -> u8 { return 1u8 }
func wrap[T: Send](x: own T) -> T { return x }
func pass(j: own Join[Res]) -> Join[Res] { return j }
func finish(j: own Join[Res]) -> u8 { x := j.get(); return 1u8 }
func give(j: own Join[Res]) {}
func discard[T](x: own T) {}
func helper(s: view[Scope]) { a := s.spawn(make) }
func hushed(s: view[Scope]) { a := s.spawn(hush) }
func around(s: view[Scope], f: closure(view[Scope])) { f(s) }
func drain(v: edit[Vec[Join[Res]]]) { v.clear() }
func open() -> Scope { q := thread.scope(); { a := q.spawn(make) }; return q }
func open_quiet() -> Scope { q := thread.scope(); { a := q.spawn(hush) }; return q }
func close(q: own Scope) {}
func open_cl(f: closure(view[Scope])) { with q := thread.scope() { f(q) } }
func owns(f: func(view[Scope])) { with q := thread.scope() { f(q) } }
func owns_fwd(f: func(view[Scope])) { owns(f) }
func own_fwd(f: closure(view[Scope])) { open_cl(f) }
func own_wrap(f: closure(view[Scope])) { with q := thread.scope() { around(q, |p: view[Scope]| { f(p) }) } }
func twice(s: view[Scope], f: closure(view[Scope])) { around(s, f); around(s, f) }
func outr(s: view[Scope]) { around(s, |q: view[Scope]| { a := q.spawn(make) }) }
func outr_local(s: view[Scope]) { with t := thread.scope() { around(t, |q: view[Scope]| { a := q.spawn(make) }) } }
func outr_worker(s: view[Scope]) -> Result[(), SpawnErr] { with t := thread.scope() { w := t.spawn(helper, s)? }; return Ok(()) }
func eat(s: own Scope) { a := s.spawn(make) }
func hand(s: view[Scope]) -> Result[Join[Res], SpawnErr] { return s.spawn(make) }
func with_ret(s: view[Scope], f: closure(view[Scope]) -> Result[Join[Res], SpawnErr]) { x := f(s) }
func keep_ret(s: view[Scope], f: closure(view[Scope]) -> Result[Join[Res], SpawnErr]) -> Result[Join[Res], SpawnErr] { return f(s) }
func two(s: view[Scope], f: closure(view[Scope]), g: closure()) { f(s); g() }
func call_it(s: view[Scope], f: func(view[Scope])) { f(s) }
interface Go { func go(view self, s: view[Scope]) }
struct Loud { x: u8 }
struct Mute { x: u8 }
impl Go for Loud { func go(view self, s: view[Scope]) { helper(s) } }
impl Go for Mute { func go(view self, s: view[Scope]) { hushed(s) } }
func drive_own[T: Go](t: view[T]) { with q := thread.scope() { t.go(q) } }
struct Carry nocopy { s: Scope }
struct Two nocopy { a: Scope; b: Scope }
func reset(s: edit[Scope]) { s = thread.scope() }
func poke(s: edit[Scope]) {}
func same(s: own Scope) -> Scope { return s }
func openw() -> Carry { q := thread.scope(); { a := q.spawn(make) }; return Carry { s: q } }
func local_only(s: view[Scope]) { q := thread.scope(); { a := q.spawn(make) } }
func late() -> Scope { q := thread.scope(); a := q.spawn(make); return q }
func store_cl(a: own Join[Res], f: closure(own Join[Res])) { f(a) }
func store_sl(a: own Join[Res], xs: edit[]Join[Res]) { xs[0usize] = a }
func keep_in(a: own Join[Res], v: edit[Vec[Join[Res]]]) { v.push(a) }
func scopes_in(v: edit[Vec[Scope]], s: own Scope) { v.push(s) }
`
	// Bodies that use a mutex of handles can share any handle they move.
	const mutexes = `func stash(m: view[Mutex[Vec[Join[Res]]]], a: own Join[Res]) { with g := m.lock() { g.push(a) } }
func stash_new(m: view[Mutex[Vec[Join[Res]]]], s: view[Scope]) { match s.spawn(make) { Ok(a) => stash(m, a); Err(e) => {} } }
func drain_far(v: edit[Vec[Join[Res]]]) { with q := thread.scope() { w := q.spawn(drain, v) } }
func count_far(v: edit[Vec[Join[Res]]]) { with q := thread.scope() { w := q.spawn(num) } }
`
	expand := strings.NewReplacer(
		"NEST", "with o := thread.scope()",
		"SCOPE", "with s := thread.scope()",
		"LOAN", "c := s.spawn(look, n)?",
		"OUT", "c := o.spawn(look, n)?",
		"VEC", "v := Vec[Join[Res]].new()",
		"MTX", "m := Mutex[Vec[Join[Res]]].new(Vec[Join[Res]].new())",
	)
	for _, tc := range []struct {
		name, body string
		conflict   bool
	}{
		{"closure", "SCOPE { around(s, |q: view[Scope]| { a := q.spawn(make) }); LOAN }", true},
		{"closure, other result", "SCOPE { around(s, |q: view[Scope]| { a := q.spawn(hush) }); LOAN }", false},
		{"worker", "SCOPE { with q := thread.scope() { w := q.spawn(helper, s)? }; LOAN }", true},
		{"mutex", "MTX; SCOPE { a := s.spawn(make)?; with g := m.lock() { g.push(a) }; LOAN }", true},
		{"failed worker leaves", "SCOPE { a := s.spawn(make)?; match s.spawn(finish, a) { Ok(q) => {}; Err(e) => return Err(e) }; LOAN }", false},
		{"handle held here", "SCOPE { a := s.spawn(make)?; { w := Vec[Join[Res]].new(); drain(w) }; k := finish(a); LOAN }", false},
		{"handle held over a loop", "VEC; SCOPE { a := s.spawn(make)?; while b { v.clear() }; LOAN; r = a.get() }", false},
		{"shared: kept", "VEC; SCOPE { v.push(s.spawn(make)?); LOAN }", false},
		{"shared: finished", "SCOPE { a := s.spawn(make)?; k := finish(a); LOAN }", false},
		{"shared: drain far", "VEC; SCOPE { v.push(s.spawn(make)?); drain_far(v); LOAN }", true},
		{"shared: count far", "VEC; SCOPE { v.push(s.spawn(make)?); count_far(v); LOAN }", false},
		{"shared: worker", "MTX; SCOPE { a := s.spawn(make)?; w := s.spawn(stash, m, a)?; LOAN }", true},
		{"shared: closure", "MTX; SCOPE { around(s, |q: view[Scope]| { match q.spawn(make) { Ok(a) => { with g := m.lock() { g.push(a) } }; Err(e) => {} } }); LOAN }", true},
		{"closure: before", "SCOPE { LOAN; around(s, |q: view[Scope]| { a := q.spawn(make) }) }", false},
		{"closure: outer loan", "NEST { SCOPE { around(s, |q: view[Scope]| { a := q.spawn(make) }); OUT } }", true},
		{"closure: outer loan first", "NEST { OUT; SCOPE { around(s, |q: view[Scope]| { a := q.spawn(make) }) } }", true},
		{"closure: other scope", "NEST { SCOPE { around(o, |q: view[Scope]| { a := q.spawn(make) }); LOAN } }", false},
		{"closure: twice", "SCOPE { twice(s, |q: view[Scope]| { a := q.spawn(make) }); LOAN }", true},
		{"closure: kept", "VEC; SCOPE { around(s, |q: view[Scope]| { match q.spawn(make) { Ok(a) => v.push(a); Err(e) => {} } }); LOAN }", false},
		{"closure: kept cleared", "VEC; SCOPE { around(s, |q: view[Scope]| { match q.spawn(make) { Ok(a) => v.push(a); Err(e) => {} } }); LOAN; v.clear() }", true},
		{"closure: taken", "SCOPE { around(s, |q: view[Scope]| { match q.spawn(make) { Ok(a) => { x := a.get() }; Err(e) => {} } }); LOAN }", false},
		{"closure: branch", "SCOPE { around(s, |q: view[Scope]| { if b { a := q.spawn(make) } }); LOAN }", true},
		{"closure: early return", "SCOPE { around(s, |q: view[Scope]| { if b { a := q.spawn(make); return }; k := num() }); LOAN }", true},
		{"closure: helper inside", "SCOPE { around(s, |q: view[Scope]| { helper(q) }); LOAN }", true},
		{"closure: helper inside quiet", "SCOPE { around(s, |q: view[Scope]| { hushed(q) }); LOAN }", false},
		{"closure: nested", "SCOPE { around(s, |q: view[Scope]| { around(q, |p: view[Scope]| { a := p.spawn(make) }) }); LOAN }", true},
		{"closure: nested quiet", "SCOPE { around(s, |q: view[Scope]| { around(q, |p: view[Scope]| { a := p.spawn(hush) }) }); LOAN }", false},
		{"closure: loan inside", "SCOPE { around(s, |q: view[Scope]| { a := q.spawn(make); match s.spawn(look, n) { Ok(c) => {}; Err(e) => {} } }) }", true},
		{"closure: returned dropped", "SCOPE { with_ret(s, |q: view[Scope]| { return q.spawn(make) }); LOAN }", true},
		{"closure: returned kept", "SCOPE { a := keep_ret(s, |q: view[Scope]| { return q.spawn(make) })?; LOAN; r = a.get() }", false},
		{"closure: returned dropped after", "SCOPE { a := keep_ret(s, |q: view[Scope]| { return q.spawn(make) })?; LOAN }", true},
		{"closure: wrapper", "SCOPE { outr(s); LOAN }", true},
		{"closure: wrapper before", "SCOPE { LOAN; outr(s) }", false},
		{"closure: wrapper local", "SCOPE { outr_local(s); LOAN }", false},
		{"closure: wrapper local inner", "SCOPE { LOAN; outr_local(s) }", true},
		{"closure: two", "SCOPE { two(s, |q: view[Scope]| { a := q.spawn(make) }, || { match s.spawn(look, n) { Ok(c) => {}; Err(e) => {} } }) }", true},
		{"closure: loop", "SCOPE { while b { LOAN; around(s, |q: view[Scope]| { a := q.spawn(make) }) } }", true},
		{"own scope: closure", "SCOPE { LOAN; open_cl(|q: view[Scope]| { a := q.spawn(make) }) }", true},
		{"own scope: closure quiet", "SCOPE { LOAN; open_cl(|q: view[Scope]| { a := q.spawn(hush) }) }", false},
		{"own scope: closure no loan", "SCOPE { open_cl(|q: view[Scope]| { a := q.spawn(make) }); LOAN }", false},
		{"own scope: func", "SCOPE { LOAN; owns(helper) }", true},
		{"own scope: func quiet", "SCOPE { LOAN; owns(hushed) }", false},
		{"own scope: func fwd", "SCOPE { LOAN; owns_fwd(helper) }", true},
		{"own scope: cl fwd", "SCOPE { LOAN; own_fwd(|q: view[Scope]| { a := q.spawn(make) }) }", true},
		{"own scope: cl wrap", "SCOPE { LOAN; own_wrap(|q: view[Scope]| { a := q.spawn(make) }) }", true},
		{"own scope: bound", "SCOPE { LOAN; l := Loud { x: 1u8 }; drive_own(l) }", true},
		{"own scope: bound quiet", "SCOPE { LOAN; l := Mute { x: 1u8 }; drive_own(l) }", false},
		{"own scope: value", "SCOPE { LOAN; h := owns; h(helper) }", true},
		{"worker: quiet", "SCOPE { with q := thread.scope() { w := q.spawn(hushed, s)? }; LOAN }", false},
		{"worker: before", "SCOPE { LOAN; with q := thread.scope() { w := q.spawn(helper, s)? } }", false},
		{"worker: inside", "SCOPE { with q := thread.scope() { w := q.spawn(helper, s)?; LOAN } }", true},
		{"worker: same scope", "SCOPE { w := s.spawn(helper, s)?; LOAN }", true},
		{"worker: outer", "NEST { OUT; SCOPE { with q := thread.scope() { w := q.spawn(helper, s)? } } }", true},
		{"worker: other", "NEST { SCOPE { with q := thread.scope() { w := q.spawn(helper, o)? }; LOAN } }", false},
		{"worker: hand", "SCOPE { with q := thread.scope() { w := q.spawn(hand, s)? }; LOAN }", true},
		{"worker: hand kept", "SCOPE { var h: Result[Join[Res], SpawnErr]; with q := thread.scope() { w := q.spawn(hand, s)?; h = w.get() }; LOAN; match move h { Ok(a) => { r = a.get() }; Err(e) => return Err(e) } }", false},
		{"worker: hand kept2", "SCOPE { with q := thread.scope() { w := q.spawn(hand, s)?; h := w.get()?; LOAN; r = h.get() } }", false},
		{"worker: wrapper", "SCOPE { outr_worker(s)?; LOAN }", true},
		{"worker: wrapper before", "SCOPE { LOAN; outr_worker(s)? }", false},
		{"worker: func arg", "SCOPE { with q := thread.scope() { w := q.spawn(call_it, s, helper)? }; LOAN }", true},
		{"worker: func arg quiet", "SCOPE { with q := thread.scope() { w := q.spawn(call_it, s, hushed)? }; LOAN }", false},
		{"worker: failed", "SCOPE { with q := thread.scope() { match q.spawn(helper, s) { Ok(w) => {}; Err(e) => { LOAN; return Ok(()) } } } }", false},
		{"worker: ignored", "SCOPE { with q := thread.scope() { q.spawn(helper, s)? }; LOAN }", true},
		{"eaten", "SCOPE { LOAN; eat(thread.scope()) }", true},
		{"eaten: named", "SCOPE { LOAN; q := thread.scope(); eat(q) }", true},
		{"eaten: first", "SCOPE { eat(thread.scope()); LOAN }", false},
		{"shared: before", "MTX; SCOPE { LOAN; a := s.spawn(make)?; with g := m.lock() { g.push(a) } }", false},
		{"shared: helper", "MTX; SCOPE { a := s.spawn(make)?; stash(m, a); LOAN }", true},
		{"shared: helper spawns", "MTX; SCOPE { stash_new(m, s); LOAN }", true},
		{"shared: taken", "MTX; SCOPE { a := s.spawn(make)?; { x := a.get() }; LOAN }", false},
		{"shared: held", "MTX; SCOPE { a := s.spawn(make)?; LOAN; r = a.get() }", false},
		{"shared: held past", "MTX; var k: Join[Res]; SCOPE { k = s.spawn(make)?; LOAN }", false},
		{"shared: other type", "m := Mutex[Vec[Join[Quiet]]].new(Vec[Join[Quiet]].new()); VEC; SCOPE { v.push(s.spawn(make)?); LOAN }", false},
		{"shared: result", "SCOPE { m := Mutex[Vec[u8]].new(Vec[u8].new()); VEC; v.push(s.spawn(make)?); drop(v); k := num() }", false},
		{"shared: outer", "MTX; NEST { SCOPE { a := s.spawn(make)?; stash(m, a) }; OUT; k := num() }", false},
		{"held: loop old", "VEC; SCOPE { while b { a := s.spawn(make)?; v.clear(); v.push(a) }; LOAN }", true},
		{"held: loop taken", "VEC; SCOPE { while b { a := s.spawn(make)?; v.clear(); { x := a.get() } }; LOAN }", false},
		{"held: match", "VEC; SCOPE { match s.spawn(make) { Ok(a) => { v.clear(); LOAN; r = a.get() }; Err(e) => return Err(e) } }", false},
		{"held: closure edit", "VEC; SCOPE { a := s.spawn(make)?; run(|| { match s.spawn(make) { Ok(j) => { a = j }; Err(e) => {} } }); LOAN }", true},
		{"held: replaced", "VEC; SCOPE { a := s.spawn(make)?; v.push(replace(a, s.spawn(make)?)); v.clear(); LOAN; k := finish(a) }", true},
		{"held: moved then clear", "VEC; SCOPE { a := s.spawn(make)?; v.push(a); v.clear(); LOAN }", true},
		{"failed: err loan", "SCOPE { match s.spawn(make) { Ok(a) => { r = a.get() }; Err(e) => { LOAN; return Ok(()) } } }", false},
		{"failed: err then loan", "SCOPE { a := s.spawn(make)?; match s.spawn(finish, a) { Ok(q) => return Ok(()); Err(e) => {} }; LOAN }", true},
		{"failed: wild after ok", "SCOPE { a := s.spawn(make)?; match s.spawn(finish, a) { Ok(q) => {}; _ => return Ok(()) }; LOAN }", false},
		{"failed: wild after ok bad", "SCOPE { a := s.spawn(make)?; match s.spawn(finish, a) { Ok(q) => return Ok(()); _ => {} }; LOAN }", true},
		{"failed: wild after err", "SCOPE { a := s.spawn(make)?; match s.spawn(finish, a) { Err(e) => return Err(e); _ => {} }; LOAN }", false},
		{"failed: ok drops", "SCOPE { match s.spawn(make) { Err(e) => return Err(e); _ => {} }; LOAN }", true},
		{"failed: nested arg", "SCOPE { match s.spawn(finish, s.spawn(make)?) { Ok(q) => return Ok(()); Err(e) => {} }; LOAN }", true},
		{"failed: nested arg ok", "SCOPE { match s.spawn(finish, s.spawn(make)?) { Ok(q) => {}; Err(e) => return Err(e) }; LOAN }", false},
		{"failed: detached", "SCOPE { a := s.spawn(make)?; match thread.spawn(give, a) { Ok(q) => { k := q.join() }; Err(e) => return Err(e) }; LOAN }", true},
		{"run: loan then make", "SCOPE { run(|| { match s.spawn(look, n) { Ok(c) => {}; Err(e) => {} }; a := s.spawn(make) }) }", true},
		{"moved scope: edit", "s := thread.scope(); { a := s.spawn(make)? }; NEST { OUT; reset(s) }", true},
		{"moved scope: edit poke", "s := thread.scope(); { a := s.spawn(make)? }; NEST { OUT; poke(s) }; k := 1u8", false},
		{"moved scope: edit empty", "s := thread.scope(); NEST { OUT; reset(s) }", false},
		// A surviving Join owns its result once the original scope ends.
		// Reusing the same slot cannot put that handle back on an open scope.
		{"moved scope: kept handle retire one arm", "s := thread.scope(); k := s.spawn(make)?; if b { close(s); s = thread.scope() }; NEST { OUT; drop(k) }", true},
		{"moved scope: kept handle retire one arm drop", "s := thread.scope(); k := s.spawn(make)?; if b { drop(s); s = thread.scope() }; NEST { OUT; drop(k) }", true},
		{"moved scope: kept handle retire direct", "s := thread.scope(); k := s.spawn(make)?; close(s); s = thread.scope(); NEST { OUT; drop(k) }", true},
		{"moved scope: kept handle retire moved", "s := thread.scope(); k := s.spawn(make)?; close(s); NEST { OUT; drop(k) }", true},
		{"moved scope: kept handle retire moved safe", "s := thread.scope(); k := s.spawn(make)?; t := s; s = thread.scope(); NEST { OUT; drop(k) }", false},
		{"moved scope: kept handle retire moved quiet", "s := thread.scope(); k := s.spawn(hush)?; if b { close(s); s = thread.scope() }; NEST { OUT; drop(k) }", false},
		{"moved scope: kept handle field same", "w := Two { a: thread.scope(), b: thread.scope() }; k := w.a.spawn(make)?; w.a = thread.scope(); NEST { OUT; drop(k) }", true},
		{"moved scope: kept handle field other", "w := Two { a: thread.scope(), b: thread.scope() }; k := w.a.spawn(make)?; w.b = thread.scope(); NEST { OUT; drop(k) }", false},
		{"moved scope: kept handle edit same", "s := thread.scope(); k := s.spawn(make)?; reset(s); NEST { OUT; drop(k) }", true},
		{"moved scope: kept handle edit other", "s := thread.scope(); k := s.spawn(make)?; poke(s); NEST { OUT; drop(k) }", false},
		{"moved scope: take kept", "s := thread.scope(); { a := s.spawn(make)? }; var t: Scope; NEST { OUT; t = replace(s, thread.scope()) }", false},
		{"moved scope: take bound", "s := thread.scope(); { a := s.spawn(make)? }; NEST { OUT; t := replace(s, thread.scope()) }", true},
		{"moved scope: moved kept", "s := thread.scope(); { a := s.spawn(make)? }; var t: Scope; NEST { OUT; k := num() }; t = s", false},
		{"moved scope: struct", "NEST { s := thread.scope(); { a := s.spawn(make)? }; w := Carry { s: s }; OUT }", true},
		{"moved scope: struct kept", "s := thread.scope(); { a := s.spawn(make)? }; w := Carry { s: s }; NEST { OUT }", false},
		{"moved scope: two field", "w := Two { a: thread.scope(), b: thread.scope() }; { a := w.b.spawn(make)? }; w.a = thread.scope(); NEST { OUT; drop(w) }", true},
		{"moved scope: vec", "NEST { vs := Vec[Scope].new(); s := thread.scope(); { a := s.spawn(make)? }; vs.push(s); OUT }", true},
		{"moved scope: vec far", "NEST { vs := Vec[Scope].new(); s := thread.scope(); { a := s.spawn(make)? }; scopes_in(vs, s); OUT }", true},
		{"moved scope: vec kept", "vs := Vec[Scope].new(); s := thread.scope(); { a := s.spawn(make)? }; vs.push(s); NEST { OUT }", false},
		{"moved scope: identity", "NEST { s := thread.scope(); { a := s.spawn(make)? }; t := same(s); OUT }", true},
		{"moved scope: two open", "NEST { w := Two { a: open(), b: open() }; OUT }", true},
		{"moved scope: open wrap", "NEST { w := openw(); OUT }", true},
		{"moved scope: open late", "NEST { w := late(); OUT }", true},
		{"moved scope: open wrap kept", "var w: Carry; NEST { OUT; w = openw() }", false},
		{"moved scope: option", "NEST { s := thread.scope(); { a := s.spawn(make)? }; t := Some(s); OUT }", true},
		{"moved scope: option match", "s := thread.scope(); { a := s.spawn(make)? }; t := Some(s); NEST { OUT; match move t { Some(q) => {}; None => {} } }", true},
		{"moved scope: helper local", "SCOPE { local_only(s); LOAN }", false},
		{"moved scope: drop then", "s := thread.scope(); { a := s.spawn(make)? }; drop(s); NEST { OUT }", false},
		{"worker scope: first", "NEST { w := o.spawn(open)?; OUT }", true},
		{"worker scope: last", "NEST { OUT; w := o.spawn(open)? }", false},
		{"worker scope: last ignored", "NEST { OUT; o.spawn(open)? }", false},
		{"worker scope: first ignored", "NEST { o.spawn(open)?; OUT }", true},
		{"worker scope: get", "NEST { OUT; w := o.spawn(open)?; q := w.get() }", true},
		{"worker scope: get kept", "var q: Scope; NEST { w := o.spawn(open)?; q = w.get(); k := 1u8 }", false},
		{"worker scope: outer", "with t := thread.scope() { e := t.spawn(look, n)?; NEST { w := o.spawn(open)? } }", true},
		{"worker scope: quiet", "NEST { w := o.spawn(open_quiet)?; OUT }", false},
		{"branches: branch first", "SCOPE { var k: Join[Res]; if b { k = s.spawn(make)? } else { k = s.spawn(make)? }; LOAN }", true},
		{"branches: branch taken", "SCOPE { var k: Join[Res]; if b { k = s.spawn(make)? } else { k = s.spawn(make)? }; LOAN; r = k.get() }", false},
		{"branches: branch cleared", "VEC; SCOPE { var k: Join[Res]; if b { k = s.spawn(make)? } else { k = s.spawn(make)? }; v.clear(); LOAN; r = k.get() }", false},
		{"branches: old elsewhere", "VEC; SCOPE { var k: Join[Res]; j := s.spawn(make)?; if b { k = j } else { v.push(j); k = s.spawn(make)? }; v.clear(); LOAN; r = k.get() }", true},
		{"branches: loop", "VEC; SCOPE { while b { var k: Join[Res]; if b { k = s.spawn(make)? } else { k = s.spawn(make)? }; v.clear(); v.push(k) }; LOAN }", true},
		{"handed over: closure store", "VEC; SCOPE { a := s.spawn(make)?; store_cl(a, |j: own Join[Res]| { v.push(j) }); v.clear(); LOAN }", true},
		{"handed over: keep in", "VEC; SCOPE { a := s.spawn(make)?; keep_in(a, v); v.clear(); LOAN }", true},
		{"handed over: keep in ok", "VEC; SCOPE { a := s.spawn(make)?; keep_in(a, v); LOAN }", false},
		{"handed over: slice store", "SCOPE { xs := [s.spawn(make)?]; a := s.spawn(make)?; store_sl(a, xs[0usize:1usize]); drop(xs); LOAN }", true},
		{"handed over: worker", "VEC; SCOPE { a := s.spawn(make)?; w := s.spawn(finish, a)?; v.clear(); LOAN }", false},
		{"failure path: keep ignored", "SCOPE { a := s.spawn(make)?; LOAN; t := s.spawn(wrap[u8], 1u8); r = a.get() }", false},
		{"failure path: loan last", "SCOPE { a := s.spawn(make)?; w := s.spawn(pass, a)?; LOAN; x := w.get(); r = x.get() }", false},
		{"failure path: loan mid", "SCOPE { a := s.spawn(make)?; LOAN; w := s.spawn(pass, a)?; x := w.get(); r = x.get() }", true},
		{"handed over: pass drop", "SCOPE { a := s.spawn(make)?; w := s.spawn(pass, a)?; drop(w); LOAN }", true},
		{"handed over: pass clear", "VEC; SCOPE { a := s.spawn(make)?; w := s.spawn(pass, a)?; v.push(w.get()); v.clear(); LOAN }", true},
		{"handed over: give worker", "SCOPE { a := s.spawn(make)?; w := s.spawn(give, a)?; LOAN }", true},
		{"unnamed scope: close", "SCOPE { LOAN; close(open()) }", true},
		{"unnamed scope: close first", "SCOPE { close(open()); LOAN }", false},
		{"unnamed scope: close quiet", "SCOPE { LOAN; close(open_quiet()) }", false},
		{"unnamed scope: close nested", "SCOPE { LOAN; close(same(open())) }", true},
		{"unnamed scope: discard", "SCOPE { LOAN; discard(open()) }", true},
		{"unnamed scope: ignored", "SCOPE { LOAN; open() }", true},
		{"failure path: keep", "SCOPE { a := s.spawn(make)?; LOAN; t := s.spawn(wrap[u8], 1u8)?; r = a.get() }", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir, write, clean := selfhostJSONProject(t)
			pre := header
			if strings.HasPrefix(tc.name, "shared") {
				pre += mutexes
			}
			body := expand.Replace(tc.body)
			if strings.Contains(body, "r = ") {
				body = "var r: Res; " + body
			}
			caller := pre + "func f(b: bool) -> Result[(), SpawnErr] { " + body + "; return Ok(()) }\nfunc main() {}\n"
			write("caller.kern", caller)
			edit := func(place string) { write("touch.kern", "module app\nfunc touch() { "+place+" = 2u8 }\n") }
			args := []string{"caller.kern", "touch.kern"}
			edit("other")
			dev := nativeDev(t, dir, append([]string{"--stdio"}, args...)...)
			for _, place := range []string{"other", "n", "other"} {
				edit(place)
				assertScopedParityDiags(t, place, tc.conflict && place == "n", checkScopedParityGo(caller, "module app\nfunc touch() { "+place+" = 2u8 }\n"))
				checkDropLoan(t, place, tc.conflict && place == "n", "caller.kern", len(pre), dev, clean, args...)
			}
		})
	}
}

// Whole programs whose handles or scopes pass through generic callbacks,
// interface methods, function values, nested scopes and containers. A loan
// lasts until its scope joins, even if its own handle is joined first. A
// spawn that fails drops its arguments while earlier workers still run.
func TestSelfhostLentScopePrograms(t *testing.T) {
	type program struct {
		name, src string
		conflict  bool
	}
	for _, group := range []struct {
		header string
		cases  []program
	}{
		{header: `module app
thread_local n: u8 = 0u8
thread_local other: u8 = 0u8
struct Item nocopy { k: u8 }
impl Item { destructor(edit self) { touch() } }
func set(x: edit[u8]) { x = 1u8 }
func make() -> Item { return Item { k: 1u8 } }
func num() -> u8 { return 1u8 }
`, cases: []program{
			{"generic r explicitly joined l dropped", `func f[T: Send](mk: func() -> T) -> Result[(), SpawnErr] {
    var x: T
    with s := thread.scope() {
        r := s.spawn(mk)?
        l := s.spawn(set, n)?
        x = r.get()
    }
    return Ok(())
}
func main() { e := f(make) }`, false},
			{"generic r explicitly joined before loan and l dropped", `func f[T: Send](mk: func() -> T) -> Result[(), SpawnErr] {
    var x: T
    with s := thread.scope() {
        r := s.spawn(mk)?
        x = r.get()
        l := s.spawn(set, n)?
    }
    return Ok(())
}
func main() { e := f(make) }`, false},
			{"generic r joined and l joined with unrelated u8 spawn", `func f[T: Send](mk: func() -> T) -> Result[(), SpawnErr] {
    var x: T
    with s := thread.scope() {
        r := s.spawn(mk)?
        x = r.get()
        l := s.spawn(set, n)?
        q := s.spawn(num)?
        l.get()
    }
    return Ok(())
}
func main() { e := f(make) }`, false},
			{"generic closure cb explicitly joins handle", `func run_cb[T: Send](mk: func() -> T, cb: closure(own Join[T]) -> T) -> Result[(), SpawnErr] {
    var x: T
    with s := thread.scope() {
        r := s.spawn(mk)?
        x = cb(r)
        l := s.spawn(set, n)?
    }
    return Ok(())
}
func wrap[U: Send](mk: func() -> U) -> Result[(), SpawnErr] {
    return run_cb(mk, |j: own Join[U]| { return j.get() })
}
func main() { e := wrap(make) }`, false},
			{"generic closure cb drops handle when l joined", `func run_cb[T: Send](mk: func() -> T, cb: closure(own Join[T])) -> Result[(), SpawnErr] {
    with s := thread.scope() {
        r := s.spawn(mk)?
        cb(r)
        l := s.spawn(set, n)?
        l.get()
    }
    return Ok(())
}
func wrap[U: Send](mk: func() -> U) -> Result[(), SpawnErr] {
    return run_cb(mk, |j: own Join[U]| {})
}
func main() { e := wrap(make) }`, true},
		}},
		{header: `module app
thread_local n: u8 = 0u8
thread_local other: u8 = 0u8
struct Item nocopy { k: u8 }
impl Item { destructor(edit self) { touch() } }
struct Box[X] nocopy { v: X }
struct Hold[T] nocopy { j: Join[T] }
struct Pair[A, B] nocopy { j: Join[Box[A]]; tag: B }
func set(x: edit[u8]) { x = 1u8 }
func make() -> Item { return Item { k: 1u8 } }
func make_box_u8() -> Box[u8] { return Box[u8] { v: 1u8 } }
func num() -> u8 { return 1u8 }
func give(j: own Join[Item]) {}
func discard[T](x: own T) {}
func start[T: Send](s: view[Scope], f: func() -> T) { j := s.spawn(f) }
func open() -> Scope { s := thread.scope(); { j := s.spawn(make) }; return s }
func consume_scope(s: own Scope) {}
func via_closure(cb: closure(view[Scope])) -> Result[(), SpawnErr] {
    with s := thread.scope() {
        cb(s)
        l := s.spawn(set, n)?
    }
    return Ok(())
}
func run_cb[T: Send](mk: func() -> T, cb: closure(view[Scope], func() -> T)) -> Result[(), SpawnErr] {
    with s := thread.scope() {
        cb(s, mk)
        l := s.spawn(set, n)?
    }
    return Ok(())
}
interface Runner { func go[U: Send](view self, s: view[Scope], f: func() -> U) }
struct MyRunner {}
impl Runner for MyRunner {
    func go[U: Send](view self, s: view[Scope], f: func() -> U) { j := s.spawn(f) }
}
func private_scope_helper() -> Result[(), SpawnErr] {
    s := thread.scope()
    { r := s.spawn(make)? }
    return Ok(())
}
func spawn_first[A: Send, B](s: view[Scope], f: func() -> Box[A], y: own B) {
    j := s.spawn(f)
}
`, cases: []program{
			{"explicitly joined then later worker drops r2", `func f() -> Result[(), SpawnErr] {
    var x: Item
    with s := thread.scope() {
        r1 := s.spawn(make)?
        x = r1.get()
        l := s.spawn(set, n)?
        r2 := s.spawn(make)?
        q := s.spawn(give, r2)?
    }
    return Ok(())
}
func main() {}`, false},
			{"explicitly joined then private scope helper", `func f() -> Result[(), SpawnErr] {
    var x: Item
    with o := thread.scope() {
        r := o.spawn(make)?
        e := private_scope_helper()?
        l := o.spawn(set, n)?
        x = r.get()
    }
    return Ok(())
}
func main() {}`, false},
			{"drop scope zombie adopted by later with", `func f() -> Result[(), SpawnErr] {
    s := thread.scope()
    { r := s.spawn(make)? }
    drop(s)
    with o := thread.scope() {
        l := o.spawn(set, n)?
    }
    return Ok(())
}
func main() {}`, false},
			{"open scope ended zombie adopted by later with", `func f() -> Result[(), SpawnErr] {
    { s := open() }
    with o := thread.scope() {
        l := o.spawn(set, n)?
    }
    return Ok(())
}
func main() {}`, false},
			{"unrelated second type param argument drops", `func f() -> Result[(), SpawnErr] {
    with s := thread.scope() {
        spawn_first(s, make_box_u8, make())
        l := s.spawn(set, n)?
    }
    return Ok(())
}
func main() {}`, false},
			{"unrelated second type param destroyed", `func f() -> Result[(), SpawnErr] {
    var x: Item
    with s := thread.scope() {
        r := s.spawn(make)?
        p := Pair[u8, Item] { j: s.spawn(make_box_u8)?, tag: make() }
        drop(p)
        l := s.spawn(set, n)?
        x = r.get()
    }
    return Ok(())
}
func main() {}`, false},
			{"both handles explicitly joined", `func f() -> Result[(), SpawnErr] {
    var x: Item
    with s := thread.scope() {
        r := s.spawn(make)?
        l := s.spawn(set, n)?
        l.get()
        x = r.get()
    }
    return Ok(())
}
func main() {}`, false},
			{"loan handle joined before abandoned drop", `func f() -> Result[(), SpawnErr] {
    with s := thread.scope() {
        r := s.spawn(make)?
        l := s.spawn(set, n)?
        l.get()
    }
    return Ok(())
}
func main() {}`, true},
			{"assign replaces outer scope inside with o", `func f() -> Result[(), SpawnErr] {
    s := thread.scope()
    { r := s.spawn(make)? }
    with o := thread.scope() {
        l := o.spawn(set, n)?
        s = thread.scope()
    }
    return Ok(())
}
func main() {}`, true},
			{"replace outer scope inside with o", `func f() -> Result[(), SpawnErr] {
    s := thread.scope()
    { r := s.spawn(make)? }
    with o := thread.scope() {
        l := o.spawn(set, n)?
        replace(s, thread.scope())
    }
    return Ok(())
}
func main() {}`, true},
			{"consume scope open inside with o", `func f() -> Result[(), SpawnErr] {
    with o := thread.scope() {
        l := o.spawn(set, n)?
        consume_scope(open())
    }
    return Ok(())
}
func main() {}`, true},
			{"generic closure callback leaves param", `func f[U: Send](mk: func() -> U) -> Result[(), SpawnErr] {
    return via_closure(|s: view[Scope]| { j := s.spawn(mk) })
}
func main() { e := f(make) }`, true},
			{"generic closure callback to generic callee", `func wrap[U: Send](mk: func() -> U) -> Result[(), SpawnErr] {
    return run_cb(mk, |s: view[Scope], f: func() -> U| { j := s.spawn(f) })
}
func main() { e := wrap(make) }`, true},
			{"interface method type param spawner", `func run_it[R: Runner](r: view[R]) -> Result[(), SpawnErr] {
    with s := thread.scope() {
        r.go(s, make)
        l := s.spawn(set, n)?
    }
    return Ok(())
}
func main() { m := MyRunner {}; e := run_it(m) }`, true},
			{"spawn aliased generic discard worker", `func f() -> Result[(), SpawnErr] {
    with s := thread.scope() {
        {
            r := s.spawn(make)?
            h := discard[Join[Item]]
            q := s.spawn(h, r)?
        }
        l := s.spawn(set, n)?
    }
    return Ok(())
}
func main() {}`, true},
			{"spawn aliased give worker", `func f() -> Result[(), SpawnErr] {
    with s := thread.scope() {
        {
            r := s.spawn(make)?
            h := give
            q := s.spawn(h, r)?
        }
        l := s.spawn(set, n)?
    }
    return Ok(())
}
func main() {}`, true},
		}},
		{header: `module app
thread_local n: u8 = 0u8
thread_local other: u8 = 0u8
struct Item nocopy { k: u8 }
impl Item { destructor(edit self) { touch() } }
struct Wrap nocopy { s: Scope }
func set(x: edit[u8]) { x = 1u8 }
func make() -> Item { return Item { k: 1u8 } }
func num() -> u8 { return 1u8 }
func fail() -> Result[u8, SpawnErr] { return Ok(1u8) }
func pass(j: own Join[Item]) -> Join[Item] { return j }
func give(j: own Join[Item]) {}
func finish(j: own Join[Item]) -> u8 { x := j.get(); return 1u8 }
func discard[T](x: own T) {}
func start[T: Send](s: view[Scope], f: func() -> T) { j := s.spawn(f) }
func open() -> Scope { s := thread.scope(); { j := s.spawn(make) }; return s }
func helper_private_with_param(o: view[Scope]) -> Result[(), SpawnErr] {
    s := thread.scope()
    { r := s.spawn(make)? }
    return Ok(())
}
func spawn_item_cb(s: view[Scope], f: func() -> Item) { j := s.spawn(f) }
`, cases: []program{
			{"nested return outer loan", `func f() -> Result[(), SpawnErr] {
    with o := thread.scope() {
        l := o.spawn(set, n)?
        with s := thread.scope() {
            r := s.spawn(make)?
            return Ok(())
        }
    }
    return Ok(())
}
func main() {}`, true},
			{"nested try outer loan", `func f() -> Result[(), SpawnErr] {
    with o := thread.scope() {
        l := o.spawn(set, n)?
        with s := thread.scope() {
            r := s.spawn(make)?
            e := fail()?
            x := r.get()
        }
    }
    return Ok(())
}
func main() {}`, true},
			{"nested continue outer loan", `func f(c: bool) -> Result[(), SpawnErr] {
    with o := thread.scope() {
        l := o.spawn(set, n)?
        while c {
            with s := thread.scope() {
                r := s.spawn(make)?
                continue
            }
        }
    }
    return Ok(())
}
func main() {}`, true},
			{"nested continue outer loan later iter", `func look(x: view[u8]) {}
func f(c: bool) -> Result[(), SpawnErr] {
    with o := thread.scope() {
        for i in 0usize..2usize {
            if c {
                with s := thread.scope() {
                    r := s.spawn(make)?
                    continue
                }
            }
            l := o.spawn(look, n)?
        }
    }
    return Ok(())
}
func main() {}`, true},
			{"outer result dropped on inner break then outer loan", `func f(c: bool) -> Result[(), SpawnErr] {
    with o := thread.scope() {
        for i in 0usize..2usize {
            with s := thread.scope() {
                r := o.spawn(make)?
                if c { break }
                x := r.get()
            }
        }
        l := o.spawn(set, n)?
    }
    return Ok(())
}
func main() {}`, true},
			{"inner result holds outer join dropped on break", `func f(c: bool) -> Result[(), SpawnErr] {
    with o := thread.scope() {
        while c {
            r_out := o.spawn(make)?
            with s := thread.scope() {
                q := s.spawn(pass, r_out)?
                break
            }
        }
        l_out := o.spawn(set, n)?
    }
    return Ok(())
}
func main() {}`, true},
			{"outer result holds inner join after inner ends", `func f() -> Result[(), SpawnErr] {
    with o := thread.scope() {
        var q: Join[Join[Item]]
        with s := thread.scope() {
            r := s.spawn(make)?
            q = o.spawn(pass, r)?
        }
        l := o.spawn(set, n)?
    }
    return Ok(())
}
func main() {}`, true},
			{"worker returns scope holding abandoned item", `func f() -> Result[(), SpawnErr] {
    with o := thread.scope() {
        r := o.spawn(open)?
        l := o.spawn(set, n)?
    }
    return Ok(())
}
func main() {}`, true},
			{"struct field scope replaced while outer holds loan", `func f() -> Result[(), SpawnErr] {
    w := Wrap { s: thread.scope() }
    { r := w.s.spawn(make)? }
    with o := thread.scope() {
        l := o.spawn(set, n)?
        w.s = thread.scope()
    }
    return Ok(())
}
func main() {}`, true},
			{"option scope assigned none while outer holds loan", `func f() -> Result[(), SpawnErr] {
    s := thread.scope()
    { r := s.spawn(make)? }
    opt := Some(s)
    with o := thread.scope() {
        l := o.spawn(set, n)?
        opt = None
    }
    return Ok(())
}
func main() {}`, true},
			{"option scope match wildcard while outer holds loan", `func f() -> Result[(), SpawnErr] {
    s := thread.scope()
    { r := s.spawn(make)? }
    opt := Some(s)
    with o := thread.scope() {
        l := o.spawn(set, n)?
        match move opt {
            _ => {}
        }
    }
    return Ok(())
}
func main() {}`, true},
			{"generic callback with local copy", `func apply_scope[T: Send](cb: func(view[Scope], func() -> T), mk: func() -> T) -> Result[(), SpawnErr] {
    with s := thread.scope() {
        f := cb
        f(s, mk)
        l := s.spawn(set, n)?
    }
    return Ok(())
}
func main() { e := apply_scope(start[Item], make) }`, true},
			{"generic callback non generic fn local copy", `func apply_scope[T: Send](cb: func(view[Scope], func() -> T), mk: func() -> T) -> Result[(), SpawnErr] {
    with s := thread.scope() {
        f := cb
        f(s, mk)
        l := s.spawn(set, n)?
    }
    return Ok(())
}
func main() { e := apply_scope(spawn_item_cb, make) }`, true},
			{"thread spawn aliased give", `func f() -> Result[(), SpawnErr] {
    with s := thread.scope() {
        {
            r := s.spawn(make)?
            h := give
            t := thread.spawn(h, r)?
        }
        l := s.spawn(set, n)?
    }
    return Ok(())
}
func main() {}`, true},
			{"explicitly joined then empty vec clear before loan", `func f() -> Result[(), SpawnErr] {
    var x: Item
    v := Vec[Join[Item]].new()
    with s := thread.scope() {
        r := s.spawn(make)?
        x = r.get()
        v.clear()
        l := s.spawn(set, n)?
    }
    return Ok(())
}
func main() {}`, false},
			{"both branches spawn after loan", `func f(c: bool) -> Result[(), SpawnErr] {
    with s := thread.scope() {
        l := s.spawn(set, n)?
        var k: Join[Item]
        if c {
            k = s.spawn(make)?
        } else {
            k = s.spawn(make)?
        }
    }
    return Ok(())
}
func main() {}`, false},
			{"open scope outlives outer scope", `func f() -> Result[(), SpawnErr] {
    var kept: Scope
    with o := thread.scope() {
        l := o.spawn(set, n)?
        kept = open()
    }
    return Ok(())
}
func main() {}`, false},
			{"handle in later failed result after loan", `func f() -> Result[(), SpawnErr] {
    with s := thread.scope() {
        r1 := s.spawn(make)?
        l := s.spawn(set, n)?
        r2 := s.spawn(pass, r1)?
    }
    return Ok(())
}
func main() {}`, true},
			{"private local scope helper given outer scope", `func f() -> Result[(), SpawnErr] {
    with o := thread.scope() {
        e := helper_private_with_param(o)?
        l := o.spawn(set, n)?
    }
    return Ok(())
}
func main() {}`, false},
			{"explicitly joined via finish then empty vec clear", `func f() -> Result[(), SpawnErr] {
    v := Vec[Join[Item]].new()
    with s := thread.scope() {
        r := s.spawn(make)?
        k := finish(r)
        v.clear()
        l := s.spawn(set, n)?
    }
    return Ok(())
}
func main() {}`, false},
		}},
		{header: `module app
thread_local n: u8 = 0u8
thread_local other: u8 = 0u8
struct Item nocopy { k: u8 }
impl Item { destructor(edit self) { touch() } }
struct Box[X] nocopy { v: X }
struct HoldBox[T] nocopy { j: Join[Box[T]] }
func set(x: edit[u8]) { x = 1u8 }
func make() -> Item { return Item { k: 1u8 } }
func make_box_u8() -> Box[u8] { return Box[u8] { v: 1u8 } }
func start[T: Send](s: view[Scope], f: func() -> T) { j := s.spawn(f) }
func give(j: own Join[Item]) {}
func run_with_drop[T: Send](mk: func() -> T, cb: closure(own Join[T])) -> Result[(), SpawnErr] {
    with s := thread.scope() {
        r := s.spawn(mk)?
        cb(r)
        l := s.spawn(set, n)?
    }
    return Ok(())
}
func via_closure_fn(cb: closure(view[Scope], func() -> Item)) -> Result[(), SpawnErr] {
    with s := thread.scope() {
        cb(s, make)
        l := s.spawn(set, n)?
    }
    return Ok(())
}
`, cases: []program{
			{"generic closure cb drops join of param", `func wrap[U: Send](mk: func() -> U) -> Result[(), SpawnErr] {
    return run_with_drop(mk, |j: own Join[U]| {})
}
func main() { e := wrap(make) }`, true},
			{"holdbox u8 falsely abandons explicitly joined item", `func f() -> Result[(), SpawnErr] {
    var x: Item
    with s := thread.scope() {
        r := s.spawn(make)?
        h := HoldBox[u8] { j: s.spawn(make_box_u8)? }
        drop(h)
        l := s.spawn(set, n)?
        x = r.get()
    }
    return Ok(())
}
func main() {}`, false},
			{"option scope outlives outer scope zombie adopt", `func f() -> Result[(), SpawnErr] {
    s := thread.scope()
    { r := s.spawn(make)? }
    opt := Some(s)
    with o := thread.scope() {
        l := o.spawn(set, n)?
    }
    return Ok(())
}
func main() {}`, false},
			{"aliased func passed to closure param", `func f() -> Result[(), SpawnErr] {
    h := start[Item]
    return via_closure_fn(|s: view[Scope], mk: func() -> Item| { h(s, mk) })
}
func main() {}`, true},
			{"generic func spawn with generic fn param cb", `func spawn_with_cb[T: Send](mk: func() -> T, cb: func(own Join[T])) -> Result[(), SpawnErr] {
    with s := thread.scope() {
        {
            r := s.spawn(mk)?
            h := cb
            q := s.spawn(h, r)?
        }
        l := s.spawn(set, n)?
    }
    return Ok(())
}
func main() { e := spawn_with_cb(make, give) }`, true},
		}},
	} {
		for _, tc := range group.cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				dir, write, clean := selfhostJSONProject(t)
				caller := group.header + tc.src + "\n"
				write("caller.kern", caller)
				edit := func(place string) { write("touch.kern", "module app\nfunc touch() { "+place+" = 2u8 }\n") }
				args := []string{"caller.kern", "touch.kern"}
				edit("other")
				dev := nativeDev(t, dir, append([]string{"--stdio"}, args...)...)
				for _, place := range []string{"other", "n", "other"} {
					edit(place)
					assertScopedParityDiags(t, place, tc.conflict && place == "n", checkScopedParityGo(caller, "module app\nfunc touch() { "+place+" = 2u8 }\n"))
					checkDropLoan(t, place, tc.conflict && place == "n", "caller.kern", 0, dev, clean, args...)
				}
			})
		}
	}
}
