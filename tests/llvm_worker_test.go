package tests

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// buildLLVMWorker builds the real worker, or skips where LLVM's development
// files are not installed.
func buildLLVMWorker(t *testing.T) string {
	t.Helper()
	config := os.Getenv("LLVM_CONFIG")
	if config == "" {
		for _, name := range []string{"llvm-config", "llvm-config-18", "/opt/homebrew/opt/llvm/bin/llvm-config"} {
			if path, err := exec.LookPath(name); err == nil {
				config = path
				break
			}
		}
	}
	if config == "" {
		t.Skip("llvm-config is not installed")
	}
	ask := func(arg string) string {
		out, err := exec.Command(config, arg).Output()
		if err != nil {
			t.Fatalf("%s %s: %v", config, arg, err)
		}
		return strings.TrimSpace(string(out))
	}
	major, _, _ := strings.Cut(ask("--version"), ".")
	if n, err := strconv.Atoi(major); err != nil || n < 18 {
		t.Skipf("the worker needs LLVM 18, found %q", major)
	}
	if _, err := os.Stat(filepath.Join(ask("--includedir"), "llvm-c", "Core.h")); err != nil {
		t.Skipf("LLVM headers are not installed: %v", err)
	}
	worker := filepath.Join(t.TempDir(), "kern-llvm-worker")
	cmd := exec.Command("sh", "../tools/kern-llvm-worker/build.sh", worker)
	cmd.Env = append(os.Environ(), "LLVM_CONFIG="+config)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build worker: %v\n%s", err, out)
	}
	return worker
}

func llvmWorkerTriple(t *testing.T) string {
	switch runtime.GOOS + "/" + runtime.GOARCH {
	case "darwin/arm64":
		return "aarch64-apple-macosx"
	case "linux/amd64":
		return "x86_64-unknown-linux-gnu"
	case "linux/arm64":
		return "aarch64-unknown-linux-gnu"
	}
	t.Skip("no worker triple for this host")
	return ""
}

type llvmWorker struct {
	t      *testing.T
	cmd    *exec.Cmd
	in     io.WriteCloser
	out    io.Reader
	stderr bytes.Buffer
}

func startLLVMWorker(t *testing.T, path, triple, opt string) *llvmWorker {
	t.Helper()
	w := &llvmWorker{t: t, cmd: exec.Command(path, triple)}
	w.cmd.Env = append(os.Environ(), "KERN_LLVM_DEV_OPT="+opt)
	w.cmd.Stderr = &w.stderr
	var err error
	if w.in, err = w.cmd.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	if w.out, err = w.cmd.StdoutPipe(); err != nil {
		t.Fatal(err)
	}
	if err := w.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// A hung worker ends the read below instead of the whole test binary.
	timer := time.AfterFunc(time.Minute, func() { _ = w.cmd.Process.Kill() })
	t.Cleanup(func() {
		timer.Stop()
		_ = w.cmd.Process.Kill()
		_ = w.cmd.Wait()
	})
	if _, err := io.WriteString(w.in, "KERNLLVM2\n"); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *llvmWorker) request(input, output string) byte {
	w.t.Helper()
	if _, err := fmt.Fprintf(w.in, "%d\n%s%d\n%s", len(input), input, len(output), output); err != nil {
		w.t.Fatal(err)
	}
	var reply [1]byte
	if _, err := io.ReadFull(w.out, reply[:]); err != nil {
		w.t.Fatalf("no reply for %s: %v", input, err)
	}
	return reply[0]
}

// close ends the session and returns what the worker wrote to stderr.
func (w *llvmWorker) close() string {
	w.t.Helper()
	_ = w.in.Close()
	if extra, err := io.ReadAll(w.out); err != nil || len(extra) != 0 {
		w.t.Fatalf("after the last reply: %q, %v", extra, err)
	}
	if err := w.cmd.Wait(); err != nil {
		w.t.Fatalf("worker exit: %v\n%s", err, w.stderr.String())
	}
	return w.stderr.String()
}

// The worker keeps state between requests, so an object must not depend on
// what the same process compiled, or failed to compile, before it.
func TestLLVMWorkerSession(t *testing.T) {
	t.Parallel()
	worker := buildLLVMWorker(t)
	triple := llvmWorkerTriple(t)
	for _, opt := range []string{"0", "1"} {
		t.Run("opt="+opt, func(t *testing.T) {
			checkLLVMWorkerSession(t, worker, triple, opt)
		})
	}
}

