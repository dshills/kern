package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/source"
	"github.com/dshills/kern/compiler/testrun"
)

// The first three schedules pass. The fourth loses an update and
// deadlocks a second test. Replaying it must isolate the two failures.
const scheduleSource = `module m
func bump(c: own Shared[Atomic[u64]]) {
    with a := c.get() {
        n := a.load(seq_cst)
        a.store(n + 1u64, seq_cst)
    }
}
//! det_sched: runs=8 seed=3
func test_lost_update() {
    c := Shared.new(Atomic.new(0u64))
    match thread.spawn(bump, c.clone()) {
        Ok(one) => {
            match thread.spawn(bump, c.clone()) {
                Ok(two) => { one.join(); two.join() }
                Err(e) => trap()
            }
        }
        Err(e) => trap()
    }
    with a := c.get() { if a.load(seq_cst) != 2u64 { trap() } }
}
struct Pair { a: Mutex[u64]; b: Mutex[u64] }
func ab(p: own Shared[Pair]) {
    with r := p.get() {
        with x := r.a.lock() { yield_now(); with y := r.b.lock() { x = x + y } }
    }
}
func ba(p: own Shared[Pair]) {
    with r := p.get() {
        with x := r.b.lock() { yield_now(); with y := r.a.lock() { x = x + y } }
    }
}
//! det_sched: runs=8 seed=3
func test_deadlock() {
    p := Shared.new(Pair { a: Mutex.new(1u64), b: Mutex.new(2u64) })
    match thread.spawn(ab, p.clone()) {
        Ok(one) => {
            match thread.spawn(ba, p.clone()) {
                Ok(two) => { one.join(); two.join() }
                Err(e) => trap()
            }
        }
        Err(e) => trap()
    }
}
func trace(id: u64, counter: own Shared[Atomic[u64]]) {
    for i in 0u64..4u64 {
        with a := counter.get() {
            n := a.fetch_add(1u64, seq_cst)
            print_u64(id); print_u64(n)
        }
    }
}
//! det_sched: runs=2 seed=41
func test_trace() {
    c := Shared.new(Atomic.new(0u64))
    match thread.spawn(trace, 1u64, c.clone()) {
        Ok(one) => {
            match thread.spawn(trace, 2u64, c.clone()) {
                Ok(two) => { one.join(); two.join() }
                Err(e) => trap()
            }
        }
        Err(e) => trap()
    }
}
`

func TestSelfhostSchedules(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	write("app.kern", "module m\n")
	write("app_test.kern", scheduleSource)
	write("kern.mod", `{"entry":"app.kern"}`)
	compare := func(opts testrun.Options, args ...string) testrun.Result {
		t.Helper()
		opts.Configs = testrun.AllConfigs[:2]
		opts.Timeout = 3 * time.Second
		want, ds, err := testrun.Execute([]*source.File{{Name: "app_test.kern", Bytes: []byte(scheduleSource)}}, opts)
		if err != nil || len(ds) != 0 || want == nil {
			t.Fatalf("reference %v %v", err, ds)
		}
		status := 0
		if !want.OK() {
			status = 1
		}
		var got testrun.Result
		run(status, &got, append([]string{"test"}, args...)...)
		for _, result := range []*testrun.Result{want, &got} {
			for _, test := range result.Tests {
				for i := range test.Runs {
					test.Runs[i].Millis = 0
				}
			}
		}
		a, _ := json.Marshal(got.Tests)
		b, _ := json.Marshal(want.Tests)
		if string(a) != string(b) || got.Summary != want.Summary {
			t.Fatalf("%q got %s want %s", args, a, b)
		}
		return got
	}
	sweep := compare(testrun.Options{})
	for i, test := range sweep.Tests[:2] {
		d := test.DetSched
		if d == nil || d.Passed == 0 || d.FailingSeed == nil || d.Deadlock != (i == 1) {
			t.Fatalf("schedule %s %+v", test.Name, d)
		}
	}
	seen := map[string]bool{}
	for _, seed := range []uint64{0, 1, 3, 6, 42, ^uint64(0)} {
		result := compare(testrun.Options{DetSeed: &seed}, "--det-seed="+fmt.Sprint(seed))
		seen[result.Tests[2].Runs[0].Stdout] = true
	}
	if len(seen) < 2 {
		t.Fatal("different seeds never changed the trace")
	}
	seed := uint64(3)
	compare(testrun.Options{DetSched: true, DetRuns: 2, Seed: &seed}, "--engine=interp", "--det-sched", "--det-runs=2", "--seed=3")
	out := sourceCommand(t, dir, nil, 1, "test", "--human", "--run=deadlock")
	if !strings.Contains(string(out), "det_sched deadlock") || !strings.Contains(string(out), "--det-seed=") {
		t.Fatalf("missing replay hint %s", out)
	}
}

