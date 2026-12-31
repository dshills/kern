package analysis_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/analysis"
	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/ir"
)

// hosted runs the hosted-only evaluation on a lowered module for the
// AArch64 freestanding target and renders each diagnostic as
// `quoted source: message`.
func hostedMod(t *testing.T, src string, mod *ir.Module) (analysis.HostedResult, []string) {
	t.Helper()
	res, err := analysis.HostedOnly(mod, "aarch64-unknown-none-elf")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, d := range res.Diagnostics {
		if d.Code != "ENV_HOSTED_ONLY" || d.Fix != nil || len(d.Related) != 0 || d.File != "m.kern" || d.Rule != "6.8" {
			t.Errorf("diagnostic %+v: want ENV_HOSTED_ONLY (6.8) in m.kern, no fix, no related", d)
		}
		out = append(out, src[d.Span.Start:d.Span.End]+": "+d.Message)
	}
	return res, out
}

func hosted(t *testing.T, src, level string) (analysis.HostedResult, []string) {
	t.Helper()
	return hostedMod(t, src, buildBudgeted(t, map[string]string{"m.kern": src}, level).mod)
}

func msg(call, name, entry string) string {
	return call + ": call to `" + name + "` needs the hosted runtime (`" + entry + "`), which a freestanding image does not have"
}

// The three programs of specs/freestanding-availability R1, at both
// levels: a library call, a prelude intrinsic called directly, and a
// library call inside a function of the program's own.
func TestHostedOnlyR1(t *testing.T) {
	for _, tc := range []struct {
		src  string
		want []string
	}{
		{`module m
import "std/time"
func main() -> i32 {
    t := time.wall_nanos()
    print_u64(t)
    return 0i32
}
`, []string{msg("time.wall_nanos()", "time.wall_nanos", "kern_time_wall_ns")}},
		{`module m
import "std/io"
func main() -> i32 {
    print_u64(u64(io.io_argc()))
    return 0i32
}
`, []string{msg("io.io_argc()", "io_argc", "kern_io_argc")}},
		{`module m
import "std/time"
func nap() { print_u64(time.wall_nanos()) }
func main() -> i32 {
    nap()
    return 0i32
}
`, []string{msg("time.wall_nanos()", "time.wall_nanos", "kern_time_wall_ns")}},
	} {
		for _, level := range []string{"debug", "release"} {
			if _, got := hosted(t, tc.src, level); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("%s:\n got %q\nwant %q\n%s", level, got, tc.want, tc.src)
			}
		}
	}
}

// What the freestanding runtime provides (console output, the allocator
// behind the containers) and a module imported but not called give
// nothing.
func TestHostedOnlyNone(t *testing.T) {
	for _, src := range []string{`module m
func main() -> i32 {
    v := Vec[u64].new()
    v.push(3u64)
    print_u64(u64(v.len()))
    println()
    return 0i32
}
`, `module m
import "std/time"
func main() -> i32 { return 0i32 }
`} {
		for _, level := range []string{"debug", "release"} {
			if res, got := hosted(t, src, level); len(got) != 0 || len(res.Entries) != 0 {
				t.Errorf("%s: %q, entries %v\n%s", level, got, res.Entries, src)
			}
		}
	}
}

// Which calls are reaching (§1): a library function referenced as a
// value is reported at the reference and its indirect call adds nothing;
// a closure of the program's own is reported at the call inside it, not
// where it is passed or called; an uncalled function, a destructor and a
// call under `if false` are reported (roots, F2); the instantiations of a
// generic function give one diagnostic.
func TestHostedOnlyReaching(t *testing.T) {
	for _, tc := range []struct {
		name string
		src  string
		want []string
	}{
		{"reference", `module m
import "std/time"
func call(f: func() -> u64) -> u64 { return f() }
func main() -> i32 {
    print_u64(call(time.wall_nanos))
    return 0i32
}
`, []string{msg("time.wall_nanos", "time.wall_nanos", "kern_time_wall_ns")}},
		{"closure", `module m
import "std/time"
func run(g: closure() -> u64) -> u64 { return g() }
func main() -> i32 {
    print_u64(run(|| time.wall_nanos()))
    return 0i32
}
`, []string{msg("time.wall_nanos()", "time.wall_nanos", "kern_time_wall_ns")}},
		{"uncalled", `module m
import "std/time"
func unused() -> u64 { return time.wall_nanos() }
func main() -> i32 { return 0i32 }
`, []string{msg("time.wall_nanos()", "time.wall_nanos", "kern_time_wall_ns")}},
		{"destructor", `module m
import "std/time"
struct Tok nocopy { id: u64 }
impl Tok {
    destructor(edit self) { print_u64(time.wall_nanos()) }
}
func main() -> i32 {
    t := Tok { id: 1u64 }
    return 0i32
}
`, []string{msg("time.wall_nanos()", "time.wall_nanos", "kern_time_wall_ns")}},
		{"dead", `module m
import "std/time"
func main() -> i32 {
    if false { print_u64(time.wall_nanos()) }
    return 0i32
}
`, []string{msg("time.wall_nanos()", "time.wall_nanos", "kern_time_wall_ns")}},
		{"instantiations", `module m
import "std/time"
func stamp[T](x: own T) -> u64 { return time.wall_nanos() }
func main() -> i32 {
    print_u64(stamp(1u64) + stamp(2u8))
    return 0i32
}
`, []string{msg("time.wall_nanos()", "time.wall_nanos", "kern_time_wall_ns")}},
	} {
		for _, level := range []string{"debug", "release"} {
			if _, got := hosted(t, tc.src, level); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("%s %s:\n got %q\nwant %q", tc.name, level, got, tc.want)
			}
		}
	}
}

