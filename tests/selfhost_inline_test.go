package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/diag"
)

// A loop guard, two layers of direct calls and a budget in a different
// file. Check the transformed IR as well as the diagnostics and result.
// An optimizer that just keeps every check would pass execution alone.
func TestSelfhostInline(t *testing.T) {
	bin := frontBinary(t)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(file, src string) {
		t.Helper()
		path := filepath.Join(dir, file)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(status int, args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, append(args, "main.kern")...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "KERN_ROOT="+root, "KERN_ALLOC_REPORT=0")
		out, err := cmd.CombinedOutput()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != status {
			t.Fatalf("%v: %v %.600s", args, err, out)
		}
		return string(out)
	}
	emit := func(kind, mode string) string {
		t.Helper()
		args := []string{kind, "--std", filepath.Join(root, "std")}
		if mode == "release" {
			args = append(args, "--release")
		}
		return run(0, args...)
	}
	write("kern.mod", `{"entry":"main.kern"}`)
	const lib = `module lib
budget { bounds_checks 0 }
func Pick(xs: view[]u64, i: usize) -> u64 { return xs[i] }
`
	write("lib/read.kern", lib)
	const program = `module demo
import "lib"
func through(xs: view[]u64, i: usize) -> u64 { return lib.Pick(xs, i) }
budget { bounds_checks 0 }
func sum(xs: view[]u64) -> u64 {
    s := 0u64
    for i in 0usize..len(xs) { s = s + through(xs, %s) }
    return s
}
func main() { xs := [1u64,2u64,3u64,4u64]; print_u64(sum(xs)) }
`
	start := strings.Index(lib, "xs[i]")
	end := start + len("xs[i]")
	for _, index := range []string{"i", "i + 1usize"} {
		write("main.kern", fmt.Sprintf(program, index))
		for _, mode := range []string{"debug", "release"} {
			unsafe := index != "i"
			checked := unsafe || mode == "debug"
			status, wantChecks := 0, 0
			if checked {
				status, wantChecks = 2, 1
			}
			var resp diag.Response
			if err := json.Unmarshal([]byte(run(status, "check", "--opt="+mode)), &resp); err != nil {
				t.Fatal(err)
			}
			if checked {
				if len(resp.Diagnostics) != 1 || resp.Diagnostics[0].Code != "BUDGET_EXCEEDED" || resp.Diagnostics[0].File != "lib/read.kern" || resp.Diagnostics[0].Span != (diag.Span{Start: start, End: end}) {
					t.Fatalf("%s %s: wrong budget attribution %+v", mode, index, resp.Diagnostics)
				}
			} else if !resp.OK || len(resp.Diagnostics) != 0 {
				t.Fatal(resp.Diagnostics)
			}
			ir := emit("emit-ir", mode)
			if mode == "release" {
				if strings.Contains(ir, "@demo.through(") || strings.Contains(ir, "@lib.Pick(") || !strings.Contains(ir, fmt.Sprintf("; %d..%d in ", start, end)) || !strings.Contains(ir, "lib/read.kern") {
					t.Fatalf("expected both calls expanded with original location: %s", ir)
				}
			} else if !strings.Contains(ir, "call @lib.Pick(") || !strings.Contains(ir, "call @demo.through(") {
				t.Fatal(ir)
			}
			llvm := emit("emit-llvm", mode)
			if strings.Contains(ir, "proven.checked.index") == checked || strings.Count(llvm, "\nbounds") != wantChecks {
				t.Fatalf("%s %s: unexpected check elimination: %s", mode, index, ir)
			}
			if unsafe {
				var rec trapRecord
				out := run(134, "run", "--opt="+mode)
				if json.Unmarshal([]byte(out), &rec) != nil || rec.Trap.Kind != "bounds" || !strings.HasSuffix(rec.Trap.File, "/lib/read.kern") || rec.Trap.Span.Start != start || rec.Trap.Span.End != end {
					t.Fatalf("expected original bounds trap: %s", out)
				}
			} else if out := run(0, "run", "--opt="+mode); out != "10" {
				t.Fatalf("sum: %q", out)
			}
		}
	}
	t.Run("long chains with mutual recursion", func(t *testing.T) {
		const depth = 20
		var src strings.Builder
		src.WriteString("module demo\n")
		src.WriteString("func main() { print_u64(even(0u64, 4u64)) }\n")
		src.WriteString("func even(n: u64, k: u64) -> u64 { if k == 0u64 { return step0(n) }; return odd(n, k - 1u64) }\n")
		src.WriteString("func odd(n: u64, k: u64) -> u64 { if k == 0u64 { return n }; return even(n, k - 1u64) }\n")
		for i := 0; i < depth; i++ {
			fmt.Fprintf(&src, "func step%d(n: u64) -> u64 { return step%d(n) }\n", i, i+1)
		}
		fmt.Fprintf(&src, "func step%d(n: u64) -> u64 { return n + 42u64 }\n", depth)
		write("main.kern", src.String())
		ir := emit("emit-ir", "release")
		if strings.Contains(ir, "@demo.step") || !strings.Contains(ir, "call @demo.even(") || !strings.Contains(ir, "call @demo.odd(") {
			t.Fatal(ir)
		}
		if got := run(0, "run", "--opt=release"); got != "42" {
			t.Fatal(got)
		}
	})
	t.Run("large single use loop", func(t *testing.T) {
		const body = `module demo
struct Pair { x: u64; y: u64 }
func collect(n: u64) -> Pair {
    s := 0u64
    for i in 0u64..n { s = s + i }
%s    return Pair { x: s, y: n }
}
`
		for _, tc := range []struct {
			main string
			keep bool
		}{
			{"func main() { p := collect(4u64); print_u64(p.x) }", false},
			{"func main() { for n in 4u64..5u64 { p := collect(n); print_u64(p.x) } }", true},
		} {
			write("main.kern", fmt.Sprintf(body, strings.Repeat("    s = s + 1u64\n", 30))+tc.main+"\n")
			ir := emit("emit-ir", "release")
			if strings.Contains(ir, "call @demo.collect(") != tc.keep {
				t.Fatalf("expected call retained %t: %s", tc.keep, ir)
			}
			if got := run(0, "run", "--opt=release"); got != "36" {
				t.Fatal(got)
			}
		}
	})
	t.Run("shared aggregate", func(t *testing.T) {
		const src = `module demo
struct Pair { left: u64; right: u64 }
func shared(n: u64) -> Pair {
    if n == 0u64 { return Pair { left: 0u64, right: 0u64 } }
    return Pair { left: n, right: n + 1u64 }
}
func main() {
`
		for _, calls := range []int{4, 5} {
			write("main.kern", src+strings.Repeat("    print_u64(shared(3u64).right)\n", calls)+"}\n")
			ir := emit("emit-ir", "release")
			want := 0
			if calls > 4 {
				want = calls
			}
			if got := strings.Count(ir, "call @demo.shared("); got != want {
				t.Fatalf("got %d shared calls, want %d", got, want)
			}
			if got := run(0, "run", "--opt=release"); got != strings.Repeat("4", calls) {
				t.Fatal(got)
			}
		}
	})
	t.Run("growth limit keeps partial callees", func(t *testing.T) {
		// Enough sites to exhaust per-caller growth. All copies of the
		// same unguarded index must still count as a single source site.
		const calls = 80
		write("main.kern", "module demo\nimport \"lib\"\nfunc total(xs: view[]u64, i: usize) -> u64 {\n    n := 0u64\n"+
			strings.Repeat("    n = n + lib.Pick(xs, i)\n", calls)+
			"    return n\n}\nfunc main() { xs := [3u64]; print_u64(total(xs,0usize)) }\n")
		ir := emit("emit-ir", "release")
		remaining := strings.Count(ir, "call @lib.Pick(")
		if remaining == 0 || remaining >= calls || strings.Count(ir, "func @lib.Pick(") != 1 {
			t.Fatalf("expected partial expansion and one remaining body, got %d calls", remaining)
		}
		var resp diag.Response
		out := run(2, "check", "--opt=release")
		if json.Unmarshal([]byte(out), &resp) != nil || len(resp.Diagnostics) != 1 ||
			resp.Diagnostics[0].File != "lib/read.kern" || resp.Diagnostics[0].Span != (diag.Span{Start: start, End: end}) ||
			!strings.Contains(resp.Diagnostics[0].Message, "has 1 runtime-checked bounds check,") {
			t.Fatal(out)
		}
		if got := run(0, "run", "--opt=release"); got != fmt.Sprint(3*calls) {
			t.Fatal(got)
		}
	})
	t.Run("cross-file overflow", func(t *testing.T) {
		const helper = "module lib\nfunc AddOne(v: u64) -> u64 { return v + 1u64 }\n"
		write("lib/read.kern", helper)
		write("main.kern", "module demo\nimport \"lib\"\nfunc main() { print_u64(lib.AddOne(18446744073709551615u64)) }\n")
		ir := emit("emit-ir", "release")
		if strings.Contains(ir, "@lib.AddOne(") || !strings.Contains(ir, "checked.uadd") {
			t.Fatal(ir)
		}
		var rec trapRecord
		out := run(134, "run", "--opt=release")
		at := strings.Index(helper, "v + 1u64")
		if json.Unmarshal([]byte(out), &rec) != nil || rec.Trap.Kind != "overflow" || !strings.HasSuffix(rec.Trap.File, "/lib/read.kern") ||
			rec.Trap.Span.Start != at || rec.Trap.Span.End != at+len("v + 1u64") {
			t.Fatal(out)
		}
	})
	for _, tc := range []struct{ name, src, output, absent, present string }{
		{"multiple returns", `func choose(xs: view[]u64, i: usize) -> u64 {
    if i >= len(xs) { return 42u64 }
    if i == 0usize { return 5u64 }
    return xs[i]
}
func main() { xs := [7u64,8u64]; for i in 0usize..3usize { print_u64(choose(xs,i)) } }`, "5842", "@demo.choose(", "proven.checked.index"},
		{"address taken", `func inc(x: u64) -> u64 { return x + 1u64 }
func apply(f: func(u64) -> u64, x: u64) -> u64 { return f(x) }
func main() { print_u64(inc(1u64)); print_u64(apply(inc, 2u64)) }`, "23", "call @demo.inc(", "func @demo.inc("},
		{"recursive", `func count(n: u64) -> u64 { if n == 0u64 { return n }; return 1u64 + count(n - 1u64) }
func main() { print_u64(count(4u64)) }`, "4", "", "call @demo.count("},
		{"evaluate once", `func next(x: edit[u64]) -> u64 { x = x + 1u64; return x }
func twice(x: u64) -> u64 { return x + x }
func main() { n := 0u64; print_u64(twice(next(n))); print_u64(n) }`, "21", "@demo.next(", "checked.uadd"},
		{"string and exit", `func say(flag: bool) { if flag { print_str("first"); return }; print_str("last") }
func main() { print_str("go"); say(true); print_str("!") }`, "gofirst!", "@demo.say(", "branch "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			write("main.kern", "module demo\n"+tc.src+"\n")
			ir := emit("emit-ir", "release")
			if tc.absent != "" && strings.Contains(ir, tc.absent) || !strings.Contains(ir, tc.present) {
				t.Fatal(ir)
			}
			for _, mode := range []string{"debug", "release"} {
				if out := run(0, "run", "--opt="+mode); out != tc.output {
					t.Fatalf("%s: got %q want %q", mode, out, tc.output)
				}
			}
		})
	}
}

