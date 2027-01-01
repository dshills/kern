package tests

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Count actual Clang compilations across separate compiler processes.
// A cache hit still has to check, link, publish and run the right program.
func TestSelfhostBuildCache(t *testing.T) {
	dir, write, request := selfhostJSONProject(t)
	if ds := request(2, nil, "build", "--cache="); len(ds) != 1 || ds[0].Code != "CLI_INVALID_FLAGS" {
		t.Fatalf("empty cache path: %+v", ds)
	}
	front := frontBinary(t)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Fatal(err)
	}
	const wrapper = `#!/bin/sh
case " $* " in
    *" -### "*)
        if test -f no-probe; then exit 1; fi
        if test -f changed-job; then echo "new SDK" >&2; fi
        ;;
    *" -E "*|*" -x cpp-output "*) ;;
    *" -c "*) echo compile >> jobs ;;
    *) echo link >> jobs ;;
esac
exec "$REAL_CLANG" "$@"
`
	install := func(script string) {
		t.Helper()
		write("clang", script)
		if err := os.Chmod(filepath.Join(dir, "clang"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	install(wrapper)
	// A warm hit must work even when the host has no checksum utility.
	for _, tool := range []string{"sha256sum", "shasum"} {
		write(tool, "#!/bin/sh\necho external-digest >> jobs\nexit 1\n")
		if err := os.Chmod(filepath.Join(dir, tool), 0700); err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, path))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	const cache = "--cache=private objects"
	build := func(want string, compiles int, flags ...string) {
		t.Helper()
		write("jobs", "")
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, front, append([]string{"build", "-o", "product"}, flags...)...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "KERN_ROOT="+root, "REAL_CLANG="+clang, "PATH="+dir+":"+os.Getenv("PATH"), "KERN_ALLOC_REPORT=0")
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v\n%.500s", flags, err, output)
		}
		if jobs := string(read("jobs")); jobs != strings.Repeat("compile\n", compiles)+"link\n" {
			t.Fatalf("%v: expected %d LLVM jobs and one link, got %q", flags, compiles, jobs)
		}
		result, err := exec.CommandContext(ctx, filepath.Join(dir, "product")).Output()
		if err != nil || string(result) != want {
			t.Fatalf("%v: got %q, %v, want %q", flags, result, err, want)
		}
	}
	write("kern.mod", `{"entry":"app.kern"}`)
	var src strings.Builder
	src.WriteString("module app\nthread_local value: u64 = 42u64\nfunc main(){ print_u64(value) }\n")
	for i := 0; i < 36; i++ {
		fmt.Fprintf(&src, "func spare%d() {}\n", i)
	}
	write("app.kern", src.String())
	build("42", 2, cache)
	build("42", 0, cache)
	entries, err := filepath.Glob(filepath.Join(dir, "private objects", "kern-llvm-v1", "*.obj"))
	if err != nil || len(entries) != 2 {
		t.Fatalf("cache entries: %v, %v", entries, err)
	}
	first := filepath.Join("private objects", "kern-llvm-v1", filepath.Base(entries[0]))
	second := filepath.Join("private objects", "kern-llvm-v1", filepath.Base(entries[1]))
	a, b := read(first), read(second)
	for name, entry := range map[string][]byte{first: a, second: b} {
		if len(entry) <= 64 {
			t.Fatalf("short cache entry %s", name)
		}
		sum := sha256.Sum256(append([]byte(filepath.Base(name)), entry[64:]...))
		if string(entry[:64]) != fmt.Sprintf("%x", sum) {
			t.Fatalf("incompatible v1 digest in %s", name)
		}
	}
	write(first, string(b))
	write(second, string(a))
	build("42", 2, cache)
	write(first, "short")
	build("42", 1, cache)
	build("42", 0, cache)
	damaged := read(first)
	damaged[len(damaged)-1] ^= 1
	write(first, string(damaged))
	build("42", 1, cache)
	write("app.kern", strings.Replace(src.String(), "42u64", "43u64", 1))
	build("43", 1, cache)
	write("app.kern", src.String())
	build("42", 0, cache)
	write("changed-job", "")
	build("42", 2, cache)
	build("42", 0, cache)
	install(wrapper + "\n# changed driver\n")
	build("42", 2, cache)
	build("42", 0, cache)
	build("42", 2, cache, "--opt=release")
	build("42", 0, cache, "--opt=release")
	// An explicit LLVM dump or C companion uses the normal single Clang job.
	build("42", 0, cache, "--emit-llvm=app.ll")
	if !bytes.Contains(read("app.ll"), []byte("define ")) {
		t.Fatal("missing LLVM output")
	}
	write("extra.c", "int extra(void){return 1;}\n")
	build("42", 0, cache, "--c-source=extra.c")
	write("unusable", "file")
	build("42", 2, "--cache=unusable")
	write("no-probe", "")
	build("42", 2, cache)
	before := read("product")
	write("app.kern", "module app\nfunc broken(\n")
	cmd := exec.CommandContext(t.Context(), front, "build", "-o", "product", cache)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "KERN_ROOT="+root)
	if output, err := cmd.CombinedOutput(); err == nil || !bytes.Contains(output, []byte("SYNTAX")) || !bytes.Equal(before, read("product")) {
		t.Fatalf("broken edit: %v %.300s", err, output)
	}
}

