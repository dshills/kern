package tests

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/backend/native"
)

// Drive real Clang from the Kern executable, in a checkout-independent
// project. Only the harness knows where the standard library lives.
func TestSelfhostDriver(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	bin := frontBinary(t)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "project with spaces")
	scratch := filepath.Join(dir, "temporary files")
	if err := os.MkdirAll(scratch, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(file, contents string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, file), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(file string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	run := func(code int, want, diagnostic string, args ...string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, append([]string{args[0], "--human"}, args[1:]...)...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "KERN_ROOT="+root, "TMPDIR="+scratch, "KERN_STACK_BYTES=", "KERN_ALLOC_REPORT=0")
		cmd.Stdin = strings.NewReader("from stdin")
		var out, diag bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &diag
		err := cmd.Run()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code || out.String() != want || !strings.Contains(diag.String(), diagnostic) || (diagnostic == "" && diag.Len() != 0) {
			t.Fatalf("%v: %v, stdout %.240q stderr %.500q", args, err, out.String(), diag.String())
		}
		for _, parent := range []string{dir, scratch} {
			files, err := os.ReadDir(parent)
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range files {
				if strings.HasPrefix(f.Name(), "kern-build-") {
					t.Fatalf("%v left %s", args, f.Name())
				}
			}
		}
	}
	const manifest = `{"entry":"app.kern","output":"my app","opt":"release","stack_bytes":1048576}`
	const app = `module app
import "std/io"
func main() -> i32 {
    args := io.args()
    print_u64(u64(thread.stack_bytes()))
    println()
    if args.len() > 1usize {
        print_str(args.get(1usize).as_view())
        println()
        match io.read_stdin() {
            Ok(text) => print_str(text.as_view())
            Err(e) => return 3i32
        }
        eprint_str("diagnostic")
        return 27i32
    }
    return 0i32
}
`
	write("kern.mod", manifest)
	write("app.kern", app)
	write("app_test.kern", "module app\nfunc test_ok() { expect(true) }\n//! expect: trap bounds\nfunc test_bounds() { trap_kind(bounds) }\n")
	run(0, "", "", "check")
	run(0, "", "", "build", "--emit-llvm=my app.ll")
	if !bytes.Contains(read("my app.ll"), []byte("call void @kern_set_stack_bytes(i64 1048576)")) {
		t.Fatal("missing manifest stack setting")
	}
	exe := filepath.Join(dir, "my app")
	before := read("my app")
	if output, err := exec.Command(exe).Output(); err != nil || string(output) != "1048576\n" {
		t.Fatalf("manifest executable: %v, %q", err, output)
	}
	run(27, "2097152\n--a b; $HOME\nfrom stdin", "diagnostic", "run", "app.kern", "--stack-bytes=2097152", "--opt=debug", "--", "--a b; $HOME")
	run(27, "2097152\n--help\nfrom stdin", "diagnostic", "run", "app.kern", "--stack-bytes=2097152", "--", "--help")
	const pass = "PASS app.test_ok\nPASS app.test_bounds\n2 passed, 0 failed, 0 mismatched, 0 timed out, 0 skipped\n"
	run(0, pass, "", "test", "--root", root)
	write("kern.mod", `{"entry":"app.kern"}`)
	run(0, pass, "", "test")
	// Tests start with fresh thread-local storage. A successful process
	// exit in one test must not prevent dispatch of the next test.
	write("app_test.kern", `module app
thread_local hits: u64 = 0u64
func test_a() { hits = hits + 1u64; expect(hits == 1u64) }
func test_b() { hits = hits + 1u64; expect(hits == 1u64) }
func test_early() { exit(0i32) }
func test_after() { print_str("after\n") }
`)
	const isolated = "PASS app.test_a\nPASS app.test_b\nPASS app.test_early\nPASS app.test_after\n4 passed, 0 failed, 0 mismatched, 0 timed out, 0 skipped\n"
	run(0, isolated, "", "test")
	run(0, "", "", "build", "--tests", "-o", "test runner")
	write("app_test.kern", "module app\nfunc test_exit() { exit(12i32) }\nfunc test_ok() {}\n")
	run(0, "PASS app.test_ok\n1 passed, 0 failed, 0 mismatched, 0 timed out, 0 skipped\n", "", "test", "--run=test_ok$", "--jobs=8")
	run(1, "FAIL app.test_exit: interp/debug exit 12\nPASS app.test_ok\n1 passed, 1 failed, 0 mismatched, 0 timed out, 0 skipped\n", "", "test", "--timeout=2")
	for _, tc := range []struct {
		arg    string
		status int
		want   string
	}{{"0", 0, ""}, {"3", 0, "after\n"}, {"4", 2, ""}, {"", 2, ""}, {"+3", 2, ""}, {" 3", 2, ""}, {"3a", 2, ""}, {"18446744073709551616", 2, ""}} {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		cmd := exec.CommandContext(ctx, filepath.Join(dir, "test runner"), tc.arg)
		result, err := cmd.CombinedOutput()
		cancel()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != tc.status || string(result) != tc.want {
			t.Fatalf("test selector %q: %v, got %q", tc.arg, err, result)
		}
	}
	run(2, "", "CLI_INVALID_FLAGS", "build")
	run(2, "", "CLI_INVALID_FLAGS", "build", "-o", "app.kern")
	run(2, "", "CLI_INVALID_FLAGS", "build", "-o", "my app", "--emit-llvm=my app")
	run(2, "", "CLI_INVALID_FLAGS", "run", "--opt=fast")
	run(2, "", "CLI_INVALID_FLAGS", "test", "--opt=release", "--test-hooks")
	run(2, "", "CLI_INVALID_FLAGS", "check", "--unexpected")
	write("kern.mod", `{"entry":"app.kern","env":"freestanding"}`)
	run(1, "", "ENV_HOSTED_ONLY", "run")
	write("kern.mod", manifest)
	write("broken.c", "this is not C\n")
	run(1, "", "BUILD_LINK", "build", "--c-source=broken.c")
	write("app.kern", "module app\nfunc main() -> i32 { return true }\n")
	run(1, "", "TYPE_MISMATCH", "check")
	run(1, "", "TYPE_MISMATCH", "build")
	if !bytes.Equal(read("my app"), before) {
		t.Fatal("failed build replaced the previous executable")
	}
	for _, src := range []string{
		"func main(x: u64) {}", "func main[T: Copy]() {}", "func main() -> bool { return true }",
		"extern \"C\" func main() -> i32",
		"interface Clock { func read(view self) -> u64 }\ncapability clock: Clock\nfunc main() needs { clock } { print_u64(clock.read()) }",
	} {
		write("app.kern", "module app\n"+src+"\n")
		run(0, "", "", "check")
		run(1, "", "IR_ENTRY", "build")
		run(1, "", "IR_ENTRY", "run")
		if !bytes.Equal(read("my app"), before) {
			t.Fatal("invalid entry replaced previous executable")
		}
	}
	for _, tc := range []struct {
		ty, literal, conversion string
		status                  int
	}{
		{"i8", "-1", "sext i8", 255}, {"u8", "254", "zext i8", 254},
		{"i16", "-2", "sext i16", 254}, {"u16", "65535", "zext i16", 255},
		{"i32", "-3", "ret i32 %r", 253}, {"u32", "4294967295", "ret i32 %r", 255},
		{"i64", "-4294967297", "trunc i64", 255}, {"u64", "4294967317", "trunc i64", 21},
		{"isize", "-4", "trunc i64", 252}, {"usize", "4294967303", "trunc i64", 7},
	} {
		write("app.kern", "module app\nfunc main() -> "+tc.ty+" { return "+tc.literal+tc.ty+" }\n")
		for _, mode := range []string{"debug", "release"} {
			run(0, "", "", "build", "--opt="+mode, "--emit-llvm=status.ll")
			_, entry, found := strings.Cut(string(read("status.ll")), "define internal i32 @kern.entry()")
			_, entry, body := strings.Cut(entry, " {\n")
			entry, _, _ = strings.Cut(entry, "}")
			if !found || !body || !strings.Contains(entry, tc.conversion) {
				t.Fatalf("%s %s: %s", tc.ty, mode, entry)
			}
			cmd := exec.Command(filepath.Join(dir, "my app"))
			out, err := cmd.CombinedOutput()
			if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != tc.status || len(out) != 0 {
				t.Fatalf("%s %s: want %d, got %v %.300s", tc.ty, mode, tc.status, err, out)
			}
		}
	}
	// The first call replaces a live output and the second initializes
	// empty storage. Check destructor order independently of the Go seed.
	write("app.kern", `module app
struct Token nocopy { id: u64 }
impl Token { destructor(edit self) { print_u64(self.id); println() } }
func write(t: out Token, b: bool) { if b { t = Token { id: 1u64 } }; t = Token { id: 2u64 } }
func main() {
    var a: Token
    write(out a, true)
    drop(a)
    var b: Token
    write(out b, false)
    drop(b)
}
`)
	for _, mode := range []string{"debug", "release"} {
		run(0, "1\n2\n2\n", "", "run", "--opt="+mode)
	}
	write("app.kern", "module app\nfunc main() { trap() }\n")
	run(134, "", `"kind":"explicit"`, "run", "--opt=debug")
}

