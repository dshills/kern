package tests

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/backend/native"
)

func TestSelfhostDevPropertyIsolation(t *testing.T) {
	t.Setenv("KERN_DEV_NATIVE_PREWARM", "0")
	propertyIsolation(t, false)
}

func TestSelfhostNativePrewarm(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Skip("native property prewarming requires Apple silicon")
	}
	t.Setenv("KERN_DEV_NATIVE_PREWARM", "1")
	propertyIsolation(t, true)
}

func propertyIsolation(t *testing.T, warm bool) {
	t.Helper()
	dir, write, _ := selfhostJSONProject(t)
	const src = `module app
import "std/io"
thread_local seen: bool = false
//! prop: cases=12
func test_input(x: u16) {
    expect(!seen)
    seen = true
    match io.read_stdin() {
        Ok(data) => expect(data.len() == 0usize)
        Err(e) => expect(false)
    }
    expect(x <= 65535u16)
}
`
	write("prop_test.kern", src)
	// A silent fallback to one-shot supervision would otherwise pass.
	root, std, runner := privateRuntime(t, dir, write)
	runner = strings.Replace(runner, "return observe_series(argv);", `
        FILE *log = fopen("series.log", "a");
        if (!log) return 1;
        fputc('S', log);
        fclose(log);
        return observe_series(argv);`, 1)
	if warm {
		runner = strings.Replace(runner, "argv = observed_args;", `argv = observed_args;
        FILE *log = fopen("series.log", "a");
        if (!log) return 1;
        fputc('W', log);
        fclose(log);`, 1)
	}
	write("private/selfhost/test_runner.c", runner)
	dev := nativeDev(t, dir, "--stdio", "--jobs=3", "--root", root, "--std", std, "prop_test.kern")
	for i := 0; i < 2; i++ {
		r := dev("test")
		if !r.OK || r.Result == nil || r.Result.Cases != 12 || r.Result.Tests.Pass != 1 || r.Result.Reused != (i != 0) {
			t.Fatalf("round %d: %+v %v", i, r.Result, r.Diagnostics)
		}
	}
	want := "SS"
	if warm {
		want = strings.Repeat("W", 24)
	}
	if log, err := os.ReadFile(filepath.Join(dir, "series.log")); err != nil || string(log) != want {
		t.Fatalf("expected %q, got %q (%v)", want, log, err)
	}
	write("prop_test.kern", strings.Replace(src, "x <= 65535u16", "x < 19u16", 1))
	if r := dev("test"); r.OK || r.Result == nil || len(r.Result.Failures) != 1 || r.Result.Failures[0].Prop == nil {
		t.Fatalf("missing counterexample: %+v %v", r.Result, r.Diagnostics)
	}
	write("prop_test.kern", src)
	if r := dev("test"); !r.OK || r.Result.Cases != 12 || r.Result.Retries != 1 {
		t.Fatalf("retry: %+v %v", r.Result, r.Diagnostics)
	}
}

