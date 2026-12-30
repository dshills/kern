package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/interp"
)

func TestSelfhostProfile(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	bin := frontBinary(t)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	dir, write, _ := selfhostJSONProject(t)
	scratch := filepath.Join(dir, "profile scratch")
	if err := os.Mkdir(scratch, 0700); err != nil {
		t.Fatal(err)
	}
	run := func(src, mode, want string, code int, rows ...interp.FunctionProfile) {
		t.Helper()
		write("app.kern", "module app\n"+src)
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, "profile", "--opt="+mode, "--backtrace", "app.kern", "--", "one two")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "KERN_ROOT="+root, "TMPDIR="+scratch, "KERN_BACKTRACE=1", "KERN_ALLOC_REPORT=0")
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code || stdout.String() != want {
			t.Fatalf("%s: %v stdout %q stderr %s", mode, err, stdout.String(), stderr.String())
		}
		lines := strings.Split(strings.TrimSuffix(stderr.String(), "\n"), "\n")
		if code == 134 {
			if len(lines) != 3 || !strings.Contains(lines[0], `"kind":"explicit"`) || !strings.Contains(lines[1], `"backtrace"`) {
				t.Fatalf("missing trap or backtrace: %s", stderr.String())
			}
		} else if len(lines) != 1 {
			t.Fatalf("extra stderr: %s", stderr.String())
		}
		var got []interp.FunctionProfile
		if err := json.Unmarshal([]byte(lines[len(lines)-1]), &got); err != nil || !slices.Equal(got, rows) {
			t.Fatalf("%s: %v got %+v, want %+v", mode, err, got, rows)
		}
		if files, err := os.ReadDir(scratch); err != nil || len(files) != 0 {
			t.Fatalf("profile cleanup: %v %v", files, err)
		}
	}
	row := func(name string, calls, blocks uint64) interp.FunctionProfile {
		return interp.FunctionProfile{Name: "app." + name, Calls: calls, Blocks: blocks}
	}
	const basic = `import "std/io"
func inc(n: u64) -> u64 { return n + 1u64 }
func unused() {}
func main() -> i32 {
    args := io.args()
    print_str(args.get(1usize).as_view())
    print_u64(inc(inc(40u64)))
    return 17i32
}
`
	run(basic, "debug", "one two42", 17, row("inc", 2, 2), row("main", 1, 1))
	// The release inliner folds both calls into the caller.
	run(basic, "release", "one two42", 17, row("main", 1, 1))
	run("func stop() { print_u64(45u64); exit(23i32) }\nfunc main() { stop() }\n",
		"debug", "45", 23, row("main", 1, 1), row("stop", 1, 1))
	for _, mode := range []string{"debug", "release"} {
		run("func fail[T: Copy](v: T) { trap() }\nfunc main() { fail(3u32) }\n",
			mode, "", 134, row("fail[T=u32]", 1, 1), row("main", 1, 1))
		// 2 threads x 2,000 loop iterations x 5 recursive calls.
		// A back edge in the worker must not count as a new call.
		run(`func walk(n: u64) -> u64 {
    if n == 0u64 { return 0u64 }
    return 1u64 + walk(n - 1u64)
}
func worker() -> u64 {
    total := 0u64
    for i in 0usize..2000usize { total = total + walk(4u64) }
    return total
}
func main() {
    match thread.spawn(worker) {
        Ok(t) => { v := worker(); print_u64(v + t.join()) }
        Err(e) => { trap() }
    }
}
`, mode, "16000", 0, row("walk", 20000, 40000), row("worker", 2, 8006), row("main", 1, 3))
	}
	// Even a program with user functions should pay nothing on normal builds.
	sourceCommand(t, dir, nil, 0, "build", "--emit-llvm=ordinary.ll", "-o", "ordinary", "app.kern")
	if ir, err := os.ReadFile(filepath.Join(dir, "ordinary.ll")); err != nil || bytes.Contains(ir, []byte("kern.profile")) {
		t.Fatalf("unexpected instrumentation in ordinary build or unreadable IR: %v", err)
	}
}
