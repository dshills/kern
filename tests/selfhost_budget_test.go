package tests

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/source"
)

// Test both the public diagnostic and the actual branch emitted for a
// surviving check. These are library sources, so check must not need main.
func TestSelfhostBudgets(t *testing.T) {
	bin := frontBinary(t)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	const limit = "budget { bounds_checks 0 }\n"
	const pick = "func pick(xs: view[]u64, i: usize) -> u64 "
	const copies = "struct Pair { x: u64; y: u64 }\n"
	for _, tc := range []struct {
		name, src, excess string
		checks            int
	}{
		{"unconditional", limit + pick + "{ return xs[i] }", "xs[i]", 1},
		{"vector get", limit + "func read(xs: view[Vec[u64]], i: usize) -> u64 { return xs.get(i) }", "", 1},
		{"vector edit", limit + "func write(xs: edit[Vec[u64]], i: usize) { xs.at(i) = 1u64 }", "", 1},
		{"vector view", limit + "func read(xs: view[Vec[u64]], i: usize) -> u64 { return xs.as_view()[i] }", "xs.as_view()[i]", 1},
		{"vector guard", limit + "func read(xs: view[Vec[u64]], i: usize) -> u64 { if i < xs.len() { return xs.get(i) }; return 0 }", "", 0},
		{"vector wrong guard", limit + "func read(xs: view[Vec[u64]], ys: view[Vec[u64]], i: usize) -> u64 { if i < ys.len() { return xs.get(i) }; return 0 }", "", 1},
		{"vector clear", limit + "func read(xs: edit[Vec[u64]], i: usize) -> u64 { if i < xs.len() { xs.clear(); return xs.get(i) }; return 0 }", "", 1},
		{"vector call", "func reset(xs: edit[Vec[u64]]) { xs.clear() }\n" + limit + "func read(xs: edit[Vec[u64]], i: usize) -> u64 { if i < xs.len() { reset(xs); return xs.get(i) }; return 0 }", "", 1},
		{"vector view budget", limit + "func read(xs: view[Vec[u64]], i: usize) -> u64 { if i < xs.len() { return xs.as_view()[i] }; return 0 }", "xs.as_view()[i]", 1},
		{"vector copy", copies + "budget { copies 0; bounds_checks 0 }\nfunc read(xs: view[Vec[Pair]], i: usize) -> u64 { p := xs.get(i); return p.x }", "xs.get(i)", 1},
		{"guard", limit + pick + "{ if i < len(xs) { return xs[i] }; return 0 }", "", 0},
		{"inverted", limit + pick + "{ if i >= len(xs) { return 0 }; return xs[i] }", "", 0},
		{"alias", limit + pick + "{ j := i; if i < len(xs) { return xs[j] }; return 0 }", "", 0},
		{"changed", limit + pick + "{ j := i; if j < len(xs) { j = i + 1usize; return xs[j] }; return 0 }", "xs[j]", 1},
		{"edited", "func bump(i: edit[usize]) { i = i + 1usize }\n" + limit + pick + "{ j := i; if j < len(xs) { bump(j); return xs[j] }; return 0 }", "xs[j]", 1},
		{"different length", limit + "func pick(xs: view[]u64, ys: view[]u64, i: usize) -> u64 { if i < len(ys) { return xs[i] }; return 0 }", "xs[i]", 1},
		{"early merge", limit + pick + "{ if i < len(xs) { print_u64(1u64) }; return xs[i] }", "xs[i]", 1},
		{"negated conjunction", limit + "func read(xs: view[]u64, i: usize, j: usize) -> u64 { if !(i < len(xs) && j < len(xs)) { return 0 }; return xs[i] + xs[j] }", "", 0},
		{"offset", limit + pick + "{ if i + 2usize <= len(xs) { return xs[i] + xs[i + 1usize] }; return 0 }", "", 0},
		{"while", limit + "func read(xs: view[]u64) { i := 0usize; while i < len(xs) { print_u64(xs[i]); i = i + 1usize } }", "", 0},
		{"for", limit + "func read(xs: view[]u64) { for i in 0usize..len(xs) { print_u64(xs[i]) } }", "", 0},
		{"bounded cursor mask", limit + "func walk(xs: view[[8]u64]) { k := 0usize; for i in 0usize..10usize { print_u64(xs[k]); k = (k + 3usize) & 7usize } }", "", 0},
		{"bounded cursor remainder", limit + "func walk(xs: view[[8]u64]) { k := 5usize; for i in 0usize..10usize { print_u64(xs[k]); k = (k + 3usize) % 8usize } }", "", 0},
		{"bounded cursor decrement", limit + "func walk(xs: view[[8]u64]) { k := 7usize; while k > 0usize { print_u64(xs[k]); k = k - 1usize } }", "", 0},
		{"invalid starting cursor", limit + "func walk(xs: view[[8]u64]) { k := 8usize; for i in 0usize..10usize { print_u64(xs[k]); k = (k + 3usize) & 7usize } }", "xs[k]", 1},
		{"array mask", limit + "func read(xs: view[[8]u64], i: usize) -> u64 { return xs[i & 7usize] }", "", 0},
		{"array remainder", limit + "func read(xs: view[[8]u64], i: usize) -> u64 { return xs[i % 8usize] }", "", 0},
		{"repeated", "budget { bounds_checks 1 }\n" + pick + "{ return xs[i] + xs[i] }", "", 1},
		{"first excess", "budget { bounds_checks 1 }\nfunc read(xs: view[]u64,i: usize,j: usize) -> u64 { return xs[i] + xs[j] }", "xs[j]", 2},
		{"truncated hints", limit + "func read(xs: view[]u64) { " +
			"print_u64(xs[0usize]); print_u64(xs[1usize]); print_u64(xs[2usize]); print_u64(xs[3usize]); " +
			"print_u64(xs[4usize]); print_u64(xs[5usize]); print_u64(xs[6usize]); print_u64(xs[7usize]); " +
			"print_u64(xs[8usize]); print_u64(xs[9usize]); print_u64(xs[10usize]) }", "xs[0usize]", 11},
		{"ordered slice", limit + "func cut(xs: view[]u8, i: usize, j: usize) { if i <= j && j <= len(xs) { print_str(xs[i:j]) } }", "", 0},
		{"unordered slice", limit + "func cut(xs: view[]u8, i: usize, j: usize) { if j <= len(xs) { print_str(xs[i:j]) } }", "xs[i:j]", 1},
		{"wide load", limit + "func read(xs: view[]u8,i: usize) -> u64 { if i + 7usize < len(xs) { return load_be[u64](xs,i) }; return 0 }", "", 0},
		{"short guard", limit + "func read(xs: view[]u8,i: usize) -> u64 { if i < len(xs) { return load_be[u64](xs,i) }; return 0 }", "load_be[u64](xs,i)", 1},
		{"explicit copy", copies + "budget { copies 0 }\nfunc read(p: Pair) { q := copy(p) }", "copy(p)", 0},
		{"copy limit", copies + "budget { copies 1; bounds_checks 0 }\nfunc read(xs: view[[2]Pair]) { p := xs[0usize]; q := xs[1usize]; print_u64(p.x + q.y) }", "xs[1usize]", 0},
		{"copy pass", copies + "budget { copies 1; bounds_checks 0; allocations 0 }\nfunc read(xs: view[[2]Pair]) { p := xs[0usize]; print_u64(p.x) }", "", 0},
		{"deep copy", "budget { copies 0 }\nfunc read(xs: view[Vec[u64]]) { ys := copy(xs) }", "copy(xs)", -1},
		{"allocation check", "budget { allocations 0 }\nfunc read() { x := Box.new(1u64) }", "Box.new(1u64)", 0},
		{"generic limit", "budget { bounds_checks 1 }\nfunc read[T: Copy](xs: view[]T,i: usize) -> T { return xs[i] }\nfunc use(i: usize) { xs := [1u64]; ys := [true]; a := read[u64](xs,i); b := read[bool](ys,i) }", "", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			src := "module demo\n" + tc.src + "\n"
			ref := checkFiles([]*source.File{{Name: "main.kern", Bytes: []byte(src)}})
			verify := func(ds []diag.Diagnostic) {
				t.Helper()
				start := strings.Index(src, tc.excess)
				if tc.excess == "" && len(ds) == 0 {
					return
				}
				if tc.excess != "" && len(ds) == 1 && ds[0].Code == "BUDGET_EXCEEDED" && ds[0].Rule == "7.6" && ds[0].Span.Start == start && ds[0].Span.End == start+len(tc.excess) {
					return
				}
				t.Fatalf("want excess at %q, got %+v", tc.excess, ds)
			}
			verify(ref)
			write := func(s string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, "main.kern"), []byte(s), 0600); err != nil {
					t.Fatal(err)
				}
			}
			run := func(status int, args ...string) string {
				t.Helper()
				cmd := exec.Command(bin, append(args, "main.kern")...)
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), "KERN_ROOT="+root)
				out, err := cmd.CombinedOutput()
				if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != status {
					t.Fatalf("%v: %v %.500s", args, err, out)
				}
				return string(out)
			}
			// Keep the last declaration reachable by taking its address.
			// This preserves the body in release even for a failing budget.
			declaration := src[strings.LastIndex(src, "func ")+len("func "):]
			rootName, _, _ := strings.Cut(declaration, "(")
			rooted := src + "func main() { keep := " + rootName + " }\n"
			for _, mode := range []string{"debug", "release"} {
				if mode == "debug" {
					write(src)
				} else {
					write(rooted)
				}
				status := 0
				if tc.excess != "" {
					status = 2
				}
				var resp diag.Response
				if err := json.Unmarshal([]byte(run(status, "check", "--opt="+mode)), &resp); err != nil {
					t.Fatal(err)
				}
				verify(resp.Diagnostics)
				if len(ref) != 0 && !slices.Equal(resp.Diagnostics[0].Related, ref[0].Related) {
					t.Fatalf("related locations: got %+v, want %+v", resp.Diagnostics[0].Related, ref[0].Related)
				}
				if len(ref) != 0 && resp.Diagnostics[0].Message != ref[0].Message {
					t.Fatalf("budget message: got %q, want %q", resp.Diagnostics[0].Message, ref[0].Message)
				}
				if tc.checks < 0 {
					continue
				}
				// Inspection is always available, even after a budget error.
				write(rooted)
				args := []string{"emit-llvm", "--std", filepath.Join(root, "std")}
				if mode == "release" {
					args = append(args, "--release")
				}
				llvm := run(0, args...)
				want := tc.checks
				// Both one-element arrays use i. Once both specializations
				// are inlined, the first successful check proves the second.
				if mode == "release" && tc.name == "generic limit" {
					want = 1
				}
				if n := strings.Count(llvm, "\nbounds"); n != want {
					t.Fatalf("%s: got %d runtime branches, want %d", mode, n, want)
				}
			}
		})
	}
}

