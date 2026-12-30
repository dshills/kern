package tests

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// RE2: the executable must supply the hosted runtime with names and
// declaration locations, including functions compiled in another object.
func TestSelfhostBacktrace(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	t.Setenv("KERN_BACKTRACE", "")
	write("kern.mod", `{"entry":"main.kern"}`)
	if err := os.Mkdir(filepath.Join(dir, "lib"), 0700); err != nil {
		t.Fatal(err)
	}
	const library = `module lib
func third(xs: view[]u64, i: usize) -> u64 {
    return xs[i]
}
func Second(xs: view[]u64, i: usize) -> u64 { return third(xs, i) + 1u64 }
`
	write("lib/read.kern", library)
	const main = `module app
import "lib"
func first(i: usize) -> u64 {
    var xs: [3]u64 = [1u64, 2u64, 3u64]
    return lib.Second(xs, i)
}
func main() { print_u64(first(7usize)) }
`
	write("main.kern", main)
	want := []struct {
		name, file string
		line       int
	}{
		{"lib.third", "lib/read.kern", 2},
		{"lib.Second", "lib/read.kern", 5},
		{"app.first", "main.kern", 3},
		{"app.main", "main.kern", 7},
	}
	check := func(t *testing.T, stderr string, enabled, all bool) {
		t.Helper()
		trap := parseTrap(t, stderr).Trap
		if trap.Kind != "bounds" || trap.File != "lib/read.kern" || trap.Line != 3 {
			t.Fatalf("unexpected trap: %s", stderr)
		}
		if !enabled {
			if strings.Count(stderr, "\n") != 1 || strings.Contains(stderr, "backtrace") {
				t.Fatalf("expected only a trap record: %s", stderr)
			}
			return
		}
		rec, _ := parseBacktrace(t, stderr)
		bt := rec.Backtrace
		if bt.Thread != 0 || bt.Truncated || len(bt.Frames) == 0 || (all && len(bt.Frames) != len(want)) {
			t.Fatalf("unexpected backtrace: %s", stderr)
		}
		// Inlined frames can disappear. Those left must remain ordered,
		// with exactly one main even when the entry thunk carries its name.
		i := 0
		for _, frame := range bt.Frames {
			for i < len(want) && want[i].name != frame.Function {
				i++
			}
			if i == len(want) || frame.Line != want[i].line || frame.File != want[i].file {
				t.Fatalf("unexpected frame %+v in %s", frame, stderr)
			}
			i++
		}
		if i != len(want) {
			t.Fatalf("missing main: %s", stderr)
		}
	}
	for _, level := range []string{"debug", "release"} {
		t.Run(level, func(t *testing.T) {
			out := sourceCommand(t, dir, nil, 134, "run", "--trim-paths", "--backtrace", "--opt="+level)
			check(t, string(out), true, level == "debug")
		})
	}
	t.Run("cached objects and environment", func(t *testing.T) {
		var src strings.Builder
		src.WriteString(main)
		for i := range 36 {
			fmt.Fprintf(&src, "func spare%d() {}\n", i)
		}
		write("main.kern", src.String())
		build := func(flags ...string) {
			t.Helper()
			args := []string{"build", "--opt=debug", "--trim-paths", "--cache=cache", "-o", "prog"}
			sourceCommand(t, dir, nil, 0, append(args, flags...)...)
		}
		run := func(env ...string) string {
			t.Helper()
			cmd := exec.CommandContext(t.Context(), filepath.Join(dir, "prog"))
			cmd.Dir = dir
			cmd.Env = append([]string{"PATH=" + os.Getenv("PATH")}, env...)
			out, err := cmd.CombinedOutput()
			if cmd.ProcessState == nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGABRT {
				t.Fatalf("expected SIGABRT, got %v: %s", err, out)
			}
			return string(out)
		}
		build()
		objects, err := filepath.Glob(filepath.Join(dir, "cache", "kern-llvm-v1", "*.obj"))
		if err != nil || len(objects) < 2 {
			t.Fatalf("expected split LLVM objects, got %v, %v", objects, err)
		}
		check(t, run(), false, false)
		check(t, run("KERN_BACKTRACE=1"), true, false)
		build("--backtrace")
		check(t, run(), true, true)
		check(t, run("KERN_BACKTRACE=0"), false, false)

		// A same-length rename changes only the location table. A cache
		// hit for the function body must still report the new name.
		write("lib/read.kern", strings.ReplaceAll(library, "third", "inner"))
		build("--backtrace")
		want[0].name = "lib.inner"
		check(t, run(), true, true)
	})
	t.Run("test with hooks", func(t *testing.T) {
		dir, write, _ := selfhostJSONProject(t)
		write("app.kern", "module app\n")
		write("app_test.kern", "module app\nfunc setup() {}\nfunc test_fails() { trap() }\nfunc teardown() {}\n")
		sourceCommand(t, dir, nil, 0, "build", "--tests", "--backtrace", "--opt=release", "--trim-paths", "-o", "suite", "app.kern")
		cmd := exec.CommandContext(t.Context(), filepath.Join(dir, "suite"), "0")
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if cmd.ProcessState == nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGABRT {
			t.Fatalf("expected test trap, got %v: %s", err, out)
		}
		rec, _ := parseBacktrace(t, string(out))
		frames := rec.Backtrace.Frames
		if len(frames) != 1 || frames[0].Function != "app.test_fails" || frames[0].File != "app_test.kern" || frames[0].Line != 3 {
			t.Fatalf("expected the test frame alone: %s", out)
		}
	})
}