func TestSelfhostInterpreterSuite(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	write("app_test.kern", `module m
thread_local count: u64 = 0u64
func setup() { count = count + 1u64; print_u64(count) }
func teardown() { print_str("!") }
func test_exit() { exit(0i32) }
//! expect: trap bounds
func test_trap() { trap_kind(bounds) }
//! prop: cases=3 range.x=7..=7
func test_prop(x: u8) { expect(x == 7u8); print_u64(u64(x)) }
func test_after() { print_str("after") }
`)
	var got testrun.Result
	run(0, &got, "test", "--engine=interp", "--jobs=2", "app_test.kern")
	if len(got.Configurations) != 2 || got.Configurations[0].Engine != "interp" || got.Summary.Pass != 4 {
		t.Fatal(got)
	}
	for i, want := range []string{"1", "1", "17!", "1after!"} {
		for _, r := range got.Tests[i].Runs {
			if r.Engine != "interp" || r.Stdout != want {
				t.Fatalf("%s %+v", got.Tests[i].Name, r)
			}
		}
	}
	write("app_test.kern", `module m
func test_timed() {
    m := Mutex[u64].new(0u64)
    cv := Condvar.new()
    with g := m.lock() { expect(!cv.wait_ns(g, 18446744073709551615u64)); g = 7u64 }
    with g := m.lock() { print_u64(g) }
}
`)
	run(0, &got, "test", "--det-runs=2", "--timeout=2", "app_test.kern")
	if got.Tests[0].Runs[0].Stdout != "7" || got.Tests[0].DetSched.Passed != 2 {
		t.Fatal(got)
	}
	// The private program can exceed the pipe buffer. The guest must
	// see the original EOF, even after a large transfer in both modes.
	write("app_test.kern", `module m
import "std/io"
func test_stdin() {
    match io.read_stdin() {
        Ok(data) => expect(data.len() == 0usize)
        Err(e) => trap()
    }
    print_str("`+strings.Repeat("x", 131072)+`")
}
`)
	run(0, &got, "test", "--det-runs=2", "app_test.kern")
	if got.Tests[0].DetSched.Passed != 2 || len(got.Tests[0].Runs) != 2 {
		t.Fatal("large trial did not finish in both modes")
	}
	for _, r := range got.Tests[0].Runs {
		if len(r.Stdout) != 65536 || r.Stdout != strings.Repeat("x", 65536) {
			t.Fatalf("large trial output length %d", len(r.Stdout))
		}
	}
	// A runnable thread that never finishes must time out, not deadlock.
	write("app_test.kern", `module m
func test_spin() { while true { yield_now() } }
func test_after() { print_str("alive") }
`)
	run(1, &got, "test", "--opt=debug", "--det-seed=42", "--timeout=1", "app_test.kern")
	if got.Tests[0].Status != "timeout" || got.Tests[0].DetSched.Deadlock || got.Tests[1].Runs[0].Stdout != "alive" {
		t.Fatal(got)
	}

	// A trial that edits its own disposable source must not silently
	// replace the test selected by the next seed's ordinal.
	write("app_test.kern", `module m
import "std/io"
func test_edit() {
    match io.write_file("app_test.kern", "module m\nfunc test_other() {}\n") {
        Ok(u) => {}
        Err(e) => trap()
    }
}
`)
	if d := run(3, nil, "test", "--opt=debug", "--det-runs=2", "app_test.kern"); d[0].Code != "INTERNAL" {
		t.Fatal(d)
	}
	for _, flag := range []string{"--det-runs=0", "--det-runs=10001", "--det-seed=-1", "--det-seed=18446744073709551616", "--engine=native", "--fuzz"} {
		if d := run(2, nil, "test", "--det-sched", flag, "app_test.kern"); d[0].Code != "CLI_INVALID_FLAGS" {
			t.Fatal(d)
		}
	}
	for _, directive := range []string{"seed=-1", "runs=0", "runs=10001", "extra=1", "runs=1\n//! det_sched: seed=1", "runs=2\n//! prop: cases=4"} {
		write("app_test.kern", "module m\n//! det_sched: "+directive+"\nfunc test_x() {}\n")
		if d := run(2, nil, "test", "--engine=interp", "app_test.kern"); d[0].Code != "TEST_DIRECTIVE" {
			t.Fatal(d)
		}
	}
}

