package tests

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// workerGuest reports what a forked test can see of its process and
// then misbehaves in every way the worker has to survive.
const workerGuest = `#include <arpa/inet.h>
#include <dispatch/dispatch.h>
#include <dlfcn.h>
#include <errno.h>
#include <fcntl.h>
#include <netdb.h>
#include <pthread.h>
#include <signal.h>
#include <spawn.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/resource.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/wait.h>
#include <unistd.h>
extern char **environ;
static int plain = 40;
static int zeroed[4096];
static _Thread_local int local = 7;
static _Thread_local int local_zero[64];
#define CHECK(x) do { if (!(x)) { fprintf(stderr, "line %d: %s errno %d\n", __LINE__, #x, errno); return 1; } } while (0)
static void *other_thread(void *p) { local++; local_zero[3]++; *(int *)p = local * 10 + local_zero[3]; return 0; }
static void *flood(void *p) { char b[65536]; memset(b, 'x', sizeof b); for (;;) (void)write((int)(long)p, b, sizeof b); }
static void wrote(void *p) { *(int *)p = 9; }
static void at_exit(void) { (void)write(1, "[atexit]", 8); }
static int fresh(char **argv) {
    CHECK(!strcmp(argv[1], "--kern-observed"));
    CHECK(++plain == 41 && ++zeroed[4095] == 1);
    CHECK(++local == 8 && ++local_zero[63] == 1);
    char c;
    CHECK(read(0, &c, 1) == 0);
    for (int fd = 3; fd < 256; fd++) CHECK(fcntl(fd, F_GETFD) < 0);
    CHECK(getpgrp() == getpid());
    CHECK(!getenv("KERN_PROP_TAPE"));
    struct sigaction sa;
    CHECK(!sigaction(SIGPIPE, 0, &sa) && sa.sa_handler == SIG_DFL);
    sigset_t set;
    CHECK(!sigprocmask(SIG_SETMASK, 0, &set) && set == 0);
    setenv("KERN_PROP_TAPE", "leak", 1);
    chdir("/");
    umask(0777);
    atexit(at_exit);
    printf("%s", argv[0]);
    return 0;
}
// Services that misbehave after fork in a process that used them before.
static int services(void) {
    pthread_t t;
    int got = 0;
    CHECK(!pthread_create(&t, 0, other_thread, &got) && !pthread_join(t, 0) && got == 81);
    CHECK(pthread_main_np() == 1);
    struct addrinfo *ai = 0;
    CHECK(!getaddrinfo("localhost", "80", 0, &ai) && ai);
    int ran = 0;
    dispatch_sync_f(dispatch_get_global_queue(0, 0), &ran, wrote);
    CHECK(ran == 9);
    ran = 0;
    dispatch_group_t g = dispatch_group_create();
    dispatch_group_async_f(g, dispatch_get_global_queue(0, 0), &ran, wrote);
    CHECK(!dispatch_group_wait(g, dispatch_time(DISPATCH_TIME_NOW, 5000000000ll)) && ran == 9);
    pid_t c;
    int st;
    char *args[] = {"/usr/bin/true", 0};
    CHECK(!posix_spawn(&c, args[0], 0, 0, args, environ) && waitpid(c, &st, 0) == c && st == 0);
    c = fork();
    if (!c) _exit(5);
    CHECK(waitpid(c, &st, 0) == c && WEXITSTATUS(st) == 5);
    void *cf = dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", RTLD_NOW);
    CHECK(cf);
    double (*now)(void) = (double (*)(void))dlsym(cf, "CFAbsoluteTimeGetCurrent");
    CHECK(now && now() > 0);
    void *(*zone)(void) = (void *(*)(void))dlsym(cf, "CFTimeZoneCopySystem");
    CHECK(zone && zone());
    printf("%08x%08x", arc4random(), arc4random());
    return 0;
}
int main(int argc, char **argv) {
    if (argc != 3) return 99;
    switch (atoi(argv[2])) {
    case 0: return fresh(argv);
    case 1: { const char *t = getenv("KERN_PROP_TAPE"); printf("<%s>%d", t ? t : "unset", ++plain); return 0; }
    case 2: printf("%d", getpid()); fflush(stdout); for (;;) pause();
    case 3: return services();
    case 4: return 125;
    case 5: kill(getpid(), SIGKILL); return 0;
    case 6: { pthread_t t; for (int i = 0; i < 6; i++) pthread_create(&t, 0, flood, (void *)(long)(1 + i % 2)); for (;;) pause(); }
    case 7: // A silent descendant keeps both pipes after the test exits.
        if (!fork()) { usleep(1500000); _exit(0); }
        printf("parent"); return 3;
    case 8: {
        char b[1000];
        for (int i = 0; i < 200; i++) {
            for (int fd = 1; fd < 3; fd++) { memset(b, 'a' + i % 26, sizeof b); if (write(fd, b, sizeof b) != sizeof b) return 1; }
        }
        return 7;
    }
    case 9: // Nothing but the process exit is left to wait for.
        close(1); close(2); usleep(50000); return 6;
    case 10: // A noisy descendant never lets the pipes run dry.
        if (!fork()) { alarm(3); flood((void *)1); }
        usleep(20000); return 4;
    case 11: // The deadline covers descendants too.
        if (!fork()) { printf("%d", getpid()); fflush(stdout); for (;;) pause(); }
        for (;;) pause();
    }
    return 98;
}
`

