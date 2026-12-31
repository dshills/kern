package tests

import (
	"bytes"
	"debug/elf"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/backend/native"
)

// Boot the actual output of the Kern driver. The fixture transcript checks
// the program, the runtime's trap locations and the final halt status.
func TestSelfhostFreestandingBoot(t *testing.T) {
	files, err := filepath.Glob("freestanding/*.out")
	if err != nil || len(files) == 0 {
		t.Fatalf("freestanding transcripts: %v", err)
	}
	for _, triple := range fsTriples {
		t.Run(triple, func(t *testing.T) {
			bootable(t, triple)
			for _, path := range files {
				name := strings.TrimSuffix(filepath.Base(path), ".out")
				if name == "mmio" && triple != native.FreestandingTriple {
					continue
				}
				for _, level := range []string{"debug", "release"} {
					t.Run(name+"/"+level, func(t *testing.T) {
						t.Parallel()
						want, err := os.ReadFile(path)
						if err != nil {
							t.Fatal(err)
						}
						image := filepath.Join(t.TempDir(), "image")
						sourceCommand(t, ".", nil, 0, "build", "--env=freestanding", "--target="+triple, "--opt="+level, "--trim-paths", "-o", image, strings.TrimSuffix(path, ".out")+".kern")
						qemuRun(t, triple, image, want)
					})
				}
			}
		})
	}
}

// Rule 6.8 applies to production declarations before unreachable bodies
// disappear. Instantiations of a generic share the same source diagnostic.
func TestSelfhostFreestandingAvailability(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"app.kern","output":"image","env":"freestanding"}`)
	write("image", "existing")
	write("app_test.kern", `module fs
import "std/time"
func test_clock() { print_u64(time.wall_nanos()) }
`)
	const src = `module fs
import "std/time"
import "std/io"
func unused() -> u64 { return time.wall_nanos() }
func call(f: func() -> u64) -> u64 { return f() }
func stamp[T](x: own T) -> i32 { return i32(io.io_argc()) }
func main() -> i32 {
    print_u64(call(time.wall_nanos))
    a := io.read_file("data")
    m := Mutex.try_new(1u64)
    return stamp(1u64) + stamp(2u8)
}
`
	write("app.kern", src)
	want := []struct{ span, entry string }{
		{"time.wall_nanos()", "kern_time_wall_ns"},
		{"io.io_argc()", "kern_io_argc"},
		{"time.wall_nanos", "kern_time_wall_ns"},
		{"io.read_file(\"data\")", "kern_io_close` and 4 more"},
		{"m := Mutex.try_new(1u64)", "kern_mutex_drop"},
		{"Mutex.try_new(1u64)", "kern_mutex_try_new"},
	}
	for _, cmd := range []string{"check", "build"} {
		for _, level := range []string{"debug", "release"} {
			var result any
			if cmd == "check" {
				result = new(any)
			}
			ds := run(2, result, cmd, "--opt="+level)
			if len(ds) != len(want) {
				t.Fatalf("%s %s expected %d sites, got %+v", cmd, level, len(want), ds)
			}
			for i, d := range ds {
				if d.Code != "ENV_HOSTED_ONLY" || d.File != "app.kern" || src[d.Span.Start:d.Span.End] != want[i].span || !strings.Contains(d.Message, want[i].entry) {
					t.Fatalf("%s %s site %d: %+v", cmd, level, i, d)
				}
			}
		}
	}
	run(0, new(any), "check", "--env=hosted")
	if data, err := os.ReadFile(filepath.Join(dir, "image")); err != nil || string(data) != "existing" {
		t.Fatalf("rejected image replaced output: %q %v", data, err)
	}
	write("app.kern", "module fs\nfunc main() { print_u64(now_ns()) }\n")
	run(0, new(any), "check", "app.kern", "app_test.kern")
}