func checkLLVMWorkerSession(t *testing.T, worker, triple, opt string) {
	t.Helper()
	dir := t.TempDir()
	header := "target triple = \"" + triple + "\"\n"
	write := func(name, text string) string {
		path := filepath.Join(dir, name+".ll")
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}

	good := map[string]string{
		"trap": header + `
@file = private unnamed_addr constant [7 x i8] c"a.kern\00"
declare void @kern_trap(i32, i64, i64, ptr)
define i64 @add(i64 %a, i64 %b) {
  %r = call { i64, i1 } @llvm.sadd.with.overflow.i64(i64 %a, i64 %b)
  %o = extractvalue { i64, i1 } %r, 1
  br i1 %o, label %bad, label %ok
bad:
  call void @kern_trap(i32 1, i64 70000, i64 70005, ptr @file)
  unreachable
ok:
  %v = extractvalue { i64, i1 } %r, 0
  ret i64 %v
}
declare { i64, i1 } @llvm.sadd.with.overflow.i64(i64, i64)
`,
		"aggregate": header + `
%P = type { i64, double, [3 x i32] }
@table = internal global [2 x ptr] [ptr @get, ptr @used]
@local = thread_local global i32 7
define internal double @get(ptr %p) {
  %v = load %P, ptr %p
  %d = extractvalue %P %v, 1
  %s = call double @llvm.sqrt.f64(double %d)
  ret double %s
}
define internal double @used(ptr %p) { ret double 1.5 }
define internal i32 @unused() { ret i32 3 }
define ptr @entry(i64 %i) {
  %p = getelementptr [2 x ptr], ptr @table, i64 0, i64 %i
  %f = load ptr, ptr %p
  ret ptr %f
}
declare double @llvm.sqrt.f64(double)
`,
		// Other subtarget features must not reach the next module.
		"features": header + `
define i32 @plain(i32 %a) { %r = mul i32 %a, 12345
  ret i32 %r }
define <4 x float> @vector(<4 x float> %a) noinline "no-builtins" "target-features"="+crc" {
  %r = fadd <4 x float> %a, %a
  ret <4 x float> %r }
`,
		"empty": header,
	}
	bad := map[string]struct{ text, reason string }{
		"syntax": {header + "define i32 @f( {", "invalid IR"},
		"triple": {"target triple = \"wasm32-unknown-unknown\"\ndefine void @f() { ret void }\n", "module is for another target"},
		// globaldce would drop this body, so it must be verified before that.
		"unreachable": {header + `
define internal i32 @unused() {
  %a = add i32 %b, 1
  %b = add i32 1, 1
  ret i32 %a
}
define void @f() { ret void }
`, "invalid module"},
		// Force the assembler to see the bad instruction. AArch64 GlobalISel
		// can discard unused inline asm without side effects even at -O0.
		"asm": {header + "define void @f() { call void asm sideeffect \"not an instruction\", \"\"()\n ret void }\n", "error"},
	}

	order := []string{"trap", "aggregate", "features", "empty"}
	inputs, want := map[string]string{}, map[string][]byte{}
	for _, name := range order {
		inputs[name] = write(name, good[name])
		w := startLLVMWorker(t, worker, triple, opt)
		output := filepath.Join(dir, name+".fresh.o")
		if reply := w.request(inputs[name], output); reply != '1' {
			t.Fatalf("%s: reply %q\n%s", name, reply, w.close())
		}
		w.close()
		object, err := os.ReadFile(output)
		if err != nil || len(object) == 0 {
			t.Fatalf("%s: %d bytes, %v", name, len(object), err)
		}
		want[name] = object
	}

	w := startLLVMWorker(t, worker, triple, opt)
	n := 0
	compile := func(name string) {
		t.Helper()
		n++
		output := filepath.Join(dir, fmt.Sprintf("session-%d.o", n))
		if reply := w.request(inputs[name], output); reply != '1' {
			t.Fatalf("%s: reply %q\n%s", name, reply, w.close())
		}
		object, err := os.ReadFile(output)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(object, want[name]) {
			t.Fatalf("request %d: %s differs from the object a new worker writes", n, name)
		}
	}
	// Every ordered pair of modules, including a module after itself.
	for _, first := range order {
		for _, second := range order {
			compile(first)
			compile(second)
		}
	}
	reasons := []string{}
	for _, name := range []string{"syntax", "triple", "unreachable", "asm"} {
		input := write(name, bad[name].text)
		output := filepath.Join(dir, name+".o")
		for range 2 {
			if reply := w.request(input, output); reply != '0' {
				t.Fatalf("%s: reply %q, want a failure", name, reply)
			}
			if _, err := os.Stat(output); !os.IsNotExist(err) {
				t.Fatalf("%s: a failed request left an object: %v", name, err)
			}
			reasons = append(reasons, bad[name].reason)
		}
		for _, next := range order {
			compile(next)
		}
	}
	if reply := w.request(inputs["trap"], filepath.Join(dir, "missing", "x.o")); reply != '0' {
		t.Fatalf("unwritable output: reply %q", reply)
	}
	compile("trap")

	stderr := w.close()
	for _, reason := range reasons {
		_, rest, found := strings.Cut(stderr, "kern-llvm-worker: "+reason)
		if !found {
			t.Fatalf("stderr is missing %q in order:\n%s", reason, stderr)
		}
		stderr = rest
	}
}
