package check_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/incremental"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

const callGlobals = `module t
struct Row { a: u8; b: u8 }
union Slot { Empty; Full(u8) }
thread_local n: u8 = 0u8
thread_local other: u8 = 0u8
thread_local data: [8]u8 = zero()
thread_local row: Row = zero()
thread_local slot: Slot = zero()
const Head: edit[]u8 = data[0usize:4usize]
const Tail: edit[]u8 = data[4usize:8usize]
const Hook: func() = touch

func add(x: edit[u8]) { x = 1u8 }
func fill(x: edit[]u8) { x[0usize] = 1u8 }
func at(x: edit[u8]) -> edit[u8] { return x }
func see(x: view[u8]) -> view[u8] { return x }
func look(x: view[u8]) {}
func scan(x: view[]u8) {}
func put(x: edit[u8], v: u8) { x = v }

func touch() { n = 2u8 }
func peek() -> u8 { return n }
func pure() {}
func tail() { with w := Tail { w[0usize] = 2u8 } }
func head() { data[1usize] = 2u8 }
func setb() { row.b = 2u8 }
func outer() { middle() }
func middle() { inner() }
func inner() { touch() }
func even(k: u8) { if k > 0u8 { odd(k - 1u8) } }
func odd(k: u8) { if k > 0u8 { even(k - 1u8) }; touch() }
func evenp(k: u8) { if k > 0u8 { oddp(k - 1u8) } }
func oddp(k: u8) { if k > 0u8 { evenp(k - 1u8) }; other = 1u8 }
func dead() { return; touch() }
func write(x: edit[u8]) { n = 2u8 }
func write_deep(x: edit[u8]) { outer() }
func lend() { add(n) }
func lend_worker() { with q := thread.scope() { j := q.spawn(add, n) } }
func start_worker() { with q := thread.scope() { j := q.spawn(touch) } }
func thread_of(x: edit[u8]) { n = 2u8; x = 1u8 }
func matches() { match slot { Full(v) => { v = 1u8 }; Empty => {} } }

func apply(f: func()) { f() }
func apply2(f: func()) { apply(f) }
func store(f: func()) -> Table { return Table { f: f } }
struct Table { f: func() }
func fire(t: view[Table]) { t.f() }
func pick() -> func() { return touch }
func takes(x: u8) { n = x }
func takes2(x: u8, y: u8) {}
func run(f: closure()) { f() }
func run2(f: closure()) { run(f) }
func count_run(f: closure()) { n = n + 1u8; f() }
func each(f: closure(own closure())) { f(|| { n = 1u8 }) }

interface Runner { func go(view self) }
struct Bad { x: u8 }
struct Good { x: u8 }
impl Runner for Bad { func go(view self) { touch() } }
impl Runner for Good { func go(view self) { other = 1u8 } }
struct Wrap[T] { t: T }
impl Bad { func named(view self) { touch() }; func make() -> u8 { touch(); return 0u8 } }
func drive[T: Runner](t: view[T]) { t.go() }
func drive2[T: Runner](t: view[T]) { drive(t) }

capability clock: Runner
func tick() needs { clock } { clock.go() }

thread_local held: Good = zero()
func set_held() { held.x = 1u8 }
func tick_set() needs { clock } { set_held(); clock.go() }
struct Gate { v: u8; rest: [2]u8 }
impl Gate {
    func enter(edit self) -> edit[u8] release leave { return self.v }
    func all(edit self) -> edit[]u8 release leave { return self.rest[0usize:2usize] }
    func leave(edit self) { touch() }
}
func through(g: edit[Gate]) { with v := g.enter() { v = 1u8 } }
`