// Compare the framed responses with independent one-shot observations.
// Include output beyond both capture limits and a deadline after pipe EOF.
func TestSelfhostPropertySeriesProtocol(t *testing.T) {
	if !native.Available() {
		t.Skip("requires clang")
	}
	dir := t.TempDir()
	c := filepath.Join(dir, "trial.c")
	exe := filepath.Join(dir, "trial")
	const fixture = `#include <stdint.h>
#include <fcntl.h>
#include <stdio.h>
#include <unistd.h>
extern int32_t kern_test_main(int32_t, char **, int32_t (*)(void), void (*const *)(void), uint64_t);
extern uint64_t kern_test_input(uint64_t);
void kern_set_args(int32_t n, char **args) {}
int32_t kern_io_flush_stdout(void) { return 0; }
void *kern_set_handler(void *handler) { return NULL; }
int32_t kern_run_main(int32_t (*run)(void)) { return run(); }
static void trial(void) {
    if (getchar() != EOF) _exit(88);
    int flags = fcntl(0, F_GETFL);
    if (flags < 0 || (flags & O_NONBLOCK) || fcntl(0, F_SETFL, flags | O_NONBLOCK)) _exit(89);
    uint64_t x = kern_test_input(0);
    if (x == 2) { close(1); close(2); sleep(5); return; }
    if (x == 3) _exit(42);
    // Pipe EOF alone must never count as process exit.
    if (x == 5) { close(1); close(2); usleep(20000); _exit(43); }
    if (x == 4) {
        for (int i = 0; i < 70000; i++) { putchar(i % 251); fputc(i % 253, stderr); }
    }
    printf("%llu", (unsigned long long)x);
}
int main(int argc, char **argv) {
    void (*cases[])(void) = {trial};
    return kern_test_main(argc, argv, NULL, cases, 1);
}
`
	if err := os.WriteFile(c, []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("clang", "-O2", c, "../selfhost/test_runner.c", "-o", exe).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	// No guest entry until a complete frame followed by EOF. The child
	// sees ordinary EOF on stdin, even after reading its launch message.
	for _, n := range []int{0, 1, 15, 16, 17} {
		child := exec.CommandContext(ctx, exe, "--kern-standby")
		child.Env = append(os.Environ(), "KERN_PROP_TAPE=3")
		child.Stdin = bytes.NewReader(make([]byte, n))
		var stdout, stderr bytes.Buffer
		child.Stdout, child.Stderr = &stdout, &stderr
		err := child.Run()
		status, marker := 2, ""
		if n == 0 {
			status = 0
		}
		if n == 16 {
			status = 42
			marker = "kern-test-ready\n"
		}
		if child.ProcessState == nil || child.ProcessState.ExitCode() != status || stdout.String() != "1" || stderr.String() != marker {
			t.Fatalf("standby frame %d: %v, stdout=%q stderr=%q", n, err, stdout.String(), stderr.String())
		}
	}
	tapes := []string{"1", "4", "3", "5", "2", "", "ff,12"}
	cmd := exec.CommandContext(ctx, exe, "--kern-property-series", "1", "n", "", "0")
	cmd.Stdin = strings.NewReader(strings.Join(tapes, "\n") + "\n")
	data, err := cmd.Output()
	if err != nil || !bytes.HasPrefix(data, []byte("KPS1")) {
		t.Fatalf("handshake: %v", err)
	}
	data = data[4:]
	for _, tape := range tapes {
		one := exec.CommandContext(ctx, exe, "--kern-observe", "1", "n", "", "0")
		one.Stdin = strings.NewReader("")
		one.Env = append(os.Environ(), "KERN_PROP_TAPE="+tape)
		var stderr bytes.Buffer
		one.Stderr = &stderr
		stdout, err := one.Output()
		if err != nil || len(stdout) < 5 || len(data) < 13 {
			t.Fatalf("tape %q: %v, stdout %d, frame %d", tape, err, len(stdout), len(data))
		}
		if stdout[0] == 88 || stdout[0] == 89 || tape == "2" && stdout[2] != 1 || tape == "3" && stdout[0] != 42 ||
			tape == "5" && (stdout[0] != 43 || stdout[2] != 0) || tape == "4" && stdout[3] != 1 {
			t.Fatalf("bad one-shot outcome for %q: %v", tape, stdout[:5])
		}
		frame := binary.LittleEndian.AppendUint32(nil, uint32(len(stdout)-5))
		frame = binary.LittleEndian.AppendUint32(frame, uint32(stderr.Len()))
		frame = append(frame, stdout...)
		frame = append(frame, stderr.Bytes()...)
		if !bytes.HasPrefix(data, frame) {
			t.Fatalf("tape %q differs from one-shot", tape)
		}
		data = data[len(frame):]
	}
	if len(data) != 0 {
		t.Fatalf("%d trailing bytes", len(data))
	}
}

// One supervisor serves the worker, but each test has a new address space,
// its own ordinal and an empty stdin. A silent fallback must fail this test.
func TestSelfhostDevTestSeries(t *testing.T) {
	for _, mode := range []string{"current", "legacy", "broken"} {
		t.Run(mode, func(t *testing.T) {
			dir, write, _ := selfhostJSONProject(t)
			write("app_test.kern", `module app
import "std/io"
thread_local seen: bool = false
func isolated() {
    expect(!seen)
    seen = true
    match io.read_stdin() {
        Ok(data) => expect(data.len() == 0usize)
        Err(e) => expect(false)
    }
}
func test_first() { isolated() }
func test_second() { isolated(); expect(false) }
func test_third() { isolated() }
`)
			root, std, runner := privateRuntime(t, dir, write)
			runner = strings.Replace(runner, "return observe_tests(argv);", `
        FILE *log = fopen("calls.log", "a");
        if (!log) return 1;
        fputc('S', log);
        fclose(log);
        return observe_tests(argv);`, 1)
			runner = strings.Replace(runner, "return observe(argv, -1, environ);", `
        FILE *log = fopen("calls.log", "a");
        if (!log) return 1;
        fputc('O', log);
        fclose(log);
        return observe(argv, -1, environ);`, 1)
			want := "SS"
			if runtime.GOOS == "darwin" {
				want = "S" // The second request reuses the validated supervisor.
			}
			switch mode {
			case "legacy":
				runner = strings.ReplaceAll(runner, "--kern-test-series", "--unsupported")
				want = "OOOOOO"
			case "broken":
				runner = strings.Replace(runner, "if (series_case(argv, environ)) return 1;", "return 1;", 1)
				want = "S"
			}
			write("private/selfhost/test_runner.c", runner)
			args := []string{"--stdio", "--jobs=1", "--root", root, "--std", std, "app_test.kern"}
			if mode == "broken" {
				ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, frontBinary(t), append([]string{"dev"}, args...)...)
				cmd.Dir = dir
				cmd.Stdin = strings.NewReader("test\n")
				out, err := cmd.Output()
				if err == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 3 || !bytes.Contains(out, []byte(`"ok":false`)) {
					t.Fatalf("missing transport failure: %v %.300s", err, out)
				}
			} else {
				dev := nativeDev(t, dir, args...)
				for i := range 2 {
					r := dev("test")
					if r.OK || r.Result == nil || r.Result.Tests == nil || r.Result.Tests.Pass != 2 ||
						len(r.Result.Failures) != 1 || !strings.HasSuffix(r.Result.Failures[0].Name, "test_second") || r.Result.Reused != (i != 0) {
						t.Fatalf("round %d: %+v %v", i, r.Result, r.Diagnostics)
					}
				}
			}
			if log, err := os.ReadFile(filepath.Join(dir, "calls.log")); err != nil || string(log) != want {
				t.Fatalf("supervisor calls %q, want %q: %v", log, want, err)
			}
		})
	}
}