// Exercise both return edges at the same call site and reuse the inlined
// owner's slots on the second iteration. Every Ticket must drop exactly once.
func TestSelfhostInlineAggregates(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	const src = `module demo
import "std/str"

struct Pair { x: u64; y: u64 }
func choose(flag: bool, n: u64) -> Pair {
    if flag { return Pair { x: n, y: 1u64 } }
    return Pair { x: 2u64, y: n }
}
func wrapper(n: u64) -> Pair { return choose(n == 3u64, n) }

struct Ticket nocopy { id: u64; data: Box[u64] }
impl Ticket {
    destructor(edit self) { print_str("drop "); print_u64(self.id); println() }
}
union Message { Send(Ticket, u64); Empty }
func pack(t: own Ticket) -> Message {
    if t.id == 3u64 { return Send(t, 7u64) }
    return Empty
}
func consume(m: own Message) -> u64 {
    match move m {
        Send(t, n) => { return t.id + n }
        Empty => { return 0u64 }
    }
}
func library(s: view[]u8) -> bool { return str.starts_with(s, "x") }
func main() {
    for i in 3u64..5u64 {
        p := wrapper(i)
        print_u64(p.x); print_u64(p.y); println()
        print_u64(consume(pack(Ticket { id: i, data: Box.new(i) }))); println()
    }
    if library("xy") { print_str("yes"); println() }
}
`
	write("main.kern", src)
	std, err := filepath.Abs("../std")
	if err != nil {
		t.Fatal(err)
	}
	// Link both modes to the debug runtime so release IR also gets an
	// allocation report. The regular release driver disables that report.
	obj := filepath.Join(dir, "kern_rt.o")
	if log, err := exec.Command("clang", "-c", "../runtime/hosted/src/kern_rt.c", "-o", obj).CombinedOutput(); err != nil {
		t.Fatalf("hosted runtime: %v: %s", err, log)
	}
	for _, mode := range []string{"debug", "release"} {
		t.Run(mode, func(t *testing.T) {
			args := []string{"--std", std}
			level := "-O0"
			copies := diag.ShowCopiesResult{Target: native.HostTriple(), Copies: []diag.Copy{}}
			if mode == "release" {
				args = append(args, "--release")
				level = "-O2"
				// The join of choose's two returns reloads one Copy aggregate.
				const call = "choose(n == 3u64, n)"
				start := strings.Index(src, call)
				copies.Copies = append(copies.Copies, diag.Copy{
					Loc:  diag.Loc{File: "main.kern", Span: diag.Span{Start: start, End: start + len(call)}},
					Type: "Pair", Bytes: 16, Kind: diag.CopyBitwise, Label: diag.LabelProven,
				})
			}
			args = append(args, "main.kern")
			emit := func(kind string) string {
				t.Helper()
				return string(sourceCommand(t, dir, nil, 0, append([]string{kind}, args...)...))
			}
			ir := emit("emit-ir")
			for _, name := range []string{"choose", "wrapper", "pack", "consume", "library"} {
				symbol := "@demo." + name + "("
				if mode == "debug" && !strings.Contains(ir, "call "+symbol) {
					t.Errorf("missing direct call to %s", name)
				}
				if mode == "release" && strings.Contains(ir, symbol) {
					t.Errorf("%s survived inlining", name)
				}
			}
			if !strings.Contains(ir, "unpack ") || !strings.Contains(ir, "call @str.starts_with(") {
				t.Error("missing payload unpack or standard library call")
			}
			write("main.ll", emit("emit-llvm"))
			exe := filepath.Join(dir, "app")
			if log, err := exec.Command("clang", level, "-Wno-override-module", filepath.Join(dir, "main.ll"), obj, "-lpthread", "-lm", "-o", exe).CombinedOutput(); err != nil {
				t.Fatalf("link: %v: %s", err, log)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, exe)
			cmd.Env = []string{"KERN_ALLOC_REPORT=1"}
			var stderr strings.Builder
			cmd.Stderr = &stderr
			const want = "31\ndrop 3\n10\n24\ndrop 4\n0\nyes\n"
			if out, err := cmd.Output(); err != nil || string(out) != want {
				t.Fatalf("run: %v, got %q want %q, stderr %s", err, out, want, stderr.String())
			}
			if a := parseReport(t, stderr.String()).Alloc; a.Total != 2 || a.Live != 0 || a.LiveBytes != 0 {
				t.Fatalf("expected two boxes, both freed: %+v", a)
			}
			compareSiteReport(t, dir, nil, diag.SchemaVersion, copies, "show-copies", "--opt="+mode, "main.kern")
		})
	}
}

// The prelude instantiates BoxIn and VecIn with the user's allocator.
// Moving that allocator into those library bodies would hide its site.
func TestSelfhostInlineLibraryBoundary(t *testing.T) {
	const file = "run/held_values.kern"
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	const expr = "self.inner.alloc(size, align)"
	start := strings.Index(string(src), expr)
	if start < 0 {
		t.Fatal("missing allocator in fixture")
	}
	for _, mode := range []string{"debug", "release"} {
		data := sourceCommand(t, ".", nil, 0, "show-allocations", "--opt="+mode, file)
		var report struct {
			Result diag.ShowAllocationsResult
		}
		if err := json.Unmarshal(data, &report); err != nil {
			t.Fatal(err)
		}
		found := 0
		for _, site := range report.Result.Sites {
			if site.Loc.File == file && site.Loc.Span == (diag.Span{Start: start, End: start + len(expr)}) {
				found++
			}
		}
		if found != 1 {
			t.Fatalf("%s: expected one allocator site, got %d: %s", mode, found, data)
		}
	}
}