// A callee reaches a thread_local without an argument saying so. That use
// must respect every loan that is live during the call.
func TestCalleeGlobals(t *testing.T) {
	// A scoped worker edits n until the join.
	worker := func(body string) string {
		return "with s := thread.scope() { j := s.spawn(add, n); " + body + " }"
	}
	lent := func(body string) string { return "with w := at(n) { w = 1u8; " + body + " }" }
	release := func(body string) string {
		return "with s := thread.scope() { with v := g.enter() { " + body + " } }"
	}
	for _, tc := range []struct {
		body     string
		conflict bool
	}{
		// the two reported programs
		{worker("touch()"), true},
		{"write(n)", true},

		{worker("pure()"), false},
		{worker("v := peek()"), true},
		{worker("lend()"), true},
		{worker("lend_worker()"), true},
		{"touch(); " + worker("pure()") + "; touch()", false},
		{"with s := thread.scope() { touch(); j := s.spawn(add, n) }", false},
		{"with s := thread.scope() { j := s.spawn(look, n); v := peek() }", false},
		{"with s := thread.scope() { j := s.spawn(look, n); touch() }", true},
		{"with s := thread.scope() { j := s.spawn(add, other); touch() }", false},
		// another thread has its own instance
		{worker("k := s.spawn(touch)"), false},
		{worker("start_worker()"), false},
		{"with s := thread.scope() { j := s.spawn(thread_of, n) }", false},
		// calls in every position of a statement
		{worker("v := 1u8 + peek()"), true},
		{worker("if peek() == 1u8 { return }"), true},
		{worker("while peek() == 1u8 { return }"), true},
		{worker("data[usize(peek())] = 1u8"), true},
		{worker("(touch)()"), true},
		{worker("v := Bad.make()"), true},
		{worker("b := Bad { x: 1u8 }; b.named()"), true},
		// a worker from an earlier iteration
		{"with s := thread.scope() { while true { touch(); j := s.spawn(look, n) } }", true},
		{"with s := thread.scope() { while true { pure(); j := s.spawn(look, n) } }", false},
		{"while true { with s := thread.scope() { touch(); j := s.spawn(look, n) } }", false},

		// transitive and recursive
		{worker("outer()"), true},
		{"write_deep(n)", true},
		{worker("even(3u8)"), true},
		{worker("odd(3u8)"), true},
		{worker("evenp(3u8)"), false},
		{worker("dead()"), false},

		// sibling arguments and enclosing bindings
		{"write(other)", false},
		{"put(n, peek())", false}, // read before the two-phase edit is active
		{"fill(data[0usize:4usize]); head()", false},
		{lent("touch()"), true},
		{lent("v := peek()"), true},
		{lent("pure()"), false},
		// a binding that only views its place leaves it readable
		{"with w := see(n) { v := peek() }", false},
		{"with w := see(n) { touch() }", true},
		{"for v in data { head() }", true},
		{"for v in data { tail() }", true},
		{"for v in data { touch() }", false},
		{"match slot { Full(v) => { v = 2u8; matches() }; Empty => {} }", true},
		{"match slot { Full(v) => matches(); Empty => {} }", false}, // v is a copy

		// disjoint places
		{"with w := Head { w[0usize] = 1u8; tail() }", false},
		{"with w := Head { w[0usize] = 1u8; head() }", true},
		{"with w := at(row.a) { w = 1u8; setb() }", false},
		{"with w := at(row.b) { w = 1u8; setb() }", true},
		{"with s := thread.scope() { with w := Head { j := s.spawn(fill, w) }; tail() }", false},
		{"with s := thread.scope() { with w := Head { j := s.spawn(fill, w) }; head() }", true},

		// function values
		{worker("apply(touch)"), true},
		{worker("apply2(touch)"), true},
		{worker("apply(pure)"), false},
		{worker("apply2(pure)"), false},
		{worker("g := pick(); g()"), true},
		{worker("h := Hook; h()"), true},
		{worker("t := store(pure); fire(t)"), true}, // any stored func() of the module
		{worker("g := takes; g(1u8)"), true},
		{worker("g := takes2; g(1u8, 2u8)"), false},
		// closures: a body that makes the call, and one that is called
		{worker("run(|| { touch() })"), true},
		{worker("run(|| { outer() })"), true},
		{worker("run(|| { pure() })"), false},
		{worker("run2(|| { other = 1u8 })"), false},
		{"count_run(|| { n = 2u8 })", false}, // neither holds a loan
		{"count_run(|| { touch() })", false},
		{"run(|| { " + worker("touch()") + " })", true},
		{"each(|f| { " + lent("f()") + " })", true},

		// bounds and capabilities
		{worker("b := Bad { x: 1u8 }; drive(b)"), true},
		{worker("b := Bad { x: 1u8 }; drive2(b)"), true},
		{worker("g := Good { x: 1u8 }; drive2(g)"), false},
		{worker("provide { clock = Bad { x: 1u8 } } { tick() }"), true},
		{worker("provide { clock = Good { x: 1u8 } } { tick() }"), false},
		{worker("v := Vec[Bad].new(); v.push(Bad { x: 1u8 })"), false}, // no bound: go is not called
		{"provide { clock = held } { tick() }", false},
		{"provide { clock = held } { tick(); set_held() }", false}, // lent for each call only
		{"provide { clock = held } { tick_set() }", true},

		// A release function runs when the binding ends.
		{"g := Gate { v: 0u8, rest: [0u8, 0u8] }; " + worker("through(g)"), true},
		{"g := Gate { v: 0u8, rest: [0u8, 0u8] }; through(g); " + worker("pure()"), false},
		{"g := Gate { v: 0u8, rest: [0u8, 0u8] }; " + release("j := s.spawn(add, n)"), true},
		{"g := Gate { v: 0u8, rest: [0u8, 0u8] }; " + release("j := s.spawn(add, other)"), false},
		{"g := Gate { v: 0u8, rest: [0u8, 0u8] }; " + release("j := s.spawn(add, n); return"), true},
		{"g := Gate { v: 0u8, rest: [0u8, 0u8] }; " + release("with w := at(n) { j := s.spawn(add, w) }"), true},
		{"g := Gate { v: 0u8, rest: [0u8, 0u8] }; while true { " + release("j := s.spawn(look, n); break") + " }", true},
		{"g := Gate { v: 0u8, rest: [0u8, 0u8] }; " + release("with w := at(n) { j := s.spawn(add, w); return }"), true},
		{"g := Gate { v: 0u8, rest: [0u8, 0u8] }; with v := g.enter() { with s := thread.scope() { j := s.spawn(add, n); return } }", false},
		{"g := Gate { v: 0u8, rest: [0u8, 0u8] }; with s := thread.scope() { with v := at(g.enter()) { j := s.spawn(add, n) } }", true},
		{"g := Gate { v: 0u8, rest: [0u8, 0u8] }; with s := thread.scope() { for v in g.all() { j := s.spawn(look, n) } }", true},
		{"g := Gate { v: 0u8, rest: [0u8, 0u8] }; with s := thread.scope() { for v in g.all() { j := s.spawn(look, other) } }", false},
	} {
		t.Run(tc.body, func(t *testing.T) {
			verifyCall(t, callGlobals+"func main() { "+tc.body+" }\n", tc.conflict, len(callGlobals))
		})
	}
}

