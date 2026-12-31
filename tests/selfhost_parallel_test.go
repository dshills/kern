package tests

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Require two Clang jobs to rendezvous before either can finish. A serial
// implementation must fail even on a host where compilation is very fast.
func TestSelfhostParallelCodegen(t *testing.T) {
	if runtime.NumCPU() < 2 {
		t.Skip("needs two available CPUs")
	}
	dir, write, _ := selfhostJSONProject(t)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("KERN_NO_RUNTIME_CACHE", "")
	front := frontBinary(t)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Fatal(err)
	}
	write("clang", `#!/bin/sh
case " $* " in
    *" -### "*|*" -E "*) ;;
    *" -x cpp-output "*) echo support >> runtime-jobs ;;
    *" -x ir -c "*)
        echo unit >> jobs
        if mkdir first 2>/dev/null; then
            n=0
            until test -f second; do
                n=$((n+1))
                if test "$n" -gt 200; then echo "no concurrent peer" >&2; exit 6; fi
                sleep 0.05
            done
            if test -f fail; then exit 7; fi
        else
            touch second
        fi
        for arg do
            case "$arg" in
                *program.ll*.o.ll)
                    cp "$arg" "${arg##*/}" || exit 8
                    if grep -q '^define available_externally hidden ' "$arg"; then echo import >> jobs; fi ;;
            esac
        done
        ;;
    *" -c "*) ;;
    *)
        case " $* " in
            *program.ll0.o*program.ll1.o*) echo ordered >> jobs ;;
            *) echo whole >> jobs ;;
        esac
        ;;
esac
exec "$REAL_CLANG" "$@"
`)
	if err := os.Chmod(filepath.Join(dir, "clang"), 0700); err != nil {
		t.Fatal(err)
	}
	// Keep the functions live, share one helper across units, and read the
	// same thread-local storage from both sides of the partition.
	var src strings.Builder
	src.WriteString(`module app
import "std/io"
thread_local bias: u64 = 17u64
func mix(x: u64) -> u64 {
    if x == 4u64 { trap() }
    return wrapping_mul(x ^ bias, 31u64)
}
func scramble(x: u64, salt: u64) -> u64 {
    a := wrapping_mul(x ^ salt, 3u64)
    b := wrapping_mul(a ^ 7u64, 9u64)
    c := wrapping_mul(b ^ 11u64, 13u64)
    return wrapping_mul(c ^ 15u64, 19u64)
}
`)
	want := uint64(3)
	const functions = 64
	const repeats = 16
	for i := 0; i < functions; i++ {
		fmt.Fprintf(&src, "func body%d(seed: u64) -> u64 {\n x := mix(seed)\n", i)
		want = (want ^ 17) * 31
		for j := 0; j < repeats; j++ {
			src.WriteString(" x = scramble(x, 5u64)\n")
			want = (want ^ 5) * 3
			want = (want ^ 7) * 9
			want = (want ^ 11) * 13
			want = (want ^ 15) * 19
		}
		for j := 0; j < 100; j++ {
			fmt.Fprintf(&src, " x = wrapping_add(x ^ %du64, %du64)\n", i, j)
			want = (want ^ uint64(i)) + uint64(j)
		}
		src.WriteString(" return x\n}\n")
	}
	src.WriteString("func main() {\n args := io.args()\n x := 0u64\n match checked_add(u64(args.len()), 2u64) {\n Some(v) => x = v\n None => trap()\n }\n")
	for i := 0; i < functions; i++ {
		fmt.Fprintf(&src, " x = body%d(x)\n", i)
	}
	src.WriteString(" print_u64(x)\n}\n")
	write("app.kern", src.String())
	build := func(jobs string, fail bool, flags ...string) string {
		t.Helper()
		write("jobs", "")
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		args := append([]string{"build", "--human", "--trim-paths", "-o", "product", "--opt=release"}, flags...)
		cmd := exec.CommandContext(ctx, front, append(args, "app.kern")...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "KERN_ROOT="+root, "TMPDIR="+dir, "REAL_CLANG="+clang, "KERN_CODEGEN_JOBS="+jobs, "KERN_ALLOC_REPORT=0")
		out, err := cmd.CombinedOutput()
		if (!fail && err != nil) || (fail && (cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1 || !strings.Contains(string(out), "BUILD_LINK"))) {
			t.Fatalf("jobs=%s, fail=%t: %v %.400s", jobs, fail, err, out)
		}
		result, err := exec.CommandContext(ctx, filepath.Join(dir, "product")).Output()
		if err != nil || string(result) != fmt.Sprint(want) {
			t.Fatalf("product: %v %q, want %d", err, result, want)
		}
		trapRun := exec.CommandContext(ctx, filepath.Join(dir, "product"), "trap")
		trapRun.Env = append(os.Environ(), "KERN_ALLOC_REPORT=0")
		stderr, err := trapRun.CombinedOutput()
		if err == nil {
			t.Fatal("expected a trap")
		}
		if trap := parseTrap(t, string(stderr)).Trap; trap.Kind != "explicit" || trap.File != "app.kern" || trap.Line != 5 {
			t.Fatalf("wrong trap location: %s", stderr)
		}
		if files, err := filepath.Glob(filepath.Join(dir, "kern-build-*")); err != nil || len(files) != 0 {
			t.Fatalf("scratch: %v %v", files, err)
		}
		data, err := os.ReadFile(filepath.Join(dir, "jobs"))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if jobs := build("2", false); strings.Count(jobs, "unit\n") != 2 || !strings.Contains(jobs, "import\n") || !strings.HasSuffix(jobs, "ordered\n") {
		t.Fatalf("expected two units, imported helper and deterministic link, got %q", jobs)
	}
	// Clang rejects missing declarations. Also catch the opposite regression
	// where both units get every signature, even for unrelated functions.
	symbol := regexp.MustCompile(`@f\.\d+\b`)
	// Only scramble has two arguments. The main function can also retain
	// calls to bodyN after Kern has inlined some of the other bodies.
	retained := regexp.MustCompile(`call i64 @f\.\d+\(i64 %v\d+, i64 %v\d+\) noinline`)
	kept := 0
	declared := 0
	// Only the entry unit should need the checked addition's Option constructor.
	constructor := regexp.MustCompile(`call %t[0-9]+ (@make\.[0-9]+\.0)\(`)
	var option string
	for i := 0; i < 2; i++ {
		data, err := os.ReadFile(filepath.Join(dir, fmt.Sprintf("program.ll%d.o.ll", i)))
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			match := constructor.FindSubmatch(data)
			if match == nil {
				t.Fatal("entry unit did not construct an option")
			}
			option = string(match[1]) + "("
		} else if strings.Contains(string(data), option) {
			t.Fatalf("unit %d duplicates entry-only constructor %s", i, option)
		}
		kept += len(retained.FindAll(data, -1))
		used := make(map[string]bool)
		var declarations []string
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "declare hidden ") {
				if name := symbol.FindString(line); name != "" {
					declarations = append(declarations, name)
				}
			} else {
				for _, name := range symbol.FindAllString(line, -1) {
					used[name] = true
				}
			}
		}
		for _, name := range declarations {
			if !used[name] {
				t.Fatalf("unit %d declares unused function %s", i, name)
			}
		}
		declared += len(declarations)
	}
	if declared == 0 {
		t.Fatal("fixture did not exercise a cross-unit declaration")
	}
	if kept != functions*repeats {
		t.Fatalf("retained %d scramble calls, want %d", kept, functions*repeats)
	}
	if jobs := build("1", false); jobs != "whole\n" {
		t.Fatalf("single worker: %q", jobs)
	}
	if jobs := build("2", false, "--emit-llvm=program.ll"); jobs != "whole\n" {
		t.Fatalf("LLVM snapshot: %q", jobs)
	}
	// The parallel and single-module builds should share one runtime.
	if jobs, err := os.ReadFile(filepath.Join(dir, "runtime-jobs")); err != nil || string(jobs) != "support\n" {
		t.Fatalf("runtime jobs: %q, %v", jobs, err)
	}
	for _, path := range []string{"first", "second"} {
		if err := os.Remove(filepath.Join(dir, path)); err != nil {
			t.Fatal(err)
		}
	}
	write("fail", "")
	// A failed compilation must leave the previously published product intact.
	write("app.kern", strings.Replace(src.String(), "17u64", "18u64", 1))
	if jobs := build("2", true); strings.Count(jobs, "unit\n") != 2 || strings.Contains(jobs, "ordered") || strings.Contains(jobs, "whole") {
		t.Fatalf("unexpected link after failure: %q", jobs)
	}
}
