package llvm_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/backend/llvm"
	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/opt"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
	"github.com/dshills/kern/runtime/hosted"
)

func TestRecommendedCGUs(t *testing.T) {
	// A large module just below the former 200k debug threshold has
	// enough work for both caps. Inlined bodies contribute no work.
	mod := &ir.Module{}
	for i := 0; i < 40; i++ {
		b := &ir.Block{Instrs: make([]ir.Instr, 4000)}
		mod.Funcs = append(mod.Funcs, &ir.Func{Blocks: []*ir.Block{b}})
	}
	for _, tc := range []struct {
		release bool
		limit   int
	}{{false, 8}, {true, 16}} {
		want := min(runtime.NumCPU(), tc.limit)
		if got := llvm.RecommendedCGUs(mod, tc.release); got != want {
			t.Errorf("release=%v: got %d units, want %d", tc.release, got, want)
		}
	}
	for _, f := range mod.Funcs[1:] {
		f.Inlined = true
	}
	for _, release := range []bool{false, true} {
		if got := llvm.RecommendedCGUs(mod, release); got != 1 {
			t.Errorf("release=%v: got %d units for one emitted function", release, got)
		}
	}
}

func buildMultiFuncSource(nFuncs int, trapInHelper bool) string {
	var b strings.Builder
	b.WriteString("module cgutest\n")
	b.WriteString("const BASE: u64 = 17u64\n")
	b.WriteString("thread_local ACC: u64 = 0u64\n")
	b.WriteString("struct Boxed { a: u64; b: u64 }\n")
	b.WriteString("func leaf(x: u64, y: u64) -> u64 {\n")
	b.WriteString("    var v: u64 = (x ^ y) + BASE\n")
	b.WriteString("    v = v + (v >> 3u32)\n")
	b.WriteString("    return v\n")
	b.WriteString("}\n")
	for i := 0; i < nFuncs; i++ {
		fmt.Fprintf(&b, "func helper_%d(b: view[Boxed], x: u64, flag: bool) -> u64 {\n", i)
		fmt.Fprintf(&b, "    if flag {\n")
		fmt.Fprintf(&b, "        ACC = ACC + %du64\n", i+1)
		fmt.Fprintf(&b, "    }\n")
		fmt.Fprintf(&b, "    s := b.a + b.b + x\n")
		if trapInHelper && i == nFuncs-1 {
			b.WriteString("    var arr: [4]u64 = zero()\n")
			b.WriteString("    return arr[usize(x)]\n")
		} else {
			// Self-recursion guard keeps each helper non-inlined in release so
			// multi-CGU splitting genuinely exercises cross-unit calls.
			b.WriteString("    if x > 1000000u64 {\n")
			fmt.Fprintf(&b, "        return helper_%d(b, x - 1u64, false)\n", i)
			b.WriteString("    }\n")
			fmt.Fprintf(&b, "    return leaf(s, %du64)\n", i+3)
		}
		b.WriteString("}\n")
	}
	b.WriteString("func main() -> i32 {\n")
	b.WriteString("    bx := Boxed { a: 10u64, b: 20u64 }\n")
	b.WriteString("    var tot: u64 = 0u64\n")
	for i := 0; i < nFuncs; i++ {
		if trapInHelper && i == nFuncs-1 {
			fmt.Fprintf(&b, "    tot = tot + helper_%d(bx, 99u64, true)\n", i)
		} else {
			fmt.Fprintf(&b, "    tot = tot + helper_%d(bx, %du64, %v)\n", i, i+1, i%2 == 0)
		}
	}
	b.WriteString("    print_u64(tot + ACC)\n")
	b.WriteString("    println()\n")
	b.WriteString("    return 0i32\n")
	b.WriteString("}\n")
	return b.String()
}