func TestSelfhostNativePrewarmDeadline(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Skip("native property prewarming requires Apple silicon")
	}
	t.Setenv("KERN_DEV_NATIVE_PREWARM", "1")
	dir, write, _ := selfhostJSONProject(t)
	write("prop_test.kern", `module app
import "std/process"
//! prop: cases=8
func test_slow(x: u16) {
    print_str("waiting")
    cmd := process.Command.new("/bin/sh")
    cmd.arg("-c")
    cmd.arg("sleep 3; : > survived")
    match cmd.output("") { Ok(o) => {}; Err(e) => {} }
}
`)
	root, std, runner := privateRuntime(t, dir, write)
	// A cancelled sibling must never receive a start frame.
	runner = strings.Replace(runner, "argv = observed_args;", `argv = observed_args;
        FILE *log = fopen("started", "a");
        if (!log) return 1;
        fputc('W', log);
        fclose(log);`, 1)
	write("private/selfhost/test_runner.c", runner)
	dev := nativeDev(t, dir, "--stdio", "--jobs=3", "--timeout=1", "--root", root, "--std", std, "prop_test.kern")
	r := dev("test")
	if r.OK || r.Result == nil || len(r.Result.Failures) != 1 || r.Result.Failures[0].Status != "timeout" || len(r.Result.Failures[0].Runs) != 1 || r.Result.Failures[0].Runs[0].Stdout != "waiting" {
		t.Fatalf("expected one timed out case with partial output: %+v %v", r.Result, r.Diagnostics)
	}
	if started, err := os.ReadFile(filepath.Join(dir, "started")); err != nil || string(started) != "W" {
		t.Fatalf("expected only first child to run, got %q (%v)", started, err)
	}
	time.Sleep(2300 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(dir, "survived")); !os.IsNotExist(err) {
		t.Fatalf("test descendant survived: %v", err)
	}
}