// Count support compilations independently of the cache implementation.
// Change both included and probed headers and check the resulting binary.
func TestSelfhostRuntimeCache(t *testing.T) {
	t.Run("explicit", func(t *testing.T) { testRuntimeCache(t, true) })
	t.Run("automatic", func(t *testing.T) { testRuntimeCache(t, false) })
}

func testRuntimeCache(t *testing.T, explicit bool) {
	dir, write, _ := selfhostJSONProject(t)
	root, std, helper := privateRuntime(t, dir, write)
	front := frontBinary(t)
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Fatal(err)
	}
	write("clang", `#!/bin/sh
# Only the separate runtime job should optimize for size. Its probe,
# preprocessing and compilation must use the same release flags.
case " $* " in
    *" -E "*|*" -x cpp-output "*)
        case " $* " in
            *" -DKERN_RELEASE "*) case " $* " in *" -Os "*) ;; *) exit 91 ;; esac ;;
            *" -Os "*) exit 92 ;;
        esac ;;
    *" -Os "*) exit 92 ;;
esac
case " $* " in
    *" -### "*)
        if test -f new-job; then echo "changed compilation job" >&2; fi
        if test -f no-probe; then exit 1; fi
        ;;
    *" -E "*)
        if test -f no-preprocess; then exit 1; fi
        case " $* " in *"/test_runner.c "*) if test -f no-runner-probe; then exit 1; fi ;; esac
        if test -f next-header; then
            "$REAL_CLANG" "$@" || exit 1
            mv next-header private/runtime/hosted/src/marker.h
            exit $?
        fi
        ;;
    *" -x ir "*|*"program.ll "*)
        if test -f fail-program; then exit 1; fi
        case " $* " in *".c "*) echo runtime >> jobs ;; esac
        ;;
    *" -x cpp-output "*|*".c "*) echo runtime >> jobs ;;
esac
exec "$REAL_CLANG" "$@"
`)
	if err := os.Chmod(filepath.Join(dir, "clang"), 0700); err != nil {
		t.Fatal(err)
	}
	const src = "private/runtime/hosted/src/"
	data, err := os.ReadFile(filepath.Join(dir, src, "kern_rt.c"))
	if err != nil {
		t.Fatal(err)
	}
	write(src+"kern_rt.c", string(data)+`
#include "marker.h"
#if __has_include("local_marker.h")
#include "local_marker.h"
#endif
uint64_t runtime_mark(void) {
    // Identity tags are zero only when the release runtime was selected.
    if (kern_next_identity() == 0) return VALUE + 1000;
#ifdef KERN_TEST_HOOKS
    return VALUE + 100;
#else
    return VALUE;
#endif
}
`)
	write(src+"marker.h", "#define VALUE 42\n")
	write("kern.mod", `{"entry":"app.kern"}`)
	write("app.kern", `module app
extern "C" func runtime_mark() -> u64
contract { requires "private runtime defines runtime_mark" }
func main() { unsafe { print_u64(runtime_mark()) } }
`)
	write("app_test.kern", "module app\nfunc test_ok() { expect(true) }\n")
	binary := filepath.Join(dir, "app")
	disable := ""
	args := []string{"build", "--root", root, "--std", std, "-o", binary}
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	if explicit {
		cache = filepath.Join(dir, "private objects")
		args = append(args, "--cache=private objects")
	}
	// Release and Linux x86-64 debug builds use three parts when each
	// has a CPU. An explicit cache overlaps them with one LLVM unit.
	t.Setenv("KERN_CODEGEN_JOBS", "")
	cold, coldCache := 1, 1
	if runtime.NumCPU() >= 3 {
		cold = 3
	}
	if runtime.NumCPU() >= 4 {
		coldCache = 3
	}
	if explicit {
		cold = coldCache
	}
	compile := func(ctx context.Context, flags ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, front, append(args, flags...)...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "KERN_NO_RUNTIME_CACHE="+disable, "REAL_CLANG="+clang,
			"PATH="+dir+":"+os.Getenv("PATH"), "TMPDIR="+dir, "KERN_ALLOC_REPORT=0")
		return cmd.CombinedOutput()
	}
	build := func(want string, jobs int, flags ...string) {
		t.Helper()
		write("jobs", "")
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		if output, err := compile(ctx, flags...); err != nil {
			t.Fatalf("%v: %v %.500s", flags, err, output)
		}
		output, err := exec.CommandContext(ctx, binary).Output()
		if err != nil || string(output) != want {
			t.Fatalf("%v: got %q, %v, want %q", flags, output, err, want)
		}
		log, err := os.ReadFile(filepath.Join(dir, "jobs"))
		if err != nil || string(log) != strings.Repeat("runtime\n", jobs) {
			t.Fatalf("%v: want %d support compilations, got %q, %v", flags, jobs, log, err)
		}
	}
	debugCold := 1
	if runtime.GOOS == "linux" && runtime.GOARCH == "amd64" {
		debugCold = cold
	}
	build("42", debugCold)
	build("42", 0)
	entries, err := filepath.Glob(filepath.Join(cache, "kern-runtime-v1/*.obj"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("runtime entries %v, %v", entries, err)
	}
	if err := os.WriteFile(entries[0], []byte("truncated"), 0600); err != nil {
		t.Fatal(err)
	}
	build("42", debugCold)
	build("42", 0)
	// An edit after preprocessing must affect the next build, and must
	// never publish the new object under the previous snapshot's key.
	write(src+"marker.h", "#define VALUE 41\n")
	write("next-header", "#define VALUE 43\n")
	build("41", debugCold)
	build("43", debugCold)
	build("43", 0)
	write(src+"marker.h", "#define VALUE 41\n")
	build("41", 0)
	write(src+"local_marker.h", "#undef VALUE\n#define VALUE 44\n")
	build("44", debugCold)
	build("144", debugCold, "--test-hooks")
	build("144", 0, "--test-hooks")
	build("1044", cold, "--opt=release")
	build("1044", 0, "--opt=release")
	if !explicit {
		// Reproduce the local compiler installation using an isolated
		// smoke build. Keep the user cache empty for the first link.
		seed := t.TempDir()
		build("1044", coldCache, "--opt=release", "--cache="+seed)
		files, err := filepath.Glob(filepath.Join(seed, "kern-runtime-v1/*.obj"))
		if err != nil || len(files) != 1 {
			t.Fatalf("smoke build objects: %v, %v", files, err)
		}
		boot := filepath.Join(root, "dist", "bootstrap")
		if err := os.MkdirAll(boot, 0700); err != nil {
			t.Fatal(err)
		}
		installed := filepath.Join(boot, "kern-runtime-release.obj")
		if err := os.Rename(files[0], installed); err != nil {
			t.Fatal(err)
		}
		empty := t.TempDir()
		t.Setenv("XDG_CACHE_HOME", empty)
		build("1044", 0, "--opt=release")
		if entries, err := os.ReadDir(filepath.Join(empty, "kern-runtime-v1")); err != nil || len(entries) != 0 {
			t.Fatalf("expected empty runtime cache: %v, %v", entries, err)
		}
		build("1044", coldCache, "--opt=release", "--cache="+seed)
		disable = "1"
		build("1044", 1, "--opt=release")
		disable = ""
		build("144", debugCold, "--test-hooks")
		write("new-job", "")
		build("1044", cold, "--opt=release")
		if err := os.Remove(filepath.Join(dir, "new-job")); err != nil {
			t.Fatal(err)
		}
		write(src+"local_marker.h", "#undef VALUE\n#define VALUE 45\n")
		build("1045", cold, "--opt=release")
		write(src+"local_marker.h", "#undef VALUE\n#define VALUE 44\n")
		build("1044", 0, "--opt=release")
		if err := os.WriteFile(installed, []byte("truncated"), 0600); err != nil {
			t.Fatal(err)
		}
		build("1044", cold, "--opt=release")
		build("1044", 0, "--opt=release")
		t.Setenv("XDG_CACHE_HOME", cache)
	}
	const pass = "PASS app.test_ok\n"
	build(pass, 1, "--tests")
	build(pass, 0, "--tests")
	// A failed second preprocessor must pass the original runner to
	// Clang, while the independently validated runtime stays cached.
	write("no-runner-probe", "")
	build(pass, 1, "--tests")
	if err := os.Remove(filepath.Join(dir, "no-runner-probe")); err != nil {
		t.Fatal(err)
	}
	build(pass, 0, "--tests")
	write("private/selfhost/test_runner.c", helper+"\nint changed_runner = 1;\n")
	build(pass, 1, "--tests")
	disable = "1"
	build("44", 1)
	disable = ""
	build("44", 0)
	// A failed LLVM job must join the support worker before cleanup.
	write("fail-program", "")
	write("app.kern", "module app\nfunc main(){ print_u64(999u64) }\n")
	if output, err := compile(t.Context()); err == nil || !bytes.Contains(output, []byte("clang failed")) {
		t.Fatalf("expected LLVM compilation failure, got %v %.500s", err, output)
	}
	if files, err := filepath.Glob(filepath.Join(dir, "kern-build-*")); err != nil || len(files) != 0 {
		t.Fatalf("left scratch files %v, %v", files, err)
	}
	if output, err := exec.CommandContext(t.Context(), binary).Output(); err != nil || string(output) != "44" {
		t.Fatalf("failed update changed executable: %v %q", err, output)
	}
	if err := os.Remove(filepath.Join(dir, "fail-program")); err != nil {
		t.Fatal(err)
	}
	// The same preprocessed source can produce a different object when
	// Clang's effective flags change. A failed probe must bypass reuse.
	write("new-job", "")
	build("999", debugCold)
	build("999", 0)
	write("no-probe", "")
	build("999", 1)
	if err := os.Remove(filepath.Join(dir, "no-probe")); err != nil {
		t.Fatal(err)
	}
	write("no-preprocess", "")
	build("999", 1)
}