func TestSelfhostBacktraceWorker(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	t.Setenv("KERN_BACKTRACE", "")
	write("worker.kern", deepChainProgram)
	out := sourceCommand(t, dir, nil, 134, "run", "--opt=debug", "--trim-paths", "--backtrace", "worker.kern")
	trap := parseTrap(t, string(out)).Trap
	rec, _ := parseBacktrace(t, string(out))
	bt := rec.Backtrace
	if trap.Kind != "bounds" || bt.Thread == 0 || bt.Thread != trap.Thread || !bt.Truncated || len(bt.Frames) != 64 {
		t.Fatalf("expected a truncated trace on the trapping worker: %s", out)
	}
	for _, f := range bt.Frames {
		if f.Function != "t.down" || f.File != "worker.kern" || f.Line != 2 {
			t.Fatalf("wrong recursive frame %+v", f)
		}
	}
}

// A page fault has no explicit trap instruction from which to recover
// the declaration. The runtime must resolve the machine PC instead.
func TestSelfhostBacktraceStack(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	t.Setenv("KERN_BACKTRACE", "")
	const src = `module t
func deep(n: u64) -> u64 {
    var pad: [64]u64 = zero()
    pad[usize(n % 64u64)] = n
    return deep(n + 1u64) + pad[usize((n + 1u64) % 64u64)]
}
func main() { print_u64(deep(0u64)) }
`
	write("app.kern", src)
	start, end := declSpan(src, "deep")
	for _, enable := range []bool{false, true} {
		args := []string{"run", "--trim-paths", "--opt=debug"}
		if enable {
			args = append(args, "--backtrace")
		}
		out := sourceCommand(t, dir, nil, 134, append(args, "app.kern")...)
		tr := parseTrap(t, string(out)).Trap
		if tr.Kind != "stack" || tr.File != "app.kern" || tr.Line != 2 || tr.Span.Start != start || tr.Span.End != end {
			t.Fatalf("wrong overflow location: %+v", tr)
		}
		if enable {
			bt, _ := parseBacktrace(t, string(out))
			if len(bt.Backtrace.Frames) != 64 || !bt.Backtrace.Truncated || bt.Backtrace.Frames[0].Function != "t.deep" {
				t.Fatalf("missing recursive frames: %+v", bt)
			}
		} else if strings.Count(string(out), "\n") != 1 {
			t.Fatalf("unexpected backtrace: %s", out)
		}
	}
}