type jitWorker struct {
	t    *testing.T
	cmd  *exec.Cmd
	in   io.WriteCloser
	out  io.Reader
	path string
}

type jitReply struct {
	status, signal               int
	timedOut, truncated, overlap bool
	stdout, stderr               string
}

func workerBundle(t *testing.T, runner string, sources ...string) string {
	t.Helper()
	dir := t.TempDir()
	bundle := []byte("KERNTST1\n")
	for i, src := range sources {
		c, o := filepath.Join(dir, fmt.Sprintf("g%d.c", i)), filepath.Join(dir, fmt.Sprintf("g%d.o", i))
		if err := os.WriteFile(c, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("clang", "-target", "arm64-apple-macosx", "-w", "-O0", "-c", "-o", o, c).CombinedOutput(); err != nil {
			t.Fatalf("clang: %v %s", err, out)
		}
		data, err := os.ReadFile(o)
		if err != nil {
			t.Fatal(err)
		}
		bundle = append(binary.LittleEndian.AppendUint64(bundle, uint64(len(data))), data...)
	}
	path := filepath.Join(dir, "suite")
	if err := os.WriteFile(path+".objects", bundle, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(runner, path); err != nil {
		t.Fatal(err)
	}
	return path
}

func startWorker(t *testing.T, path string) *jitWorker {
	t.Helper()
	w := &jitWorker{t: t, cmd: exec.Command(path, "--kern-jit-supervisor"), path: path}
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
	// A worker that stops answering must fail the test, not hang it.
	stop := time.AfterFunc(15*time.Second, func() { _ = w.cmd.Process.Kill() })
	t.Cleanup(func() {
		_ = w.in.Close()
		stop.Stop()
		_ = w.cmd.Process.Kill()
		_ = w.cmd.Wait()
	})
	w.expect("KJS1")
	return w
}

func (w *jitWorker) expect(want string) {
	w.t.Helper()
	got := make([]byte, len(want))
	if n, err := io.ReadFull(w.out, got); err != nil || string(got) != want {
		w.t.Fatalf("want %q from the worker, got %q %v", want, got[:n], err)
	}
}

func (w *jitWorker) send(b []byte) {
	w.t.Helper()
	if _, err := w.in.Write(b); err != nil {
		w.t.Fatal(err)
	}
}

var le = binary.LittleEndian

func runFrame(ordinal, timeout int, argv0 string) []byte {
	b := le.AppendUint64(le.AppendUint64([]byte("R"), uint64(ordinal)), uint64(timeout))
	b = le.AppendUint32(append(le.AppendUint32(b, uint32(len(argv0))), 0), 0)
	return append(b, argv0...)
}

func armFrame(ordinal int, argv0 string) []byte {
	return append(le.AppendUint32(le.AppendUint64([]byte("P"), uint64(ordinal)), uint32(len(argv0))), argv0...)
}

func goFrame(timeout int, rearm bool, tape string) []byte {
	b := append(le.AppendUint64([]byte("G"), uint64(timeout)), 0)
	if rearm {
		b[9] = 1
	}
	return append(le.AppendUint32(b, uint32(len(tape))), tape...)
}

func (w *jitWorker) reply() jitReply {
	w.t.Helper()
	var h [13]byte
	if _, err := io.ReadFull(w.out, h[:]); err != nil {
		w.t.Fatalf("no reply: %v", err)
	}
	n, m := le.Uint32(h[:]), le.Uint32(h[4:])
	if n > 65536 || m > 65536 {
		w.t.Fatalf("oversized reply %d %d", n, m)
	}
	data := make([]byte, n+m)
	if _, err := io.ReadFull(w.out, data); err != nil {
		w.t.Fatal(err)
	}
	return jitReply{int(h[8]), int(h[9]), h[10] != 0, h[11] != 0, h[12] != 0, string(data[:n]), string(data[n:])}
}

func (w *jitWorker) run(ordinal, timeout int) jitReply {
	w.t.Helper()
	w.send(runFrame(ordinal, timeout, w.path))
	return w.reply()
}

func (w *jitWorker) ended() {
	w.t.Helper()
	done := make(chan error, 1)
	go func() { _, err := io.Copy(io.Discard, w.out); done <- err }()
	select {
	case err := <-done:
		if err != nil {
			w.t.Fatalf("reading worker output during shutdown: %v", err)
		}
	case <-time.After(5 * time.Second):
		w.t.Fatal("the worker did not exit")
	}
}

func gone(t *testing.T, pid int, limit time.Duration) {
	t.Helper()
	for end := time.Now().Add(limit); syscall.Kill(pid, 0) == nil; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			_ = syscall.Kill(-pid, syscall.SIGKILL)
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("test process %d outlived its worker", pid)
		}
	}
}