// Enumerate concrete witnesses independently of the compiler's proof
// rules. All offsets lie in [-2,2], so every possible failing ordering
// in these families has a witness at i=2 and length <= 5. Arithmetic
// underflow would trap before indexing and does not witness a bounds trap.
func TestSelfhostBoundsMatrix(t *testing.T) {
	bin := frontBinary(t)
	std, err := filepath.Abs("../std")
	if err != nil {
		t.Fatal(err)
	}
	offset := func(d int) string {
		if d < 0 {
			return fmt.Sprintf("i - %dusize", -d)
		}
		if d > 0 {
			return fmt.Sprintf("i + %dusize", d)
		}
		return "i"
	}
	var src strings.Builder
	src.WriteString("module demo\n")
	type site struct {
		start, end int
		expr       string
		trap       bool
	}
	var sites []site
	add := func(guard, access string, unsafe bool) {
		fmt.Fprintf(&src, "func trial%d(xs: view[]u8, i: usize) { if %s { ", len(sites), guard)
		start := src.Len()
		src.WriteString(access)
		sites = append(sites, site{start, src.Len(), guard + " -> " + access, unsafe})
		src.WriteString(" } }\n")
	}
	for g := -2; g <= 2; g++ {
		for a := -2; a <= 2; a++ {
			for _, strict := range []bool{true, false} {
				cmp, rev := "<", ">="
				if !strict {
					cmp, rev = "<=", ">"
				}
				unsafe := false
				for i := 0; i <= 7; i++ {
					for n := 0; n <= 8; n++ {
						if i+g >= 0 && (i+g < n || (!strict && i+g == n)) && i+a >= n {
							unsafe = true
						}
					}
				}
				access := "xs[" + offset(a) + "]"
				add(offset(g)+" "+cmp+" len(xs)", access, unsafe)
				add("!("+offset(g)+" "+rev+" len(xs))", access, unsafe)
			}
			for b := -2; b <= 2; b++ {
				unsafe := false
				for i := 0; i <= 7; i++ {
					for n := 0; n <= 8; n++ {
						if i+g >= 0 && i+g <= n && i+a >= 0 && i+b >= 0 && (i+a > i+b || i+b > n) {
							unsafe = true
						}
					}
				}
				add(offset(g)+" <= len(xs)", "xs["+offset(a)+":"+offset(b)+"]", unsafe)
			}
		}
	}
	src.WriteString("func main() {\n")
	for i := range sites {
		fmt.Fprintf(&src, "    keep%d := trial%d\n", i, i)
	}
	src.WriteString("}\n")
	dir := t.TempDir()
	path := filepath.Join(dir, "main.kern")
	if err := os.WriteFile(path, []byte(src.String()), 0600); err != nil {
		t.Fatal(err)
	}
	for _, release := range []bool{false, true} {
		args := []string{"emit-llvm", "--std", std}
		if release {
			args = append(args, "--release")
		}
		out, err := exec.Command(bin, append(args, path)...).CombinedOutput()
		if err != nil {
			t.Fatalf("%v %.500s", err, out)
		}
		llvm := string(out)
		if got := strings.Count(llvm, "define internal void @f."); got != len(sites)+1 {
			t.Fatalf("expected %d functions, got %d", len(sites)+1, got)
		}
		kept := 0
		for _, s := range sites {
			needle := fmt.Sprintf("call void @kern_trap(i32 0, i64 %d, i64 %d,", s.start, s.end)
			present := strings.Contains(llvm, needle)
			if present {
				kept++
			}
			if present != s.trap {
				t.Errorf("release=%t %s at %d..%d: bounds branch=%t, concrete witness=%t", release, s.expr, s.start, s.end, present, s.trap)
			}
		}
		t.Logf("release=%t, %d sites, %d checked, %d proven", release, len(sites), kept, len(sites)-kept)
	}
}

