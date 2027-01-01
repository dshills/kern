package tests

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

// A successful generic check can survive edits to literal values. A change in
// an importing module can also invalidate copy(x) in an unchanged library.
func TestSelfhostDevGenericInstances(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	if err := os.Mkdir(filepath.Join(dir, "lib"), 0700); err != nil {
		t.Fatal(err)
	}
	library := func(n int) {
		write("lib/lib.kern", fmt.Sprintf("module lib\nfunc Dup[T](x: view[T]) -> T { print_u64(%du64); return copy(x) }\n", n))
	}
	app := func(x string, n int) {
		write("app.kern", fmt.Sprintf("module app\nimport \"lib\"\nfunc main() { x := %s; y := lib.Dup(x); print_u64(%du64) }\n", x, n))
	}
	library(1)
	app("Box.new(8u8)", 2)
	dev := nativeDev(t, dir, "--stdio", "app.kern")
	check := func(code diag.Code, hits int, functions ...string) {
		t.Helper()
		status := 0
		if code != "" {
			status = 2
		}
		r := dev("check")
		ref := run(status, &diag.CheckResult{}, "check", "app.kern")
		if r.OK != (status == 0) || r.Result == nil || !reflect.DeepEqual(r.Diagnostics, ref) || (code != "" && (len(ref) != 1 || ref[0].Code != code)) {
			t.Fatalf("want %q, session %+v, clean %+v", code, r.Diagnostics, ref)
		}
		if r.Result.Hits != hits || !reflect.DeepEqual(r.checkedFunctions(), functions) {
			t.Fatalf("want %d hits, functions %v, got %+v", hits, functions, r.Result)
		}
	}
	check("", 0)
	app("Box.new(128u8)", 33)
	check("", 1, "app.main")
	app("Box.new(256u8)", 4)
	check("TYPE_MISMATCH", 1, "app.main")
	library(55)
	check("TYPE_MISMATCH", 0, "app.main", "lib.Dup")
	app("Box.new(7u8)", 4)
	check("", 0, "app.main", "lib.Dup")
	library(6)
	check("", 1, "lib.Dup")
	app("Box.new(7u16)", 4)
	check("", 0)
	app("Mutex.new(7u16)", 4)
	check("CONSTRAINT_UNSATISFIED", 0)
	library(77)
	check("CONSTRAINT_UNSATISFIED", 0)
	app("Box.new(9u16)", 8)
	check("", 0, "app.main", "lib.Dup")
	if r := dev(`run {"engine":"interp"}`); !r.OK || r.Result == nil || r.Result.Run == nil || r.Result.Run.Stdout != "778" {
		t.Fatalf("run after repair %+v %v", r.Result, r.Diagnostics)
	}
}

// A fixed-size buffer in a generic body doesn't depend on T. Introducing
// copy(x) later must still validate every concrete caller, even unedited ones.
func TestSelfhostDevConcreteGenericOperations(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	if err := os.Mkdir(filepath.Join(dir, "lib"), 0700); err != nil {
		t.Fatal(err)
	}
	library := func(body string) {
		write("lib/lib.kern", "module lib\nfunc Inspect[T](x: view[T]) { "+body+" }\n"+
			"func Retain[T](x: view[Shared[T]]) { handle := x.clone() }\n")
	}
	app := func(x string) {
		write("app.kern", "module app\nimport \"lib\"\nfunc main() { x := "+x+"; lib.Inspect(x) }\n")
	}
	const fixed = "var buf: [4]u8 = zero()"
	library(fixed)
	app("Box.new(7u8)")
	dev := nativeDev(t, dir, "--stdio", "app.kern")
	check := func(status int, functions ...string) {
		t.Helper()
		r := dev("check")
		ref := run(status, &diag.CheckResult{}, "check", "app.kern")
		if r.OK != (status == 0) || r.Result == nil || !reflect.DeepEqual(r.Diagnostics, ref) ||
			!reflect.DeepEqual(r.checkedFunctions(), functions) {
			t.Fatalf("want functions %v, clean diagnostics %+v, got %v %+v", functions, ref, r.Result, r.Diagnostics)
		}
		if status != 0 && (len(ref) != 1 || ref[0].Code != "CONSTRAINT_UNSATISFIED") {
			t.Fatalf("unexpected diagnostic %+v", ref)
		}
	}
	check(0)
	app("Mutex.new(8u16)")
	check(0, "app.main")
	library(fixed + "; n := 2usize")
	check(0, "lib.Inspect")
	library("y := copy(x)")
	check(2)
	app("Box.new(7u8)")
	check(0)
	app("Mutex.new(8u16)")
	check(2)
	library(fixed)
	check(0)
	app("Box.new(9u16)")
	check(0, "app.main")
}