// One worker serves every scenario in turn, so each also checks that
// the previous guest left nothing behind.
func TestSelfhostJITWorker(t *testing.T) {
	path := workerBundle(t, jitRunner(t), workerGuest)
	w := startWorker(t, path)
	clean := func(t *testing.T) {
		t.Helper()
		w.t = t
		if r := w.run(0, 10); r != (jitReply{stdout: "[atexit]" + path}) {
			t.Fatalf("not a fresh process: %+v", r)
		}
	}
	check := func(name string, f func(t *testing.T)) {
		t.Run(name, func(t *testing.T) { w.t = t; f(t); clean(t) })
	}
	check("fresh", clean)
	check("argument zero", func(t *testing.T) {
		// A cached program runs again under the next request's path.
		w.send(runFrame(0, 10, "/next/request/suite"))
		if r := w.reply(); r.status != 0 || r.stdout != "[atexit]/next/request/suite" {
			t.Fatalf("%+v", r)
		}
	})
	check("services", func(t *testing.T) {
		a, b := w.run(3, 20), w.run(3, 20)
		if a.status != 0 || a.signal != 0 || b.status != 0 || b.signal != 0 || a.timedOut || a.stdout == b.stdout {
			t.Fatalf("%+v\n%+v", a, b)
		}
	})
	check("status", func(t *testing.T) {
		if r := w.run(4, 10); r != (jitReply{status: 125}) {
			t.Fatalf("%+v", r)
		}
		if r := w.run(5, 10); r != (jitReply{signal: 9}) {
			t.Fatalf("%+v", r)
		}
		if r := w.run(9, 10); r != (jitReply{status: 6}) {
			t.Fatalf("%+v", r)
		}
	})
	check("capture", func(t *testing.T) {
		r := w.run(8, 10)
		var all strings.Builder
		for i := range 200 {
			all.Write(bytes.Repeat([]byte{byte('a' + i%26)}, 1000))
		}
		want := all.String()
		if r.status != 7 || !r.truncated || r.overlap || r.stdout != want[:65536] || r.stderr != want[len(want)-65536:] {
			t.Fatalf("status %d truncated %t, %d and %d bytes", r.status, r.truncated, len(r.stdout), len(r.stderr))
		}
	})
	check("deadline", func(t *testing.T) {
		started := time.Now()
		r := w.run(11, 1)
		if took := time.Since(started); !r.timedOut || took < time.Second || took > 3*time.Second {
			t.Fatalf("%+v after %v", r, took)
		}
		pid, err := strconv.Atoi(r.stdout)
		if err != nil {
			t.Fatal(err)
		}
		gone(t, pid, 2*time.Second)
	})
	check("deadline under load", func(t *testing.T) {
		started := time.Now()
		r := w.run(6, 1)
		if took := time.Since(started); !r.timedOut || !r.truncated || took > 3*time.Second {
			t.Fatalf("timeout %t truncated %t after %v", r.timedOut, r.truncated, took)
		}
	})
	check("silent descendant", func(t *testing.T) {
		for range 20 {
			started := time.Now()
			r := w.run(7, 10)
			if took := time.Since(started); r != (jitReply{status: 3, stdout: "parent"}) || took > time.Second {
				t.Fatalf("%+v after %v", r, took)
			}
		}
	})
	check("noisy descendant", func(t *testing.T) {
		started := time.Now()
		r := w.run(10, 10)
		if took := time.Since(started); r.status != 4 || r.timedOut || took > 2*time.Second {
			t.Fatalf("status %d after %v", r.status, took)
		}
	})
	check("armed", func(t *testing.T) {
		w.send(armFrame(1, path))
		w.expect("A")
		long := strings.Repeat("0123456789abcdef,", 3850)
		for i, tape := range []string{"1,2", "", long} {
			w.send(goFrame(10, i < 2, tape))
			if r := w.reply(); r != (jitReply{stdout: "<" + tape + ">41"}) {
				t.Fatalf("%q: %+v", tape[:min(len(tape), 20)], r)
			}
			if i < 2 {
				w.expect("A")
			}
		}
		// Cancelling and replacing an armed case runs neither.
		w.send(armFrame(1, path))
		w.expect("A")
		w.send([]byte("C"))
		w.expect("X")
		w.send(armFrame(4, path))
		w.expect("A")
		w.send(armFrame(1, path))
		w.expect("A")
		w.send(goFrame(10, false, "7"))
		if r := w.reply(); r.stdout != "<7>41" {
			t.Fatalf("%+v", r)
		}
		w.send(armFrame(1, path))
		w.expect("A")
	})
	_ = w.in.Close()
	if err := w.cmd.Wait(); err != nil {
		t.Errorf("worker exit: %v", err)
	}
}