func checkBudgetCommand(t *testing.T, bin, dir, command, level, src, excess string, files ...string) {
	t.Helper()
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	args := []string{command, "--opt=" + level}
	target := filepath.Join(t.TempDir(), "out")
	if command == "build" {
		args = append(args, "-o", target, "--emit-llvm="+target+".ll")
	}
	cmd := exec.Command(bin, append(args, files...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "KERN_ROOT="+root)
	out, err := cmd.CombinedOutput()
	want := 0
	if excess != "" {
		want = 2
	}
	var r diag.Response
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != want || json.Unmarshal(out, &r) != nil || r.OK != (want == 0) {
		t.Fatalf("%v: %v %.500s", args, err, out)
	}
	if want == 0 {
		return
	}
	decl := strings.Index(src, "budget {")
	start := decl + strings.Index(src[decl:], excess)
	if len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != "BUDGET_EXCEEDED" || r.Diagnostics[0].Span != (diag.Span{Start: start, End: start + len(excess)}) {
		t.Fatalf("expected budget error at %q, got %.500s", excess, out)
	}
	for _, p := range []string{target, target + ".ll"} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("unexpected artifact %q, stat %v", p, err)
		}
	}
}

func TestSelfhostBudgetCommands(t *testing.T) {
	bin := frontBinary(t)
	dir := t.TempDir()
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	const src = "module demo\nbudget { allocations 0 }\nfunc main() { x := Box.new(1u64); print_u64(7u64) }\n"
	if err := os.WriteFile(filepath.Join(dir, "main.kern"), []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main_test.kern"), []byte("module demo\nfunc test_ok() { main() }\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, cmdName := range []string{"run", "test"} {
		cmd := exec.Command(bin, cmdName, "main.kern")
		cmd.Env = append(os.Environ(), "KERN_ROOT="+root)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil || cmdName == "run" && string(out) != "7" || cmdName == "test" && !strings.Contains(string(out), `"pass":1`) {
			t.Fatalf("%s: %v %.500s", cmdName, err, out)
		}
	}
}

// A generic specialization or a caller that exists only in tests must
// never change a production function's budget (declared budgets R3).
func TestSelfhostBudgetInventories(t *testing.T) {
	bin := frontBinary(t)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	const alloc = "budget { allocations 0 }\n"
	const mainAlloc = alloc + "func main() { x := Box.new(1u64) }"
	const helper = alloc + "func make() { x := Box.new(1u64) }\nfunc main() {}"
	const testAlloc = alloc + "func another() { y := Box.new(2u64) }\nfunc test_other() { another() }"
	for _, tc := range []struct{ name, app, tests, debug, release string }{
		{"test instantiation", "budget { bounds_checks 0 }\nfunc at[T: Copy](xs:view[]T, i:usize) -> T { return xs[i] }\nfunc main() {}", "func test_read() { xs := [1u64]; print_u64(at[u64](xs, 0usize)) }", "", ""},
		{"test call", helper, "func test_use() { make() }", "main.kern", ""},
		{"both inventories", mainAlloc, testAlloc, "main.kern main_test.kern", "main.kern"},
		{"test only", "func main() {}", testAlloc, "main_test.kern", ""},
		{"test declarations", mainAlloc, "const Five: u64 = 5u64\nstruct TestFoo { item: u64 }\nfunc test_use(){ a := TestFoo { item: Five }; print_u64(a.item) }", "main.kern", "main.kern"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			files := map[string]string{"main.kern": "module demo\n" + tc.app + "\n", "main_test.kern": "module demo\n" + tc.tests + "\n"}
			for file, src := range files {
				if err := os.WriteFile(filepath.Join(dir, file), []byte(src), 0600); err != nil {
					t.Fatal(err)
				}
			}
			for _, mode := range []string{"debug", "release"} {
				want := tc.debug
				if mode == "release" {
					want = tc.release
				}
				cmd := exec.Command(bin, "check", "--opt="+mode, "main.kern")
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), "KERN_ROOT="+root)
				data, err := cmd.CombinedOutput()
				var r diag.Response
				status := 0
				if want != "" {
					status = 2
				}
				if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != status || json.Unmarshal(data, &r) != nil || r.OK != (status == 0) {
					t.Fatalf("%s expected %q, got %v %.600s", mode, want, err, data)
				}
				var got []string
				for _, d := range r.Diagnostics {
					site := "Box.new(1u64)"
					if d.File == "main_test.kern" {
						site = "Box.new(2u64)"
					}
					at := strings.Index(files[d.File], site)
					if at < 0 || d.Code != "BUDGET_EXCEEDED" || d.Span != (diag.Span{Start: at, End: at + len(site)}) {
						t.Fatal(d)
					}
					got = append(got, d.File)
				}
				if strings.Join(got, " ") != want {
					t.Fatalf("%s: got %v want %q", mode, got, want)
				}
			}
		})
	}
}

