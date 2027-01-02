package tests

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

type bodyParityRun struct {
	Engine, Opt, Outcome, Stdout string
	Status                       int
	Trap                         any
}

// Compare a live test request with a fresh process over the same sources.
// The reports deliberately contain a failing test, so they include what the
// program printed and not only the number of tests that passed.
func bodyParity(t *testing.T, label string, r devReply, clean func(int, any, ...string) []diag.Diagnostic, args []string) int {
	t.Helper()
	status := 0
	if len(r.Diagnostics) != 0 {
		status = 2
	} else if !r.OK {
		status = 1
	}
	if status == 2 {
		want := clean(2, nil, args...)
		if r.OK || !reflect.DeepEqual(r.Diagnostics, want) {
			t.Fatalf("%s: warm %+v, clean %+v", label, r.Diagnostics, want)
		}
		return status
	}
	var ref struct {
		Tests []struct {
			Name, Status string
			Runs         []bodyParityRun
		}
		Summary struct{ Pass, Fail, Mismatch, Skipped int }
	}
	clean(status, &ref, args...)
	if r.Result == nil || r.Result.Tests == nil {
		t.Fatalf("%s: no test result %+v", label, r.Result)
	}
	if ref.Summary.Mismatch != 0 || r.Result.Tests.Pass != ref.Summary.Pass || r.Result.Tests.Fail != ref.Summary.Fail {
		t.Fatalf("%s: warm %+v, clean %+v", label, *r.Result.Tests, ref.Summary)
	}
	// A session runs the native debug configuration only.
	want := map[string]bodyParityRun{}
	for _, test := range ref.Tests {
		if test.Status != "fail" {
			continue
		}
		for _, run := range test.Runs {
			if run.Engine == "native" && run.Opt == "debug" {
				want[test.Name] = run
			}
		}
	}
	got := map[string]bodyParityRun{}
	for _, f := range r.Result.Failures {
		if len(f.Runs) != 1 {
			t.Fatalf("%s: %s has %d runs", label, f.Name, len(f.Runs))
		}
		run := f.Runs[0]
		got[f.Name] = bodyParityRun{run.Engine, "debug", run.Outcome, run.Stdout, run.Status, run.Trap}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s: warm failures %+v, clean %+v", label, got, want)
	}
	return status
}

type cleanReply struct {
	result      json.RawMessage
	diagnostics []diag.Diagnostic
}

// Run a fresh process once per distinct project. The key holds every source
// written through the returned function, the arguments and the expected
// status, so any difference runs the compiler again. Dev requests are never
// reused: each one is still compared with a fresh process's reply.
func reuseClean(t *testing.T, seen map[string]cleanReply, write func(string, string), clean func(int, any, ...string) []diag.Diagnostic) (func(string, string), func(int, any, ...string) []diag.Diagnostic) {
	sources := map[string]string{}
	return func(name, src string) {
			t.Helper()
			write(name, src)
			sources[name] = src
		}, func(status int, target any, args ...string) []diag.Diagnostic {
			t.Helper()
			// fmt prints maps in key order.
			key := fmt.Sprintf("%d %t %q %q", status, target == nil, args, sources)
			reply, ok := seen[key]
			if !ok {
				if target == nil {
					reply.diagnostics = clean(status, nil, args...)
				} else {
					reply.diagnostics = clean(status, &reply.result, args...)
				}
				seen[key] = reply
			}
			if target != nil {
				if err := json.Unmarshal(reply.result, target); err != nil {
					t.Fatalf("%q: invalid result %v %.400s", args, err, reply.result)
				}
			}
			return reply.diagnostics
		}
}

// Each entry holds alternative bodies for one file. Everything outside the
// bodies stays the same, so a session can keep the facts of other files.
// Locals are kept in number unless a variant is there to shift them.
type bodyParityFile struct {
	name, source string
	good, bad    []string
}