func TestSelfhostDevGenericZeroTransition(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	dev := nativeDev(t, dir, "--stdio", "app.kern")
	check := func(zeroType, callerType string, status int) {
		t.Helper()
		write("app.kern", fmt.Sprintf(`module app
struct Hooks { run: func() }
func clear[T: Copy]() { v := zero[%s]() }
func relay[T: Copy]() { clear[T]() }
func main() { relay[%s]() }
`, zeroType, callerType))
		r := dev("check")
		ref := run(status, &diag.CheckResult{}, "check", "app.kern")
		if r.OK != (status == 0) || !reflect.DeepEqual(r.Diagnostics, ref) {
			t.Fatalf("zero[%s] via relay[%s]: session %+v, clean %+v", zeroType, callerType, r.Diagnostics, ref)
		}
	}
	check("u64", "u64", 0)
	check("u64", "Hooks", 0)
	check("T", "Hooks", 2)
	check("T", "u64", 0)
	check("T", "Hooks", 2)
	check("u64", "Hooks", 0)
}

// A helper can introduce an obligation in a library that had none.
// The only concrete instantiation here lives in the unchanged caller.
func TestSelfhostDevGenericHelperExtraction(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	if err := os.Mkdir(filepath.Join(dir, "lib"), 0700); err != nil {
		t.Fatal(err)
	}
	write("kern.mod", `{"entry":"app.kern"}`)
	const caller = "module app\nimport \"lib\"\nfunc main() { x := Mutex.new(5u64); lib.Inspect(x) }\n"
	write("app.kern", caller)
	const original = "module lib\nfunc Inspect[T](x: view[T]) { var buf: [4]u8 = zero() }\n"
	const refactor = "module lib\nfunc extracted[T](x: view[T]) { %s }\nfunc Inspect[T](x: view[T]) { extracted(x) }\n"
	dev := nativeDev(t, dir, "--stdio")
	check := func(lib string, status int) {
		t.Helper()
		write("lib/lib.kern", lib)
		r := dev("check")
		ref := run(status, &diag.CheckResult{}, "check")
		if r.OK != (status == 0) || !reflect.DeepEqual(r.Diagnostics, ref) {
			t.Fatalf("session %+v, clean %+v", r.Diagnostics, ref)
		}
		if status != 0 && (len(ref) != 1 || ref[0].Code != "CONSTRAINT_UNSATISFIED") {
			t.Fatalf("unexpected diagnostic %+v", ref)
		}
	}
	copying := fmt.Sprintf(refactor, "y := copy(x)")
	fixed := fmt.Sprintf(refactor, "var buf: [4]u8 = zero()")
	check(original, 0)
	check(copying, 2)
	check(fixed, 0)
	check(original, 0)
	write("app.kern", "module app\nimport \"lib\"\nfunc main() { x := Box.new(5u64); lib.Inspect(x) }\n")
	check(original, 0)
	check(copying, 0)
	write("app.kern", caller)
	check(copying, 2)
	check(original, 0)
}

// Every request interns a different local type. Failed edits must discard
// those types too, without disturbing the declarations in the snapshot.
func TestSelfhostDevTypeRollback(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	dev := nativeDev(t, dir, "--stdio", "app.kern")
	check := func(n, m, status int) {
		t.Helper()
		write("app.kern", fmt.Sprintf(`module app
func probe() { var a: [%d]u8 = zero(); var b: [%d]u8 = a }
`, n, m))
		r := dev("check")
		ref := run(status, &diag.CheckResult{}, "check", "app.kern")
		if r.OK != (status == 0) || !reflect.DeepEqual(r.Diagnostics, ref) {
			t.Fatalf("array lengths %d and %d: session %+v, clean %+v", n, m, r.Diagnostics, ref)
		}
	}
	check(4, 4, 0)
	for i := 100; i < 108; i++ {
		check(i, i+1, 2)
		check(i, i, 0)
	}
	check(4, 4, 0)
}