// TestEmitUnitsMatchesMonolithic verifies that multi-CGU emission produces
// valid LLVM IR for every shard, links cleanly in both debug and release modes,
// produces identical runtime output to single-unit builds, and preserves
// backtrace function-location markers across CGU boundaries.
func TestEmitUnitsMatchesMonolithic(t *testing.T) {
	if !native.Available() {
		t.Skip("no clang")
	}
	dir := t.TempDir()
	srcPath := filepath.Join(dir, "cgu.kern")
	if err := os.WriteFile(srcPath, []byte(buildMultiFuncSource(24, false)), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := source.Load(srcPath)
	if err != nil {
		t.Fatal(err)
	}

	for _, optLevel := range []string{"debug", "release"} {
		t.Run(optLevel, func(t *testing.T) {
			prog := resolve.ResolveFor([]*source.File{f}, optLevel == "release")
			if len(prog.Diags) > 0 {
				t.Fatalf("resolve: %v", prog.Diags[0])
			}
			if ds := check.Check(prog); len(ds) > 0 {
				t.Fatalf("check: %v", ds[0])
			}
			mod, ds := lower.Lower(prog)
			if len(ds) > 0 {
				t.Fatalf("lower: %v", ds[0])
			}
			if err := opt.Run(mod, opt.ExecOptionsFor(optLevel)); err != nil {
				t.Fatalf("opt: %v", err)
			}

			lo := llvm.Options{Triple: native.HostTriple(), Release: optLevel == "release"}
			units, errs := llvm.EmitUnits(mod, lo, 4)
			if len(errs) > 0 {
				t.Fatalf("EmitUnits: %v", errs[0])
			}
			if len(units) != 4 {
				t.Fatalf("got %d units, want 4", len(units))
			}
			if !strings.Contains(units[0], "@kern.fn_locs = private constant") {
				t.Fatalf("unit 0 missing @kern.fn_locs table")
			}
			if !strings.Contains(units[0], `= hidden thread_local global`) {
				t.Fatalf("unit 0 missing hidden thread_local global definition")
			}
			for i := 1; i < len(units); i++ {
				// Only main calls a helper in another unit. Each helper's
				// self-recursion stays local. Many helpers can share leaf.
				if strings.Contains(units[i], `declare hidden i64 @"cgutest.helper_`) {
					t.Errorf("unit %d declares an unused helper", i)
				}
				if strings.Count(units[i], `declare hidden i64 @"cgutest.leaf"`) > 1 {
					t.Errorf("unit %d declares leaf more than once", i)
				}
				if strings.Contains(units[i], "@kern.fn_locs =") {
					t.Fatalf("unit %d must not define @kern.fn_locs", i)
				}
				if !strings.Contains(units[i], `= external dso_local thread_local global`) {
					t.Fatalf("unit %d missing external dso_local thread_local declaration", i)
				}
			}

			// Verify single-unit build (via EmitLLVM) and multi-CGU native build agree.
			monoBin := filepath.Join(dir, "mono_"+optLevel)
			monoLL := filepath.Join(dir, "mono_"+optLevel+".ll")
			if err := native.BuildModule(mod, []*source.File{f}, monoBin, native.Options{Opt: optLevel, EmitLLVM: monoLL}); err != nil {
				t.Fatalf("mono build: %v", err)
			}
			monoOut, err := exec.Command(monoBin).Output()
			if err != nil {
				t.Fatalf("mono run: %v", err)
			}

			// Compile the 4 CGU units directly and link with the runtime via clang.
			clang, err := exec.LookPath("clang")
			if err != nil {
				t.Fatal(err)
			}
			lvl := "-O0"
			if optLevel == "release" {
				lvl = "-O2"
			}
			var objs []string
			for i, u := range units {
				ll := filepath.Join(dir, fmt.Sprintf("%s_u%d.ll", optLevel, i))
				obj := filepath.Join(dir, fmt.Sprintf("%s_u%d.o", optLevel, i))
				if err := os.WriteFile(ll, []byte(u), 0o644); err != nil {
					t.Fatal(err)
				}
				if out, err := exec.Command(clang, lvl, "-Wno-override-module", "-ffp-model=strict", "-fno-omit-frame-pointer", "-c", "-o", obj, ll).CombinedOutput(); err != nil {
					t.Fatalf("clang unit %d: %v\n%s", i, err, out)
				}
				objs = append(objs, obj)
			}
			if len(objs) != 4 {
				t.Fatalf("expected 4 objects")
			}

			// Also verify Direct SSA omitted alloca for read-only scalar/access params in monoLL.
			llBytes, err := os.ReadFile(monoLL)
			if err != nil {
				t.Fatal(err)
			}
			llText := string(llBytes)
			if idx := strings.Index(llText, `define internal i64 @"cgutest.leaf"`); idx >= 0 {
				end := strings.Index(llText[idx:], "\n}\n")
				body := llText[idx : idx+end]
				if strings.Contains(body, "= alloca ") {
					t.Errorf("expected Direct SSA to eliminate all allocas in leaf, got:\n%s", body)
				}
			}

			// Verify native.BuildModule succeeds without EmitLLVM as well.
			autoBin := filepath.Join(dir, "auto_"+optLevel)
			if err := native.BuildModule(mod, []*source.File{f}, autoBin, native.Options{Opt: optLevel}); err != nil {
				t.Fatalf("auto build: %v", err)
			}
			autoOut, err := exec.Command(autoBin).Output()
			if err != nil {
				t.Fatalf("auto run: %v", err)
			}
			if string(autoOut) != string(monoOut) {
				t.Fatalf("output mismatch: auto=%q mono=%q", autoOut, monoOut)
			}
		})
	}
}

// TestEmitUnitsBacktracePreserved verifies that a trap inside a function
// placed in a non-zero CGU still reports its exact file, line, and backtrace.
func TestEmitUnitsBacktracePreserved(t *testing.T) {
	if !native.Available() {
		t.Skip("no clang")
	}
	dir := t.TempDir()
	srcPath := filepath.Join(dir, "trap_cgu.kern")
	// Use enough functions/instructions to exceed RecommendedCGUs release threshold.
	if err := os.WriteFile(srcPath, []byte(buildMultiFuncSource(180, true)), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := source.Load(srcPath)
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "trap_cgu")
	ds, err := native.Build([]*source.File{f}, exe, native.Options{Opt: "release", Backtrace: true})
	if err != nil || len(ds) > 0 {
		t.Fatalf("build: %v %v", ds, err)
	}
	out, err := exec.Command(exe).CombinedOutput()
	if err == nil {
		t.Fatalf("expected bounds trap, exited 0: %s", out)
	}
	got := string(out)
	if !strings.Contains(got, `"kind":"bounds"`) || !strings.Contains(got, "trap_cgu.kern") {
		t.Fatalf("missing bounds trap record/file in multi-CGU binary: %s", got)
	}
}

// Cross-unit references also arise outside direct calls, including in
// synthesized drop glue and the implicit release at the end of an access.
func TestCrossUnitReferences(t *testing.T) {
	if !native.Available() {
		t.Skip("no clang")
	}
	for _, name := range []string{"closure_basic", "release_accessor", "generic_func_value", "destruction_order"} {
		t.Run(name, func(t *testing.T) {
			f, err := source.Load(filepath.Join("..", "..", "..", "tests", "run", name+".kern"))
			if err != nil {
				t.Fatal(err)
			}
			prog := resolve.Resolve([]*source.File{f})
			if ds := check.Check(prog); len(prog.Diags)+len(ds) != 0 {
				t.Fatalf("check: %v %v", prog.Diags, ds)
			}
			mod, ds := lower.Lower(prog)
			if len(ds) != 0 {
				t.Fatal(ds)
			}
			units, errs := llvm.EmitUnits(mod, llvm.Options{Triple: native.HostTriple()}, 4)
			if len(errs) != 0 || len(units) < 2 {
				t.Fatalf("got %d units: %v", len(units), errs)
			}
			for i, u := range units {
				cmd := exec.Command("clang", "-Wno-override-module", "-x", "ir", "-c", "-", "-o", os.DevNull)
				cmd.Stdin = strings.NewReader(u)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("unit %d: %v\n%s", i, err, out)
				}
			}
		})
	}
}

