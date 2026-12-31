package tests

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/source"
)

// Compare the complete frames against independent source expectations.
// A shared wrong line or symbol must fail even if all engines agree.
func TestSelfhostBacktraceSymbols(t *testing.T) {
	t.Setenv("KERN_BACKTRACE", "")
	for _, tc := range []struct {
		name, main, path, other string
		want                    string
	}{
		{"generic callback", `module app
func inner[T: Copy](k: T) -> u64 { trap(); return 4u64 }
func via(f: func(u32) -> u64) -> u64 { return f(0u32) }
func main() { print_u64(via(inner[u32])) }
`, "", "", "app.inner[T=u32]@app.kern:2 app.via@app.kern:3 app.main@app.kern:4"},
		{"function type argument", `module app
func inner[T: Copy](v: T) { trap() }
func noop() {}
func main() { inner[func()](noop) }
`, "", "", "app.inner[T=func()]@app.kern:2 app.main@app.kern:4"},
		{"method", `module app
struct V { x: u64 }
impl V {
    func touch(view self) { trap() }
}
func main() { v := V { x: 1u64 }; v.touch() }
`, "", "", "V.touch@app.kern:4 app.main@app.kern:6"},
		{"specialized method", `module app
struct Boxed[T: Copy] { x: T }
impl[T: Copy] Boxed[T] {
    func mark[U: Copy](view self, y: U) { trap() }
}
func main() { v := Boxed[u32] { x: 1u32 }; v.mark(4u8) }
`, "", "", "Boxed.mark[T=u32,U=u8]@app.kern:4 app.main@app.kern:6"},
		{"nested closures", `module app
func via(f: closure(u64) -> u64) -> u64 { return f(1u64) }
func main() {
    var a: [1]u64 = zero()
    print_u64(via(|i| via(|j| a[usize(i+j)])))
}
`, "", "", "app.main$closure1$closure2@app.kern:5 app.via@app.kern:2 app.main$closure1@app.kern:5 app.via@app.kern:2 app.main@app.kern:3"},
		{"destructor in another file", `module app
struct V nocopy { x: u64 }
func main() { v := V { x: 1u64 } }
`, "cleanup.kern", `module app

impl V {
    destructor(edit self) { trap() }
}
`, "V.destructor@cleanup.kern:4 app.main@app.kern:3"},
		{"generic destructor", `module app
struct Pair[T: Copy] nocopy { x: T }
impl[T: Copy] Pair[T] { destructor(edit self) { trap() } }
func main() { v := Pair[u8] { x: 1u8 } }
`, "", "", "Pair[u8].destructor@app.kern:3 app.main@app.kern:4"},
		{"unused imported closure and duplicate type", `module app
import "lib"
struct Cell { x: u8 }
func main() { lib.Fail() }
`, "lib/other.kern", `module lib
struct Cell { x: u8 }
func via(f: closure(u64) -> u64) -> u64 { return f(1u64) }
func unused() -> u64 { return via(|i| i) }
impl Cell {
    func stop(view self) {
        var a: [1]u64 = zero()
        print_u64(via(|i| a[usize(i)]))
    }
}
func Fail() { v := Cell { x: 1u8 }; v.stop() }
`, "lib.Cell.stop$closure1@lib/other.kern:8 lib.via@lib/other.kern:3 lib.Cell.stop@lib/other.kern:6 lib.Fail@lib/other.kern:11 app.main@app.kern:4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, write, _ := selfhostJSONProject(t)
			files := []*source.File{{Name: "app.kern", Bytes: []byte(tc.main)}}
			if tc.path != "" {
				if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(tc.path)), 0700); err != nil {
					t.Fatal(err)
				}
				files = append(files, &source.File{Name: tc.path, Bytes: []byte(tc.other)})
			}
			args := []string{"run", "--opt=debug", "--trim-paths", "--backtrace"}
			for _, f := range files {
				write(f.Name, string(f.Bytes))
				if filepath.Dir(f.Name) == "." {
					args = append(args, f.Name)
				}
			}
			check := func(engine, output string) {
				t.Helper()
				rec, _ := parseBacktrace(t, output)
				var frames []string
				for _, frame := range rec.Backtrace.Frames {
					frames = append(frames, fmt.Sprintf("%s@%s:%d", frame.Function, frame.File, frame.Line))
				}
				if got := strings.Join(frames, " "); got != tc.want || rec.Backtrace.Truncated {
					t.Errorf("%s frames %q, want %q", engine, got, tc.want)
				}
			}
			check("Go interpreter", interpTrap(t, files, "debug", true))
			check("Kern interpreter", string(sourceCommand(t, dir, nil, 134, append([]string{"run", "--engine=interp"}, args[1:]...)...)))
			check("Go native", nativeTrap(t, files, native.Options{Backtrace: true}))
			check("Kern native", string(sourceCommand(t, dir, nil, 134, args...)))
		})
	}
}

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
			out = sourceCommand(t, dir, nil, 134, "run", "--engine=interp", "--trim-paths", "--backtrace", "--opt="+level)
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