// A process that never reached the test is no verdict. Kill an armed
// child before its tape arrives: the worker must not invent a result.
func TestSelfhostJITWorkerNeverGuesses(t *testing.T) {
	path := workerBundle(t, jitRunner(t), workerGuest)
	t.Run("armed child lost", func(t *testing.T) {
		for _, stop := range []bool{false, true} {
			w := startWorker(t, path)
			w.send(armFrame(1, path))
			w.expect("A")
			out, err := exec.Command("pgrep", "-P", strconv.Itoa(w.cmd.Process.Pid)).Output()
			pid, perr := strconv.Atoi(strings.TrimSpace(string(out)))
			if err != nil || perr != nil {
				t.Fatalf("no armed child: %q %v", out, err)
			}
			if stop {
				// The frame is written before the signal arrives.
				if err := syscall.Kill(pid, syscall.SIGSTOP); err != nil {
					t.Fatal(err)
				}
				w.send(goFrame(10, false, "1"))
				time.Sleep(50 * time.Millisecond)
			}
			if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
				t.Fatal(err)
			}
			if !stop {
				time.Sleep(20 * time.Millisecond)
				w.send(goFrame(10, false, "1"))
			}
			if n, _ := io.ReadFull(w.out, make([]byte, 1)); n != 0 {
				t.Errorf("stop=%t: a test that never ran has a result", stop)
			}
		}
	})
	t.Run("malformed", func(t *testing.T) {
		for name, frame := range map[string][]byte{
			"command":     []byte("Z"),
			"no timeout":  runFrame(0, 0, path),
			"timeout":     runFrame(0, 3601, path),
			"empty path":  runFrame(0, 1, ""),
			"long path":   runFrame(0, 1, strings.Repeat("x", 4081)),
			"nothing due": goFrame(1, false, ""),
			"long tape":   append(armFrame(1, path), le.AppendUint32(append(le.AppendUint64([]byte("G"), 1), 0), 65537)...),
		} {
			w := startWorker(t, path)
			w.send(frame)
			got, _ := io.ReadAll(w.out)
			if s := strings.TrimPrefix(string(got), "A"); s != "" {
				t.Errorf("%s: replied %q", name, got)
			}
			if err := w.cmd.Wait(); w.cmd.ProcessState.ExitCode() != 125 {
				t.Errorf("%s: %v", name, err)
			}
		}
		w := startWorker(t, path)
		w.send(runFrame(0, 1, path)[:12])
		_ = w.in.Close()
		if got, _ := io.ReadAll(w.out); len(got) != 0 {
			t.Errorf("ran a partial request: %q", got)
		}
	})
}