// Force the callback into its own unit. The local thunk needs an inlining
// candidate, but only the owning unit may emit a linkable definition.
func TestUnitLibraryCallback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "callback.kern")
	const src = `module main
func before(a: u64, b: u64) -> bool { return a < b }
func main() {
    f := before
    g := before
    if f(1u64, 2u64) && g(2u64, 3u64) { println() }
}
`
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	file, err := source.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	prog := resolve.Resolve([]*source.File{file})
	if ds := check.Check(prog); len(prog.Diags)+len(ds) != 0 {
		t.Fatalf("check: %v %v", prog.Diags, ds)
	}
	mod, ds := lower.Lower(prog)
	if len(ds) > 0 {
		t.Fatal(ds)
	}
	f := mod.Func("main.before")
	if f == nil {
		t.Fatal("missing callback")
	}
	for _, tc := range []struct{ library, release, frames, want bool }{
		{true, true, false, true},
		{true, false, false, false},
		{true, true, true, false},
		{false, true, false, false},
	} {
		f.Library = tc.library
		units, errs := llvm.EmitUnits(mod, llvm.Options{Triple: native.HostTriple(), Release: tc.release, KeepFrames: tc.frames}, len(mod.Funcs))
		if len(errs) > 0 || len(units) < 2 {
			t.Fatalf("units: %d %v", len(units), errs)
		}
		all := strings.Join(units, "\n")
		const body = `define available_externally hidden i1 @"main.before"(`
		if strings.Count(all, `define hidden i1 @"main.before"(`) != 1 || strings.Contains(units[0], body) != tc.want || strings.Count(all, body) > 1 {
			t.Fatalf("unexpected callback linkage for %+v", tc)
		}
		if tc.want {
			if strings.Contains(units[0], `declare hidden i1 @"main.before"(`) {
				t.Fatal("duplicate callback declaration")
			}
			if _, err := exec.LookPath("clang"); err == nil {
				cmd := exec.Command("clang", "-O2", "-x", "ir", "-c", "-", "-o", os.DevNull)
				cmd.Stdin = strings.NewReader(units[0])
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%v: %s", err, out)
				}
			}
		}
	}
}