// Library reachability is a fixed point: two library functions that call
// each other, one of which requests a hosted entry, both reach it, and a
// call of the other is reported. The cycle is made by marking two of the
// program's functions as library ones.
func TestHostedOnlyLibraryCycle(t *testing.T) {
	src := `module m
import "std/io"
func ping(n: u64) -> u64 { if n == 0u64 { return u64(io.io_argc()) } return pong(n - 1u64) }
func pong(n: u64) -> u64 { return ping(n) }
func main() -> i32 {
    print_u64(pong(3u64))
    return 0i32
}
`
	mod := buildBudgeted(t, map[string]string{"m.kern": src}, "debug").mod
	for _, name := range []string{"m.ping", "m.pong"} {
		mod.Func(name).Library = true
	}
	res, got := hostedMod(t, src, mod)
	if want := []string{msg("pong(3u64)", "m.pong", "kern_io_argc")}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	for _, name := range []string{"m.ping", "m.pong"} {
		if !reflect.DeepEqual(res.Library[name], []string{"kern_io_argc"}) {
			t.Errorf("Library[%s] = %v", name, res.Library[name])
		}
	}
}

// A call the compiler generated with no position is reported at its
// function's declaration (F1).
func TestHostedOnlyNoPosition(t *testing.T) {
	src := `module m
import "std/time"
func main() -> i32 {
    print_u64(time.wall_nanos())
    return 0i32
}
`
	mod := buildBudgeted(t, map[string]string{"m.kern": src}, "debug").mod
	main := mod.Func("m.main")
	for _, b := range main.Blocks {
		for _, in := range b.Instrs {
			if c, ok := in.(*ir.Call); ok && strings.HasPrefix(c.Callee, "time.wall_nanos") {
				c.Pos = ast.Pos{}
			}
		}
	}
	_, got := hostedMod(t, src, mod)
	if len(got) != 1 || !strings.HasPrefix(got[0], "func main()") {
		t.Errorf("got %q, want one diagnostic at main's declaration", got)
	}
}

// The timeout functions of specs/std-timeouts reach the hosted runtime, so
// a freestanding call to each is ENV_HOSTED_ONLY at the call (R6).
func TestHostedOnlyTimeouts(t *testing.T) {
	src := `module m
import "std/io"
import "std/process"
import "std/time"
func main() -> i32 {
    var buf: [4]u8 = zero()
    r := io.read_stdin_timeout(buf, time.millis(1u64))
    c := process.Command.new("true")
    with o := c.output_timeout("", time.millis(1u64)) { }
    with s := c.spawn() {
        match s {
            Ok(ch) => {
                w := ch.wait_timeout(time.millis(1u64))
                with p := ch.take_stdout() {
                    match p {
                        Ok(pipe) => { x := pipe.read_timeout(buf, time.millis(1u64)) }
                        Err(e) => { }
                    }
                }
            }
            Err(e) => { }
        }
    }
    return 0i32
}
`
	for _, level := range []string{"debug", "release"} {
		_, got := hosted(t, src, level)
		joined := strings.Join(got, "\n")
		for _, call := range []string{"io.read_stdin_timeout(", "c.output_timeout(", "ch.wait_timeout(", "pipe.read_timeout("} {
			if !strings.Contains(joined, call) {
				t.Errorf("%s: no ENV_HOSTED_ONLY at %s…\n%s", level, call, joined)
			}
		}
	}
}

