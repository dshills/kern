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