// The check must move only if every update preserves the bound. Every
// function still owes exactly one check at the original source location.
func TestSelfhostLoopChecks(t *testing.T) {
	bin := frontBinary(t)
	std, err := filepath.Abs("../std")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, before, update string
		move                 bool
	}{
		{"invariant", "", "", true},
		{"checked decrement", "", "k = k - 1usize", true},
		{"bounded reset", "", "k = 7usize", true},
		{"invalid reset", "", "k = 8usize", false},
		{"mask", "", "k = (k + 3usize) & 7usize", true},
		{"remainder", "", "k = (k + 3usize) % 8usize", true},
		{"mask too wide", "", "k = (k + 3usize) & 8usize", false},
		{"remainder too wide", "", "k = (k + 3usize) % 9usize", false},
		{"wrapping", "", "k = wrapping_sub(k, 1usize)", false},
		{"stale decrement", "", "k = n - 1usize", false},
		{"conditional increase", "", "if k == 1usize { k = k + 1usize; continue }; k = k - 1usize", false},
		{"edited", "", "advance(k)", false},
		{"early exit", "if k == 99usize { break }; ", "", false},
		{"effect", "print_str(\"before\"); ", "", false},
		{"updated first", "k = k - 1usize; ", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := fmt.Sprintf(`module demo
func advance(k: edit[usize]) { k = k + 1usize }
budget { bounds_checks 0 }
func walk(xs: view[[8]u64], start: usize, n: usize) {
    k := start
    for step in 0usize..n {
        %sprint_u64(xs[k])
        %s
    }
}
func main() { keep := walk }
`, tc.before, tc.update)
			dir := t.TempDir()
			path := filepath.Join(dir, "main.kern")
			if err := os.WriteFile(path, []byte(src), 0600); err != nil {
				t.Fatal(err)
			}
			for _, mode := range []string{"debug", "release"} {
				checkBudgetCommand(t, bin, dir, "check", mode, src, "xs[k]", "main.kern")
				args := []string{"emit-ir", "--std", std}
				if mode == "release" {
					args = append(args, "--release")
				}
				out, err := exec.Command(bin, append(args, path)...).CombinedOutput()
				want := mode == "release" && tc.move
				if ir := string(out); err != nil || strings.Count(ir, "= checked.index") != 1 ||
					strings.Contains(ir, "proven.checked.index") != want {
					t.Fatalf("%s expected moved=%t: %v\n%s", mode, want, err, ir)
				}
			}
		})
	}
}

