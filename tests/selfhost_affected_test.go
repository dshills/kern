package tests

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func expectSelection(t *testing.T, r devReply, mode string, passed, failed, omitted int, names ...string) {
	t.Helper()
	x := r.Result
	if x == nil || x.Selection == nil || x.Tests == nil || len(r.Diagnostics) != 0 {
		t.Fatalf("missing test selection %+v, diagnostics %+v", x, r.Diagnostics)
	}
	if r.OK != (failed == 0) || x.Selection.Mode != mode || x.Omitted != omitted || x.Tests.Pass != passed || x.Tests.Fail != failed || len(x.Selection.Reasons) != len(names) {
		t.Fatalf("want %s %d/%d omitted %d %v, got %+v, %+v, %+v", mode, passed, failed, omitted, names, x, x.Tests, x.Selection)
	}
	for _, name := range names {
		if x.Selection.Reasons["app.test_"+name].Reason == "" {
			t.Fatalf("missing %s in %+v", name, x.Selection)
		}
	}
}

func TestSelfhostDevAffected(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	app := `module app
func leaf(x: u64) -> u64 { return x + 1u64 }
func east(x: u64) -> u64 { return leaf(x) }
func west(x: u64) -> u64 { return x + 3u64 }
func apply(f: func(u64) -> u64) -> u64 { return f(0u64) }
func invoke(f: closure(u64) -> u64) -> u64 { return f(5u64) }
func spare() -> u64 { return 7u64 }
`
	write("app.kern", app)
	write("app_test.kern", `module app
func test_unrelated() {}
func test_east() { expect(apply(east)==1u64) }
func test_west() { expect(apply(west)==3u64) }
func test_capture() { k := 8u64; print_u64(invoke(|x| east(x) + k)) }
func test_thread() {
    match thread.spawn(east, 0u64) {
        Ok(task) => print_u64(task.join())
        Err(e) => trap()
    }
}
`)
	dev := nativeDev(t, dir, "--stdio", "--affected", "--explain", "--opt=release", "app.kern")
	expectSelection(t, dev("test"), "full_compile", 5, 0, 0)
	expectSelection(t, dev("test"), "unchanged", 5, 0, 0)
	// A failed test compilation must leave both the check snapshot and
	// the last completed run available for the repair.
	write("app.kern", strings.Replace(app, "x + 1u64", "false", 1))
	if r := dev("test"); r.OK || r.Result == nil || r.Result.Tests != nil || r.Result.Reused ||
		len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != "TYPE_MISMATCH" {
		t.Fatalf("expected failed compilation, got %+v %+v", r.Result, r.Diagnostics)
	}
	app = strings.Replace(app, "+ 1u64", "+ 2u64", 1)
	write("app.kern", app)
	if r := dev("check"); !r.OK || r.Result.Function != "app.leaf" {
		t.Fatal(r.Result)
	}
	r := dev("test")
	expectSelection(t, r, "affected", 2, 1, 2, "east", "capture", "thread")
	if r.Result.Failures[0].Name != "app.test_east" || !slices.Equal(r.Result.Selection.Reasons["app.test_east"].Path, []string{"app.test_east", "app.east", "app.leaf"}) {
		t.Fatal(r.Result.Selection)
	}
	app = strings.Replace(app, "+ 3u64", "+ 4u64", 1)
	write("app.kern", app)
	r = dev("test")
	expectSelection(t, r, "affected", 0, 2, 3, "east", "west")
	if r.Result.Selection.Reasons["app.test_east"].Reason != "previous_failure" {
		t.Fatal(r.Result.Selection)
	}
	app = strings.Replace(app, "+ 2u64", "+ 1u64", 1)
	write("app.kern", app)
	if !dev("check").OK {
		t.Fatal("check")
	}
	app = strings.Replace(app, "+ 4u64", "+ 3u64", 1)
	write("app.kern", app)
	r = dev("test")
	expectSelection(t, r, "affected", 4, 0, 1, "east", "capture", "thread", "west")
	if !slices.Equal(r.Result.Functions, []string{"app.leaf", "app.west"}) {
		t.Fatal(r.Result.Functions)
	}
	write("app.kern", strings.NewReplacer("7u64", "8u64", "+ 1u64", "+ 2u64").Replace(app))
	expectSelection(t, dev("test"), "unknown_callers", 4, 1, 0)
	write("app.kern", app+"func added() {}\n")
	expectSelection(t, dev("test"), "full_compile", 5, 0, 0)
}