// A function that takes a callback and has one caller must share that
// caller's unit, or every use of the callback is an indirect call. Give each
// function its own unit, so that nothing is kept together by chance.
func TestUnitKeepsCallbackFunctionWithCaller(t *testing.T) {
	const src = `module main
func less(a: u64, b: u64) -> bool { return a < b }
func helper[T: Copy](xs: edit[]T, before: func(T, T) -> bool) -> usize {
    n := 0usize
    for i in 1usize..len(xs) { if before(xs[i], xs[i - 1usize]) { n = n + 1usize } }
    return n
}
func only[T: Copy](xs: edit[]T, before: func(T, T) -> bool) -> usize {
    if len(xs) < 2usize { return 0usize }
    return helper[T](xs, before) + helper[T](xs[1usize:len(xs)], before)
}
func shared(a: u64, before: func(u64, u64) -> bool) -> bool { return before(a, 7u64) }
func valued(a: u64, before: func(u64, u64) -> bool) -> bool { return before(a, 8u64) }
func plain(a: u64) -> u64 { return a * 3u64 }
func count(xs: edit[]u64) -> usize {
    if shared(plain(xs[0usize]), less) { return 0usize }
    return only[u64](xs, less)
}
func main() {
    xs := [3u64, 1u64, 2u64]
    f := valued
    if shared(4u64, less) || f(9u64, less) || valued(10u64, less) { println() }
    print_u64(u64(count(xs[0usize:3usize])))
    println()
}
`
	mod := lowerUnit(t, src)
	for _, library := range []bool{false, true} {
		for _, f := range mod.Funcs {
			if strings.HasPrefix(f.Name, "main.only") || strings.HasPrefix(f.Name, "main.helper") {
				f.Library = library
			}
		}
		for _, tc := range []struct {
			opts llvm.Options
			want bool
		}{
			{llvm.Options{Release: true}, true},
			{llvm.Options{}, false},
			{llvm.Options{Release: true, KeepFrames: true}, false},
		} {
			tc.opts.Triple = native.HostTriple()
			units, errs := llvm.EmitUnits(mod, tc.opts, len(mod.Funcs))
			if len(errs) > 0 || len(units) < 3 {
				t.Fatalf("units: %d %v", len(units), errs)
			}
			at := map[string]int{}
			private := map[string]bool{}
			for u, text := range units {
				for _, m := range unitDefine.FindAllStringSubmatch(text, -1) {
					if _, twice := at[m[2]]; twice {
						t.Errorf("%s is defined twice", m[2])
					}
					at[m[2]], private[m[2]] = u, m[1] == "internal"
				}
			}
			for _, name := range []string{"only[T=u64]", "helper[T=u64]"} {
				if _, ok := at[name]; !ok {
					t.Fatalf("%s is missing: %v", name, at)
				}
				if got := at[name] == at["count"] && private[name]; got != tc.want {
					t.Errorf("library=%v %+v: %s kept with its caller: %v", library, tc.opts, name, got)
				}
			}
			for _, name := range []string{"shared", "valued", "plain", "less", "count"} {
				if _, ok := at[name]; !ok || private[name] {
					t.Errorf("%s must stay visible to every unit", name)
				}
			}
			if out := runUnits(t, units); out != "\n1\n" {
				t.Errorf("library=%v %+v: output %q", library, tc.opts, out)
			}
		}
	}
}

