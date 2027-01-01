package tests

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// Keep the global declarations and local counts stable while editing an
// early file. The unchanged generic, closure and test live at shifted syntax
// offsets, and the callback targets already have distinct object slots.
func TestSelfhostDevLowerReplay(t *testing.T) {
	t.Setenv("KERN_BACKTRACE", "")
	dir, write, clean := selfhostJSONProject(t)
	var later strings.Builder
	later.WriteString(`module app
struct Pair[T] { first: T; second: T }
func other() -> usize { return size_of[Pair[u16]]() }
func one() -> u64 { return 1u64 }
func two() -> u64 { return 2u64 }
func apply(f: func() -> u64) -> u64 { return f() }
func invoke(f: closure()) { f() }
func report() {
    x := value()
    invoke(|| { print_u64(x); trap() })
}
`)
	// Exercise the large-program path without compiling extra live code.
	for i := 0; i < 260; i++ {
		fmt.Fprintf(&later, "func unused%d() {}\n", i)
	}
	write("later.kern", later.String())
	write("app_test.kern", "module app\nfunc test_current() { report() }\n")
	args := []string{"--backtrace", "--trim-paths", "early.kern", "later.kern", "app_test.kern"}
	edit := func(pad, ty, target, result string) {
		t.Helper()
		write("early.kern", fmt.Sprintf(`module app
func value() -> u64 {
    xs := Vec[u8].new()
    %s
    row := Pair[%s] { first: 3%s, second: 9%s }
    return u64(row.second) + u64(size_of[Pair[%s]]()) + apply(%s)
}
func dead() { var cb: func() -> %s }
`, pad, ty, ty, ty, ty, target, result))
	}
	edit("", "u8", "one", "u64")
	session := nativeDev(t, dir, append([]string{"--stdio"}, args...)...)
	check := func(want string) {
		t.Helper()
		r := session("test")
		if r.OK || len(r.Diagnostics) != 0 || r.Result == nil || len(r.Result.Failures) != 1 || len(r.Result.Failures[0].Runs) != 1 {
			t.Fatalf("missing failing test: %+v diagnostics %+v", r.Result, r.Diagnostics)
		}
		run := r.Result.Failures[0].Runs[0]
		if run.Stdout != want || !strings.Contains(functions(run.backtraceRecord), "$closure") {
			t.Fatalf("expected %q and closure frame, got %+v", want, run)
		}
		var cold struct {
			Tests []struct {
				Runs []struct {
					backtraceRecord
					Stdout string
					Trap   any
				}
			}
		}
		clean(1, &cold, append([]string{"test", "--engine=native", "--opt=debug"}, args...)...)
		if len(cold.Tests) != 1 || len(cold.Tests[0].Runs) != 1 {
			t.Fatalf("unexpected clean suite: %+v", cold)
		}
		ref := cold.Tests[0].Runs[0]
		if run.Stdout != ref.Stdout || !reflect.DeepEqual(run.Backtrace.Frames, ref.Backtrace.Frames) || !reflect.DeepEqual(run.Trap, ref.Trap) {
			t.Fatalf("warm %+v, clean %+v", run, ref)
		}
	}
	check("12")
	// Request the same Vec storage again and make a stale body observable.
	const pad = "print_u64(u64(xs.len()))"
	edit(pad, "u8", "one", "u64")
	check("012")
	// Only lowering rejects this callback. An unused body must still fail.
	edit(pad, "u8", "one", "view[u64]")
	r := session("test")
	want := clean(3, nil, append([]string{"test", "--engine=native", "--opt=debug"}, args...)...)
	if r.OK || len(want) != 1 || !strings.Contains(want[0].Message, "IR_UNSUPPORTED") || !reflect.DeepEqual(r.Diagnostics, want) {
		t.Fatalf("warm %+v, clean %+v", r.Diagnostics, want)
	}
	edit(pad, "u8", "one", "u64")
	check("012")

	edit(pad, "u8", "two", "u64")
	check("013")
	// Pair[u16] already exists in other(). Pair[u64] needs a new layout.
	edit(pad, "u16", "two", "u64")
	check("015")
	edit(pad, "u64", "two", "u64")
	check("027")
	edit("", "u8", "one", "u64")
	check("12")
	// A generated array copier in a later file has its node offset in
	// its name. Shift that offset without editing the copier itself.
	later.WriteString("func duplicate(a: view[[2]Box[u64]]) -> [2]Box[u64] { return copy(a) }\n")
	write("later.kern", later.String())
	check("12")
	edit(pad, "u8", "one", "u64")
	check("012")
}