func TestSelfhostFreestandingOptions(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	write("app.kern", boardProgram)
	board, err := os.ReadFile("board/prefix_board.c")
	if err != nil {
		t.Fatal(err)
	}
	write("board.c", string(board))
	write("kern.mod", `{"entry":"app.kern","output":"image","env":"freestanding","board":"board.c","stack_bytes":65537,"heap_bytes":32768}`)
	for _, arg := range []string{"--tests", "--test-hooks", "--backtrace", "--cache=obj", "--c-source=board.c", "--heap-bytes=0", "--heap-bytes=31", "--heap-bytes=1073741840", "--startup=missing", "--linker-script=missing", "--board=missing", "--emit-llvm=board.c", "--target=" + native.HostTriple()} {
		if ds := run(2, nil, "build", arg); ds[0].Code != "CLI_INVALID_FLAGS" {
			t.Fatalf("%s: %v", arg, ds)
		}
	}
	for _, bad := range []string{`"heap_bytes":17`, `"board":"../board.c"`, `"startup":0`, `"linker_script":"/script"`} {
		write("kern.mod", `{"entry":"app.kern","env":"freestanding",`+bad+`}`)
		if ds := run(2, nil, "build"); ds[0].Code != "PROJECT_INVALID" {
			t.Fatal(ds)
		}
	}
	write("kern.mod", `{"entry":"app.kern","output":"image","env":"freestanding","board":"board.c","stack_bytes":65537,"heap_bytes":32768}`)
	sourceCommand(t, dir, nil, 0, "build", "--emit-llvm=app.ll")
	checkGuard := func(enabled bool) {
		data, err := os.ReadFile(filepath.Join(dir, "app.ll"))
		if err != nil || !strings.Contains(string(data), "define i32 @kern_main()") || strings.Contains(string(data), "@kern_set_args") || strings.Contains(string(data), "@kern_stack_limit") != enabled {
			t.Fatalf("wrong image entry or stack guard %v: %v", enabled, err)
		}
	}
	checkGuard(true)
	if native.Linkable() && native.QEMUAvailable(native.FreestandingTriple) {
		qemuRunCode(t, native.FreestandingTriple, filepath.Join(dir, "image"), []byte("up\n| hello from a board of the program's own\n| an hour's sleep returns at once without a clock; the time is 0\n| {\"halt\":{\"code\":7}}\n"), 7)
	}
	sourceCommand(t, dir, nil, 0, "build", "--emit-llvm=app.ll", "--unsafe-no-stack-check")
	checkGuard(false)
}

// Exercise the last fallback even where LLVM is installed. Darwin ar
// can exit successfully with an empty archive after invoking ranlib.
func TestSelfhostFreestandingArchive(t *testing.T) {
	dir, _, _ := selfhostJSONProject(t)
	for _, tool := range []string{"clang", "ar"} {
		path, err := exec.LookPath(tool)
		if err != nil {
			t.Skipf("%s unavailable", tool)
		}
		if err = os.Symlink(path, filepath.Join(dir, tool)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	archive := filepath.Join(dir, "program.a")
	for _, triple := range fsTriples {
		sourceCommand(t, ".", nil, 0, "build", "--env=freestanding", "--target="+triple, "-o", archive, "freestanding/hello.kern")
		list, err := exec.Command("ar", "t", archive).Output()
		if err != nil || len(strings.Fields(string(list))) != 5 {
			t.Fatalf("%s: expected five objects, got %s (%v)", triple, list, err)
		}
		want := elf.EM_AARCH64
		if triple == native.FreestandingTripleX8664 {
			want = elf.EM_X86_64
		}
		for _, name := range strings.Fields(string(list)) {
			data, err := exec.Command("ar", "p", archive, name).Output()
			if err != nil {
				t.Fatal(err)
			}
			obj, err := elf.NewFile(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if obj.Machine != want || obj.Type != elf.ET_REL {
				t.Fatalf("%s: %s %s", name, obj.Machine, obj.Type)
			}
		}
	}
}
