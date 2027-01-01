package tests

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/backend/native"
)

const workerHelperEnv = "KERN_TEST_LLVM_WORKER_HELPER"

// Subprocess entry point invoked by the fake KERN_LLVM_WORKER wrapper script.
// Calls os.Exit directly so testing never writes PASS to the worker's stdout.
func TestSelfhostWorkerHelper(t *testing.T) {
	if os.Getenv(workerHelperEnv) != "1" {
		return
	}
	os.Exit(runFakeLLVMWorker(flag.Args()))
}

func runFakeLLVMWorker(args []string) int {
	if len(args) < 3 {
		return 2
	}
	logPath, clangPath, modePath := args[0], args[1], args[2]
	appendLog := func(line string) {
		f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
		if err != nil {
			return
		}
		_, _ = f.WriteString(line + "\n")
		_ = f.Close()
	}
	if len(args) != 4 {
		appendLog("bad-args " + strconv.Quote(strings.Join(args[3:], " ")))
		return 2
	}
	triple := args[3]
	appendLog("start " + triple)

	r := bufio.NewReader(os.Stdin)
	header, err := r.ReadString('\n')
	if err != nil || header != "KERNLLVM2\n" {
		appendLog(fmt.Sprintf("bad-header %q %v", header, err))
		return 2
	}
	readPath := func(allowEOF bool) (string, bool, error) {
		line, err := r.ReadString('\n')
		if err != nil {
			if allowEOF && err == io.EOF && line == "" {
				return "", true, nil
			}
			return "", false, fmt.Errorf("read length: %w", err)
		}
		raw := strings.TrimSuffix(line, "\n")
		if len(raw) == 0 {
			return "", false, fmt.Errorf("empty length")
		}
		for i := 0; i < len(raw); i++ {
			if raw[i] < '0' || raw[i] > '9' {
				return "", false, fmt.Errorf("non-decimal length %q", raw)
			}
		}
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			return "", false, fmt.Errorf("invalid length %q", raw)
		}
		buf := make([]byte, n)
		if _, err := io.ReadFull(r, buf); err != nil {
			return "", false, fmt.Errorf("read path (%d): %w", n, err)
		}
		return string(buf), false, nil
	}

	for {
		inPath, eof, err := readPath(true)
		if eof {
			return 0
		}
		if err != nil {
			appendLog("proto-err " + err.Error())
			return 2
		}
		outPath, _, err := readPath(false)
		if err != nil {
			appendLog("proto-err " + err.Error())
			return 2
		}
		modeBytes, _ := os.ReadFile(modePath)
		mode := strings.TrimSpace(string(modeBytes))
		appendLog("req " + strconv.Quote(inPath) + " " + strconv.Quote(outPath))
		switch mode {
		case "exit":
			return 1
		case "zero", "bad-reply", "truncated", "missing":
			reply := byte('0')
			if mode == "bad-reply" {
				reply = '?'
			}
			if mode == "missing" {
				reply = '1'
			}
			if mode == "truncated" {
				if err := os.WriteFile(outPath, []byte("incomplete"), 0600); err != nil {
					return 1
				}
				reply = '1'
			}
			if _, err := os.Stdout.Write([]byte{reply}); err != nil {
				return 1
			}
			continue
		}
		cc := exec.Command(clangPath, "-target", triple, "-Wno-override-module", "-fno-omit-frame-pointer", "-O0", "-x", "ir", "-c", inPath, "-o", outPath)
		if out, err := cc.CombinedOutput(); err != nil {
			appendLog(fmt.Sprintf("clang-err %v: %s", err, strings.TrimSpace(string(out))))
			if _, err := os.Stdout.Write([]byte{'0'}); err != nil {
				return 1
			}
			continue
		}
		if _, err := os.Stdout.Write([]byte{'1'}); err != nil {
			return 1
		}
	}
}

type fakeLLVMWorker struct {
	path     string
	logPath  string
	modePath string
}

type workerLog struct {
	starts []string
	reqs   int
	raw    string
}

