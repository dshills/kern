package testrun

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/incremental"
	"github.com/dshills/kern/compiler/source"
)

// Compare the entire public response, including failure locations and
// counterexamples. Elapsed real time is the only non-deterministic field.
func TestSessionMatchesFresh(t *testing.T) {
	var s Session
	var checks incremental.Session
	cfg := incremental.Config{Opt: "debug", Env: "hosted"}
	o := Options{Timeout: 3 * time.Second, Jobs: 2}
	files := srcs(map[string]string{
		"a.kern": "module t\nfunc twice(x: u64) -> u64 { return x + x }\n",
		"a_test.kern": `module t
func setup() { print_str("A") }
func teardown() { print_str("B") }
func test_number() { expect_msg(twice(3u64) == 6u64, "wrong") }
`,
		"b_test.kern": `module t
//! prop: cases=3 seed=9
func test_property() { expect(twice(2u64) == 4u64) }
//! det_sched: runs=2 seed=7
func test_sched() { expect(twice(4u64) == 8u64) }
`,
	})
	canonical := func(r *Result) string {
		for _, t := range r.Tests {
			for i := range t.Runs {
				t.Runs[i].Millis = 0
			}
		}
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	run := func(want string) {
		t.Helper()
		plan, ds, err := s.Prepare(&checks, files, cfg, nil, o)
		if err != nil || len(ds) > 0 {
			t.Fatalf("prepare: %v %v", err, ds)
		}
		got, ds, err := plan.Run()
		if err != nil || len(ds) > 0 {
			t.Fatalf("run: %v %v", err, ds)
		}
		fresh := o
		fresh.Configs = []Config{{"interp", "debug"}}
		ref, ds, err := Execute(files, fresh)
		if err != nil || len(ds) > 0 || canonical(got) != canonical(ref) {
			t.Fatalf("got %s\nwant %s (%v %v)", canonical(got), canonical(ref), err, ds)
		}
		switch want {
		case "full":
			if plan.IR.Hits != 0 || plan.Function != "" {
				t.Fatalf("expected fallback: %+v", plan)
			}
		case "same":
			if plan.IR.Functions == 0 || plan.IR.Hits != plan.IR.Functions {
				t.Fatalf("missed identical request: %+v", plan.IR)
			}
		default:
			if plan.IR.Hits == 0 || plan.IR.Hits >= plan.IR.Functions || plan.Function != want {
				t.Fatalf("expected %q, got %q %+v", want, plan.Function, plan.IR)
			}
		}
	}
	replace := func(i int, from, to string) {
		t.Helper()
		old := string(files[i].Bytes)
		if !strings.Contains(old, from) {
			t.Fatal(from)
		}
		files[i].Bytes = []byte(strings.Replace(old, from, to, 1))
	}
	run("full")
	run("same")
	files[0].Bytes[strings.Index(string(files[0].Bytes), "+")] = '*'
	run("t.twice")
	replace(1, "wrong", "try again")
	run("t.test_number")
	replace(0, "x * x", "x + x + 0u64")
	run("t.twice")
	replace(1, `"A"`, `"Z"`)
	run("t.setup")
	replace(1, `"B"`, `"Q"`)
	run("t.teardown")
	replace(1, "expect_msg(twice(3u64) == 6u64, \"try again\")", "expect(false)")
	run("t.test_number")
	// Later declarations and trap locations move. Refresh them in the batch.
	replace(1, `"Z"`, `"changed"`)
	run("t.setup")
	replace(2, "cases=3", "cases=5")
	run("full")
	o.Filter = regexp.MustCompile("number$")
	run("full")
	run("same")
	cfg.Target = "different"
	run("full")
	replace(0, "twice", "double")
	replace(2, "twice(2u64)", "double(2u64)")
	replace(2, "twice(4u64)", "double(4u64)")
	run("full")
}

func TestSessionFreshRuntimeOnIdenticalCode(t *testing.T) {
	var s Session
	var checks incremental.Session
	path := filepath.Join(t.TempDir(), "input")
	files := srcs(map[string]string{"a_test.kern": `module t
import "std/io"
thread_local n: u64 = 0u64
func test_read() {
    n = n + 1u64
    expect(n == 1u64)
    match io.read_file("` + path + `") {
        Ok(data) => { expect(data.len() == 1usize) }
        Err(e) => { expect(false) }
    }
}
`})
	for i, text := range []string{"a", "bb", "c"} {
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		p, ds, err := s.Prepare(&checks, files, incremental.Config{}, nil, Options{Timeout: 3 * time.Second})
		if err != nil || len(ds) != 0 {
			t.Fatalf("prepare %v %v", err, ds)
		}
		r, ds, err := p.Run()
		if err != nil || len(ds) > 0 || r.Summary.Pass != 1-i%2 || r.Summary.Fail != i%2 {
			t.Fatalf("request %d: %+v %v %v", i, r, ds, err)
		}
		if i > 0 && (p.IR.Hits == 0 || p.IR.Hits != p.IR.Functions) {
			t.Fatal(p.IR)
		}
	}
}

func TestSessionDropsAndFailedEdits(t *testing.T) {
	var s Session
	var checks incremental.Session
	files := []*source.File{
		{Name: "a_test.kern", Bytes: []byte("module t\nimport \"lib\"\nfunc test_item() { lib.Use() }\n")},
		{Name: "lib/lib.kern"},
	}
	update := func(body string) {
		files[1].Bytes = []byte(`module lib
struct Item nocopy { value: u64 }
impl Item { destructor(edit self) { print_str("drop") } }
func Use() { x := Item { value: 3u64 }; ` + body + " }\n")
	}
	prepare := func(want string) *Plan {
		t.Helper()
		p, ds, err := s.Prepare(&checks, files, incremental.Config{}, nil, Options{Timeout: 3 * time.Second})
		if err != nil || (want == "" && len(ds) > 0) || (want != "" && (len(ds) == 0 || string(ds[0].Code) != want)) {
			t.Fatalf("want %q: %v %v", want, err, ds)
		}
		return p
	}
	run := func(p *Plan, want string) {
		t.Helper()
		r, ds, err := p.Run()
		if err != nil || len(ds) > 0 || r.Summary.Pass != 1 || r.Tests[0].Runs[0].Stdout != want {
			t.Fatalf("expected %q: %+v %v %v", want, r, ds, err)
		}
	}
	update("print_u64(x.value)")
	run(prepare(""), "3drop")
	update("y := x; print_u64(x.value)")
	prepare("OWN_USE_AFTER_MOVE")
	update("print_u64(x.value) }\nfunc new_fn() { missing()")
	prepare("NAME_UNRESOLVED")
	update("print_u64(x.value + 1u64)")
	p := prepare("")
	run(p, "4drop")
	if p.Function != "lib.Use" {
		t.Fatal(p.Function)
	}
	before := p.IR.Functions
	update("print_u64(x.value); y := Vec[u64].new(); y.push(x.value)")
	p = prepare("")
	run(p, "3drop")
	if p.IR.Hits == 0 || p.IR.Functions <= before {
		t.Fatalf("expected new specializations plus retained callers: %+v", p.IR)
	}
	update("print_u64(x.value)")
	p = prepare("")
	run(p, "3drop")
	if p.IR.Functions != before || p.IR.Hits != before-1 {
		t.Fatalf("obsolete vector functions retained: %+v", p.IR)
	}
}

func TestSessionAffectedDropsAndHooks(t *testing.T) {
	var s Session
	var checks incremental.Session
	files := srcs(map[string]string{
		"a.kern": `module t
struct A nocopy { x: u64 }
impl A { destructor(edit self) { report() } }
func report() { print_str("1") }
`,
		"a_test.kern": `module t
func test_drop() { a := A { x: 1u64 } }
func test_unrelated() { expect(true) }
`,
		"b_test.kern": `module t
func teardown() { report() }
func test_hook() { print_str("hook") }
`,
	})
	run := func() *Result {
		t.Helper()
		p, ds, err := s.Prepare(&checks, files, incremental.Config{}, nil, Options{Timeout: 3 * time.Second})
		if err != nil || len(ds) != 0 {
			t.Fatalf("prepare: %v %v", err, ds)
		}
		r, ds, err := p.RunAffected()
		if err != nil || len(ds) != 0 || !r.OK() {
			t.Fatalf("result: %+v %v %v", r, err, ds)
		}
		return r
	}
	if r := run(); r.Summary.Pass != 3 {
		t.Fatal(r.Summary)
	}
	files[0].Bytes = []byte(strings.Replace(string(files[0].Bytes), `"1"`, `"2"`, 1))
	r := run()
	if len(r.Tests) != 2 || r.Tests[0].Runs[0].Stdout != "2" || r.Tests[1].Runs[0].Stdout != "hook2" {
		t.Fatalf("affected: %+v", r.Tests)
	}
	if r := run(); r.Summary.Pass != 3 {
		t.Fatal(r.Summary)
	}
}