func TestSelfhostNativePrewarmFallback(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Skip("native property prewarming requires Apple silicon")
	}
	t.Setenv("KERN_DEV_NATIVE_PREWARM", "1")
	dir, write, _ := selfhostJSONProject(t)
	write("prop_test.kern", `module app
//! prop: cases=8
func test_input(x: u16) { expect(x <= 65535u16) }
`)
	root, std, runner := privateRuntime(t, dir, write)
	// A runner from before the protocol exits without acknowledging it.
	runner = strings.ReplaceAll(runner, "--kern-standby", "--unknown")
	write("private/selfhost/test_runner.c", runner)
	dev := nativeDev(t, dir, "--stdio", "--jobs=2", "--root", root, "--std", std, "prop_test.kern")
	r := dev("test")
	if !r.OK || r.Result == nil || r.Result.Cases != 8 || r.Result.Tests.Pass != 1 {
		t.Fatalf("fallback lost cases: %+v %v", r.Result, r.Diagnostics)
	}
}

func TestSelfhostNativeSupervisorLifetime(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS retained debug images")
	}
	dir, write, _ := selfhostJSONProject(t)
	root, std, runner := privateRuntime(t, dir, write)
	// Record both process roles. Every guest must run even on image hits.
	runner = strings.Replace(runner, "executable = argv[0];", `executable = argv[0];
    if (argc >= 2) {
        FILE *log = fopen("starts.log", "a");
        if (!log) return 1;
        fputc(!strcmp(argv[1], "--kern-test-series") ? 'S' :
              !strcmp(argv[1], "--kern-observed") ? 'G' : '?', log);
        fclose(log);
    }`, 1)
	write("private/selfhost/test_runner.c", runner)
	const src = `module app
import "std/io"
thread_local seen: bool = false
func test_marker() {
    expect(!seen)
    seen = true
    expect(io.exists("marker"))
}
`
	write("app_test.kern", src)
	dev := nativeDevWithScratch(t, dir, dir, "--stdio", "--engine=native", "--root", root, "--std", std, "app_test.kern")
	check := func(pass, reused bool, starts string) {
		t.Helper()
		r := dev("test")
		if r.OK != pass || r.Result == nil || r.Result.ImageReused != reused || r.Result.Tests == nil ||
			r.Result.Tests.Pass+r.Result.Tests.Fail != 1 {
			t.Fatalf("unexpected run %+v diagnostics %+v", r.Result, r.Diagnostics)
		}
		if got, err := os.ReadFile(filepath.Join(dir, "starts.log")); err != nil || string(got) != starts {
			t.Fatalf("starts %q, want %q, error %v", got, starts, err)
		}
	}
	check(false, false, "SG")
	write("marker", "present")
	check(true, true, "SGG")
	// A relink changes both the test and its supervisor. A subsequent
	// revert can reuse the old image, but its supervisor was retired.
	write("app_test.kern", strings.Replace(src, "marker\"", "absent\"", 1))
	check(false, false, "SGGSG")
	write("app_test.kern", src)
	check(true, true, "SGGSGSG")
	check(true, true, "SGGSGSGG")
}