func TestSelfhostDevAffectedValues(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	if err := os.Mkdir(filepath.Join(dir, "lib"), 0700); err != nil {
		t.Fatal(err)
	}
	lib := `module lib
const Step: u64 = 2u64
const Twice: u64 = Step + Step
func Identity[T: Copy](x: T) -> T { return x }
`
	app := `module app
import "lib"
thread_local count: u64 = 4u64
struct Item nocopy { n: u64 }
impl Item {
    destructor(edit self) { report() }
    func get(view self) -> u64 { return self.n }
}
func report(){ print_str("A") }
func value() -> u64 { return lib.Twice }
`
	write("lib/lib.kern", lib)
	write("app.kern", app)
	write("app_test.kern", `module app
import "lib"
func test_unrelated() {}
func test_value(){ expect(value()==4u64) }
func test_tls(){ expect(count==4u64) }
func test_one(){ expect(lib.Identity(2u64)==2u64) }
func test_two(){ expect(lib.Identity(true)) }
func test_drop(){ a := Item { n: 9u64 } }
`)
	write("b_test.kern", "module app\nfunc teardown(){ report() }\nfunc test_hook() {}\n")
	dev := nativeDev(t, dir, "--stdio", "--affected", "--explain", "app.kern")
	expectSelection(t, dev("test"), "full_compile", 7, 0, 0)
	app = strings.Replace(app, `"A"`, `"B"`, 1)
	write("app.kern", app)
	r := dev("test")
	expectSelection(t, r, "affected", 2, 0, 5, "drop", "hook")
	if why := r.Result.Selection.Reasons["app.test_hook"]; why.Hook != "teardown" || !slices.Equal(why.Path, []string{"app.teardown", "app.report"}) {
		t.Fatal(why)
	}
	app = strings.Replace(app, "{ report() }", "{ report(); report() }", 1)
	write("app.kern", app)
	if r := dev("check"); !r.OK || r.Result.Function != "app.Item.destructor" || r.Result.Hits != 1 {
		t.Fatalf("destructor before method: %+v %v", r.Result, r.Diagnostics)
	}
	expectSelection(t, dev("test"), "affected", 1, 0, 6, "drop")
	lib = strings.Replace(lib, "return x", "y := x; return y", 1)
	write("lib/lib.kern", lib)
	expectSelection(t, dev("test"), "affected", 2, 0, 5, "one", "two")
	write("lib/lib.kern", strings.Replace(lib, "2u64", "3u64", 1))
	write("app.kern", strings.Replace(app, "4u64", "5u64", 1))
	if r := dev("check"); !r.OK || !slices.Equal(r.Result.Initializers, []string{"app.count", "lib.Step"}) || r.Result.Hits != 0 {
		t.Fatalf("changed initializers: %+v %v", r.Result, r.Diagnostics)
	}
	r = dev("test")
	expectSelection(t, r, "affected", 0, 2, 5, "tls", "value")
	if !slices.Equal(r.Result.Initializers, []string{"app.count", "lib.Step"}) {
		t.Fatal(r.Result.Initializers)
	}
}

func TestSelfhostDevAffectedOwner(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	app := `module app
thread_local drops: u64 = 0u64
struct Item { value: u64; data: Box[u64] }
impl Item { destructor(edit self) { drops = drops + 1u64 } }
func seed() -> u64 { return 3u64 }
const ITEM: Item = Item { value: seed(), data: Box[u64].new(0u64) }
const VALUE: u64 = ITEM.value
`
	write("app.kern", app)
	write("app_test.kern", `module app
func test_unrelated() {}
func test_read() {
    expect(VALUE == 3u64)
    expect(VALUE == 3u64)
    expect(drops == 2u64)
}
`)
	dev := nativeDev(t, dir, "--stdio", "--affected", "--explain", "app.kern")
	expectSelection(t, dev("test"), "full_compile", 2, 0, 0)
	for _, edit := range [][2]string{
		{"return 3u64", "return 4u64"},
		{"value: seed()", "value: 5u64"},
		{"drops + 1u64", "drops + 2u64"},
	} {
		write("app.kern", strings.Replace(app, edit[0], edit[1], 1))
		expectSelection(t, dev("test"), "affected", 0, 1, 1, "read")
		write("app.kern", app)
		expectSelection(t, dev("test"), "affected", 1, 0, 1, "read")
	}
}

