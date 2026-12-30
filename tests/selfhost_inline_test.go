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