// Parts are an implementation detail of a cold miss. Any problem with one
// has to end in the ordinary whole compilation, and every cached form has
// to link the same program.
func TestSelfhostRuntimeParts(t *testing.T) {
	t.Run("release", func(t *testing.T) { testRuntimeParts(t, "--opt=release") })
	if runtime.GOOS == "linux" && runtime.GOARCH == "amd64" {
		t.Run("debug", func(t *testing.T) { testRuntimeParts(t, "--opt=debug") })
	}
}

func testRuntimeParts(t *testing.T, opt string) {
	if runtime.NumCPU() < 4 {
		t.Skip("needs a CPU for the LLVM unit and each runtime part")
	}
	dir, write, _ := selfhostJSONProject(t)
	root, std, _ := privateRuntime(t, dir, write)
	front := frontBinary(t)
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Fatal(err)
	}
	// Runtime inputs end in .o.i for a part and in .i for the whole.
	write("clang", `#!/bin/sh
case " $* " in
    *" -### "*|*" -E "*) ;;
    *" -x cpp-output "*".o.i "*)
        echo part >> jobs
        case " $* " in *".1.o.i "*)
            if test -f fail-part; then echo "broken part" >&2; exit 1; fi
            if test -f warn-part; then echo "suspicious part" >&2; fi
        esac ;;
    *" -x cpp-output "*) echo whole >> jobs ;;
esac
exec "$REAL_CLANG" "$@"
`)
	if err := os.Chmod(filepath.Join(dir, "clang"), 0700); err != nil {
		t.Fatal(err)
	}
	// Reach state that one part defines and another uses.
	write("app.kern", `module app
import "std/io"
import "std/process"
func main() {
    print_str("first ")
    match process.Command.new("true").status() {
        Ok(s) => { if s.success() { print_str("child ") } }
        Err(e) => print_str("failed ")
    }
    match io.write_stdout("last") { Ok(u) => {}; Err(e) => {} }
}
`)
	build := func(cache, jobs, want string) {
		t.Helper()
		write("jobs", "")
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, front, "build", "--root", root, "--std", std, opt, "--cache="+cache, "-o", "app", "app.kern")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "REAL_CLANG="+clang, "PATH="+dir+":"+os.Getenv("PATH"),
			"KERN_NO_RUNTIME_CACHE=", "KERN_CODEGEN_JOBS="+jobs, "KERN_ALLOC_REPORT=0")
		if output, err := cmd.CombinedOutput(); err != nil || len(output) != 0 {
			t.Fatalf("build: %v %.500s", err, output)
		}
		if output, err := exec.CommandContext(ctx, filepath.Join(dir, "app")).Output(); err != nil || string(output) != "first child last" {
			t.Fatalf("program: %q, %v", output, err)
		}
		log, err := os.ReadFile(filepath.Join(dir, "jobs"))
		if err != nil || string(log) != want {
			t.Fatalf("job log: got %q, %v, want %q", log, err, want)
		}
	}
	entry := func(cache string) string {
		t.Helper()
		files, err := filepath.Glob(filepath.Join(cache, "kern-runtime-v1", "*.obj"))
		if err != nil || len(files) != 1 {
			t.Fatalf("runtime entries: %v, %v", files, err)
		}
		return files[0]
	}
	const parts, whole = "part\npart\npart\n", "whole\n"
	split := t.TempDir()
	build(split, "", parts)
	build(split, "", "")
	build(split, "1", "")

	// Mutable state must have one definition across the parts.
	data, err := os.ReadFile(entry(split))
	if err != nil {
		t.Fatal(err)
	}
	data = data[64:]
	owner := map[string]int{}
	for i := 0; i < 3; i++ {
		head, tail, ok := bytes.Cut(data, []byte("\n"))
		size, err := strconv.Atoi(string(head))
		if !ok || err != nil || size > len(tail) {
			t.Fatalf("part %d: bad length %.20q", i, head)
		}
		object := filepath.Join(dir, "part.o")
		if err := os.WriteFile(object, tail[:size], 0600); err != nil {
			t.Fatal(err)
		}
		data = tail[size:]
		symbols, err := exec.CommandContext(t.Context(), "nm", object).Output()
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(symbols), "\n") {
			f := strings.Fields(line)
			if len(f) < 2 || !strings.Contains("bBdDsSC", f[len(f)-2]) || !strings.Contains(f[len(f)-1], "kern_") {
				continue
			}
			if first, dup := owner[f[len(f)-1]]; dup {
				t.Errorf("%s has a copy in parts %d and %d", f[len(f)-1], first, i)
			}
			owner[f[len(f)-1]] = i
		}
	}
	if len(data) != 0 || len(owner) < 10 {
		t.Fatalf("%d trailing bytes, %d variables", len(data), len(owner))
	}

	build(t.TempDir(), "4", parts)
	// Without a spare CPU for each part the runtime stays in one process.
	// Its object remains valid when more jobs are allowed again.
	capped := t.TempDir()
	build(capped, "3", whole)
	build(capped, "", "")
	entry(capped)
	for _, problem := range []string{"fail-part", "warn-part"} {
		write(problem, "")
		cache := t.TempDir()
		build(cache, "", parts+whole)
		build(cache, "", "")
		entry(cache)
		if err := os.Remove(filepath.Join(dir, problem)); err != nil {
			t.Fatal(err)
		}
	}
	// A damaged packed entry is replaced, never linked.
	if err := os.Truncate(entry(split), 4096); err != nil {
		t.Fatal(err)
	}
	build(split, "", parts)
	build(split, "", "")
	// An unknown layout compiles as one unit.
	main := filepath.Join(root, "runtime", "hosted", "src", "kern_rt.c")
	text, err := os.ReadFile(main)
	if err != nil {
		t.Fatal(err)
	}
	inline, err := os.ReadFile(filepath.Join(filepath.Dir(main), "rt_rand.c"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(main, bytes.Replace(text, []byte("#include \"rt_rand.c\"\n"), inline, 1), 0600); err != nil {
		t.Fatal(err)
	}
	build(t.TempDir(), "", whole)
}

// Two projects can share the hosted runtime without sharing any application
// objects. Use the real HOME fallback with a disposable home directory.
func TestSelfhostRuntimeCacheProjects(t *testing.T) {
	tools, write, _ := selfhostJSONProject(t)
	t.Setenv("KERN_FRONT", frontBinary(t))
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Fatal(err)
	}
	write("clang", `#!/bin/sh
case " $* " in
    *" -### "*|*" -E "*) ;;
    *" -x cpp-output "*) echo compile >> jobs ;;
    *"kern_rt.c "*) echo direct >> jobs ;;
esac
exec "$REAL_CLANG" "$@"
`)
	if err := os.Chmod(filepath.Join(tools, "clang"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", "")
	t.Setenv("KERN_NO_RUNTIME_CACHE", "")
	t.Setenv("REAL_CLANG", clang)
	t.Setenv("PATH", tools+":"+os.Getenv("PATH"))
	homeCache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	build := func(value, want string) {
		t.Helper()
		dir := t.TempDir()
		text := "module demo\nfunc main() { print_u64(" + value + "u64) }\n"
		if err := os.WriteFile(filepath.Join(dir, "app.kern"), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		sourceCommand(t, dir, nil, 0, "build", "-o", "app", "app.kern")
		output, err := exec.CommandContext(t.Context(), filepath.Join(dir, "app")).Output()
		if err != nil || string(output) != value {
			t.Fatalf("program: %q, %v", output, err)
		}
		jobs, err := os.ReadFile(filepath.Join(dir, "jobs"))
		if (err != nil && !os.IsNotExist(err)) || string(jobs) != want {
			t.Fatalf("job log: %q, %v, want %q", jobs, err, want)
		}
		if _, err := os.Stat(filepath.Join(dir, "relative")); !os.IsNotExist(err) {
			t.Fatal("created project-local cache")
		}
	}
	t.Setenv("KERN_CODEGEN_JOBS", "")
	cold := "compile\n"
	if runtime.GOOS == "linux" && runtime.GOARCH == "amd64" && runtime.NumCPU() >= 3 {
		cold = strings.Repeat(cold, 3)
	}
	build("41", cold)
	build("42", "")
	entries, err := os.ReadDir(filepath.Join(homeCache, "kern-runtime-v1"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected one shared runtime object: %v, %v", entries, err)
	}
	if _, err := os.Stat(filepath.Join(homeCache, "kern-llvm-v1")); !os.IsNotExist(err) {
		t.Fatal("persisted application IR")
	}
	t.Setenv("XDG_CACHE_HOME", "relative")
	build("43", "direct\n")
	t.Setenv("XDG_CACHE_HOME", filepath.Join(tools, "clang"))
	build("44", "direct\n")
	public := t.TempDir()
	if err := os.Chmod(public, 0777); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CACHE_HOME", public)
	build("45", "direct\n")
	if _, err := os.Stat(filepath.Join(public, "kern-runtime-v1")); !os.IsNotExist(err) {
		t.Fatal("used a public cache root")
	}
}