// The body that holds a loan while it calls its own parameter is checked
// against what its callers pass, so the callback need not be there.
func TestCalleeGlobalsParameters(t *testing.T) {
	const loan = "with s := thread.scope() { j := s.spawn(add, n); "
	for _, tc := range []struct {
		decls    string
		conflict bool
	}{
		{"func hold(f: func()) { " + loan + "f() } }\nfunc main() { hold(touch) }", true},
		{"func hold(f: func()) { " + loan + "f() } }\nfunc main() { hold(pure) }", false},
		{"func hold(f: func()) { " + loan + "apply(f) } }\nfunc main() { hold(touch) }", true},
		{"func hold(f: func()) { " + loan + "f() } }\nfunc via(f: func()) { hold(f) }\nfunc main() { via(touch) }", true},
		{"func hold(f: func()) { " + loan + "f() } }\nfunc main() { h := hold; h(touch) }", true},
		{"func hold(f: func()) { " + loan + "f() } }\nfunc main() { with s := thread.scope() { j := s.spawn(hold, touch) } }", true},
		{"func hold(f: closure()) { " + loan + "f() } }\nfunc main() { hold(|| { n = 1u8 }) }", true},
		{"func hold(f: closure()) { " + loan + "f() } }\nfunc main() { hold(|| { touch() }) }", true},
		{"func hold(f: closure()) { " + loan + "f() } }\nfunc main() { hold(|| { other = 1u8 }) }", false},
		{"func hold(f: closure()) { " + loan + "run(|| { f() }) } }\nfunc main() { hold(|| { n = 1u8 }) }", true},
		{"func hold[T: Runner](t: view[T]) { " + loan + "t.go() } }\nfunc main() {}", true},
		{"struct Owner { x: u8 }\nimpl Owner { destructor(edit self) { " + loan + "touch() } } }\nfunc main() {}", true},
	} {
		t.Run(tc.decls, func(t *testing.T) {
			verifyCall(t, callGlobals+tc.decls+"\n", tc.conflict, len(callGlobals))
		})
	}
}

func verifyCall(t *testing.T, src string, conflict bool, start int) {
	t.Helper()
	ds := checkProgram(t, src)
	if !conflict {
		if len(ds) != 0 {
			t.Fatal(diagSummary(ds))
		}
		return
	}
	if len(ds) != 1 || ds[0].Code != "ACC_CONFLICT" || ds[0].Rule != "5.4.4" || ds[0].Span.Start < start {
		t.Fatalf("want one conflict in the added code, got %+v", ds)
	}
}

