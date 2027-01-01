package tests

import (
	"strings"
	"testing"
)

// A scope joins its workers in creation order and destroys each result
// whose handle is gone right after its own join. Later workers of that
// scope, and all workers of outer scopes, can still hold what the
// destructor touches. As in TestSelfhostDropLoans, each case edits only
// touch. The rejected programs race: check them, never run them.
func TestSelfhostAbandonedResults(t *testing.T) {
	const header = `module app
thread_local n: u8 = 0u8
thread_local other: u8 = 0u8
struct Item nocopy { k: u8 }
impl Item { destructor(edit self) { touch() } }
func set(x: edit[u8]) { x = 1u8 }
func make() -> Item { return Item { k: 1u8 } }
func look(x: view[u8]) -> Item { return Item { k: x } }
func num() -> u8 { return 1u8 }
func fail() -> Result[u8, SpawnErr] { return Ok(1u8) }
func pass(j: own Join[Item]) -> Join[Item] { return j }
func finish(j: own Join[Item]) -> u8 { x := j.get(); return 1u8 }
func give(j: own Join[Item]) {}
func discard[T](x: own T) {}
func identity[T](x: own T) -> T { return x }
func run(f: closure()) { f() }
func lend(s: view[Scope]) -> Result[(), SpawnErr] { j := s.spawn(make)?; return Ok(()) }
func forward(s: view[Scope]) -> Result[(), SpawnErr] { return lend(s) }
func start[T: Send](s: view[Scope], f: func() -> T) { j := s.spawn(f) }
func hand(s: view[Scope]) -> Result[Join[Item], SpawnErr] { return s.spawn(make) }
func fill(s: view[Scope], v: edit[Vec[Join[Item]]]) -> Result[(), SpawnErr] { v.push(s.spawn(make)?); return Ok(()) }
func open() -> Scope { s := thread.scope(); { j := s.spawn(make) }; return s }
struct Keep nocopy { j: Join[Item] }
func restart(s: edit[Scope]) { s = thread.scope() }
func stash(s: edit[Scope], k: edit[Vec[Scope]]) { k.push(replace(s, thread.scope())) }
func main() {}
`
	// LEND lends n to a worker of s, OUTER to one of o. NEST opens both.
	replace := strings.NewReplacer(
		"NEST", "with o := thread.scope() { with s := thread.scope()",
		"SCOPE", "with s := thread.scope()",
		"LEND", "l := s.spawn(set, n)?",
		"OUTER", "l := o.spawn(set, n)?",
		"MAKE", "r := s.spawn(make)?",
	)
	for _, tc := range []struct {
		name, body string
		conflict   bool
	}{
		// The order of the spawns decides within one scope.
		{"later loan", "SCOPE { MAKE; LEND }", true},
		{"earlier loan", "SCOPE { LEND; MAKE }", false},
		{"later loan, handle dropped first", "SCOPE { { MAKE }; LEND }", true},
		{"earlier loan, explicit drop", "SCOPE { LEND; MAKE; drop(r) }", false},
		{"later shared loan", "SCOPE { MAKE; l := s.spawn(look, n)? }", true},
		{"own loan", "SCOPE { r := s.spawn(look, n)? }", false},
		{"ignored result", "SCOPE { s.spawn(make)?; LEND }", true},
		{"ignored result after loan", "SCOPE { LEND; s.spawn(make)? }", false},
		{"wildcard", "SCOPE { match s.spawn(make) { Ok(j) => {}; Err(e) => {} }; LEND }", true},
		{"wildcard after loan", "SCOPE { LEND; match s.spawn(make) { Ok(j) => {}; Err(e) => {} } }", false},
		{"plain result", "SCOPE { r := s.spawn(num)?; LEND }", false},

		// An outer scope joins last, whatever the order.
		{"outer loan after", "NEST { { MAKE }; OUTER } }", true},
		{"outer loan before", "NEST { OUTER; { MAKE } } }", true},
		{"outer loan after the inner join", "NEST { MAKE }; OUTER }", false},
		{"outer result, inner loan", "NEST { { r := o.spawn(make)? }; LEND } }", false},
		{"outer result, outer loan", "NEST { { r := o.spawn(make)? }; OUTER } }", true},

		// A result that is taken, or whose handle outlives the scope.
		{"taken before loan", "SCOPE { { MAKE; x := r.get() }; LEND }", false},
		{"taken after loan", "var k: Item; SCOPE { MAKE; LEND; k = r.get() }", false},
		{"kept past the join", "var k: Join[Item]; NEST { MAKE; k = r }; OUTER }", false},
		{"dropped past the join", "with o := thread.scope() { var k: Join[Item]; SCOPE { MAKE; k = r }; OUTER }", true},

		// Paths, exits and iterations.
		{"exclusive branches", "SCOPE { if c { MAKE } else { LEND } }", false},
		{"result on one branch", "SCOPE { if c { MAKE }; LEND }", true},
		{"loan on one branch", "SCOPE { if c { LEND }; MAKE }", false},
		{"return", "SCOPE { { MAKE }; LEND; return Ok(()) }", true},
		{"return after loan", "SCOPE { LEND; MAKE; return Ok(()) }", false},
		{"failure after loan", "var k: Item; SCOPE { MAKE; LEND; e := fail()?; k = r.get() }", true},
		{"failure before loan", "var k: Item; SCOPE { MAKE; e := fail()?; LEND; k = r.get() }", false},
		{"break", "SCOPE { while c { SCOPE2 { MAKE; break } }; LEND }", true},
		{"later iteration", "SCOPE { for i in 0usize..2usize { if c { LEND; break }; MAKE } }", true},
		{"own loan in a loop", "SCOPE { for i in 0usize..2usize { r := s.spawn(look, n)? } }", true},
		{"loop after loan", "SCOPE { LEND; for i in 0usize..2usize { MAKE } }", false},
		{"scope in a loop", "for i in 0usize..2usize { SCOPE { LEND; MAKE } }", false},

		// Handles that move, or are exchanged.
		{"callee drops", "SCOPE { MAKE; give(r); LEND }", true},
		{"callee takes", "SCOPE { MAKE; x := finish(r); LEND }", false},
		{"generic drop", "SCOPE { MAKE; discard(r); LEND }", true},
		{"generic transfer", "var k: Item; SCOPE { MAKE; q := identity(r); LEND; k = q.get() }", false},
		{"worker drops", "SCOPE { { MAKE; q := s.spawn(give, r)? }; LEND }", true},
		{"worker takes", "SCOPE { { MAKE; q := s.spawn(finish, r)? }; LEND }", false},
		{"handle in a result", "SCOPE { { MAKE; q := s.spawn(pass, r)? }; LEND }", true},
		{"handle in a result after loan", "SCOPE { LEND; { MAKE; q := s.spawn(pass, r)? } }", false},
		{"replaced handle", "SCOPE { var k: Join[Item]; k = s.spawn(make)?; k = s.spawn(make)?; LEND }", true},
		{"replaced handle after loan", "SCOPE { LEND; var k: Join[Item]; k = s.spawn(make)?; k = s.spawn(make)? }", false},
		{"container", "v := Vec[Join[Item]].new(); SCOPE { v.push(s.spawn(make)?); LEND }", false},
		{"container cleared", "v := Vec[Join[Item]].new(); SCOPE { v.push(s.spawn(make)?); v.clear(); LEND }", true},
		{"callback", "SCOPE { run(|| { { q := s.spawn(make) } }); LEND }", true},

		// A stored handle has no spawn of its own. It only leaves its result
		// while every scope it can come from is open.
		{"field after loan", "SCOPE { LEND; x := Keep { j: s.spawn(make)? } }", false},
		{"field before loan", "SCOPE { x := Keep { j: s.spawn(make)? }; LEND }", true},
		{"container after loan", "SCOPE { LEND; v := Vec[Join[Item]].new(); v.push(s.spawn(make)?) }", false},
		{"container after loan, explicit drop", "SCOPE { LEND; v := Vec[Join[Item]].new(); v.push(s.spawn(make)?); drop(v) }", false},
		{"container after loan, cleared", "SCOPE { LEND; v := Vec[Join[Item]].new(); v.push(s.spawn(make)?); v.clear() }", true},
		{"field past the join", "with o := thread.scope() { OUTER; var x: Keep; SCOPE { x = Keep { j: s.spawn(make)? } } }", true},
		{"container filled by a callee", "SCOPE { LEND; v := Vec[Join[Item]].new(); e := fill(s, v)? }", true},
		{"handle of an earlier iteration", "w := Vec[Join[Item]].new(); with o := thread.scope() { OUTER; while c { SCOPE { v := Vec[Join[Item]].new(); match w.pop() { Some(j) => { v.push(j) }; None => {} }; w.push(s.spawn(make)?) } } }", true},

		// Another scope can take the place of one that has lent something.
		{"callee replaces scope", "SCOPE { LEND; restart(s); MAKE }", true},
		{"callee replaces scope, plain result", "SCOPE { LEND; restart(s); r := s.spawn(num)? }", false},
		{"callee keeps old scope", "k := Vec[Scope].new(); SCOPE { LEND; stash(s, k); MAKE }", true},
		{"callee keeps old results", "k := Vec[Scope].new(); SCOPE { { MAKE }; stash(s, k) }; with o := thread.scope() { OUTER; k.clear() }", true},
		{"assigned scope", "SCOPE { LEND; s = thread.scope(); MAKE }", true},
		{"old scope kept outside", "var k: Scope; SCOPE { LEND; k = replace(s, thread.scope()); MAKE }", true},

		// Scopes that are lent, returned or moved.
		{"lent scope", "NEST { e := forward(s)?; OUTER } }", true},
		{"lent scope, later loan", "SCOPE { e := lend(s)?; LEND }", true},
		{"lent scope, earlier loan", "SCOPE { LEND; e := lend(s)? }", false},
		{"generic lent scope", "NEST { start(s, make); OUTER } }", true},
		{"generic lent scope, plain result", "NEST { start(s, num); OUTER } }", false},
		{"handed back", "NEST { { r := hand(s)? }; OUTER } }", true},
		{"filled container", "NEST { { v := Vec[Join[Item]].new(); e := fill(s, v)? }; OUTER } }", true},
		{"filled container kept", "v := Vec[Join[Item]].new(); NEST { e := fill(s, v)?; OUTER } }", false},
		{"returned scope", "with o := thread.scope() { with s := open() { OUTER } }", true},
		{"unbound scope", "with o := thread.scope() { s := thread.scope(); { MAKE }; OUTER }", true},
		{"moved scope", "with o := thread.scope() { s := thread.scope(); { MAKE }; with q := move s { OUTER } }", true},
		{"dropped scope", "s := thread.scope(); MAKE; drop(s); with o := thread.scope() { OUTER; drop(r) }", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, write, clean := selfhostJSONProject(t)
			body := replace.Replace(strings.ReplaceAll(tc.body, "SCOPE2", "with i := thread.scope()"))
			caller := header + "func f(c: bool) -> Result[(), SpawnErr] { " + body + "; return Ok(()) }\n"
			write("caller.kern", caller)
			edit := func(place string) { write("touch.kern", "module app\nfunc touch() { "+place+" = 2u8 }\n") }
			args := []string{"caller.kern", "touch.kern"}
			edit("other")
			dev := nativeDev(t, dir, append([]string{"--stdio"}, args...)...)
			for _, place := range []string{"other", "n", "other"} {
				edit(place)
				assertScopedParityDiags(t, place, tc.conflict && place == "n", checkScopedParityGo(caller, "module app\nfunc touch() { "+place+" = 2u8 }\n"))
				checkDropLoan(t, place, tc.conflict && place == "n", "caller.kern", len(header), dev, clean, args...)
			}
		})
	}
}

