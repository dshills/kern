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

// A successful build alone could be a silent Clang retry. Use a marker
// symbol to prove the worker's objects reached the final executable.
func TestSelfhostReleaseBatch(t *testing.T) {
	linker := os.Getenv("KERN_RELEASE_LINKER")
	t.Setenv("KERN_RELEASE_LINKER", "")
	if runtime.NumCPU() < 2 {
		t.Skip("needs parallel codegen")
	}
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Skip(err)
	}
	cpu := "apple-m1"
	switch {
	case runtime.GOOS == "linux" && runtime.GOARCH == "amd64":
		if os.Getenv("KERN_LLVM_LINUX_RELEASE") != "1" {
			t.Skip("set KERN_LLVM_LINUX_RELEASE=1 with matching Ubuntu Clang and LLVM 18.1.3")
		}
		cpu = "x86-64"
	case runtime.GOOS == "darwin" && runtime.GOARCH == "arm64":
		real, err := filepath.EvalSymlinks(clang)
		if err != nil || real != "/opt/homebrew/Cellar/llvm/23.1.8/bin/clang-23" {
			t.Skip("needs Homebrew Clang 23")
		}
		t.Setenv("LLVM_CONFIG", filepath.Join(filepath.Dir(real), "llvm-config"))
	default:
		t.Skip("unsupported release worker target")
	}
	worker := buildLLVMWorker(t)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	compiler := frontBinary(t)
	dir := t.TempDir()
	wrapper := filepath.Join(dir, "release helper")
	trace := filepath.Join(dir, "trace")
	const script = `#!/bin/sh
set -eu
echo "$1 $3" >> "$TRACE"
case "$MODE" in
    fail) exit 1 ;;
    missing) echo KERNRELEASE1; exit 0 ;;
    marker|noise) echo '@kern_test_batch_marker = global i32 42' >> "$5" ;;
esac
"$WORKER" "$@"
echo done >> "$TRACE"
if [ "$MODE" = noise ]; then echo warning >&2; fi
`
	if err := os.WriteFile(wrapper, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(dir, "app")
	build := func(mode string, jobs string, flags ...string) []byte {
		t.Helper()
		if err := os.WriteFile(trace, nil, 0600); err != nil {
			t.Fatal(err)
		}
		args := append([]string{"build", "-o", app}, flags...)
		cmd := exec.Command(compiler, append(args, filepath.Join(root, "bench/mesh/welding.kern"))...)
		cmd.Dir = dir
		path := wrapper
		if mode == "baseline" {
			path = ""
		}
		cmd.Env = append(os.Environ(), "KERN_ROOT="+root, "KERN_LLVM_RELEASE_BATCH="+path, "KERN_NO_RUNTIME_CACHE=", "KERN_CODEGEN_JOBS="+jobs, "MODE="+mode, "TRACE="+trace, "WORKER="+worker)
		if out, err := cmd.CombinedOutput(); err != nil || len(out) != 0 {
			t.Fatalf("%s: %v %s", mode, err, out)
		}
		want := ""
		switch mode {
		case "real", "marker", "noise":
			want = "--batch-release " + cpu + "\ndone\n"
		case "fail", "missing":
			want = "--batch-release " + cpu + "\n"
		}
		if data, err := os.ReadFile(trace); err != nil || string(data) != want {
			t.Fatalf("%s trace %q, want %q (%v)", mode, data, want, err)
		}
		data, err := os.ReadFile(app)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte("kern_test_batch_marker")) != (mode == "marker") {
			t.Fatalf("%s: unexpected worker object selection", mode)
		}
		return data
	}
	baseline := build("baseline", "4", "--opt=release")
	for _, mode := range []string{"real", "fail", "missing", "noise"} {
		if !bytes.Equal(baseline, build(mode, "4", "--opt=release")) {
			t.Fatalf("%s: executable differs from clang", mode)
		}
	}
	build("marker", "4", "--opt=release")
	build("disabled", "1", "--opt=release")
	build("disabled", "4", "--opt=debug")
	build("disabled", "4", "--opt=release", "--cache=cache")
	if runtime.GOOS != "linux" {
		return
	}
	// A malformed output must be discarded before retrying the validated
	// system job. An ineligible batch must never launch the release linker.
	bad := filepath.Join(dir, "bad release linker")
	const fake = `#!/bin/sh
set -eu
echo started >> "$0.calls"
read -r magic
test "$magic" = KERNLLD1
read -r size
file=$(dd bs=1 count="$size" 2>/dev/null)
tr '\000' '\n' < "$file" > "$0.args"
out=$(awk '$0 == "-o" {getline; print; exit}' "$0.args")
if [ "$MODE" = marker ]; then
    mkdir "$out"
else
    head -c 64 /bin/sh > "$out"
    chmod +x "$out"
fi
printf 1
`
	if err := os.WriteFile(bad, []byte(fake), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KERN_RELEASE_LINKER", bad)
	build("disabled", "1", "--opt=release")
	build("disabled", "4", "--opt=debug")
	build("baseline", "4", "--opt=release")
	if !bytes.Equal(baseline, build("real", "4", "--opt=release")) {
		t.Fatal("invalid LLD output did not fall back to the system linker")
	}
	build("marker", "4", "--opt=release")
	if calls, err := os.ReadFile(bad + ".calls"); err != nil || string(calls) != "started\nstarted\n" {
		t.Fatalf("release linker launches %q (%v)", calls, err)
	}
	if args, err := os.ReadFile(bad + ".args"); err != nil || !bytes.HasPrefix(args, []byte("--fatal-warnings\n")) {
		t.Fatalf("expected fatal warnings in release link arguments %q (%v)", args, err)
	}
	if filepath.IsAbs(linker) {
		// Identify the accepted link independently of the system ld version.
		probe := filepath.Join(dir, "release probe")
		const forward = `#!/bin/sh
set -eu
read -r magic
read -r size
file=$(dd bs=1 count="$size" 2>/dev/null)
printf '%s\000' '--defsym=kern_release_lld_marker=1' >> "$file"
printf '%s\n%s\n%s' "$magic" "$size" "$file" | "$REAL_LINKER" "$@"
`
		if err := os.WriteFile(probe, []byte(forward), 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("REAL_LINKER", linker)
		t.Setenv("KERN_RELEASE_LINKER", probe)
		if !bytes.Contains(build("real", "4", "--opt=release"), []byte("kern_release_lld_marker")) {
			t.Fatal("release linker output was not retained")
		}
		if out, err := exec.Command(app, "1", "1", "1", "3").CombinedOutput(); err != nil || !bytes.HasSuffix(out, []byte("done\n")) {
			t.Fatalf("LLD welding smoke: %v %s", err, out)
		}
	}
}