func TestCalleeGlobalsMessage(t *testing.T) {
	ds := checkProgram(t, callGlobals+"func main() { with s := thread.scope() { j := s.spawn(add, n); outer() } }")
	const want = "call to outer edits n by name, which conflicts with a live edit access to n"
	if len(ds) != 1 || ds[0].Message != want {
		t.Fatalf("got %s", diagSummary(ds))
	}
}

// A standard-library body is not read: what it can call is in its types.
func TestCalleeGlobalsLibrary(t *testing.T) {
	const src = `module t
import "std/sort"
thread_local n: u8 = 0u8
func add(x: edit[u8]) { x = 1u8 }
func less(a: u8, b: u8) -> bool { return a < b }
func counting(a: u8, b: u8) -> bool { n = n + 1u8; return a < b }
func main() {
    xs := zero[[4]u8]()
    with s := thread.scope() { j := s.spawn(add, n); sort.by(xs, ORDER) }
}
`
	verifyCall(t, strings.Replace(src, "ORDER", "less", 1), false, 0)
	verifyCall(t, strings.Replace(src, "ORDER", "counting", 1), true, 0)
}

func checkFiles(t *testing.T, files []*source.File) []diag.Diagnostic {
	t.Helper()
	prog := resolve.Resolve(files)
	if len(prog.Diags) != 0 {
		t.Fatal(diagSummary(prog.Diags))
	}
	return check.Check(prog)
}

// An exported access constant lends a thread_local to an importer, and a
// callback leads back from a library module to what imports it. The edits
// run through one warm session and one cache directory.
func TestCalleeGlobalsModules(t *testing.T) {
	const lib = `module lib
import "base"
thread_local Data: [8]u8 = zero()
const Head: edit[]u8 = Data[0usize:4usize]
const Tail: edit[]u8 = Data[4usize:8usize]
func Touch() { Data[1usize] = 3u8 }
func Deep() { base.Write() }
func Run(f: func()) { f() }
func Hold(f: closure()) { with w := Head { w[0usize] = 1u8; f() } }
`
	const base = "module base\nthread_local n: [2]u8 = zero()\nconst All: edit[]u8 = n[0usize:2usize]\nfunc Write() { n[0usize] = 1u8 }\nfunc Edit(x: edit[]u8) {}\n"
	var bodies, modules incremental.Session
	dir := t.TempDir()
	for _, tc := range []struct{ name, body, from, to, conflict string }{
		{"with", "with w := lib.Head { lib.Touch() }", "", "", "app.kern"},
		{"disjoint callee", "with w := lib.Head { lib.Touch() }", "Data[1usize]", "Data[7usize]", ""},
		{"callee edited back", "with w := lib.Head { lib.Touch() }", "", "", "app.kern"},
		{"disjoint loan", "with w := lib.Tail { lib.Touch() }", "", "", ""},
		{"argument", "base.Edit(lib.Head)", "", "", ""},
		{"worker", "with w := lib.Head { with s := thread.scope() { j := s.spawn(base.Edit, w); lib.Touch() } }", "", "", "app.kern"},
		{"two modules down", "with w := base.All { lib.Deep() }", "", "", "app.kern"},
		{"function value", "with w := lib.Head { lib.Run(lib.Touch) }", "", "", "app.kern"},
		{"harmless value", "with w := lib.Head { lib.Run(pure) }", "", "", ""},
		{"callback of the importer", "lib.Hold(|| { pure() })", "", "", ""},
		{"callback edited", "lib.Hold(|| { lib.Touch() })", "", "", "lib/lib.kern"},
		{"callback fixed", "lib.Hold(|| { base.Write() })", "", "", ""},
	} {
		app := "module app\nimport \"lib\"\nimport \"base\"\nfunc pure() {}\nfunc main() { " + tc.body + " }\n"
		src := lib
		if tc.from != "" {
			src = strings.Replace(lib, tc.from, tc.to, 1)
		}
		files := []*source.File{{Name: "app.kern", Bytes: []byte(app)}, {Name: "base/base.kern", Bytes: []byte(base)}, {Name: "lib/lib.kern", Bytes: []byte(src)}}
		cold := checkFiles(t, files)
		if tc.conflict == "" && len(cold) != 0 || tc.conflict != "" && (len(cold) != 1 || cold[0].Code != "ACC_CONFLICT" || cold[0].File != tc.conflict) {
			t.Errorf("%s: want a conflict in %q, got %s", tc.name, tc.conflict, diagSummary(cold))
		}
		verifyWarm(t, tc.name, cold, files, &bodies, &modules, dir)
	}
}

