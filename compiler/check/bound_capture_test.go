package check_test

import (
	"strings"
	"testing"
)

// A receiver can mention type parameters of the function that made it.
// They are not those of the generic body that calls it through a bound,
// whatever the names.
func TestScopedResultBoundCapture(t *testing.T) {
	const pre = `module t
thread_local n: u8 = 0u8
func add(x: edit[u8]) { x = 1u8 }
func look(x: view[u8]) {}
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
struct Calm {}
impl Spawn for Calm { func go(view self, s: view[Scope]) {} }
func around(s: view[Scope], f: closure(view[Scope])) { f(s) }
`
	const inner = `func inner[P: Spawn](x: view[P]) -> Result[(), SpawnErr] {
    with s := thread.scope() { x.go(s); l := s.spawn(add, n)? }
    return Ok(())
}
`
	const late = `func inner[P: Spawn](x: view[P]) {
    with s := thread.scope() { x.go(s) }
}
`
	const inClosure = `func inner[P: Spawn](s: view[Scope], x: view[P]) {
    around(s, |q: view[Scope]| { x.go(q) })
}
`
	const outer = `func outer[Q: Send](f: func() -> Q) { g := Maker[Q] { f: f }; e := inner(g) }
`
	// The second frame destroys a Q of the first, which has the loan. The
	// call between them binds Q to Maker[Q], which has no destructor. The
	// loan is a view so that naming n again is no conflict by itself.
	const nested = `func outer[Q: Send + Spawn](s: view[Scope], x: view[Q], f: func() -> Q, k: u8) -> Result[(), SpawnErr] {
    if k == 0u8 { inner(x); return Ok(()) }
    g := Maker[Q] { f: f }
    with q := thread.scope() { l := q.spawn(look, n)?; e := outer(q, g, again[Q], k - 1u8) }
    return Ok(())
}
func again[P: Send]() -> Maker[P] { return again() }
struct Loud nocopy { v: u8 }
impl Loud { destructor(edit self) { touch() } }
impl Spawn for Loud { func go(view self, s: view[Scope]) {} }
func loud() -> Loud { return Loud { v: 0u8 } }
struct Soft nocopy { v: u8 }
impl Spawn for Soft { func go(view self, s: view[Scope]) {} }
func soft() -> Soft { return Soft { v: 0u8 } }
`
	const hold = `struct Hold[Q: Send] nocopy { f: func() -> Q }
impl[Q: Send] Hold[Q] { destructor(edit self) { g := Maker[Q] { f: self.f }; e := inner(g) } }
`
	for _, tc := range []struct {
		name, src string
		bad       bool
	}{
		{"direct", inner + outer + "func main() { outer(make) }\n", true},
		{"direct, plain", inner + outer + "func main() { outer(num) }\n", false},
		{"never instantiated", inner + outer + "func main() {}\n", false},
		{"wrapped", inner + "func outer[Q: Send](f: func() -> Q) { g := Wrapped[Q] { f: f }; e := inner(g) }\nfunc main() { outer(make) }\n", true},
		{"wrapped, plain", inner + "func outer[Q: Send](f: func() -> Q) { g := Wrapped[Q] { f: f }; e := inner(g) }\nfunc main() { outer(num) }\n", false},
		{"relay", inner + "func relay[R: Spawn](x: view[R]) { e := inner(x) }\nfunc outer[Q: Send](f: func() -> Q) { g := Maker[Q] { f: f }; relay(g) }\nfunc main() { outer(make) }\n", true},
		{"relay, plain", inner + "func relay[R: Spawn](x: view[R]) { e := inner(x) }\nfunc outer[Q: Send](f: func() -> Q) { g := Maker[Q] { f: f }; relay(g) }\nfunc main() { outer(num) }\n", false},
		{"outer forwards", inner + outer + "func top[R: Send](f: func() -> R) { outer(f) }\nfunc main() { top(make) }\n", true},
		{"outer forwards, plain", inner + outer + "func top[R: Send](f: func() -> R) { outer(f) }\nfunc main() { top(num) }\n", false},
		{"method", inner + "struct Box2[Q: Send] { f: func() -> Q }\nimpl[Q: Send] Box2[Q] { func run(view self) { g := Maker[Q] { f: self.f }; e := inner(g) } }\nfunc main() { b := Box2[Item] { f: make }; b.run() }\n", true},
		{"method, plain", inner + "struct Box2[Q: Send] { f: func() -> Q }\nimpl[Q: Send] Box2[Q] { func run(view self) { g := Maker[Q] { f: self.f }; e := inner(g) } }\nfunc main() { b := Box2[u8] { f: num }; b.run() }\n", false},
		{"where", inner + "struct Box2[Q] { f: func() -> Q }\nimpl[Q] Box2[Q] { func run(view self) where Q: Send { g := Maker[Q] { f: self.f }; e := inner(g) } }\nfunc main() { b := Box2[Item] { f: make }; b.run() }\n", true},
		{"where, plain", inner + "struct Box2[Q] { f: func() -> Q }\nimpl[Q] Box2[Q] { func run(view self) where Q: Send { g := Maker[Q] { f: self.f }; e := inner(g) } }\nfunc main() { b := Box2[u8] { f: num }; b.run() }\n", false},
		// Instantiations of outer stay apart in its callers.
		{"caller's loan", late + outer + "func main() { with s := thread.scope() { match s.spawn(add, n) { Ok(l) => { outer(make) }; Err(e) => {} } } }\n", true},
		{"caller's loan, other instance", late + outer + "func main() { outer(make); with s := thread.scope() { match s.spawn(add, n) { Ok(l) => { outer(num) }; Err(e) => {} } } }\n", false},
		{"closure", inClosure + "func outer[Q: Send](s: view[Scope], f: func() -> Q) { g := Maker[Q] { f: f }; inner(s, g) }\nfunc main() { with s := thread.scope() { outer(s, make); match s.spawn(add, n) { Ok(l) => {}; Err(e) => {} } } }\n", true},
		{"closure, other instance", inClosure + "func outer[Q: Send](s: view[Scope], f: func() -> Q) { g := Maker[Q] { f: f }; inner(s, g) }\nfunc main() { with o := thread.scope() { outer(o, make) }; with s := thread.scope() { outer(s, num); match s.spawn(add, n) { Ok(l) => {}; Err(e) => {} } } }\n", false},
		// A destructor declares the parameters of its type.
		{"destructor", late + hold + "func main() { with s := thread.scope() { match s.spawn(look, n) { Ok(l) => { h := Hold[Item] { f: make } }; Err(e) => {} } } }\n", true},
		{"destructor, other instance", late + hold + "func main() { { h := Hold[Item] { f: make } }; with s := thread.scope() { match s.spawn(look, n) { Ok(l) => { h := Hold[u8] { f: num } }; Err(e) => {} } } }\n", false},
		{"destructor's own loan", inner + hold + "func main() { h := Hold[Item] { f: make } }\n", true},
		{"destructor's own loan, plain", inner + hold + "func main() { h := Hold[u8] { f: num } }\n", false},
		{"recursive outer", late + nested + "func main() { with s := thread.scope() { l := loud(); e := outer(s, l, loud, 1u8) } }\n", true},
		{"recursive outer, plain", late + nested + "func main() { with s := thread.scope() { l := soft(); e := outer(s, l, soft, 1u8) } }\n", false},
	} {
		// The first pair captured Q as P.
		for _, names := range [][2]string{{"T", "T"}, {"K", "T"}, {"T", "K"}, {"U", "U"}, {"U", "T"}, {"T", "U"}} {
			t.Run(tc.name+"/"+names[0]+names[1], func(t *testing.T) {
				src := strings.NewReplacer("[P]", "["+names[0]+"]", "[P:", "["+names[0]+":", "[Q]", "["+names[1]+"]", "[Q:", "["+names[1]+":", "-> Q", "-> "+names[1], "where Q", "where "+names[1]).Replace(tc.src)
				verifyDrop(t, pre+src, tc.bad, len(pre))
			})
		}
	}
}