// Trimming is opt-in and affects the runtime file table alone. Compare
// builds under different roots and keep user strings and siblings intact.
func TestSelfhostTrimPaths(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	bin := frontBinary(t)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	write := func(dir, src string) string {
		t.Helper()
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "main.kern")
		if err := os.WriteFile(path, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	run := func(dir string, status int, args ...string) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "KERN_ROOT="+root, "KERN_ALLOC_REPORT=0")
		got, err := cmd.CombinedOutput()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != status {
			t.Fatalf("%v: %v %.400s", args, err, got)
		}
		return got
	}
	src := "module app\nfunc main() { trap() }\n"
	var first []byte
	for _, name := range []string{"proj", "proj sibling"} {
		dir := filepath.Join(parent, name)
		path := write(dir, src)
		plain := run(dir, 0, "emit-llvm", "--release", "--std", filepath.Join(root, "std"), path)
		if !bytes.Contains(plain, []byte(path)) {
			t.Fatal("missing default absolute source path")
		}
		trimmed := run(dir, 0, "emit-llvm", "--trim-paths", "--release", "--std", filepath.Join(root, "std"), path)
		if bytes.Contains(trimmed, []byte(dir)) || !bytes.Contains(trimmed, []byte(`c"main.kern\00"`)) {
			t.Fatal("source file was not made relative")
		}
		if first != nil && !bytes.Equal(first, trimmed) {
			t.Fatal("LLVM changed when moving project")
		}
		first = trimmed
		run(dir, 0, "build", "--trim-paths", "--opt=release", "--emit-llvm=main.ll", "-o", "main", path)
		linked, err := os.ReadFile(filepath.Join(dir, "main.ll"))
		if err != nil || !bytes.Equal(linked, trimmed) {
			t.Fatalf("driver and emitter differ: %v", err)
		}
	}
	dir := filepath.Join(parent, "proj")
	sibling := filepath.Join(parent, "proj sibling", "main.kern")
	external := run(dir, 0, "emit-llvm", "--std", filepath.Join(root, "std"), "--trim-paths", sibling)
	if !bytes.Contains(external, []byte(sibling)) {
		t.Fatal("trim matched a sibling directory")
	}
	trace := run(dir, 134, "run", "--trim-paths", "main.kern")
	if !bytes.Contains(trace, []byte(`"file":"main.kern","span":{"start":25,"end":31}`)) {
		t.Fatalf("wrong runtime location: %s", trace)
	}
	path := write(dir, "module app\nfunc main() { print_str(\""+dir+"/literal\") }\n")
	got := run(dir, 0, "run", "--trim-paths", path)
	if string(got) != dir+"/literal" {
		t.Fatalf("altered user string: %q", got)
	}
	write(dir, "module app\nfunc main() { missing() }\n")
	bad := run(dir, 2, "build", "--trim-paths", "-o", "app", path)
	if !bytes.Contains(bad, []byte(path)) {
		t.Fatalf("changed diagnostic path: %s", bad)
	}
}