// verifyWarm compares every kind of cached check with a cold one.
func verifyWarm(t *testing.T, name string, cold []diag.Diagnostic, files []*source.File, bodies, modules *incremental.Session, dir string) {
	t.Helper()
	cfg := incremental.Config{}
	for how, run := range map[string]func() ([]diag.Diagnostic, error){
		"body edits": func() ([]diag.Diagnostic, error) { ds, _, _, err := bodies.CheckEdits(files, cfg, nil); return ds, err },
		"modules":    func() ([]diag.Diagnostic, error) { ds, _, err := modules.Check(files, cfg); return ds, err },
		"disk cache": func() ([]diag.Diagnostic, error) { ds, _, err := incremental.Check(dir, files, cfg); return ds, err },
	} {
		ds, err := run()
		if err != nil || len(ds)+len(cold) > 0 && !reflect.DeepEqual(ds, cold) {
			t.Errorf("%s: %s: %v %v, want %v", name, how, err, ds, cold)
		}
	}
}

// An edited body can change what its unchanged callers do. Every kind of
// incremental check must answer as a cold one.
func TestCalleeGlobalEdits(t *testing.T) {
	const lib = `module lib
thread_local n: u8 = 0u8
thread_local other: u8 = 0u8
func add(x: edit[u8]) { x = 1u8 }
func touch() { other = 1u8 }
func middle() { touch() }
func Hold() { with s := thread.scope() { j := s.spawn(add, n); middle() } }
const Hook: func() = pure
func pure() {}
func set() { n = 1u8 }
func stored() { h := Hook; with s := thread.scope() { j := s.spawn(add, n); h() } }
func last() -> u8 { return 1u8 }
`
	const app = "module app\nimport \"lib\"\nfunc main() { lib.Hold() }\n"
	edit := func(pairs ...string) string { return strings.NewReplacer(pairs...).Replace(lib) }
	steps := []struct {
		name, src string
		conflict  bool
	}{
		{"start", lib, false},
		{"callee writes the lent variable", edit("other = 1u8", "n = 1u8"), true},
		{"callee is fixed", lib, false},
		{"unrelated body", edit("return 1u8", "return 2u8"), false},
		{"after a warm edit", edit("return 1u8", "return 2u8", "{ touch() }", "{ n = 3u8 }"), true},
		{"again clean", lib, false},
		{"caller adds the call", edit("middle() }", "lib_add() }", "func last", "func lib_add() { add(n) }\nfunc last"), true},
		{"clean with a longer body", edit("other = 1u8", "other = 1u8; other = 2u8"), false},
		{"constant", edit("= pure", "= set"), true},
		{"constant again", lib, false},
		{"two bodies", edit("other = 1u8", "pad := 1u8; other = pad", "{ touch() }", "{ add(n) }"), true},
	}
	var bodies, modules incremental.Session
	dir := t.TempDir()
	var batch incremental.Bodies
	replaced := 0
	for _, step := range steps {
		files := []*source.File{{Name: "app.kern", Bytes: []byte(app)}, {Name: "lib/lib.kern", Bytes: []byte(step.src)}}
		prog := resolve.Resolve(files)
		if len(prog.Diags) != 0 {
			t.Fatal(diagSummary(prog.Diags))
		}
		cold := check.Check(prog)
		if got := len(cold) == 1 && cold[0].Code == "ACC_CONFLICT" && cold[0].File == "lib/lib.kern"; got != step.conflict || !step.conflict && len(cold) != 0 {
			t.Fatalf("%s: cold: %s", step.name, diagSummary(cold))
		}
		verifyWarm(t, step.name, cold, files, &bodies, &modules, dir)
		// the sessions that replace function bodies in a built program
		if step.name == "start" {
			batch = incremental.NewBodies(prog, incremental.Config{}, 2)
		} else if next, ok := batch.Recheck(files, incremental.Config{}, nil); ok {
			if step.conflict {
				t.Errorf("%s: a replacement body was accepted", step.name)
			}
			batch, replaced = next.Next, replaced+1
		}
	} // clean edits of a module with thread_locals still replace bodies
	if replaced < 4 {
		t.Errorf("%d edits were replaced in place", replaced)
	}
}