// However the driver or the worker ends, the running test ends with it.
func TestSelfhostJITWorkerLeavesNothing(t *testing.T) {
	path := workerBundle(t, jitRunner(t), workerGuest)
	for _, how := range []string{"driver exits", "driver exits after more input", "worker killed"} {
		t.Run(how, func(t *testing.T) {
			w := startWorker(t, path)
			w.send(runFrame(2, 30, path))
			pid := 0
			for end := time.Now().Add(5 * time.Second); pid == 0 && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
				out, _ := exec.Command("pgrep", "-P", strconv.Itoa(w.cmd.Process.Pid)).Output()
				pid, _ = strconv.Atoi(strings.TrimSpace(string(out)))
			}
			if pid == 0 {
				t.Fatal("no test process")
			}
			time.Sleep(100 * time.Millisecond)
			switch how {
			case "driver exits after more input":
				w.send([]byte("C"))
				time.Sleep(20 * time.Millisecond)
				fallthrough
			case "driver exits":
				_ = w.in.Close()
			default:
				_ = w.cmd.Process.Kill()
			}
			gone(t, pid, 2*time.Second)
			w.ended()
		})
	}
	t.Run("armed", func(t *testing.T) {
		w := startWorker(t, path)
		w.send(armFrame(2, path))
		w.expect("A")
		out, _ := exec.Command("pgrep", "-P", strconv.Itoa(w.cmd.Process.Pid)).Output()
		pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
		if err != nil {
			t.Fatal(err)
		}
		_ = w.cmd.Process.Kill()
		gone(t, pid, 2*time.Second)
		w.ended()
	})
}

// A test that takes its worker down ends the request with a diagnostic.
// There are no results, nothing runs twice, and the session recovers.
func TestSelfhostJITWorkerLost(t *testing.T) {
	jitRunner(t)
	const src = `module app
import "std/io"
import "std/process"
func hit() {
    cmd := process.Command.new("/bin/sh")
    cmd.arg("-c")
    cmd.arg("echo x >> ran; test -e armed && kill -9 $(ps -o ppid= -p $PPID); sleep 0.2")
    match cmd.output("") { Ok(o) => {}; Err(e) => {} }
}
`
	for name, tests := range map[string]string{
		"test":     "func test_hit() { hit() }\nfunc test_other() {}\n",
		"property": "//! prop: cases=3\nfunc test_hit(x: u8) { hit() }\n",
	} {
		for _, prewarm := range []string{"0", "1"} {
			t.Run(name+prewarm, func(t *testing.T) {
				t.Setenv("KERN_DEV_JIT_PREWARM", prewarm)
				dir, write, dev := jitTests(t, "module app\nfunc main() {}\n", src+tests, "--engine=jit", "--jobs=1", "--timeout=5")
				if r := dev("test"); !r.OK {
					t.Fatalf("%+v %v", r.Result, r.Diagnostics)
				}
				write("armed", "")
				write("ran", "")
				r := dev("test")
				if r.OK || len(r.Diagnostics) != 1 || !strings.Contains(r.Diagnostics[0].Message, "BUILD_LINK") || r.Result != nil && r.Result.Tests != nil {
					t.Fatalf("%+v %v", r.Result, r.Diagnostics)
				}
				if ran, err := os.ReadFile(filepath.Join(dir, "ran")); err != nil || string(ran) != "x\n" {
					t.Fatalf("the test ran %q times: %v", ran, err)
				}
				if err := os.Remove(filepath.Join(dir, "armed")); err != nil {
					t.Fatal(err)
				}
				if r := dev("test"); !r.OK {
					t.Fatalf("no recovery: %+v %v", r.Result, r.Diagnostics)
				}
			})
		}
	}
}

