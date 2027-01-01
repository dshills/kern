package tests

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestLLVMWorkerBatch(t *testing.T) {
	worker, triple := buildLLVMWorker(t), llvmWorkerTriple(t)
	dir := t.TempDir()
	args := []string{"--batch", triple}
	var main strings.Builder
	main.WriteString("int main(void) {\n")
	objects := []string{}
	for i := 0; i < 16; i++ {
		src := filepath.Join(dir, fmt.Sprintf("unit %d.ll", i))
		ir := fmt.Sprintf("target triple = %q\ndefine i32 @unit%d() { ret i32 %d }\n", triple, i, i)
		if err := os.WriteFile(src, []byte(ir), 0600); err != nil {
			t.Fatal(err)
		}
		args = append(args, src, src+".o")
		objects = append(objects, src+".o")
		fmt.Fprintf(&main, "extern int unit%d(void); if (unit%d() != %d) return 1;\n", i, i, i)
	}
	main.WriteString("return 0; }\n")
	if out, err := exec.Command(worker, args...).CombinedOutput(); err != nil || string(out) != "KERNBATCH1\n" {
		t.Fatalf("batch: %v %s", err, out)
	}
	app := filepath.Join(dir, "app")
	cc := exec.Command("clang", append(objects, "-x", "c", "-", "-o", app)...)
	cc.Stdin = strings.NewReader(main.String())
	if out, err := cc.CombinedOutput(); err != nil {
		t.Fatalf("link: %v %s", err, out)
	}
	if err := exec.Command(app).Run(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]string{args[:4], args[:5], append(args, args[2:4]...), append(args[:4:4], filepath.Join(dir, "missing.ll"), objects[1])} {
		if out, err := exec.Command(worker, bad...).CombinedOutput(); err == nil || bytes.Contains(out, []byte("KERNBATCH1")) {
			t.Fatalf("bad batch accepted: %v %s", err, out)
		}
	}
}

func TestSelfhostBatchCodegen(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" || runtime.NumCPU() < 2 {
		t.Skip("needs parallel Linux x86-64 codegen")
	}
	compiler := frontBinary(t)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	trace := filepath.Join(dir, "trace")
	wrapper := filepath.Join(dir, "batch helper")
	script := `#!/bin/sh
echo "$1 $2" >> "$TRACE"
case "$MODE" in
    fail) exit 7 ;;
    missing) echo KERNBATCH1 ;;
    noisy) echo warning >&2; echo KERNBATCH1 ;;
    broken) shift 2; while [ "$#" -gt 0 ]; do echo broken > "$2"; shift 2; done; echo KERNBATCH1 ;;
    unlinkable)
        shift 2
        clang -x c -c /dev/null -o empty.o || exit 1
        while [ "$#" -gt 0 ]; do cp empty.o "$2"; shift 2; done
        echo KERNBATCH1 ;;
    real)
        "$WORKER" "$@" || exit 1
        echo completed >> "$TRACE" ;;
esac
`
	if err := os.WriteFile(wrapper, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	build := func(t *testing.T, mode string, expect bool, flags ...string) {
		t.Helper()
		if err := os.WriteFile(trace, nil, 0600); err != nil {
			t.Fatal(err)
		}
		app := filepath.Join(t.TempDir(), "ksort")
		args := append([]string{"build", "-o", app}, flags...)
		cmd := exec.Command(compiler, append(args, filepath.Join(root, "examples/ksort/ksort.kern"))...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "KERN_ROOT="+root, "KERN_LLVM_BATCH="+wrapper, "TRACE="+trace, "MODE="+mode, "KERN_NO_RUNTIME_CACHE=", "KERN_CODEGEN_JOBS=4")
		if out, err := cmd.CombinedOutput(); err != nil || len(out) != 0 {
			t.Fatalf("build: %v %s", err, out)
		}
		calls, err := os.ReadFile(trace)
		if err != nil {
			t.Fatal(err)
		}
		want := ""
		if expect {
			want = "--batch x86_64-unknown-linux-gnu\n"
		}
		if mode == "real" {
			want += "completed\n"
		}
		if string(calls) != want {
			t.Fatalf("helper calls %q, want %q", calls, want)
		}
		run := exec.Command(app, "-r")
		run.Stdin = strings.NewReader("cat\napple\ncat\n")
		if out, err := run.CombinedOutput(); err != nil || string(out) != "cat\ncat\napple\n" {
			t.Fatalf("run: %v %s", err, out)
		}
	}
	for _, mode := range []string{"fail", "missing", "noisy", "broken", "unlinkable"} {
		t.Run(mode, func(t *testing.T) { build(t, mode, true, "--opt=debug") })
	}
	build(t, "fail", false, "--opt=release")
	build(t, "fail", false, "--opt=debug", "--cache="+filepath.Join(dir, "cache"))
	t.Run("real", func(t *testing.T) {
		t.Setenv("WORKER", buildLLVMWorker(t))
		build(t, "real", true, "--opt=debug")
	})
}