func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func newFakeLLVMWorker(t *testing.T) *fakeLLVMWorker {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		t.Fatal(err)
	}
	clangPath, err := exec.LookPath("clang")
	if err != nil {
		t.Fatal(err)
	}
	tools := t.TempDir()
	w := &fakeLLVMWorker{
		path:     filepath.Join(tools, "worker"),
		logPath:  filepath.Join(tools, "worker.log"),
		modePath: filepath.Join(tools, "mode"),
	}
	w.path, err = filepath.Abs(w.path)
	if err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf("#!/bin/sh\n%s=1 exec %s -test.run='^TestSelfhostWorkerHelper$' -- %s %s %s \"$@\"\n",
		workerHelperEnv, shQuote(exe), shQuote(w.logPath), shQuote(clangPath), shQuote(w.modePath))
	if err := os.WriteFile(w.path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *fakeLLVMWorker) setMode(t *testing.T, mode string) {
	t.Helper()
	if err := os.WriteFile(w.modePath, []byte(mode), 0600); err != nil {
		t.Fatal(err)
	}
}

func (w *fakeLLVMWorker) readLog(t *testing.T) workerLog {
	t.Helper()
	data, err := os.ReadFile(w.logPath)
	if os.IsNotExist(err) {
		return workerLog{}
	}
	if err != nil {
		t.Fatal(err)
	}
	raw := string(data)
	log := workerLog{raw: raw}
	host := native.HostTriple()
	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		if line == "" {
			continue
		}
		switch {
		case strings.HasPrefix(line, "start "):
			triple := strings.TrimPrefix(line, "start ")
			if triple != host {
				t.Fatalf("worker triple %q, want %q\nlog:\n%s", triple, host, raw)
			}
			log.starts = append(log.starts, triple)
		case strings.HasPrefix(line, "req "):
			log.reqs++
		default:
			t.Fatalf("unexpected worker log line %q\nlog:\n%s", line, raw)
		}
	}
	return log
}