func TestSelfhostDevAffectedCorpus(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	src := `module app
func test_first() {}
//! prop: cases=4
func test_prop(x: u16) { expect(false) }
func test_last() {}
`
	write("p_test.kern", src)
	dev := nativeDev(t, dir, "--stdio", "--affected", "--explain", "--seed=7", "p_test.kern")
	expectSelection(t, dev("test"), "full_compile", 2, 1, 0)
	captured := dev("capture")
	if !captured.OK || len(captured.Result.Captured) != 1 {
		t.Fatal(captured)
	}
	src = strings.Replace(src, "false", "true", 1)
	write("p_test.kern", src)
	r := dev("test")
	expectSelection(t, r, "corpus_changed", 3, 0, 0)
	if r.Result.Regressions != 1 {
		t.Fatal(r.Result)
	}
	write("p_test.kern", strings.Replace(src, "true", "x == x", 1))
	r = dev("test")
	expectSelection(t, r, "affected", 1, 0, 2, "prop")
	if r.Result.Regressions != 1 || r.Result.Cases != 4 {
		t.Fatal(r.Result)
	}
	if err := os.Remove(filepath.Join(dir, captured.Result.Captured[0])); err != nil {
		t.Fatal(err)
	}
	// Keep source and executable fixed while the saved corpus changes.
	expectSelection(t, dev("test"), "corpus_changed", 3, 0, 0)
	r = dev("test")
	expectSelection(t, r, "unchanged", 3, 0, 0)
	if r.Result.Regressions != 0 || r.Result.Cases != 4 {
		t.Fatal(r.Result)
	}
	// The last successful selection must still own its source snapshot.
	write("p_test.kern", src)
	expectSelection(t, dev("test"), "affected", 1, 0, 2, "prop")
}

func TestSelfhostDevAffectedForeign(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	src := `module app
extern "C" func abs(x: i32) -> i32
contract { requires "input fits in an absolute i32" }
func call_abs() { unsafe { expect(abs(-2i32)==2i32) } }
`
	write("app.kern", src)
	tests := `module app
func test_other() {}
func test_abs() { call_abs() }
func test_edit() { expect(true) }
`
	write("app_test.kern", tests)
	dev := nativeDev(t, dir, "--stdio", "--affected", "--explain", "app.kern")
	expectSelection(t, dev("test"), "full_compile", 3, 0, 0)
	write("app_test.kern", strings.Replace(tests, "true", "false", 1))
	r := dev("test")
	expectSelection(t, r, "affected", 1, 1, 1, "abs", "edit")
	if r.Result.Selection.Reasons["app.test_abs"].Reason != "foreign" {
		t.Fatal(r.Result.Selection)
	}
}

func TestSelfhostDevAffectedWatch(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	src := "module app\nstruct Cell { n: u64 }\nimpl Cell { func value(view self) -> u64 { return self.n } }\n"
	write("app.kern", src)
	write("app_test.kern", "module app\nfunc test_first() {}\nfunc test_method(){ c := Cell{ n: 2u64 }; expect(c.value()==2u64) }\n")
	read := nativeDev(t, dir, "--json", "--affected", "--explain", "app.kern")
	expectSelection(t, read("test"), "full_compile", 2, 0, 0)
	watchSave(t, dir, "app.kern", strings.Replace(src, "return self.n", "return 3u64", 1))
	r := read("test")
	expectSelection(t, r, "affected", 0, 1, 1, "method")
	if r.Result.Function != "app.Cell.value" || !slices.Equal(r.Result.Selection.Reasons["app.test_method"].Path, []string{"app.test_method", "app.Cell.value"}) {
		t.Fatal(r.Result.Selection)
	}
}

func TestSelfhostDevAffectedFiltered(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	src := "module app\nfunc value() -> u64 { return 1u64 }\n"
	write("app.kern", src)
	write("app_test.kern", `module app
func test_ignored() { expect(false) }
func test_include_other() {}
func test_include_value() { expect(value() == 1u64) }
`)
	dev := nativeDev(t, dir, "--stdio", "--affected", "--run=include", "app.kern")
	if r := dev("test"); !r.OK || r.Result.Tests.Pass != 2 || r.Result.Selection != nil || r.Result.Omitted != 0 {
		t.Fatal(r)
	}
	write("app.kern", strings.Replace(src, "1u64", "false", 1))
	if r := dev("test"); r.OK || len(r.Diagnostics) == 0 || r.Result.Tests != nil {
		t.Fatal(r)
	}
	write("app.kern", strings.Replace(src, "1u64", "2u64", 1))
	r := dev("test")
	if r.OK || r.Result.Selection != nil || r.Result.Omitted != 1 || r.Result.Tests.Fail != 1 || r.Result.Tests.Pass != 0 || r.Result.Failures[0].Name != "app.test_include_value" {
		t.Fatal(r.Result)
	}
	// The cached binary is the complete filtered suite. Narrowing a
	// single cycle must not change its dispatch table or future requests.
	r = dev("test")
	if r.OK || !r.Result.Reused || r.Result.Omitted != 0 || r.Result.Tests.Fail != 1 || r.Result.Tests.Pass != 1 {
		t.Fatal(r.Result)
	}
	single := nativeDev(t, dir, "--stdio", "--affected", "--explain", "--run=include_value", "app.kern")
	expectSelection(t, single("test"), "full_compile", 0, 1, 0)
	write("app.kern", src)
	expectSelection(t, single("test"), "single_test", 1, 0, 0)
}