// Help must work before project discovery, JSON input or a dev session.
func TestSelfhostHelp(t *testing.T) {
	bin := frontBinary(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "kern.mod"), []byte("broken manifest"), 0600); err != nil {
		t.Fatal(err)
	}
	// Keep stdin open without writing anything. Reading a request would hang.
	input, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range []*os.File{input, writer} {
		t.Cleanup(func() {
			if err := file.Close(); err != nil {
				t.Error(err)
			}
		})
	}
	run := func(status int, args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "KERN_ROOT="+filepath.Join(dir, "absent"), "KERN_ALLOC_REPORT=0")
		cmd.Stdin = input
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != status ||
			(status == 0 && stderr.Len() != 0) ||
			(status != 0 && (stdout.Len() != 0 || !strings.Contains(stderr.String(), "usage:"))) {
			t.Fatalf("%v: %v stdout %.240q stderr %.240q", args, err, stdout.String(), stderr.String())
		}
		return stdout.String()
	}
	overview := run(0, "--help")
	if !strings.Contains(overview, "Kern native compiler") || overview != run(0, "-h") || overview != run(0, "help") {
		t.Fatalf("inconsistent help: %s", overview)
	}
	for _, name := range strings.Fields("new guide doctor lsp check dev build run profile test version format apply-structured-edit explain-ownership gate show-reach show-layout show-effects show-allocations show-copies show-bounds-checks emit-ir emit-asm emit-llvm emit-tests lex parse index syntax resolve types") {
		text := run(0, "help", name)
		if !strings.Contains(overview, name) || !strings.HasPrefix(text, "Usage: kern "+name) || text != run(0, name, "--help") {
			t.Errorf("inconsistent help for %s: %s", name, text)
		}
	}
	if !strings.Contains(run(0, "dev", "-h"), "--stdio") || !strings.Contains(run(0, "test", "-h"), "--capture") {
		t.Error("missing dev session or property capture options")
	}
	run(2, "help", "unknown")
	run(2, "unknown", "--help")
	run(2, "help", "dev", "extra")
}

func TestSelfhostStackEnvironment(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"app.kern","stack_bytes":3145728}`)
	write("app.kern", "module m\nfunc main() { print_u64(u64(thread.stack_bytes())) }\n")
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ value, want string }{
		{"0002097152", "2097152"},
		{"00002097152", "3145728"}, // RB1 accepts at most ten decimal digits.
	} {
		cmd := exec.Command(frontBinary(t), "run", "--engine=interp")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "KERN_ROOT="+root, "KERN_STACK_BYTES="+tt.value)
		if out, err := cmd.Output(); err != nil || string(out) != tt.want {
			t.Fatalf("KERN_STACK_BYTES=%s: %v, got %q, want %q", tt.value, err, out, tt.want)
		}
	}
}
