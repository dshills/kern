package tests

import (
	"bytes"
	"context"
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