func TestSelfhostAbandonedResultsGenericLinks(t *testing.T) {
	const header = `module app
thread_local n: u8 = 0u8
thread_local other: u8 = 0u8
struct Item nocopy { k: u8 }
impl Item { destructor(edit self) { touch() } }
func set(x: edit[u8]) { x = 1u8 }
func make() -> Item { return Item { k: 1u8 } }
func num() -> u8 { return 1u8 }
func discard[T](x: own T) {}
func apply[T](x: own T, f: func(own T)) { f(x) }
func start[T: Send](s: view[Scope], f: func() -> T) { j := s.spawn(f) }
struct Hold[T] nocopy { j: Join[T] }
struct Box[X] nocopy { v: X }
func make_box[X: Send](f: func() -> X) -> Box[X] { return Box[X] { v: f() } }
interface Spawner { func go(view self, s: view[Scope]) }
struct GenSpawner[U: Send] { f: func() -> U }
impl[U: Send] Spawner for GenSpawner[U] {
    func go(view self, s: view[Scope]) { j := s.spawn(self.f) }
}
struct BoxSpawner[U: Send] { f: func() -> U }
impl[U: Send] Spawner for BoxSpawner[U] {
    func go(view self, s: view[Scope]) { j := s.spawn(make_box[U], self.f) }
}
func run_spawner[T: Spawner](x: view[T]) -> Result[(), SpawnErr] {
    with s := thread.scope() {
        x.go(s)
        l := s.spawn(set, n)?
    }
    return Ok(())
}
`
	for _, tc := range []struct {
		name, src string
		conflict  bool
	}{
		{"fn value discard join apply", `func f() -> Result[(), SpawnErr] { with s := thread.scope() { r := s.spawn(make)?; apply(r, discard[Join[Item]]); l := s.spawn(set, n)? }; return Ok(()) }
func main() {}`, true},
		{"aliased discard join drops handle", `func f() -> Result[(), SpawnErr] { with s := thread.scope() { r := s.spawn(make)?; h := discard[Join[Item]]; h(r); l := s.spawn(set, n)? }; return Ok(()) }
func main() {}`, true},
		{"aliased start item leaves result", `func f() -> Result[(), SpawnErr] { with s := thread.scope() { h := start[Item]; h(s, make); l := s.spawn(set, n)? }; return Ok(()) }
func main() {}`, true},
		{"aliased start plain isolated from item", `func other_fn() { h := start[Item] }
func f() -> Result[(), SpawnErr] { with s := thread.scope() { h := start[u8]; h(s, num); l := s.spawn(set, n)? }; return Ok(()) }
func main() {}`, false},
		{"open local plain only", `func f[T: Send](mk: func() -> T) -> Result[(), SpawnErr] { with s := thread.scope() { r := s.spawn(mk)?; l := s.spawn(set, n)? }; return Ok(()) }
func main() { e := f(num) }`, false},
		{"open local item", `func f[T: Send](mk: func() -> T) -> Result[(), SpawnErr] { with s := thread.scope() { r := s.spawn(mk)?; l := s.spawn(set, n)? }; return Ok(()) }
func main() { e := f(make) }`, true},
		{"open lent plain only", `func f[U: Send](mk: func() -> U) -> Result[(), SpawnErr] { with s := thread.scope() { start(s, mk); l := s.spawn(set, n)? }; return Ok(()) }
func main() { e := f(num) }`, false},
		{"open lent item", `func f[U: Send](mk: func() -> U) -> Result[(), SpawnErr] { with s := thread.scope() { start(s, mk); l := s.spawn(set, n)? }; return Ok(()) }
func main() { e := f(make) }`, true},
		{"open aliased start plain only", `func f[U: Send](mk: func() -> U) -> Result[(), SpawnErr] { with s := thread.scope() { h := start[U]; h(s, mk); l := s.spawn(set, n)? }; return Ok(()) }
func main() { e := f(num) }`, false},
		{"open aliased start item", `func f[U: Send](mk: func() -> U) -> Result[(), SpawnErr] { with s := thread.scope() { h := start[U]; h(s, mk); l := s.spawn(set, n)? }; return Ok(()) }
func main() { e := f(make) }`, true},
		{"iface spawner plain only", `func main() { g := GenSpawner[u8] { f: num }; e := run_spawner(g) }`, false},
		{"iface spawner item", `func main() { g := GenSpawner[Item] { f: make }; e := run_spawner(g) }`, true},
		{"iface box spawner plain only", `func main() { g := BoxSpawner[u8] { f: num }; e := run_spawner(g) }`, false},
		{"iface box spawner item", `func main() { g := BoxSpawner[Item] { f: make }; e := run_spawner(g) }`, true},
		{"hold plain does not abandon item", `func f() -> Result[(), SpawnErr] { var x: Item; with s := thread.scope() { r := s.spawn(make)?; h := Hold[u8] { j: s.spawn(num)? }; drop(h); l := s.spawn(set, n)?; x = r.get() }; return Ok(()) }
func main() {}`, false},
		{"hold item abandons item", `func f() -> Result[(), SpawnErr] { with s := thread.scope() { h := Hold[Item] { j: s.spawn(make)? }; drop(h); l := s.spawn(set, n)? }; return Ok(()) }
func main() {}`, true},
		{"callback leaves generic type link", `struct Inner[V] nocopy { v: V }
impl[V] Inner[V] { destructor(edit self) { with s := thread.scope() { l := s.spawn(set, n); drop_opt(none_v[V]()) } } }
func none_v[V]() -> Option[V] { return None }
func drop_opt[V](x: own Option[V]) {}
func make_inner() -> Inner[Item] { return Inner[Item] { v: make() } }
func spawn_inner(s: view[Scope]) -> Result[(), SpawnErr] { j := s.spawn(make_inner)?; return Ok(()) }
func via_cb(cb: func(view[Scope]) -> Result[(), SpawnErr]) -> Result[(), SpawnErr] { with s := thread.scope() { cb(s)? }; return Ok(()) }
func main() { e := via_cb(spawn_inner) }`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, write, clean := selfhostJSONProject(t)
			caller := header + tc.src + "\n"
			write("caller.kern", caller)
			edit := func(place string) { write("touch.kern", "module app\nfunc touch() { "+place+" = 2u8 }\n") }
			args := []string{"caller.kern", "touch.kern"}
			edit("other")
			dev := nativeDev(t, dir, append([]string{"--stdio"}, args...)...)
			for _, place := range []string{"other", "n", "other"} {
				edit(place)
				start := 0
				if !strings.HasPrefix(tc.name, "iface ") {
					start = len(header)
				}
				assertScopedParityDiags(t, place, tc.conflict && place == "n", checkScopedParityGo(caller, "module app\nfunc touch() { "+place+" = 2u8 }\n"))
				checkDropLoan(t, place, tc.conflict && place == "n", "caller.kern", start, dev, clean, args...)
			}
		})
	}
}