// The runtime objects' try_new forms need the hosted runtime, as their new
// forms do (specs/fallible-runtime-objects R5).
func TestHostedOnlyRuntimeTryNew(t *testing.T) {
	src := `module m
func main() -> i32 {
    s := Shared.try_new(1u64)
    m := Mutex.try_new(2u64)
    c := Condvar.try_new()
    return 0i32
}
`
	for _, level := range []string{"debug", "release"} {
		_, got := hosted(t, src, level)
		joined := strings.Join(got, "\n")
		for _, call := range []string{"Shared.try_new(1u64)", "Mutex.try_new(2u64)", "Condvar.try_new()"} {
			if !strings.Contains(joined, call) {
				t.Errorf("%s: no ENV_HOSTED_ONLY at %s\n%s", level, call, joined)
			}
		}
	}
}

// Sharing the emitted glue must not make a later caller disappear. A borrowed
// parameter does not run a destructor, even when an owned one has the same type.
func TestHostedOnlyRepeatedCleanup(t *testing.T) {
	const src = `module m
import "std/io"
struct Holder { x: Shared[u64] }
func first(x: own Holder) {}
func second(y: own Holder) {}
func close_a(a: own io.File) {}
func close_b(b: own io.File) {}
func borrow(c: view[io.File]) {}
func main() {}
`
	want := []string{
		msg("x: own Holder", "an operation", "kern_shared_drop"),
		msg("y: own Holder", "an operation", "kern_shared_drop"),
		msg("a: own io.File", "an operation", "kern_io_close"),
		msg("b: own io.File", "an operation", "kern_io_close"),
	}
	for _, level := range []string{"debug", "release"} {
		if _, got := hosted(t, src, level); !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n got %q\nwant %q", level, got, want)
		}
	}
}

// Generic destructors keep their `.destructor` suffix in the library map
// while normal generic methods and user-site diagnostics stay unchanged.
func TestHostedOnlyGenericDestructors(t *testing.T) {
	const src = `module m
import "std/io"
import "std/mem"
func use_arena() {
    a := ArenaIn[u64, mem.PageAllocator].new_in(mem.PageAllocator.new())
    r := a.try_alloc(1u64)
}
func use_box() {
    b := BoxIn[u64, mem.PageAllocator].try_new_in(1u64, mem.PageAllocator.new())
}
func use_writer(w: own io.BufWriter[io.File]) {
    r := w.flush()
}
func use_vec(v: own Vec[io.File]) {}
func main() {}
`
	wantMsg := func(call, name, entries string) string {
		return call + ": call to `" + name + "` needs the hosted runtime (" + entries + "), which a freestanding image does not have"
	}
	wantDiags := []string{
		wantMsg("a := ArenaIn[u64, mem.PageAllocator].new_in(mem.PageAllocator.new())", "an operation", "`kern_mem_page_size` and 1 more"),
		wantMsg("a.try_alloc(1u64)", "ArenaIn.try_alloc", "`kern_mem_map` and 2 more"),
		wantMsg("b := BoxIn[u64, mem.PageAllocator].try_new_in(1u64, mem.PageAllocator.new())", "an operation", "`kern_mem_page_size` and 1 more"),
		wantMsg("BoxIn[u64, mem.PageAllocator].try_new_in(1u64, mem.PageAllocator.new())", "BoxIn.try_new_in", "`kern_mem_map` and 1 more"),
		wantMsg("w: own io.BufWriter[io.File]", "an operation", "`kern_io_close` and 2 more"),
		wantMsg("w.flush()", "BufWriter.flush", "`kern_io_err_code` and 1 more"),
		wantMsg("v: own Vec[io.File]", "an operation", "`kern_io_close`"),
	}
	for _, level := range []string{"debug", "release"} {
		res, got := hosted(t, src, level)
		if !reflect.DeepEqual(got, wantDiags) {
			t.Errorf("%s diagnostics:\n got %q\nwant %q", level, got, wantDiags)
		}
		for _, bad := range []string{"ArenaIn", "BoxIn", "BufWriter", "Vec"} {
			if entries, ok := res.Library[bad]; ok {
				t.Errorf("%s: truncated destructor key %q present with %v", level, bad, entries)
			}
		}
		for _, want := range []string{
			"ArenaIn.destructor",
			"ArenaIn.try_alloc",
			"BoxIn.destructor",
			"BoxIn.try_new_in",
			"BufWriter.destructor",
			"BufWriter.flush",
			"Vec.destructor",
		} {
			if len(res.Library[want]) == 0 {
				t.Errorf("%s: missing expected library entry %q in %v", level, want, res.Library)
			}
		}
	}
}
