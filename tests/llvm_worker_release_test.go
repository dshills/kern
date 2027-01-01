package tests

import (
	"bytes"
	"debug/elf"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The features Clang 23 passes for arm64-apple-macosx and apple-m1.
const releaseFeatures = "+v8.4a,+aes,+altnzcv,+ccdp,+ccpp,+complxnum,+crc,+dotprod,+flagm,+fp-armv8,+fp16fml,+fptoint,+fullfp16,+jsconv,+lse,+neon,+pauth,+perfmon,+predres,+ras,+rcpc,+rdm,+sb,+sha2,+sha3,+specrestrict,+ssbs"

func TestLLVMWorkerReleaseBatch(t *testing.T) {
	worker := buildLLVMWorker(t)
	dir := t.TempDir()
	path := func(name string) string { return filepath.Join(dir, name) }
	write := func(name, text string) string {
		t.Helper()
		if err := os.WriteFile(path(name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		return path(name)
	}
	head := []string{"--batch-release", "arm64-apple-macosx15.0.0", "apple-m1", releaseFeatures}
	module, otherModule := "aarch64-apple-macosx", "x86_64-unknown-linux-gnu"
	invalidFeatures := ""
	linux := runtime.GOOS == "linux" && runtime.GOARCH == "amd64" && os.Getenv("KERN_LLVM_LINUX_RELEASE") == "1"
	if linux {
		f, err := elf.Open(worker)
		if err != nil {
			t.Fatal(err)
		}
		libs, err := f.ImportedLibraries()
		if closeErr := f.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		if err != nil {
			t.Fatal(err)
		}
		if os.Getenv("KERN_LLVM_JEMALLOC") == "1" && (len(libs) == 0 || libs[0] != "libjemalloc.so.2") {
			t.Fatalf("expected jemalloc first in worker dependencies, got %v", libs)
		}
		if os.Getenv("KERN_LLVM_STATIC") == "1" {
			for _, lib := range libs {
				if strings.HasPrefix(lib, "libLLVM") {
					t.Fatalf("static LLVM worker depends on %s", lib)
				}
			}
		}
		module, otherModule = otherModule, module
		head[1], head[2], head[3] = module, "x86-64", ""
		invalidFeatures = "+avx"
	}
	job := func(paths ...string) []string { return append(head[:4:4], paths...) }

	const loop = `target triple = "%s"
define i64 @unit%d(ptr %%p, i64 %%n) {
entry:
  br label %%loop
loop:
  %%i = phi i64 [ 0, %%entry ], [ %%next, %%loop ]
  %%sum = phi i64 [ %d, %%entry ], [ %%total, %%loop ]
  %%at = getelementptr i64, ptr %%p, i64 %%i
  %%v = load i64, ptr %%at
  %%total = add i64 %%sum, %%v
  %%next = add nuw i64 %%i, 1
  %%more = icmp ult i64 %%next, %%n
  br i1 %%more, label %%loop, label %%done
done:
  ret i64 %%total
}
`
	var pairs, sources []string
	for i := 0; i < 16; i++ {
		src := write(fmt.Sprintf("unit %d.ll", i), fmt.Sprintf(loop, module, i, i))
		sources = append(sources, src)
		pairs = append(pairs, src, src+".o")
	}
	out, err := exec.Command(worker, job(pairs...)...).CombinedOutput()
	if bytes.Contains(out, []byte("release batches need")) {
		if runtime.GOOS == "darwin" && runtime.GOARCH == "arm64" {
			t.Skip("needs LLVM 23")
		}
		t.Skip("needs Apple silicon")
	}
	if err != nil || string(out) != "KERNRELEASE1\n" {
		t.Fatalf("release batch: %v %q", err, out)
	}

	// Compare with Clang from the same LLVM when there is one.
	clang := "/opt/homebrew/opt/llvm/bin/clang"
	flags := []string{"-target", head[1], "-Wno-override-module", "-fno-omit-frame-pointer", "-O2"}
	if linux {
		clang = "clang"
	} else {
		flags = append(flags, "-mllvm", "-slp-phi-vectorization-budget=128")
	}
	version, err := exec.Command(clang, "--version").Output()
	if linux || (err == nil && bytes.Contains(version, []byte("clang version 23."))) {
		for _, i := range []int{0, 15} {
			want := path("clang.o")
			cc := exec.Command(clang, append(flags, "-x", "ir", "-c", sources[i], "-o", want)...)
			if out, err := cc.CombinedOutput(); err != nil {
				t.Fatalf("clang: %v %s", err, out)
			}
			a, err := os.ReadFile(want)
			if err != nil {
				t.Fatal(err)
			}
			if b, err := os.ReadFile(sources[i] + ".o"); err != nil || !bytes.Equal(a, b) {
				t.Errorf("unit %d differs from Clang's object: %v", i, err)
			}
		}
	}

	good := pairs[:2]
	second := path("second.o")
	other := write("other.ll", fmt.Sprintf("target triple = %q\n", otherModule))
	invalid := write("invalid.ll", "garbage\n")
	layout := write("layout.ll", fmt.Sprintf("target datalayout = \"e-m:o-i64:64\"\ntarget triple = %q\n", module))
	with := func(i int, value string) []string {
		args := job(pairs[:4]...)
		args[i] = value
		return args
	}
	for name, args := range map[string][]string{
		"no jobs":             job(),
		"one job":             job(good...),
		"missing output":      job(pairs[:3]...),
		"too many":            job(append(pairs[:32:32], sources[0], second)...),
		"relative path":       with(4, "unit.ll"),
		"shared output":       with(7, pairs[1]),
		"overwritten":         with(7, pairs[0]),
		"no patch level":      with(1, "arm64-apple-macosx15.0"),
		"other target":        with(1, "aarch64-apple-macosx15.0.0"),
		"trailing text":       with(1, "arm64-apple-macosx15.0.0x"),
		"other CPU":           with(2, "apple-m4"),
		"unexpected features": with(3, invalidFeatures),
		"bad features":        with(3, "+neon,,+aes"),
		"missing input":       with(6, path("missing.ll")),
		"other module":        with(6, other),
		"invalid IR":          with(6, invalid),
		"own layout":          with(6, layout),
		"bad directory":       with(7, path("missing/out.o")),
	} {
		cmd := exec.Command(worker, args...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err == nil || stdout.Len() != 0 || stderr.Len() == 0 {
			t.Errorf("%s: %v, stdout %q, stderr %q", name, err, &stdout, &stderr)
		}
		if _, err := os.Stat(sources[0]); err != nil {
			t.Fatalf("%s: input lost: %v", name, err)
		}
	}

	// A job that reads a FIFO never finishes on its own.
	hung := path("hung.ll")
	if err := syscall.Mkfifo(hung, 0600); err != nil {
		t.Fatal(err)
	}
	// Each name is unique to this test's directory.
	jobs := func() string {
		out, _ := exec.Command("pgrep", "-f", dir).Output()
		return strings.TrimSpace(string(out))
	}
	gone := func(what string) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); jobs() != ""; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s left jobs %s", what, jobs())
			}
		}
	}
	waitJobs := func(n int) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); len(strings.Fields(jobs())) != n; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("want %d processes, have %s", n, jobs())
			}
		}
	}
	start := func(args []string) *exec.Cmd {
		t.Helper()
		cmd := exec.Command(worker, args...)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill() })
		return cmd
	}

	// One failure stops the others and removes finished objects.
	failing := start(job(hung, path("h.o"), invalid, path("i.o"), sources[0], path("g.o")))
	done := make(chan error, 1)
	go func() { done <- failing.Wait() }()
	select {
	case err := <-done:
		if err == nil {
			t.Error("batch with invalid IR succeeded")
		}
	case <-time.After(20 * time.Second):
		t.Fatal("a failed batch kept waiting for a hung job")
	}
	gone("a failed batch")
	for _, name := range []string{"h.o", "i.o", "g.o"} {
		if _, err := os.Stat(path(name)); !os.IsNotExist(err) {
			t.Errorf("failed batch left %s: %v", name, err)
		}
	}

	for _, sig := range []os.Signal{syscall.SIGKILL, syscall.SIGTERM} {
		cmd := start(job(hung, path("h.o"), hung, path("i.o")))
		waitJobs(3)
		if err := cmd.Process.Signal(sig); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Wait(); err == nil {
			t.Errorf("batch survived %v", sig)
		}
		gone(sig.String())
	}
}