// A call can choose the result by its own type arguments, and the worker by
// the type behind a bound. Only types that some caller passes for that bound
// count. The program is otherwise free to declare implementations that spawn.
func TestSelfhostAbandonedResultsReceivers(t *testing.T) {
	const header = `module app
thread_local n: u8 = 0u8
thread_local other: u8 = 0u8
struct Item nocopy { k: u8 }
impl Item { destructor(edit self) { touch() } }
func set(x: edit[u8]) { x = 1u8 }
func make() -> Item { return Item { k: 1u8 } }
interface Runner { func go[U: Send](view self, s: view[Scope], f: func() -> U) }
struct Busy {}
impl Runner for Busy { func go[U: Send](view self, s: view[Scope], f: func() -> U) { j := s.spawn(f) } }
struct Calm {}
impl Runner for Calm { func go[U: Send](view self, s: view[Scope], f: func() -> U) {} }
func run[R: Runner](r: view[R]) -> Result[(), SpawnErr] {
    with s := thread.scope() { r.go(s, make); l := s.spawn(set, n)? }
    return Ok(())
}
func forward[W: Runner](w: view[W], k: u8) { if k == 0u8 { e := run(w) } else { again(w, k) } }
func again[W: Runner](w: view[W], k: u8) { forward(w, k - 1u8) }
func apply(f: func(view[Busy]) -> Result[(), SpawnErr]) { b := Busy {}; e := f(b) }
interface Driver { func drive[V: Runner](view self, v: view[V]) }
struct Plain {}
impl Driver for Plain { func drive[V: Runner](view self, v: view[V]) { e := run(v) } }
func top[D: Driver, V: Runner](d: view[D], v: view[V]) { d.drive(v) }
`
	const hold = `struct Hold[T: Runner] nocopy { r: T }
impl[T: Runner] Hold[T] {
    destructor(edit self) { with s := thread.scope() { self.r.go(s, make); l := s.spawn(set, n) } }
}
`
	for _, tc := range []struct {
		name, src string
		conflict  bool
	}{
		{"never called", `func main() {}`, false},
		{"called", `func main() { b := Busy {}; e := run(b) }`, true},
		{"called without a spawn", `func main() { c := Calm {}; e := run(c) }`, false},
		{"forwarded", `func main() { b := Busy {}; forward(b, 2u8) }`, true},
		{"forwarded without a spawn", `func main() { c := Calm {}; forward(c, 2u8) }`, false},
		{"function value", `func main() { h := run[Busy]; b := Busy {}; e := h(b) }`, true},
		{"callback", `func main() { apply(run[Busy]) }`, true},
		{"destructor", hold + `func main() { h := Hold[Busy] { r: Busy {} } }`, true},
		{"destructor in a container", hold + `func main() { v := Vec[Hold[Busy]].new(); v.push(Hold[Busy] { r: Busy {} }) }`, true},
		{"passed by a bound call", `func main() { d := Plain {}; b := Busy {}; top(d, b) }`, true},
		{"passed by a bound call without a spawn", `func main() { d := Plain {}; c := Calm {}; top(d, c) }`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, write, run := selfhostJSONProject(t)
			write("caller.kern", header+tc.src+"\n")
			for _, place := range []string{"other", "n"} {
				write("touch.kern", "module app\nfunc touch() { "+place+" = 2u8 }\n")
				status := 0
				if tc.conflict && place == "n" {
					status = 2
				}
				assertScopedParityDiags(t, place, tc.conflict && place == "n", checkScopedParityGo(header+tc.src+"\n", "module app\nfunc touch() { "+place+" = 2u8 }\n"))
				var res struct{ Files []string }
				ds := run(status, &res, "check", "caller.kern", "touch.kern")
				if status != 0 && (len(ds) != 1 || ds[0].Code != "ACC_CONFLICT" || ds[0].File != "caller.kern") {
					t.Fatalf("%s: got %+v", place, ds)
				}
			}
		})
	}
}
