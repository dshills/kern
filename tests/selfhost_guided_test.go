package tests

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/testrun"
)

func TestSelfhostGuided(t *testing.T) {
	// nativeDev verifies the compiler's allocation report at EOF.
	t.Setenv("KERN_FRONT", frontBinaryAt(t, "debug"))
	t.Run("marker", guidedMarker)
	t.Run("inputs", guidedInputs)
	t.Run("edges", guidedEdges)
	t.Run("flags", guidedFlags)
}

func guidedEdges(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"app.kern"}`)
	// Force the debug object split. A library call and the test wrapper
	// contribute no edges, while the worker contributes its own entry.
	var app strings.Builder
	app.WriteString("module app\n")
	for i := range 40 {
		fmt.Fprintf(&app, "func helper%d() {}\n", i)
	}
	app.WriteString("func worker() -> u64 { helper0(); helper1(); helper2(); helper3(); helper4(); helper5(); return 8u64 }\n")
	write("app.kern", app.String())
	write("app_test.kern", `module app
import "std/str"
//! prop:
func test_one(x: u8) { a := str.equal("one", "two") }
//! prop:
func test_both(x: u8) { if x == 0u8 { return }; helper1() }
//! prop:
func test_thread() {
    match thread.spawn(worker) {
        Ok(h) => { x := h.join() }
        Err(e) => trap()
    }
}
`)
	dev := nativeDev(t, dir, "--stdio", "--fuzz", "--cases=9")
	for i := range 2 {
		r := dev("test")
		if !r.OK || r.Result == nil || r.Result.Reused != (i != 0) {
			t.Fatal(r)
		}
		c := r.Result.Coverage
		if len(c) != 3 || c["app.test_one"] == nil || c["app.test_one"].Edges != 1 ||
			c["app.test_both"] == nil || c["app.test_both"].Corpus != 2 || c["app.test_both"].Edges < 4 ||
			c["app.test_thread"] == nil || c["app.test_thread"].Edges < 8 {
			t.Fatalf("unexpected coverage one=%+v both=%+v thread=%+v", c["app.test_one"], c["app.test_both"], c["app.test_thread"])
		}
	}
}

func guidedMarker(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	read := func(name string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join("..", "examples", "property_lab", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	good := read("lab.kern")
	write("kern.mod", read("kern.mod"))
	write("lab_test.kern", read("lab_test.kern"))
	write("lab.kern", strings.Replace(good, "return d == 4u8", "return false", 1))
	const name = "lab.test_marker"
	const replay = "1,2,3,4"
	search := func(status int, flags ...string) *testrun.PropResult {
		t.Helper()
		var r testrun.Result
		run(status, &r, append([]string{"test", "--run=marker"}, flags...)...)
		if len(r.Configurations) != 1 || r.Configurations[0] != (testrun.Config{Engine: "native", Opt: "debug"}) ||
			len(r.Tests) != 1 || r.Tests[0].Name != name || r.Tests[0].Prop == nil {
			t.Fatalf("unexpected marker result: %+v", r)
		}
		return r.Tests[0].Prop
	}
	// The first 100 ordinary inputs miss the marker with the same seed.
	if p := search(0, "--opt=debug", "--cases=100"); p.Coverage != nil || p.Passed != 100 || p.Seed != 42 {
		t.Fatalf("unguided run: %+v", p)
	}
	p := search(1, "--fuzz")
	c := p.Coverage
	if p.Replay != replay || p.Seed != 42 || c == nil || c.Corpus < 3 || c.Mutations == 0 || c.Edges < c.Corpus {
		t.Fatalf("guided run: %+v, coverage %+v", p, c)
	}
	if again := search(1, "--fuzz"); !reflect.DeepEqual(again, p) {
		t.Fatalf("search changed: %+v / %+v, coverage %+v / %+v", p, again, c, again.Coverage)
	}
	if exact := search(1, "--opt=debug", "--replay="+p.Replay); exact.Replay != replay || exact.Coverage != nil {
		t.Fatalf("ordinary replay: %+v", exact)
	}

	dev := nativeDev(t, dir, "--stdio", "--fuzz", "--capture", "--run=marker")
	first := dev("test").Result
	if first == nil || len(first.Captured) != 1 || len(first.Failures) != 1 || first.Failures[0].Prop == nil ||
		first.Failures[0].Prop.Replay != replay || first.Coverage[name] == nil || first.Coverage[name].Mutations == 0 {
		t.Fatalf("guided capture: %+v", first)
	}
	saved := dev("test").Result
	if saved == nil || !saved.Reused || saved.Regressions != 1 || saved.Cases != 0 || saved.Retries != 0 ||
		saved.Coverage[name] == nil || saved.Coverage[name].Mutations != 0 || len(saved.Failures) != 1 ||
		saved.Failures[0].Prop == nil || saved.Failures[0].Prop.Regression != first.Captured[0] {
		t.Fatalf("saved input should fail before mutation: %+v", saved)
	}
	write("lab.kern", good)
	fixed := dev("test")
	if !fixed.OK || fixed.Result == nil || fixed.Result.Regressions != 1 || fixed.Result.Cases != p.Cases ||
		fixed.Result.Coverage[name] == nil || fixed.Result.Coverage[name].Mutations == 0 {
		t.Fatalf("repaired property: %+v %v", fixed.Result, fixed.Diagnostics)
	}
}

func guidedInputs(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	write("p_test.kern", `module lab
import "std/prop"
//! prop: range.x=-17..=-9 range.y=10..=10
func test_typed(x: i8, y: u64) {
    expect(x >= -17i8 && x <= -9i8 && y == 10u64)
    print_str("typed")
}
//! prop:
func test_manual() {
    g := prop.Gen.new()
    n := g.u64_range(1u64, 16u64)
    expect(n >= 1u64 && n <= 16u64)
    print_str("manual")
}
func test_ordinary() { print_str("ordinary") }
`)
	var r testrun.Result
	run(0, &r, "test", "--fuzz", "--opt=release", "--cases=16", "--seed=0", "p_test.kern")
	if len(r.Configurations) != 1 || r.Configurations[0] != (testrun.Config{Engine: "native", Opt: "release"}) ||
		len(r.Tests) != 3 || r.Summary.Pass != 3 {
		t.Fatalf("expected three release passes: %+v", r)
	}
	for _, test := range r.Tests {
		// The supervisor's bitmap must never appear in the captured output.
		if len(test.Runs) != 1 || test.Runs[0].Stdout != strings.TrimPrefix(test.Name, "lab.test_") {
			t.Fatalf("bad stdout: %+v", test)
		}
		if test.Name == "lab.test_ordinary" {
			if test.Prop != nil {
				t.Fatal(test.Prop)
			}
			continue
		}
		// Seven boundary trials, then mutations except at indices 8 and 12.
		p := test.Prop
		if p == nil || p.Passed != 16 || p.Seed != 0 || p.Coverage == nil || p.Coverage.Corpus != 1 ||
			p.Coverage.Mutations != 7 || p.Coverage.Edges == 0 {
			t.Fatalf("expected one retained input and seven mutations for %s: %+v", test.Name, p)
		}
	}
}

func guidedFlags(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	write("p_test.kern", "module lab\n//! prop:\nfunc test_prop(x: u8) {}\nfunc test_plain() {}\n")
	for _, args := range [][]string{
		{"test", "--fuzz", "--replay=1"},
		{"dev", "--json", "--once", "--fuzz", "--replay=1"},
		{"dev", "--json", "--once", "--check-only", "--fuzz"},
		{"test", "--fuzz", "--run=plain"},
		{"test", "--fuzz", "--run=missing"},
	} {
		ds := run(2, nil, append(args, "p_test.kern")...)
		if len(ds) != 1 || ds[0].Code != "CLI_INVALID_FLAGS" {
			t.Fatal(args, ds)
		}
		if strings.HasPrefix(args[2], "--run=") && !strings.Contains(ds[0].Message, "--fuzz selected no runnable properties") {
			t.Fatal(ds)
		}
	}
}