func writeWorkerApp(t *testing.T, dir string, value int, suffix string) {
	t.Helper()
	src := fmt.Sprintf("module app\nfunc main() { print_u64(%du64) }\n%s", value, suffix)
	if err := os.WriteFile(filepath.Join(dir, "app.kern"), []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
}

func expectWorkerRun(t *testing.T, dev func(string) devReply, want string, reused bool) {
	t.Helper()
	r := dev("run")
	if !r.OK || r.Result == nil || r.Result.Run == nil || r.Result.Run.Stdout != want || r.Result.Reused != reused {
		t.Fatalf("run want stdout=%q reused=%v, got %+v diagnostics=%+v", want, reused, r.Result, r.Diagnostics)
	}
}

func TestSelfhostDevLLVMWorker(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}

	t.Run("bounds-after-layout-edit", func(t *testing.T) {
		dir := t.TempDir()
		w := newFakeLLVMWorker(t)
		t.Setenv("KERN_LLVM_WORKER", w.path)
		// Keep the index instruction identical while changing the fixed
		// array length. The loop-free body is large enough for proof reuse.
		write := func(size, index int) int {
			t.Helper()
			src := fmt.Sprintf("module app\nfunc main() {\n xs := zero[[%d]u64]()\n n := 0u64\n%s print_u64(n + xs[%dusize])\n}\n",
				size, strings.Repeat(" n = n + 1u64\n", 100), index)
			if err := os.WriteFile(filepath.Join(dir, "app.kern"), []byte(src), 0600); err != nil {
				t.Fatal(err)
			}
			return strings.Index(src, "xs[")
		}
		write(8, 7)
		dev := nativeDev(t, dir, "--stdio", "app.kern")
		expectWorkerRun(t, dev, "100", false)
		for _, edit := range [][2]int{{7, 7}, {8, 8}} {
			start := write(edit[0], edit[1])
			r := dev("run")
			if r.Result == nil || r.Result.Run == nil {
				t.Fatalf("missing run: %+v", r)
			}
			if r.OK || r.Result.Run.Outcome != "trap" ||
				r.Result.Run.Trap.Kind != "bounds" || r.Result.Run.Trap.Span.Start != start || !strings.Contains(r.Result.Run.Stderr, `"line":105,`) {
				t.Fatalf("edit %v expected bounds trap on line 105, got %+v %v", edit, r.Result.Run, r.Diagnostics)
			}
			write(8, 7)
			expectWorkerRun(t, dev, "100", false)
		}
	})

	t.Run("edits-and-cache", func(t *testing.T) {
		dir := t.TempDir()
		w := newFakeLLVMWorker(t)
		t.Setenv("KERN_LLVM_WORKER", w.path)
		writeWorkerApp(t, dir, 10, "")
		dev := nativeDev(t, dir, "--stdio", "-o", "demo", "app.kern")

		assertCounts := func(wantStarts, wantReqs int) {
			t.Helper()
			log := w.readLog(t)
			if len(log.starts) != wantStarts || log.reqs != wantReqs {
				t.Fatalf("want %d starts and %d requests, got %d starts and %d requests\nlog:\n%s",
					wantStarts, wantReqs, len(log.starts), log.reqs, log.raw)
			}
		}

		expectWorkerRun(t, dev, "10", false)
		assertCounts(1, 1)

		// Unchanged run, build, and trailing-comment edit all hit cache and skip the worker.
		expectWorkerRun(t, dev, "10", true)
		if r := dev("build"); !r.OK || r.Result == nil || !r.Result.Reused || r.Result.Output != "demo" {
			t.Fatalf("build want reused demo, got %+v diagnostics=%+v", r.Result, r.Diagnostics)
		}
		writeWorkerApp(t, dir, 10, "// unchanged IR\n")
		expectWorkerRun(t, dev, "10", true)
		assertCounts(1, 1)

		// Changing edits reuse the single persistent worker process.
		writeWorkerApp(t, dir, 20, "")
		expectWorkerRun(t, dev, "20", false)
		assertCounts(1, 2)

		writeWorkerApp(t, dir, 30, "")
		expectWorkerRun(t, dev, "30", false)
		assertCounts(1, 3)

		expectWorkerRun(t, dev, "30", true)
		assertCounts(1, 3)
	})

	t.Run("release-flag", func(t *testing.T) {
		dir := t.TempDir()
		w := newFakeLLVMWorker(t)
		t.Setenv("KERN_LLVM_WORKER", w.path)
		writeWorkerApp(t, dir, 10, "")
		dev := nativeDev(t, dir, "--stdio", "--opt=release", "app.kern")

		expectWorkerRun(t, dev, "10", false)
		writeWorkerApp(t, dir, 20, "")
		expectWorkerRun(t, dev, "20", false)

		if log := w.readLog(t); len(log.starts) != 0 || log.reqs != 0 {
			t.Fatalf("release build used worker: %d starts, %d requests\nlog:\n%s", len(log.starts), log.reqs, log.raw)
		}
	})

	largeEdit := func(t *testing.T, jobs, limit int) {
		dir := t.TempDir()
		w := newFakeLLVMWorker(t)
		t.Setenv("KERN_LLVM_WORKER", w.path)
		t.Setenv("KERN_CODEGEN_JOBS", strconv.Itoa(jobs))
		write := func(delta int) {
			var src strings.Builder
			src.WriteString("module app\n")
			for i := 0; i < 200; i++ {
				value := i
				if i == 191 {
					value += delta
				}
				fmt.Fprintf(&src, "func item%d() -> u64 { return %du64 }\n", i, value)
			}
			src.WriteString("func main() {\n x := 0u64\n")
			for i := 0; i < 200; i++ {
				fmt.Fprintf(&src, " x = x + item%d()\n", i)
			}
			src.WriteString(" print_u64(x)\n}\n")
			if err := os.WriteFile(filepath.Join(dir, "app.kern"), []byte(src.String()), 0600); err != nil {
				t.Fatal(err)
			}
		}
		write(0)
		dev := nativeDev(t, dir, "--stdio", "app.kern")
		expectWorkerRun(t, dev, "19900", false)
		first := w.readLog(t)
		if first.reqs != 32 || len(first.starts) > limit {
			t.Fatalf("expected 32 units with at most %d workers: %s", limit, first.raw)
		}
		write(1)
		expectWorkerRun(t, dev, "19901", false)
		edited := w.readLog(t)
		if edited.reqs != first.reqs+1 || len(edited.starts) != len(first.starts) {
			t.Fatalf("expected one recompiled unit and no new worker: %s", edited.raw)
		}
	}
	t.Run("large-edit", func(t *testing.T) { largeEdit(t, 2, 2) })
	t.Run("large-edit-pool-cap", func(t *testing.T) { largeEdit(t, 16, 8) })

	t.Run("release-manifest", func(t *testing.T) {
		dir := t.TempDir()
		w := newFakeLLVMWorker(t)
		t.Setenv("KERN_LLVM_WORKER", w.path)
		if err := os.WriteFile(filepath.Join(dir, "kern.mod"), []byte(`{"entry":"app.kern"}`), 0600); err != nil {
			t.Fatal(err)
		}
		writeWorkerApp(t, dir, 10, "")
		dev := nativeDev(t, dir, "--stdio")

		expectWorkerRun(t, dev, "10", false)
		if log := w.readLog(t); len(log.starts) != 1 || log.reqs != 1 {
			t.Fatalf("debug build want 1 start and 1 request, got %d starts and %d requests\nlog:\n%s",
				len(log.starts), log.reqs, log.raw)
		}

		if err := os.WriteFile(filepath.Join(dir, "kern.mod"), []byte(`{"entry":"app.kern","opt":"release"}`), 0600); err != nil {
			t.Fatal(err)
		}
		writeWorkerApp(t, dir, 20, "")
		expectWorkerRun(t, dev, "20", false)
		if log := w.readLog(t); len(log.starts) != 1 || log.reqs != 1 {
			t.Fatalf("release switch used worker: %d starts, %d requests\nlog:\n%s",
				len(log.starts), log.reqs, log.raw)
		}
	})

	for _, mode := range []string{"zero", "bad-reply", "truncated"} {
		t.Run("fallback-"+mode, func(t *testing.T) {
			dir := t.TempDir()
			w := newFakeLLVMWorker(t)
			w.setMode(t, mode)
			t.Setenv("KERN_LLVM_WORKER", w.path)
			writeWorkerApp(t, dir, 10, "")
			dev := nativeDev(t, dir, "--stdio", "app.kern")
			expectWorkerRun(t, dev, "10", false)
			writeWorkerApp(t, dir, 20, "")
			expectWorkerRun(t, dev, "20", false)
			if log := w.readLog(t); len(log.starts) != 1 || log.reqs != 1 {
				t.Fatalf("expected one failed attempt followed by clang fallback, got %s", log.raw)
			}
		})
	}

	// On a warm edit the runtime object is a cache hit, and the worker
	// claims success for the changed unit without writing its object.
	// Clang must rebuild that unit before the resulting image is cached.
	for _, jobs := range []string{"1", "2"} {
		t.Run("warm-missing-output-jobs-"+jobs, func(t *testing.T) {
			dir := t.TempDir()
			w := newFakeLLVMWorker(t)
			t.Setenv("KERN_LLVM_WORKER", w.path)
			t.Setenv("KERN_CODEGEN_JOBS", jobs)
			writeWorkerApp(t, dir, 10, "")
			dev := nativeDev(t, dir, "--stdio", "app.kern")
			expectWorkerRun(t, dev, "10", false)
			w.setMode(t, "missing")
			writeWorkerApp(t, dir, 20, "")
			expectWorkerRun(t, dev, "20", false)
			expectWorkerRun(t, dev, "20", true)
			writeWorkerApp(t, dir, 30, "")
			expectWorkerRun(t, dev, "30", false)
			if log := w.readLog(t); len(log.starts) != 1 || log.reqs != 2 {
				t.Fatalf("expected one warm failure followed by Clang fallback: %s", log.raw)
			}
		})
	}

	t.Run("fallback-exit", func(t *testing.T) {
		dir := t.TempDir()
		w := newFakeLLVMWorker(t)
		t.Setenv("KERN_LLVM_WORKER", w.path)
		writeWorkerApp(t, dir, 10, "")
		dev := nativeDev(t, dir, "--stdio", "app.kern")

		expectWorkerRun(t, dev, "10", false)
		if log := w.readLog(t); len(log.starts) != 1 || log.reqs != 1 {
			t.Fatalf("initial build want 1 start and 1 request, got %d starts and %d requests\nlog:\n%s",
				len(log.starts), log.reqs, log.raw)
		}

		w.setMode(t, "exit")
		writeWorkerApp(t, dir, 20, "")
		expectWorkerRun(t, dev, "20", false)
		if log := w.readLog(t); log.reqs < 2 {
			t.Fatalf("expected worker crash attempt before clang fallback, got %d requests\nlog:\n%s", log.reqs, log.raw)
		}

		writeWorkerApp(t, dir, 30, "")
		expectWorkerRun(t, dev, "30", false)
	})
}