// Workers outlive a request only while the program is unchanged, and the
// next request's own path is what a test sees and can start again.
func TestSelfhostJITWorkerReuse(t *testing.T) {
	jitRunner(t)
	app := func(n int) string {
		return fmt.Sprintf("module app\nfunc value() -> u64 { return %du64 }\nfunc main() {}\n", n)
	}
	const src = `module app
import "std/io"
import "std/process"
func probe() {
    args := io.args()
    print_str(args.get(0usize).as_view())
    cmd := process.Command.new("/bin/sh")
    cmd.arg("-c")
    cmd.arg("ps -o ppid= -p $PPID | tr -d ' \\n'")
    match cmd.output("") { Ok(o) => { print_str(" "); print_str(o.stdout.as_view()) }; Err(e) => {} }
}
func test_again() {
    args := io.args()
    cmd := process.Command.new(args.get(0usize).as_view())
    cmd.arg("2")
    match cmd.output("") { Ok(o) => expect(o.status.success()); Err(e) => expect(false) }
}
func test_probe() { probe(); print_str(" "); print_u64(value()); expect(false) }
func test_quiet() {}
`
	for _, prewarm := range []string{"0", "1"} {
		t.Run(prewarm, func(t *testing.T) {
			t.Setenv("KERN_DEV_JIT_PREWARM", prewarm)
			_, write, dev := jitTests(t, app(1), src, "--engine=jit", "--jobs=1")
			probe := func(value string) (string, string) {
				t.Helper()
				r := dev("test")
				if len(r.Diagnostics) != 0 || r.Result.Tests == nil || r.Result.Tests.Pass != 2 || len(r.Result.Failures) != 1 {
					t.Fatalf("%+v %v", r.Result, r.Diagnostics)
				}
				f := strings.Fields(r.Result.Failures[0].Runs[0].Stdout)
				if len(f) != 3 || f[2] != value {
					t.Fatalf("want value %s: %q", value, f)
				}
				return f[0], f[1]
			}
			path1, worker1 := probe("1")
			path2, worker2 := probe("1")
			if path1 == path2 || worker1 != worker2 {
				t.Errorf("rerun: paths %s %s, workers %s %s", path1, path2, worker1, worker2)
			}
			write("app.kern", app(5))
			if _, worker := probe("5"); worker == worker2 {
				t.Errorf("an edited program kept worker %s", worker)
			}
			write("app.kern", app(1))
			probe("1")
		})
	}
}

// Tests that may have started are never repeated, and a runner that
// declines the protocol still runs each of them exactly once.
func TestSelfhostJITWorkerFallback(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Skip("macOS arm64 only")
	}
	const tests = "module app\nfunc test_a() {}\nfunc test_b() {}\n//! prop: cases=2\nfunc test_p(x: u8) {}\n"
	for _, tc := range []struct {
		name, worker string
		declined     bool
	}{
		{"declined", "exit 2", true},
		{"declined with output", "echo noise >&2; exit 2", true},
		{"entered", "echo kern-test-ready >&2; exit 0", false},
		{"crashed", "kill -9 $$", false},
		{"wrong greeting", "printf KJS9; exit 0", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner := filepath.Join(t.TempDir(), "runner")
			script := "#!/bin/sh\nif [ \"$1\" = --kern-jit-supervisor ]; then " + tc.worker + "; fi\necho x >> ran\necho kern-test-ready >&2\n"
			if err := os.WriteFile(runner, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("KERN_DEV_JIT", runner)
			t.Setenv("KERN_DEV_JIT_PREWARM", "0")
			dir, _, dev := jitTests(t, "module app\nfunc main() {}\n", tests, "--engine=jit", "--jobs=1")
			r := dev("test")
			ran, _ := os.ReadFile(filepath.Join(dir, "ran"))
			if tc.declined {
				if !r.OK || string(ran) != "x\nx\nx\nx\n" {
					t.Fatalf("%+v %v, ran %q", r.Result, r.Diagnostics, ran)
				}
			} else if r.OK || len(r.Diagnostics) != 1 || !strings.Contains(r.Diagnostics[0].Message, "BUILD_LINK") || len(ran) != 0 {
				t.Fatalf("%+v %v, ran %q", r.Result, r.Diagnostics, ran)
			}
		})
	}
}