// Budgets must report exactly the public sites, including named match
// bindings and the last byte of a wide load, even after release inlining.
func TestSelfhostBudgetReports(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	const src = `module app
struct Pair { x: u64; y: u64 }
func make_pair() -> Result[Pair, Pair] { return Ok(Pair { x: 1u64, y: 2u64 }) }
budget { copies 1; allocations 0 }
func bindings() {
    match make_pair() { Ok(p) => {}; Err(e) => {} }
    box := Box.new(1u64)
}
budget { bounds_checks 1 }
func read(xs: view[]u8, i: usize, j: usize) -> u64 {
    if j <= len(xs) { print_str(xs[i:j]) }
    return load_be[u64](xs,i)
}
func main() { bindings(); keep := read }
`
	write("main.kern", src)
	for _, mode := range []string{"debug", "release"} {
		t.Run(mode, func(t *testing.T) {
			opt := "--opt=" + mode
			var copies diag.ShowCopiesResult
			var alloc diag.ShowAllocationsResult
			var bounds diag.ShowBoundsChecksResult
			run(0, &copies, "show-copies", opt, "main.kern")
			run(0, &alloc, "show-allocations", opt, "main.kern")
			run(0, &bounds, "show-bounds-checks", opt, "main.kern")
			var runtime []diag.BoundsCheck
			for _, b := range bounds.Checks {
				if b.Kind == diag.CheckBounds && b.Label == "runtime-checked" {
					runtime = append(runtime, b)
				}
			}
			if len(copies.Copies) != 2 || len(alloc.Sites) != 1 || len(runtime) != 2 {
				t.Fatalf("unexpected sites: %+v %+v %+v", copies, alloc, bounds)
			}
			ref := checkFilesAt([]*source.File{{Name: "main.kern", Bytes: []byte(src)}}, "hosted", mode)
			for _, ds := range [][]diag.Diagnostic{
				run(2, &diag.CheckResult{}, "check", opt, "main.kern"),
				run(2, nil, "build", opt, "-o", "app", "main.kern"),
			} {
				if len(ds) != 3 || ds[0].Span != copies.Copies[1].Loc.Span || ds[1].Span != alloc.Sites[0].Loc.Span || ds[2].Span != runtime[1].Loc.Span {
					t.Fatalf("budget sites disagree with inspection: %+v", ds)
				}
				for _, b := range runtime {
					if b.Hint == nil || !strings.Contains(ds[2].Message, "("+*b.Hint+")") {
						t.Fatalf("missing hint for %+v in %q", b, ds[2].Message)
					}
				}
				if len(ref) != len(ds) {
					t.Fatalf("reference: %+v", ref)
				}
				for i, d := range ds {
					if d.Code != "BUDGET_EXCEEDED" || d.Message != ref[i].Message || !slices.Equal(d.Related, ref[i].Related) {
						t.Fatalf("got %+v, want %+v", d, ref[i])
					}
				}
			}
		})
	}
}