// The first result is abandoned. Its destructor must run at its own join,
// because the second worker cannot finish until the channel closes.
// Keep even the interpreters in subprocesses so a stalled join is bounded.
func TestSelfhostScopeJoinOrder(t *testing.T) {
	const src = `module app
import "std/sync"
struct Signal nocopy { gate: Shared[sync.Channel[u8]] }
impl Signal {
    destructor(edit self) { self.gate.get().close() }
}
func signal(g: own Shared[sync.Channel[u8]]) -> Signal { return Signal { gate: g } }
func await_close(g: own Shared[sync.Channel[u8]]) {
    match g.get().recv() {
        Some(v) => trap()
        None => { print_str("closed"); println() }
    }
}
func demo() -> Result[(), SpawnErr] {
    gate := Shared[sync.Channel[u8]].new(sync.Channel[u8].new(1usize))
    with s := thread.scope() {
        { a := s.spawn(signal, gate.clone())? }
        b := s.spawn(await_close, gate.clone())?
    }
    return Ok(())
}
func test_finish() { match demo() { Ok(u) => {}; Err(e) => trap() } }
`
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	for _, driver := range []struct{ name, bin string }{{"go", kernBinary(t)}, {"selfhost", frontBinary(t)}} {
		for _, mode := range []string{"native", "interp", "seeded"} {
			t.Run(driver.name+"/"+mode, func(t *testing.T) {
				dir := t.TempDir()
				if err := os.WriteFile(filepath.Join(dir, "app_test.kern"), []byte(src), 0600); err != nil {
					t.Fatal(err)
				}
				engine := mode
				args := []string{"test", "--opt=debug", "--timeout=3"}
				if mode == "seeded" {
					engine = "interp"
					args = append(args, "--det-seed=3")
				}
				ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, driver.bin, append(args, "--engine="+engine, "app_test.kern")...)
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), "KERN_ROOT="+root, "TMPDIR="+dir, "KERN_ALLOC_REPORT=0", "KERN_STACK_BYTES=")
				var stdout, stderr bytes.Buffer
				cmd.Stdout, cmd.Stderr = &stdout, &stderr
				if err := runInterpreterCase(t, ctx, cmd); err != nil {
					t.Fatalf("%v: %.800s %.400s", err, stdout.Bytes(), stderr.Bytes())
				}
				var got struct{ Result testrun.Result }
				if err := json.Unmarshal(stdout.Bytes(), &got); err != nil || len(got.Result.Tests) != 1 {
					t.Fatalf("unexpected response %v: %.800s", err, stdout.Bytes())
				}
				test := got.Result.Tests[0]
				if test.Status != "pass" || len(test.Runs) != 1 || test.Runs[0].Engine != engine || test.Runs[0].Stdout != "closed\n" {
					t.Fatalf("unexpected result %+v", test)
				}
				if d := test.DetSched; mode == "seeded" && (d == nil || d.Seed != 3 || d.Passed != 1) {
					t.Fatalf("unexpected schedule %+v", d)
				}
			})
		}
	}
}

func TestSelfhostTestStackBytes(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"app.kern","stack_bytes":2097152}`)
	write("app.kern", "module m\nfunc main() -> i32 { return 0i32 }\n")
	write("app_test.kern", "module m\nfunc test_limit() { expect(thread.stack_bytes() == 2097152usize) }\n")
	for _, engine := range []string{"interp", "native"} {
		var got testrun.Result
		run(0, &got, "test", "--engine="+engine, "app_test.kern", "app.kern")
		if got.Summary.Pass != 1 || len(got.Configurations) != 2 {
			t.Fatalf("%s: %+v", engine, got)
		}
	}
}

func TestSelfhostStackRounding(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"app.kern","stack_bytes":2097153}`)
	write("app.kern", "module m\nfunc main() {}\n")
	write("app_test.kern", `module m
import "std/mem"
func test_limit() {
    page := mem.page_size()
    expect(thread.stack_bytes() == (2097152usize + page) / page * page)
    expect(thread.set_stack_bytes(65537usize))
    expect(thread.stack_bytes() == (65536usize + page) / page * page)
    expect(thread.set_stack_bytes(1073741823usize))
    expect(thread.stack_bytes() == 1073741824usize)
    expect(!thread.set_stack_bytes(1073741825usize))
    expect(thread.stack_bytes() == 1073741824usize)
}
`)
	var got testrun.Result
	run(0, &got, "test", "app_test.kern", "app.kern")
	if got.Summary.Pass != 1 || len(got.Configurations) != 4 {
		t.Fatalf("%+v", got)
	}
}
