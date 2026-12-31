package tests

import (
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

func requireTakeError(t *testing.T, src string, ds []diag.Diagnostic) {
	t.Helper()
	start := strings.Index(src, "take(")
	end := start + strings.Index(src[start:], ")") + 1
	if len(ds) != 1 || ds[0].Code != "CONSTRAINT_UNSATISFIED" || ds[0].File != "app.kern" || ds[0].Span != (diag.Span{Start: start, End: end}) || !strings.Contains(ds[0].Message, "replace") {
		t.Fatalf("expected one take diagnostic at %d..%d, got %+v\n%s", start, end, ds, src)
	}
}

func TestSelfhostTakeDefaults(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	const head = "module app\nstruct Token nocopy { n: u8 }\nfunc work() {}\n"
	const reset = "func reset[T](x: edit[T]) -> T { return take(x) }\n"
	for _, body := range []string{
		"func unused(x: edit[Box[u8]]) { old := take(x) }",
		"func main() { x := Token { n: 1u8 }; old := take(x) }",
		"func main() { x := [work]; old := take(x) }",
		"func f(x: edit[]u8) { old := take(x) }",
		reset + "func main() { x := Box[u8].new(1u8); old := reset(x) }",
		reset + "func relay[U](v: edit[U]) { old := reset(v) }\nfunc main() { x := work; relay(x) }",
		"struct Cell[T] { v: T }\nimpl[T] Cell[T] { func clear(edit self) { old := take(self.v) } }\nfunc main() { x := Cell[func()] { v: work }; x.clear() }",
	} {
		src := head + body + "\n"
		write("app.kern", src)
		for _, opt := range []string{"--opt=debug", "--opt=release"} {
			requireTakeError(t, src, run(2, &diag.CheckResult{}, "check", opt, "app.kern"))
			requireTakeError(t, src, run(2, nil, "emit-ir", "--json", opt, "app.kern"))
		}
	}
	write("app.kern", head+reset+`func main() {
    var a: Option[u8] = Some(5u8)
    before := reset(a)
    match a { Some(v) => print_u64(u64(v)); None => trap() }
    var b: Option[func()] = Some(work)
    prior := reset(b)
    match b { Some(v) => trap(); None => print_str("N") }
    xs := Vec[u8].new()
    xs.push(1u8)
    items := reset(xs)
    print_u64(u64(xs.len()))
    print_u64(u64(items.len()))
    t := Token { n: 2u8 }
    old := replace(t, Token { n: 3u8 })
    print_u64(u64(old.n))
    print_u64(u64(t.n))
}
`)
	for _, opt := range []string{"--opt=debug", "--opt=release"} {
		run(0, &diag.CheckResult{}, "check", opt, "app.kern")
		for _, engine := range []string{"--engine=interp", "--engine=native"} {
			if out := sourceCommand(t, dir, nil, 0, "run", engine, opt, "app.kern"); string(out) != "0N0123" {
				t.Fatalf("%s %s: %q", engine, opt, out)
			}
		}
	}
}

func TestSelfhostTakeRecheck(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	const shared = "module app\nfunc reset[T: Copy](x: edit[T]) -> T { return take(x) }\nfunc work() {}\n"
	const good = shared + "func main() { x := 1u8; old := reset(x) }\n"
	const bad = shared + "func main() { x := work; old := reset(x) }\n"
	cache := "--cache=" + t.TempDir()
	dev := nativeDev(t, dir, "--stdio", "app.kern")
	for _, src := range []string{good, bad, bad, good} {
		write("app.kern", src)
		r := dev("check")
		if src == bad {
			requireTakeError(t, src, r.Diagnostics)
			requireTakeError(t, src, run(2, &diag.CheckResult{}, "check", cache, "app.kern"))
		} else {
			if !r.OK {
				t.Fatal(r.Diagnostics)
			}
			run(0, &diag.CheckResult{}, "check", cache, "app.kern")
		}
	}
}

// Copy permits a function, but the all-zero value cannot initialize one.
// Changing only the caller must recheck the unchanged generic body.
func TestSelfhostGenericZero(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	const prefix = `module app
struct Hooks { run: func() }
func clear[T: Copy]() -> T { return zero[T]() }
func relay[T: Copy]() -> T { return clear[T]() }
`
	cache := "--cache=" + t.TempDir()
	dev := nativeDev(t, dir, "--stdio", "app.kern")
	for _, tc := range []struct {
		typ   string
		valid bool
	}{
		{"u8", true}, {"func()", false}, {"Option[func()]", false}, {"[2]Hooks", false},
		{"RawPtr[Hooks]", true}, {"[2]Option[u64]", true},
	} {
		src := prefix + "func main() { x := relay[" + tc.typ + "]() }\n"
		write("app.kern", src)
		start := strings.Index(src, "zero[T]()")
		validate := func(ds []diag.Diagnostic) {
			t.Helper()
			if tc.valid {
				if len(ds) != 0 {
					t.Fatalf("%s: %v", tc.typ, ds)
				}
				return
			}
			if len(ds) != 1 || ds[0].Code != "CONSTRAINT_UNSATISFIED" || ds[0].Span != (diag.Span{Start: start, End: start + len("zero[T]()")}) {
				t.Fatalf("%s: %v", tc.typ, ds)
			}
		}
		validate(dev("check").Diagnostics)
		status := 2
		if tc.valid {
			status = 0
		}
		validate(run(status, &diag.CheckResult{}, "check", cache, "app.kern"))
		if !tc.valid {
			validate(run(2, nil, "emit-ir", "--json", "--opt=release", "app.kern"))
		}
	}
	// Inferred zero in a generic implementation is checked after binding
	// the owner, even when the constructor is used only from a test file.
	const owner = `module app
struct Cell[T: Copy] { data: T }
impl[T: Copy] Cell[T] { func clear(edit self) { self.data = zero() } }
func work() {}
func main() {}
`
	write("app.kern", owner)
	write("app_test.kern", "module app\nfunc test_reset() { c := Cell[func()] { data: work }; c.clear() }\n")
	ds := run(2, &diag.CheckResult{}, "check", "app.kern")
	if len(ds) != 1 || ds[0].Code != "CONSTRAINT_UNSATISFIED" || ds[0].Span.Start != strings.Index(owner, "zero()") {
		t.Fatal(ds)
	}
}
