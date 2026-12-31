package tests

import (
	"bytes"
	"debug/dwarf"
	"debug/elf"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/source"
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

func TestSelfhostFreestandingDebug(t *testing.T) {
	want, err := os.ReadFile("freestanding/hello.out")
	if err != nil {
		t.Fatal(err)
	}
	for _, triple := range fsTriples {
		t.Run(triple, func(t *testing.T) {
			bootable(t, triple)
			image := filepath.Join(t.TempDir(), "image")
			if b := sourceCommand(t, ".", nil, 0, "build", "--env=freestanding", "--debug", "--target="+triple, "-o", image, "freestanding/hello.kern"); len(b) > 0 {
				t.Fatalf("debug image: %s", b)
			}
			f, err := elf.Open(image)
			if err != nil {
				t.Fatal(err)
			}
			data, err := f.DWARF()
			if err != nil {
				t.Fatal(err)
			}
			r := data.Reader()
			for {
				e, err := r.Next()
				if err != nil || e == nil {
					t.Fatalf("no Kern DWARF: %v", err)
				}
				if e.Tag == dwarf.TagSubprogram && e.Val(dwarf.AttrName) == "fs.main" {
					break
				}
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			qemuRun(t, triple, image, want)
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

// The emulator and queries need the target but never link board inputs.
// A hosted-only action must distinguish an incompatible command from a
// malformed project, even when the test filter would select nothing.
func TestSelfhostFreestandingProject(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	// Resolve the compiler before hiding the toolchain from source commands.
	t.Setenv("KERN_FRONT", frontBinary(t))
	write("app.kern", "module fs\nfunc main() -> i32 { print_str(\"works\"); return 7i32 }\n")
	const want = "works{\"halt\":{\"code\":7}}\n"
	for _, triple := range fsTriples {
		write("kern.mod", `{"entry":"app.kern","env":"freestanding","target":"`+triple+`","board":"missing.c","linker_script":"missing.ld","startup":"missing.S","heap_bytes":32768}`)
		for _, action := range []string{"show-layout", "show-effects", "show-copies", "emit-asm"} {
			var result struct{ Target string }
			run(0, &result, action)
			if result.Target != triple {
				t.Fatalf("%s: expected %s, got %s", action, triple, result.Target)
			}
		}
		for _, args := range [][]string{{"test"}, {"test", "--engine=interp"}, {"test", "--engine=native"}, {"test", "--env=hosted"}, {"test", "--run=missing"}, {"run", "--engine=native"}, {"debug"}, {"profile"}, {"build", "-o", "image"}} {
			if ds := run(2, nil, args...); len(ds) != 1 || ds[0].Code != "CLI_INVALID_FLAGS" {
				t.Fatalf("%s: %+v", args, ds)
			}
		}
		t.Run(triple, func(t *testing.T) {
			t.Setenv("PATH", t.TempDir())
			for _, args := range [][]string{{"run"}, {"run", "--engine=interp"}} {
				if got := sourceCommand(t, dir, nil, 7, args...); string(got) != want {
					t.Fatalf("%s: %q", args, got)
				}
			}
			for _, action := range []string{"check", "show-allocations", "show-bounds-checks", "emit-ir"} {
				run(0, new(any), action, "--json")
			}
		})
	}
	write("kern.mod", `{"entry":"app.kern","env":"freestanding","heap_bytes":17}`)
	for _, action := range []string{"test", "run", "show-layout"} {
		if ds := run(2, nil, action); ds[0].Code != "PROJECT_INVALID" {
			t.Fatalf("%s: %+v", action, ds)
		}
	}
	write("kern.mod", `{"entry":"app.kern","env":"hosted"}`)
	t.Setenv("PATH", t.TempDir())
	if got := sourceCommand(t, dir, nil, 7, "run", "--env=freestanding"); string(got) != want {
		t.Fatalf("explicit bare-metal run: %q", got)
	}
	write("kern.mod", `{"entry":"app.kern","env":"freestanding"}`)
	if got := sourceCommand(t, dir, nil, 7, "run", "--env=hosted", "--engine=interp"); string(got) != "works" {
		t.Fatalf("hosted override: %q", got)
	}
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
	t.Run("boot", func(t *testing.T) {
		bootable(t, native.FreestandingTriple)
		qemuRunCode(t, native.FreestandingTriple, filepath.Join(dir, "image"), []byte("up\n| hello from a board of the program's own\n| an hour's sleep returns at once without a clock; the time is 0\n| {\"halt\":{\"code\":7}}\n"), 7)
	})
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

func TestSelfhostFreestandingCleanup(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	const lock = "func use(m: view[Mutex[u64]]) { with x := m.lock() { x = 3u64 } }"
	const src = `module fs
import "std/io"
struct Holder { x: Shared[u64] }
func first(x: own Holder) {}
func second(y: own Holder) {}
func close_a(a: own io.File) {}
func close_b(b: own io.File) {}
func borrow(c: view[io.File]) {}
func explicit(d: own io.File) { drop(d) }
func matched() { match io.open_read("path") { Ok(file) => {}; Err(e) => {} } }
` + lock + `
func main() {}
`
	write("app.kern", src)
	want := []struct{ span, name, entries string }{
		{"x: own Holder", "an operation", "`kern_shared_drop`"},
		{"y: own Holder", "an operation", "`kern_shared_drop`"},
		{"a: own io.File", "an operation", "`kern_io_close`"},
		{"b: own io.File", "an operation", "`kern_io_close`"},
		{"drop(d)", "an operation", "`kern_io_close`"},
		{"io.open_read(\"path\")", "io.open_read", "`kern_io_err_code` and 1 more"},
		{"file", "an operation", "`kern_io_close`"},
		{lock, "Mutex.unlock", "`kern_mutex_unlock`"},
		{"m.lock()", "Mutex.lock", "`kern_mutex_lock`"},
	}
	for _, level := range []string{"debug", "release"} {
		ds := run(2, new(any), "check", "--env=freestanding", "--opt="+level, "app.kern")
		if len(ds) != len(want) {
			t.Fatalf("%s: expected %d sites, got %+v", level, len(want), ds)
		}
		for i, d := range ds {
			w := want[i]
			message := "call to `" + w.name + "` needs the hosted runtime (" + w.entries + "), which a freestanding image does not have"
			if d.Code != "ENV_HOSTED_ONLY" || src[d.Span.Start:d.Span.End] != w.span || d.Message != message {
				t.Fatalf("%s: site %d at %q: %+v", level, i, src[d.Span.Start:d.Span.End], d)
			}
		}
	}
	std, err := filepath.Abs("../std")
	if err != nil {
		t.Fatal(err)
	}
	write("app.kern", "module fs\n"+lock+"\nfunc main() { m := Mutex.new(1u64); use(m) }\n")
	program := sourceCommand(t, dir, nil, 0, "emit-llvm", "--std", std, "app.kern")
	if !bytes.Contains(program, []byte("call ptr @kern_mutex_lock(")) || bytes.Contains(program, []byte("call ptr @kern_mutex_data(")) {
		t.Fatal("expected lock to supply the data pointer directly")
	}
}

// Generic library destructors and generic methods report matching freestanding
// diagnostics in the Go seed and self-hosted compilers.
func TestSelfhostFreestandingGenericDestructorParity(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	const src = `module fs
import "std/io"
import "std/mem"
func use_arena() {
    a := ArenaIn[u64, mem.PageAllocator].new_in(mem.PageAllocator.new())
    r := a.try_alloc(1u64)
}
func use_box() {
    b := BoxIn[u64, mem.PageAllocator].try_new_in(1u64, mem.PageAllocator.new())
}
func use_writer(w: own io.BufWriter[io.File]) {
    r := w.flush()
}
func use_vec(v: own Vec[io.File]) {}
func main() {}
`
	write("app.kern", src)
	fs := []*source.File{{Name: "app.kern", Bytes: []byte(src)}}
	for _, level := range []string{"debug", "release"} {
		goDiags := checkFilesAt(fs, "freestanding", level)
		shDiags := run(2, new(any), "check", "--env=freestanding", "--opt="+level, "app.kern")
		if len(shDiags) != len(goDiags) {
			t.Fatalf("%s: selfhost %d diagnostics != go %d\nselfhost: %+v\ngo: %+v", level, len(shDiags), len(goDiags), shDiags, goDiags)
		}
		for i, g := range goDiags {
			s := shDiags[i]
			if s.Code != g.Code || s.Span.Start != g.Span.Start || s.Span.End != g.Span.End || s.Message != g.Message {
				t.Fatalf("%s site %d mismatch:\nselfhost: %+v\ngo:       %+v", level, i, s, g)
			}
		}
	}
}