var bodyParityFiles = []bodyParityFile{
	// First in the graph: its length moves the nodes of every later file.
	{"a.kern", `module app
import "lib"
func seed(pad: u8) -> u64 { $ }
func sink(b: own Box[u64]) { }
func summarize() -> u64 { x := Box.new(seed(1u8)); return lib.Measure(x) + chained() }
`, []string{
		"n := 3u64; return n",
		"n := 4u64; if n == 9u64 { return 1u64 }; return n + lib.Measure(n)",
		"n := true; return lib.Measure(n) + lib.Measure(pad)",                  // same slots, new specializations
		"n := lib.Pair[u8, u64] { A: 1u8, B: 6u64 }; return n.B + lib.Left(n)", // types no signature mentions
		"n := 3u64; m := 5u64; return n * m",                                   // one more local: later slots shift
		"return 8u64",                                                          // one fewer
	}, []string{
		"n := 3u64; return n == 3u64",
		"n := Box.new(2u64); sink(n); return n.get()",
		"var n: u64; return n",
		"n := 3u64; step(n); return n",
		"n := Mutex.new(3u64); return lib.Copied(n)", // rejected inside the untouched library
	}},
	{"caps.kern", `module app
interface Counter { func get(view self) -> u64; func add(edit self, n: u64) }
interface Scale { func factor(view self) -> u64 }
struct Count { total: u64 }
impl Counter for Count {
    func get(view self) -> u64 { return self.total }
    func add(edit self, n: u64) { self.total = self.total + n }
}
struct Mul { k: u64 }
impl Scale for Mul { func factor(view self) -> u64 { return self.k } }
capability counter: edit Counter
capability scale: Scale
func step(n: u64) needs { counter, scale } { $ }
func read_scale() -> u64 needs { scale } { return scale.factor() }
func apply(f: closure(u64) -> u64, x: u64) -> u64 { return f(x) }
`, []string{
		"counter.add(n * scale.factor())",
		"counter.add(n + read_scale())",
		"counter.add(n); counter.add(read_scale() + scale.factor())",
		"provide { scale = Mul { k: 9u64 } } { counter.add(n * read_scale()) }",
	}, []string{
		"scale.factor()(n)",
		"counter.add(read_scale)",
		"counter.add(missing)",
	}},
	// Providers and closures here refer to rows recorded for other files.
	{"chain.kern", `module app
func chained() -> u64 {
    c := Count { total: 10u64 }
    m := Mul { k: 2u64 }
    provide { counter = c, scale = m } {
        step(2u64)
        provide { scale = Mul { k: 5u64 } } { step(3u64) }
        x := apply(|n: u64| { step(n); return counter.get() }, 4u64)
        $
    }
    return c.total
}
`, []string{
		"step(x)",
		"step(x + read_scale())",
		"step(1u64); step(x)",
	}, []string{
		"step(true)",
		"provide { counter = m } { step(x) }",
		"m.k = 2u64; drop(c); step(x)",
	}},
	// Lowering reads what the body pass recorded about these local names.
	{"locals.kern", `module app
import "lib"
union Shape { Dot; Square(u64) }
union Mark { Dot; Cross(u64) }
func locals() -> u64 {
    xs := Vec[u64].new()
    xs.push(3u64); xs.push(4u64)
    for x in xs.as_edit() { x = x + 1u64 }
    var shape: Shape = Square(5u64)
    match shape { Square(side) => { side = side * 2u64 }; Dot => {} }
    // Both unions have a Dot, so only the expected type selects one.
    var mark: Mark = Cross(1u64)
    mark = Dot
    total := 0u64
    match mark { Cross(n) => { total = n }; Mark.Dot => { total = 100u64 } }
    for x in xs.as_view() { total = total + x }
    for i in 0u8..3u8 { total = total + u64(i) }
    match shape { Square(side) => { total = total + side }; Dot => {} }
    $
}
`, []string{
		"return total",
		"return total + lib.Measure(total)",
	}, []string{
		"return xs",
	}},
	{"uncapped.kern", `module app
func quiet() -> u64 { $ }
`, []string{
		"return 1u64",
		"return apply(|n: u64| { return n + 1u64 }, seed(2u8))",
	}, []string{
		"return read_scale()",
		"step(1u64); return 1u64",
	}},
	{"store.kern", `module app
thread_local data: [8]u64 = zero()
const Head: edit[]u64 = data[0usize:4usize]
const Alias: edit[]u64 = Head
const Tail: edit[]u64 = data[4usize:8usize]
func exchange(a: edit[]u64, b: edit[]u64) { a[0usize] = a[0usize] + 1u64; b[0usize] = b[0usize] + 10u64 }
func own_store() -> u64 { $ }
`, []string{
		"exchange(Head, Tail); return data[0usize] + data[4usize]",
		"exchange(Tail, Alias); return data[0usize] * 100u64 + data[4usize]",
	}, []string{
		"exchange(Head, Alias); return 1u64",
		"exchange(Alias, data[3usize:5usize]); return 1u64",
	}},
	{"user.kern", `module app
func use_store() -> u64 { $ }
`, []string{
		"exchange(Alias, Tail); return data[0usize] + data[4usize]",
		"with a := Alias { a[1usize] = 7u64; exchange(data[4usize:5usize], data[5usize:6usize]) }; return data[1usize]",
		"with a := Tail { a[1usize] = 8u64; exchange(data[0usize:2usize], data[2usize:3usize]) }; return data[5usize]",
	}, []string{
		"exchange(Alias, Head); return 1u64",
		"with a := Alias { data[1usize] = 4u64; print_u64(a[1usize]) }; return 1u64",
		"with a := Tail { exchange(Head, data[7usize:8usize]); print_u64(a[3usize]) }; return 1u64",
	}},
	{"lib/lib.kern", `module lib
struct Pair[X, Y] { A: X; B: Y }
func Left[X: Copy, Y: Copy](p: view[Pair[X, Y]]) -> u64 { return inner(p.A) }
func inner[T](x: view[T]) -> u64 { return 2u64 }
func Copied[T](x: view[T]) -> u64 { y := copy(x); return inner(y) }
func Measure[T](x: view[T]) -> u64 { $ }
`, []string{
		"return inner(x)",
		"return inner(x) + 20u64",
		"y := 4u16; return inner(x) * 3u64 + inner(y)",
	}, []string{
		"return x",
		"return unknown(x)",
	}},
}