// A helper and its callers can be checked on top of the last indexed tree.
// Compare every transition with a fresh check, including stale-name failures.
func TestSelfhostDevScratchHelper(t *testing.T) {
	dir, write, clean := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"app.kern"}`)
	if err := os.Mkdir(filepath.Join(dir, "lib"), 0700); err != nil {
		t.Fatal(err)
	}
	write("lib/lib.kern", "module lib\nfunc Seed() -> u64 { return 4u64 }\n")
	write("app_test.kern", "module app\nfunc test_answer() { expect(answer() == 5u64) }\n")
	const header = "module app\nimport \"lib\"\n"
	const original = "func answer() -> u64 { return lib.Seed() }\n"
	const caller = "func answer() -> u64 { return incremented(lib.Seed()) }\n"
	const helper = "func incremented(x: u64) -> u64 { return x + 1u64 }\n"
	dev := nativeDev(t, dir, "--stdio")
	check := func(src string, status int) devReply {
		t.Helper()
		write("app.kern", header+src)
		r := dev("check")
		want := clean(status, &diag.CheckResult{}, "check")
		if r.OK != (status == 0) || !reflect.DeepEqual(r.Diagnostics, want) {
			t.Fatalf("source %q: session %+v, clean %+v", src, r.Diagnostics, want)
		}
		return r
	}
	check(original, 0)
	if x := check(caller+helper, 0).Result; x.Hits != 1 || !reflect.DeepEqual(x.Rechecked, []string{"app"}) {
		t.Fatalf("expected only app to be checked: %+v", x)
	}
	if x := check(caller+helper, 0).Result; x.Hits != x.Modules {
		t.Fatalf("unchanged helper rechecked: %+v", x)
	}
	// Never treat an invalid body as an exact-repeat hit. Repairing back to
	// the last successful source, however, needs no recheck.
	const bad = "func incremented(x: u64) -> u64 { return false }\n"
	check(caller+bad, 2)
	check(caller+bad, 2)
	if x := check(caller+helper, 0).Result; x.Hits != x.Modules {
		t.Fatalf("failed edit discarded valid helper: %+v", x)
	}
	check(caller, 2)
	check(helper+caller, 0)
	check("func incremented(x: bool) -> u64 { return 1u64 }\n"+caller, 2)
	check(caller+"func incremented(x: u64) -> u64 { return unknown(x) }\n", 2)
	check(original, 0)
	check(helper+helper+caller, 2)
	check(helper+caller, 0)
	// A successful check must not certify a previous test binary.
	if r := dev("test"); !r.OK || r.Result.Tests == nil || r.Result.Tests.Pass != 1 {
		t.Fatalf("test after helper extraction: %+v", r)
	}
	check(original, 0)
	check(caller, 2)
}

// Inserting an ordinary function can detach a directive from a test.
func TestSelfhostDevHelperDirective(t *testing.T) {
	dir, write, clean := selfhostJSONProject(t)
	const file = "p_test.kern"
	const prefix = "module app\n//! prop: cases=4\n"
	const test = "func test_small(x: u16) { expect(true) }\n"
	write(file, prefix+test)
	dev := nativeDev(t, dir, "--stdio", file)
	if r := dev("check"); !r.OK {
		t.Fatal(r)
	}
	write(file, prefix+"func separate() {}\n"+test)
	want := clean(2, &diag.CheckResult{}, "check", file)
	if r := dev("check"); r.OK || !reflect.DeepEqual(r.Diagnostics, want) {
		t.Fatalf("session %+v, clean %+v", r.Diagnostics, want)
	}
}

// The entry module is visited before lib. A new generic must be visible
// before resolving the first caller and disappear again on rollback.
func TestSelfhostDevCrossFileHelper(t *testing.T) {
	dir, write, clean := selfhostJSONProject(t)
	for _, name := range []string{"lib", "other"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write("kern.mod", `{"entry":"app.kern"}`)
	write("other/value.kern", "module other\nfunc Seed() -> u64 { return 1u64 }\n")
	const header = "module app\nimport \"lib\"\nimport \"other\"\n"
	const base = "module lib\nfunc Value() -> u64 { return 4u64 }\n"
	const helper = "func Combine[T, U](x: view[T], y: view[U], n: u64) -> u64 { return n }\n"
	const call = "lib.Combine(a, b, other.Seed())"
	dev := nativeDev(t, dir, "--stdio")
	check := func(decl, expr string, status int) devReply {
		t.Helper()
		write("app.kern", header+"func value() -> u64 { a := lib.Value(); b := true; return "+expr+" }\n")
		write("lib/value.kern", base+decl)
		r := dev("check")
		want := clean(status, &diag.CheckResult{}, "check")
		if r.OK != (status == 0) || !reflect.DeepEqual(r.Diagnostics, want) {
			t.Fatalf("helper %q, caller %q: session %+v, clean %+v", decl, expr, r.Diagnostics, want)
		}
		return r
	}
	check("", "a", 0)
	first := check(helper, call, 0)
	if x := first.Result; x.Hits != 1 || !reflect.DeepEqual(x.Rechecked, []string{"app", "lib"}) || len(first.checkedFunctions()) != 0 {
		t.Fatalf("unexpected structural edit report: %+v", x)
	}
	if x := check(helper, call, 0).Result; x.Hits != x.Modules {
		t.Fatalf("exact repeat missed: %+v", x)
	}
	check(helper, "lib.Combine(a, b, false)", 2)
	check(helper, "lib.Combine[u64, bool](a, b, a)", 0)
	check("func Combine(x: bool) -> u64 { return 1u64 }\n", call, 2)
	check(helper, "a", 0)
	check("", call, 2)
	check(helper, call, 0)
	check("", "a", 0)
	check("func Combine[T: Copy](x: view[T]) -> T { return copy(x) }\n", "lib.Combine(a)", 0)
	check("", "a", 0)
	check("func local(x: u64) -> u64 { return x }\n", "lib.local(a)", 2)
}
