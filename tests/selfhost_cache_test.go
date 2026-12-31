package tests

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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
	dir, write, _ := selfhostJSONProject(t)
	root, std, helper := privateRuntime(t, dir, write)
	front := frontBinary(t)
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Fatal(err)
	}
	write("clang", `#!/bin/sh
case " $* " in
    *" -### "*) ;;
    *" -E "*)
        if test -f no-preprocess; then exit 1; fi
        if test -f next-header; then
            "$REAL_CLANG" "$@" || exit 1
            mv next-header private/runtime/hosted/src/marker.h
            exit $?
        fi
        ;;
    *" -x ir "*) if test -f fail-program; then exit 1; fi ;;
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
	args := []string{"build", "--root", root, "--std", std, "--cache=private objects", "-o", binary}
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
	build("42", 1)
	build("42", 0)
	entries, err := filepath.Glob(filepath.Join(dir, "private objects/kern-runtime-v1/*.obj"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("runtime entries %v, %v", entries, err)
	}
	if err := os.WriteFile(entries[0], []byte("truncated"), 0600); err != nil {
		t.Fatal(err)
	}
	build("42", 1)
	build("42", 0)
	// An edit after preprocessing must affect the next build, and must
	// never publish the new object under the previous snapshot's key.
	write(src+"marker.h", "#define VALUE 41\n")
	write("next-header", "#define VALUE 43\n")
	build("41", 1)
	build("43", 1)
	build("43", 0)
	write(src+"marker.h", "#define VALUE 41\n")
	build("41", 0)
	write(src+"local_marker.h", "#undef VALUE\n#define VALUE 44\n")
	build("44", 1)
	build("144", 1, "--test-hooks")
	build("144", 0, "--test-hooks")
	build("44", 1, "--opt=release")
	build("44", 0, "--opt=release")
	const pass = "PASS app.test_ok\n"
	build(pass, 1, "--tests")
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
	write("no-preprocess", "")
	build("999", 1)
}