const bodyParityReport = `module app
func test_pass() { expect(seed(1u8) != 0u64) }
func test_report() {
    print_u64(summarize()); println(); print_u64(quiet()); println()
    print_u64(own_store()); println(); print_u64(use_store()); println(); print_u64(locals()); println()
    expect(false)
}
`

type bodyParitySession struct {
	t     *testing.T
	good  []int
	dev   func(string) devReply
	write func(string, string)
	clean func(int, any, ...string) []diag.Diagnostic
	args  []string
}

func newBodyParitySession(t *testing.T, seen map[string]cleanReply) *bodyParitySession {
	t.Helper()
	dir, write, clean := selfhostJSONProject(t)
	write, clean = reuseClean(t, seen, write, clean)
	if err := os.Mkdir(filepath.Join(dir, "lib"), 0700); err != nil {
		t.Fatal(err)
	}
	s := &bodyParitySession{t: t, good: make([]int, len(bodyParityFiles)), write: write, clean: clean, args: []string{"test"}}
	for i, f := range bodyParityFiles {
		s.put(i, f.good[0])
		if !strings.Contains(f.name, "/") {
			s.args = append(s.args, f.name)
		}
	}
	write("report_test.kern", bodyParityReport)
	s.args = append(s.args, "report_test.kern")
	s.dev = nativeDev(t, dir, append([]string{"--stdio"}, s.args[1:]...)...)
	s.expect("initial", 1)
	return s
}

func (s *bodyParitySession) put(file int, body string) {
	f := bodyParityFiles[file]
	s.write(f.name, strings.Replace(f.source, "$", body, 1))
}

func (s *bodyParitySession) expect(label string, status int) {
	s.t.Helper()
	r := s.dev("test")
	if got := bodyParity(s.t, label, r, s.clean, s.args); got != status {
		s.t.Fatalf("%s: status %d, want %d: %+v", label, got, status, r.Diagnostics)
	}
	for _, d := range r.Diagnostics {
		s.t.Logf("%s: %s %s:%d %s", label, d.Code, d.File, d.Span.Start, d.Message)
	}
}

// Visit every alternative alone. A failed edit is repaired in the same
// step as another file's edit, so the session never sees them apart.
func TestSelfhostDevBodyParity(t *testing.T) {
	// Every subtest starts from the same sources and returns to them.
	seen := map[string]cleanReply{}
	for i, f := range bodyParityFiles {
		t.Run(f.name, func(t *testing.T) {
			s := newBodyParitySession(t, seen)
			for j, body := range f.good[1:] {
				s.put(i, body)
				s.expect(fmt.Sprintf("good %d", j+1), 1)
			}
			s.put(i, f.good[0])
			s.expect("restored", 1)
			for j, body := range f.bad {
				s.put(i, body)
				s.expect(fmt.Sprintf("bad %d", j), 2)
				s.put(i, f.good[0])
				other := (i + 1 + j) % len(bodyParityFiles)
				s.good[other] = (s.good[other] + 1) % len(bodyParityFiles[other].good)
				s.put(other, bodyParityFiles[other].good[s.good[other]])
				s.expect(fmt.Sprintf("repaired after bad %d", j), 1)
			}
		})
	}
}

