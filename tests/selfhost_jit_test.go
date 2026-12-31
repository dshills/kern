package tests

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

// jitRunner is the built tools/kern-jit-runner, or a skip.
func jitRunner(t *testing.T) string {
	t.Helper()
	path := os.Getenv("KERN_DEV_JIT")
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" || !filepath.IsAbs(path) {
		t.Skip("set KERN_DEV_JIT to the built kern-jit-runner on macOS arm64")
	}
	return path
}

const (
	runJIT    = `run {"engine":"jit"}`
	runLinked = `run {"engine":"native"}`
)

func jitProject(t *testing.T, src string, args ...string) (string, func(string), func(string) devReply) {
	t.Helper()
	dir, write, _ := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"app.kern"}`)
	write("app.kern", src)
	return dir, func(s string) { write("app.kern", s) }, nativeDev(t, dir, append([]string{"--stdio"}, args...)...)
}

// Both engines run the same objects, and either reuses the other's.
func TestSelfhostJITSwitchesEngines(t *testing.T) {
	jitRunner(t)
	program := func(n int) string { return fmt.Sprintf("module app\nfunc main() { print_u64(%du64) }\n", n) }
	dir, edit, dev := jitProject(t, program(10), "-o", "product")
	run := func(cmd, engine string, n int, reused bool) {
		t.Helper()
		r := dev(cmd)
		if !r.OK || r.Result.Run == nil || r.Result.Run.Engine != engine || r.Result.Run.Stdout != fmt.Sprint(n) || r.Result.Reused != reused || r.Result.ImageReused && engine == "jit" {
			t.Fatalf("%s: want %s %d reused=%t, got %+v %v", cmd, engine, n, reused, r.Result, r.Diagnostics)
		}
		left, err := filepath.Glob(filepath.Join(dir, "kern-dev-*", "suite.*"))
		if err != nil || len(left) != 0 {
			t.Fatalf("runner inputs left behind: %v %v", left, err)
		}
	}
	run(runJIT, "jit", 10, false)
	run(runJIT, "jit", 10, true)
	run("run", "native", 10, false)
	run("run", "native", 10, true)
	run(runJIT, "jit", 10, true)
	edit(program(11))
	run(runJIT, "jit", 11, false)
	// The JIT never produced a file, so a build has to link one.
	if r := dev("build"); !r.OK {
		t.Fatalf("build %+v", r.Diagnostics)
	}
	if out, err := exec.Command(filepath.Join(dir, "product")).Output(); err != nil || string(out) != "11" {
		t.Fatalf("product: %q %v", out, err)
	}
	edit("module app\nfunc main() { print_u64(nope) }\n")
	if r := dev(runJIT); r.OK || len(r.Diagnostics) == 0 || r.Result.Run != nil {
		t.Fatalf("broken edit ran: %+v", r.Result)
	}
	edit(program(12))
	run(runJIT, "jit", 12, false)
	run(runLinked, "native", 12, false)
}

// Everything a program can observe about how it was started and ended.
func TestSelfhostJITMatchesNative(t *testing.T) {
	jitRunner(t)
	const src = `module app
import "std/io"
import "std/process"
import "std/str"

thread_local mark: u64 = 40u64