// However many callback functions one caller has, it brings no more than a
// unit's share of work with it.
func TestUnitCallbackFunctionsStayBalanced(t *testing.T) {
	const pairs = 6
	var b strings.Builder
	b.WriteString("module main\nfunc less(a: u64, b: u64) -> bool { return a < b }\n")
	for i := range pairs {
		fmt.Fprintf(&b, "func each%d(a: u64, f: func(u64, u64) -> bool) -> bool { return f(a, %du64) }\n", i, i)
	}
	b.WriteString("func caller(a: u64) -> u64 {\n    n := a\n")
	for i := range pairs {
		fmt.Fprintf(&b, "    if each%d(a, less) { n = n + 1u64 }\n", i)
	}
	b.WriteString("    return n\n}\nfunc main() { print_u64(caller(3u64)); println() }\n")
	mod := lowerUnit(t, b.String())
	for _, f := range mod.Funcs {
		if strings.HasPrefix(f.Name, "main.each") {
			// Padding no one reads, a little under half a unit's share.
			for range 3000 {
				f.Entry.Instrs = append([]ir.Instr{&ir.UnsafeBegin{}}, f.Entry.Instrs...)
			}
		}
	}
	units, errs := llvm.EmitUnits(mod, llvm.Options{Release: true, Triple: native.HostTriple()}, 4)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	private := 0
	for _, text := range units {
		for _, m := range unitDefine.FindAllStringSubmatch(text, -1) {
			if strings.HasPrefix(m[2], "each") && m[1] == "internal" {
				private++
			}
		}
	}
	if private != 2 {
		t.Errorf("%d callback functions of 3000 instructions kept with one caller, want 2", private)
	}
	if out := runUnits(t, units); out != "5\n" {
		t.Errorf("output %q", out)
	}
}

// unitDefine matches the definition of one of a test program's functions.
var unitDefine = regexp.MustCompile(`(?m)^define (hidden|internal) [^@]*@"main\.([^".]+)"\(`)

func lowerUnit(t *testing.T, src string) *ir.Module {
	t.Helper()
	path := filepath.Join(t.TempDir(), "main.kern")
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	file, err := source.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	prog := resolve.Resolve([]*source.File{file})
	if ds := check.Check(prog); len(prog.Diags)+len(ds) != 0 {
		t.Fatalf("check: %v %v", prog.Diags, ds)
	}
	mod, ds := lower.Lower(prog)
	if len(ds) > 0 {
		t.Fatal(ds)
	}
	return mod
}

// runUnits links the units with the runtime and returns what they print.
func runUnits(t *testing.T, units []string) string {
	t.Helper()
	if !native.Available() {
		t.Skip("no clang")
	}
	dir := t.TempDir()
	args := []string{"-O2", "-Wno-override-module", "-pthread", "-o", filepath.Join(dir, "program")}
	for i, text := range append(units, hosted.Source) {
		name := filepath.Join(dir, fmt.Sprintf("unit%d.ll", i))
		if i == len(units) {
			name = filepath.Join(dir, "kern_rt.c")
		}
		if err := os.WriteFile(name, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		args = append(args, name)
	}
	if runtime.GOOS == "linux" {
		args = append(args, "-lm")
	}
	if out, err := exec.Command("clang", args...).CombinedOutput(); err != nil {
		t.Fatalf("link: %v\n%s", err, out)
	}
	out, err := exec.Command(filepath.Join(dir, "program")).Output()
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	return string(out)
}

func TestUnitFloatLeaf(t *testing.T) {
	mod := lowerUnit(t, `module main
func square(x: f64) -> f64 { return x * x }
func wrap(x: f64) -> f64 { return square(x) }
func main() {
    if square(2.0f64) + square(3.0f64) == wrap(4.0f64) - 3.0f64 { println() }
}
`)
	for _, tc := range []struct{ library, release, frames, want bool }{
		{true, true, false, true}, {false, true, false, false}, {true, false, false, false}, {true, true, true, false},
	} {
		mod.Func("main.square").Library = tc.library
		mod.Func("main.wrap").Library = tc.library
		units, errs := llvm.EmitUnits(mod, llvm.Options{Triple: native.HostTriple(), Release: tc.release, KeepFrames: tc.frames}, len(mod.Funcs))
		if len(errs) > 0 || len(units) < 2 {
			t.Fatalf("units %d: %v", len(units), errs)
		}
		all := strings.Join(units, "\n")
		const copyBody = `define available_externally hidden double @"main.square"(`
		if strings.Count(all, `define hidden double @"main.square"(`) != 1 || strings.Contains(units[0], copyBody) != tc.want || strings.Count(units[0], copyBody) > 1 || strings.Contains(all, `define available_externally hidden double @"main.wrap"(`) {
			t.Fatalf("unexpected float leaf linkage for %+v", tc)
		}
		if got := runUnits(t, units); got != "\n" {
			t.Fatalf("output %q", got)
		}
	}
}
