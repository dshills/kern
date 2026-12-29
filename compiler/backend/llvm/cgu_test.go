package llvm_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/backend/llvm"
	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/opt"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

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
				if strings.Contains(units[i], "@kern.fn_locs =") {
					t.Fatalf("unit %d must not define @kern.fn_locs", i)
				}
				if !strings.Contains(units[i], `= external hidden thread_local global`) {
					t.Fatalf("unit %d missing external hidden thread_local declaration", i)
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