func pick(xs: view[]u64, i: usize) -> u64 { return xs[i] }
func deep(n: u64) -> u64 { if n == 0u64 { return 0u64 } return deep(n + 1u64) + n }
func bump(n: u64) -> u64 { mark = mark + n; return mark }
func child() -> i32 {
    args := io.args()
    cmd := process.Command.new(args.get(0usize).as_view())
    cmd.arg("status")
    match cmd.output("") {
        Ok(o) => { match o.status { Exited(code) => return code; Signaled(sig) => return -1i32 } }
        Err(e) => return -2i32
    }
}
func main() -> i32 {
    args := io.args()
    print_str("start ")
    if args.len() < 2usize { print_str("none"); return 0i32 }
    with mode := args.get(1usize) {
        if str.equal(mode.as_view(), "status") { return 125i32 }
        if str.equal(mode.as_view(), "exit") { exit(3i32) }
        if str.equal(mode.as_view(), "bounds") { var a: [2]u64 = [1u64, 2u64]; print_u64(pick(a[:], mode.len())) }
        if str.equal(mode.as_view(), "stack") { print_u64(deep(1u64)) }
        if str.equal(mode.as_view(), "again") { print_i64(i64(child())) }
        if str.equal(mode.as_view(), "threads") {
            seen := bump(1u64)
            match thread.spawn(bump, 2u64) { Ok(h) => print_u64(h.join()); Err(e) => print_str("spawn") }
            print_u64(seen)
        }
        if str.equal(mode.as_view(), "files") {
            match io.list_dir("/dev/fd") { Ok(names) => print_u64(u64(names.len())); Err(e) => print_str("error") }
        }
    }
    return 0i32
}
`
	_, _, dev := jitProject(t, src, "--backtrace")
	for mode, want := range map[string]struct {
		outcome string
		status  int
		stdout  string
	}{
		"status": {"exit", 125, "start "}, "exit": {"exit", 3, "start "}, "again": {"return", 0, "start 125"},
		"bounds": {"trap", 134, "start "}, "stack": {"trap", 134, "start "}, "threads": {"return", 0, "start 4241"},
		"files": {"return", 0, ""},
	} {
		ask := func(engine string) devReply {
			r := dev(fmt.Sprintf(`run {"engine":%q,"args":[%q]}`, engine, mode))
			if r.Result == nil || r.Result.Run == nil || r.Result.Run.Engine != engine {
				t.Fatalf("%s %s: %+v %v", mode, engine, r.Result, r.Diagnostics)
			}
			return r
		}
		jit, native := ask("jit").Result.Run, ask("native").Result.Run
		if jit.Outcome != want.outcome || jit.Status != want.status || want.stdout != "" && jit.Stdout != want.stdout {
			t.Errorf("%s: jit %+v", mode, jit)
		}
		if jit.Outcome != native.Outcome || jit.Status != native.Status || jit.Stdout != native.Stdout || jit.Stderr != native.Stderr {
			t.Errorf("%s: engines differ\njit    %+v\nnative %+v", mode, jit, native)
		}
		if want.outcome == "trap" && (!strings.Contains(jit.Stderr, `"line":`) || !strings.Contains(jit.Stderr, `{"backtrace":`)) {
			t.Errorf("%s: no location or backtrace in %q", mode, jit.Stderr)
		}
	}
}

// A helper that cannot start the program is an error. Kern must neither
// use another engine nor start a program twice.
func TestSelfhostJITNeverFallsBack(t *testing.T) {
	const src = "module app\nfunc main() { print_u64(5u64) }\n"
	helper := func(t *testing.T, script string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "helper")
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("KERN_DEV_JIT", path)
		return path
	}
	calls := func(t *testing.T, path string) string {
		t.Helper()
		b, err := os.ReadFile(path + ".calls")
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		return string(b)
	}
	refuse := func(t *testing.T, dev func(string) devReply, code diag.Code, text string) {
		t.Helper()
		r := dev(runJIT)
		if r.OK || len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != code || !strings.Contains(r.Diagnostics[0].Message, text) {
			t.Fatalf("want %s %q, got %+v %v", code, text, r.Result, r.Diagnostics)
		}
		if r.Result != nil && r.Result.Run != nil {
			t.Fatalf("refused request ran: %+v", r.Result.Run)
		}
	}
	works := func(t *testing.T, dev func(string) devReply) {
		t.Helper()
		if r := dev("run"); !r.OK || r.Result.Run.Engine != "native" || r.Result.Run.Stdout != "5" {
			t.Fatalf("native after a refusal: %+v %v", r.Result, r.Diagnostics)
		}
	}
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Setenv("KERN_DEV_JIT", "/bin/sh")
		_, _, dev := jitProject(t, src)
		refuse(t, dev, "CLI_INVALID_FLAGS", "macOS on arm64")
		works(t, dev)
		return
	}
	for name, value := range map[string]string{"unset": "", "relative": "kern-jit-runner", "missing": "/nonexistent/kern-jit-runner"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("KERN_DEV_JIT", value)
			_, _, dev := jitProject(t, src)
			refuse(t, dev, "CLI_INVALID_FLAGS", "KERN_DEV_JIT")
			works(t, dev)
		})
	}
	t.Run("cannot-exec", func(t *testing.T) {
		path := helper(t, "")
		if err := os.WriteFile(path, []byte("#!/nonexistent/kern-interpreter\n"), 0700); err != nil {
			t.Fatal(err)
		}
		_, _, dev := jitProject(t, src)
		refuse(t, dev, "INTERNAL", "did not start")
		works(t, dev)
	})
	t.Run("release", func(t *testing.T) {
		helper(t, "exit 0\n")
		_, _, dev := jitProject(t, src, "--opt=release")
		refuse(t, dev, "CLI_INVALID_FLAGS", "debug")
	})
	// $0 is the private name. The log is kept beside the helper itself.
	for name, c := range map[string]struct{ script, text string }{
		"reason": {`echo 'cannot link: x' >&2; exit 125`, "cannot link: x"},
		"silent": {`exit 0`, "did not start"},
		"killed": {`kill -9 $$`, "did not start"},
	} {
		t.Run(name, func(t *testing.T) {
			path := helper(t, "")
			if err := os.WriteFile(path, []byte("#!/bin/sh\nprintf X >> '"+path+".calls'\n"+c.script+"\n"), 0700); err != nil {
				t.Fatal(err)
			}
			_, _, dev := jitProject(t, src)
			refuse(t, dev, "INTERNAL", c.text)
			if got := calls(t, path); got != "X" {
				t.Fatalf("helper started %d times", len(got))
			}
			works(t, dev)
		})
	}
	t.Run("entered", func(t *testing.T) {
		path := helper(t, "")
		script := "#!/bin/sh\nprintf X >> '" + path + ".calls'\n: > \"$0.entered\"\nprintf partial\necho 'cannot link: x' >&2\nexit 9\n"
		if err := os.WriteFile(path, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		_, _, dev := jitProject(t, src)
		r := dev(runJIT)
		if r.OK || r.Result.Run == nil || r.Result.Run.Engine != "jit" || r.Result.Run.Status != 9 || r.Result.Run.Stdout != "partial" || len(r.Diagnostics) != 0 {
			t.Fatalf("entered program: %+v %v", r.Result, r.Diagnostics)
		}
		if got := calls(t, path); got != "X" {
			t.Fatalf("program started %d times", len(got))
		}
	})
}

// The runner alone, on objects the compiler would never give it.
func TestSelfhostJITRunner(t *testing.T) {
	runner := jitRunner(t)
	// Each source becomes one object of a bundle.
	stage := func(t *testing.T, sources ...string) (string, []string) {
		t.Helper()
		dir := t.TempDir()
		bundle := []byte("KERNJIT1\n")
		var objects []string
		for i, src := range sources {
			c, o := filepath.Join(dir, fmt.Sprintf("u%d.c", i)), filepath.Join(dir, fmt.Sprintf("u%d.o", i))
			if err := os.WriteFile(c, []byte(src), 0600); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command("clang", "-target", "arm64-apple-macosx", "-O0", "-c", "-o", o, c).CombinedOutput(); err != nil {
				t.Fatalf("clang: %v %s", err, out)
			}
			data, err := os.ReadFile(o)
			if err != nil {
				t.Fatal(err)
			}
			bundle = append(binary.LittleEndian.AppendUint64(bundle, uint64(len(data))), data...)
			objects = append(objects, o)
		}
		path := filepath.Join(dir, "suite")
		if err := os.WriteFile(path+".objects", bundle, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(runner, path); err != nil {
			t.Fatal(err)
		}
		return path, objects
	}
	start := func(path string, args ...string) (string, string, int) {
		cmd := exec.Command(path, args...)
		var out, errs strings.Builder
		cmd.Stdout, cmd.Stderr = &out, &errs
		_ = cmd.Run()
		return out.String(), errs.String(), cmd.ProcessState.ExitCode()
	}
	t.Run("common", func(t *testing.T) {
		// Force a tentative definition even on toolchains defaulting to -fno-common.
		path, _ := stage(t, `__attribute__((common, aligned(64))) int items[1024];`,
			`extern int items[1024];
int main(void) {
    if ((unsigned long)items % 64 || items[1023] != 0) return 1;
    items[1023] = 17;
    return items[1023];
}`)
		if out, errs, status := start(path); out != "" || errs != "" || status != 17 {
			t.Fatalf("common storage: %q %q %d", out, errs, status)
		}
	})
	t.Run("storage", func(t *testing.T) {
		const src = `#include <pthread.h>
#include <stdio.h>
static const int fixed[2] = {1, 2};
static int *const slot = (int *)fixed;
static int shared = 3;
static __thread int *target = &shared;
static __thread long row[5] = {5, 6, 7};
static __thread char big[70000];
static __thread _Alignas(64) int wide = 9;
static void *show(void *x) {
    row[1]++; big[69999]++;
    printf("%d %ld %ld %d %d %d\n", *target, row[1], row[4], big[69999], wide, (int)((unsigned long)&wide % 64));
    return x;
}
int main(int argc, char **argv) {
    pthread_t t; (void)argv;
    row[1] = 100; show(0);
    pthread_create(&t, 0, show, 0); pthread_join(t, 0); fflush(stdout);
    if (argc > 1) *(volatile int *)(argc > 2 ? (int *)&slot : slot) = 5;
    return 7;
}
`
		path, objects := stage(t, src)
		native := filepath.Join(t.TempDir(), "native")
		if out, err := exec.Command("clang", append(objects, "-o", native)...).CombinedOutput(); err != nil {
			t.Fatalf("clang: %v %s", err, out)
		}
		// With arguments the program writes to constant data and must fault.
		for i, args := range [][]string{nil, {"text"}, {"data", "const"}} {
			out, errs, status := start(path, args...)
			wantOut, _, wantStatus := start(native, args...)
			if out != wantOut || status != wantStatus || errs != "" || (i == 0) != (status == 7) {
				t.Errorf("%q: got %q %q %d, want %q %d", args, out, errs, status, wantOut, wantStatus)
			}
		}
	})
	for name, c := range map[string]struct {
		text    string
		sources []string
	}{
		"constructor": {"unsupported section __DATA,__mod_init_func", []string{"__attribute__((constructor)) static void f(void) {}\nint main(void) { return 0; }\n"}},
		"duplicate":   {"duplicate symbol _main", []string{"int main(void) { return 0; }\n", "int main(void) { return 1; }\n"}},
		"undefined":   {"_nowhere", []string{"void nowhere(void);\nint main(void) { nowhere(); return 0; }\n"}},
		"no-main":     {"_main", []string{"int other(void) { return 0; }\n"}},
		"section":     {"no section for section$start$__TEXT$__none", []string{"extern char lo __asm(\"section$start$__TEXT$__none\");\nint main(void) { return lo; }\n"}},
		// LLVM's own names must stay invisible to a program.
		"private": {"_LLVMContextCreate", []string{"void LLVMContextCreate(void);\nint main(void) { LLVMContextCreate(); return 0; }\n"}},
	} {
		t.Run(name, func(t *testing.T) {
			path, _ := stage(t, c.sources...)
			out, errs, status := start(path)
			if out != "" || status != 125 || !strings.Contains(errs, c.text) {
				t.Fatalf("got %q %q %d, want %q", out, errs, status, c.text)
			}
			if _, err := os.Stat(path + ".entered"); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("recorded a start: %v", err)
			}
		})
	}
	t.Run("bundle", func(t *testing.T) {
		path, _ := stage(t, "int main(void) { return 0; }\n")
		good, err := os.ReadFile(path + ".objects")
		if err != nil {
			t.Fatal(err)
		}
		if _, errs, status := start(path); status != 0 || errs != "" {
			t.Fatalf("control: %q %d", errs, status)
		}
		if err := os.Remove(path + ".entered"); err != nil {
			t.Fatal(err)
		}
		for name, data := range map[string][]byte{
			"empty": {}, "header": good[:5], "none": good[:9], "size": good[:12], "short": good[:len(good)-1],
			"foreign": append(append([]byte{}, good[:17]...), make([]byte, len(good)-17)...),
		} {
			if err := os.WriteFile(path+".objects", data, 0600); err != nil {
				t.Fatal(err)
			}
			if _, errs, status := start(path); status != 125 || !strings.Contains(errs, "kern-jit-runner: ") {
				t.Errorf("%s: %q %d", name, errs, status)
			}
		}
		if err := os.WriteFile(path+".objects", good, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path+".objects", 0666); err != nil {
			t.Fatal(err)
		}
		if _, errs, status := start(path); status != 125 || !strings.Contains(errs, "not a private file") {
			t.Errorf("writable: %q %d", errs, status)
		}
		if err := os.Remove(path + ".objects"); err != nil {
			t.Fatal(err)
		}
		if _, errs, status := start(path); status != 125 || !strings.Contains(errs, "cannot open") {
			t.Errorf("missing: %q %d", errs, status)
		}
		if _, err := os.Stat(path + ".entered"); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("recorded a start: %v", err)
		}
	})
}