// Move a local from the last file to the first and back. The total stays
// the same while the untouched file between them gets other declaration IDs.
func TestSelfhostDevBodyMovedLocal(t *testing.T) {
	dir, write, clean := selfhostJSONProject(t)
	write, clean = reuseClean(t, map[string]cleanReply{}, write, clean)
	edit := func(first, last string) {
		write("a.kern", "module app\nfunc first() -> u64 { "+first+" }\n")
		write("z_test.kern", "module app\nfunc last() -> u64 { "+last+" }\n"+
			"func test_report() { print_u64(first()); print_u64(middle()); print_u64(last()); expect(false) }\n")
	}
	write("m.kern", `module app
func middle() -> u64 {
    for x in numbers().as_view() { if x == 4u8 { return u64(x) } }
    return 0u64
}
func numbers() -> Vec[u8] {
    xs := Vec[u8].new()
    xs.push(3u8); xs.push(4u8)
    return xs
}
`)
	const one, two = "n := 3u64; return n", "n := 3u64; m := 5u64; return n * m"
	files := []string{"a.kern", "m.kern", "z_test.kern"}
	args := append([]string{"test"}, files...)
	edit(one, two)
	dev := nativeDev(t, dir, append([]string{"--stdio"}, files...)...)
	for i, step := range [][2]string{{one, two}, {two, one}, {one, two}, {"return 9u64", two + " + 1u64"}, {two, one}} {
		edit(step[0], step[1])
		r := dev("test")
		if got := bodyParity(t, fmt.Sprintf("step %d", i), r, clean, args); got != 1 {
			t.Fatalf("step %d: status %d %+v", i, got, r.Diagnostics)
		}
	}
}

func TestSelfhostDevBodyParityWalk(t *testing.T) {
	s := newBodyParitySession(t, map[string]cleanReply{})
	// Edit several files per step and interleave requests that replace or
	// bypass the snapshot. Keep the seed fixed so a failure can be replayed.
	rng := rand.New(rand.NewSource(20270101))
	for step := 0; step < 30; step++ {
		status, label := 1, fmt.Sprintf("step %d", step)
		broken := map[int]bool{}
		for _, i := range rng.Perm(len(bodyParityFiles))[:1+rng.Intn(4)] {
			f := bodyParityFiles[i]
			if rng.Intn(6) == 0 {
				j := rng.Intn(len(f.bad))
				s.put(i, f.bad[j])
				broken[i], status = true, 2
				label += fmt.Sprintf(", %s bad %d", f.name, j)
				continue
			}
			s.good[i] = rng.Intn(len(f.good))
			s.put(i, f.good[s.good[i]])
			label += fmt.Sprintf(", %s good %d", f.name, s.good[i])
		}
		if rng.Intn(5) == 0 {
			label += ", check first"
			r := s.dev("check")
			if r.OK != (status == 1) {
				t.Fatalf("%s: check %+v", label, r.Diagnostics)
			}
		}
		s.expect(label, status)
		for i := range broken {
			s.put(i, bodyParityFiles[i].good[s.good[i]])
		}
	}
}

// Resolve storage links before checking any bodies. A warm and a fresh
// check must reject overlaps and accept disjoint ranges in both orders.
func TestSelfhostDevBodyConstantOrder(t *testing.T) {
	const edited = `module app
func apply(f: closure(u8), xs: edit[]u8) { f(1u8); xs[0usize] = 2u8 }
func run() { apply(|x: u8| { with b := Head { b[0usize] = x } }, %s) }
`
	const constants = `module app
thread_local data: [8]u8 = zero()
thread_local other: [8]u8 = zero()
const Head: edit[]u8 = data[0usize:4usize]
const Middle: edit[]u8 = data[2usize:6usize]
const Tail: edit[]u8 = data[4usize:8usize]
const Free: edit[]u8 = other[0usize:4usize]
`
	const report = "module app\nfunc test_run() { run(); print_u64(u64(data[0usize])); expect(false) }\n"
	for _, order := range [][]string{
		{"edited.kern", "store.kern", "run_test.kern"},
		{"store.kern", "edited.kern", "run_test.kern"},
	} {
		for _, arg := range []string{"Tail", "Middle", "Head", "data[0usize:4usize]", "data[4usize:8usize]"} {
			t.Run(strings.TrimSuffix(order[0], ".kern")+" first/"+arg, func(t *testing.T) {
				dir, write, clean := selfhostJSONProject(t)
				write("store.kern", constants)
				write("run_test.kern", report)
				write("edited.kern", fmt.Sprintf(edited, "Free"))
				args := append([]string{"test"}, order...)
				dev := nativeDev(t, dir, append([]string{"--stdio"}, order...)...)
				if got := bodyParity(t, "initial", dev("test"), clean, args); got != 1 {
					t.Fatalf("initial status %d", got)
				}
				write("edited.kern", fmt.Sprintf(edited, arg))
				r := dev("test")
				got := bodyParity(t, arg, r, clean, args)
				if arg == "Tail" || arg == "data[4usize:8usize]" {
					if got != 1 {
						t.Fatalf("disjoint argument rejected: %+v", r.Diagnostics)
					}
				} else if got != 2 || len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != "ACC_CONFLICT" {
					t.Fatalf("expected overlapping access conflict, got %+v", r.Diagnostics)
				}
			})
		}
	}
}