func TestSelfhostDevAffectedRerunFailures(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	src := `module app
import "std/io"
func test_marker() { expect(io.exists("marker")) }
func test_edit() { expect(true) }
func test_unrelated() {}
`
	write("a_test.kern", src)
	write("marker", "present")
	dev := nativeDev(t, dir, "--stdio", "--affected", "--explain", "a_test.kern")
	expectSelection(t, dev("test"), "full_compile", 3, 0, 0)
	if err := os.Remove(filepath.Join(dir, "marker")); err != nil {
		t.Fatal(err)
	}
	expectSelection(t, dev("test"), "unchanged", 2, 1, 0)
	write("marker", "back")
	write("a_test.kern", strings.Replace(src, "true", "1u64 == 1u64", 1))
	r := dev("test")
	expectSelection(t, r, "affected", 2, 0, 1, "marker", "edit")
	if r.Result.Selection.Reasons["app.test_marker"].Reason != "previous_failure" {
		t.Fatal(r.Result.Selection)
	}
	expectSelection(t, dev("test"), "unchanged", 3, 0, 0)
	write("a_test.kern", src)
	expectSelection(t, dev("test"), "affected", 1, 0, 2, "edit")
}

func TestSelfhostDevAffectedAppend(t *testing.T) {
	for _, engine := range []string{"native", "interp"} {
		t.Run(engine, func(t *testing.T) {
			dir, write, _ := selfhostJSONProject(t)
			const base = "module app\nfunc test_first() { expect(true) }\nfunc test_second() {}\n"
			const extra = `struct Sample { v: u64 }
func make_sample() -> Sample { return Sample { v: 17u64 } }
func test_added() { s := make_sample(); expect(s.v == 18u64) }
`
			write("app_test.kern", base)
			dev := nativeDev(t, dir, "--stdio", "--affected", "--explain", "--engine="+engine, "app_test.kern")
			expectSelection(t, dev("test"), "full_compile", 2, 0, 0)
			expectSelection(t, dev("test"), "unchanged", 2, 0, 0)
			write("app_test.kern", base+extra)
			if !dev("check").OK {
				t.Fatal("intervening check")
			}
			expectSelection(t, dev("test"), "affected", 0, 1, 2, "added")
			src := base + extra + "func test_last() {}\n"
			write("app_test.kern", src)
			expectSelection(t, dev("test"), "affected", 1, 1, 2, "added", "last")
			write("app_test.kern", strings.Replace(src, "17u64", "18u64", 1))
			expectSelection(t, dev("test"), "affected", 1, 0, 3, "added")
			write("app_test.kern", base)
			expectSelection(t, dev("test"), "full_compile", 2, 0, 0)
			// A simultaneous body change, a new hook and an uncalled
			// helper must each retain the full-suite fallback.
			write("app_test.kern", strings.Replace(base, "true", "true && true", 1)+"func test_more() {}\n")
			expectSelection(t, dev("test"), "full_compile", 3, 0, 0)
			write("app_test.kern", base)
			expectSelection(t, dev("test"), "full_compile", 2, 0, 0)
			src = base + "func setup() {}\nfunc test_more() {}\n"
			write("app_test.kern", src)
			expectSelection(t, dev("test"), "full_compile", 3, 0, 0)
			write("app_test.kern", src+"func nowhere() {}\nfunc test_next() {}\n")
			expectSelection(t, dev("test"), "unknown_callers", 4, 0, 0)
		})
	}
}

func TestSelfhostDevAffectedAppendIsolation(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	write("app.kern", "module app\nfunc value() -> u64 { return 1u64 }\n")
	const base = "module app\nfunc test_old() { expect(value() == 1u64) }\nfunc test_other() {}\n"
	write("app_test.kern", base)
	dev := nativeDev(t, dir, "--stdio", "--affected", "--explain", "app.kern")
	expectSelection(t, dev("test"), "full_compile", 2, 0, 0)
	// A length check alone misses the edit in the production file.
	write("app.kern", "module app\nfunc value() -> u64 { return 2u64 }\n")
	src := base + "func test_more() {}\n"
	write("app_test.kern", src)
	expectSelection(t, dev("test"), "full_compile", 2, 1, 0)
	write("app_test.kern", src+"func test_extra() {}\n")
	expectSelection(t, dev("test"), "affected", 1, 1, 2, "old", "extra")
}
