package tests

import (
	"context"
	"debug/dwarf"
	"debug/elf"
	"debug/macho"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/backend/native"
)

// Read the linked image, since clang can discard invalid LLVM metadata
// with only a warning, and a C runtime alone also supplies a line table.
func linkedDWARF(t *testing.T, exe string) *dwarf.Data {
	t.Helper()
	var data *dwarf.Data
	var err error
	if runtime.GOOS == "darwin" {
		f, openErr := macho.Open(filepath.Join(exe+".dSYM", "Contents/Resources/DWARF", filepath.Base(exe)))
		if openErr != nil {
			t.Fatal(openErr)
		}
		t.Cleanup(func() {
			if err := f.Close(); err != nil {
				t.Error(err)
			}
		})
		data, err = f.DWARF()
	} else {
		f, openErr := elf.Open(exe)
		if openErr != nil {
			t.Fatal(openErr)
		}
		t.Cleanup(func() {
			if err := f.Close(); err != nil {
				t.Error(err)
			}
		})
		data, err = f.DWARF()
	}
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func checkKernDWARF(t *testing.T, exe string) {
	t.Helper()
	data := linkedDWARF(t, exe)
	r := data.Reader()
	var function, param, record, source bool
	for {
		e, err := r.Next()
		if err != nil {
			t.Fatal(err)
		}
		if e == nil {
			break
		}
		name, _ := e.Val(dwarf.AttrName).(string)
		switch e.Tag {
		case dwarf.TagCompileUnit:
			if e.Val(dwarf.AttrProducer) != "kern" {
				r.SkipChildren()
				continue
			}
			lines, err := data.LineReader(e)
			if err != nil || lines == nil {
				t.Fatalf("Kern line table: %v", err)
			}
			var row dwarf.LineEntry
			for {
				err := lines.Next(&row)
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				if !row.EndSequence && row.File != nil && filepath.Base(row.File.Name) == "other.kern" && row.Line == 5 && row.Column == 15 {
					source = true
				}
			}
		case dwarf.TagSubprogram:
			if name == "lib.Plus" {
				function = true
			} else {
				r.SkipChildren()
			}
		case dwarf.TagFormalParameter:
			if name == "num" {
				param = true
			}
		case dwarf.TagVariable:
			if name != "data" {
				continue
			}
			off, ok := e.Val(dwarf.AttrType).(dwarf.Offset)
			if !ok {
				t.Fatal("missing record type")
			}
			ty, err := data.Type(off)
			if err != nil {
				t.Fatal(err)
			}
			st, ok := ty.(*dwarf.StructType)
			record = ok && st.StructName == "Pair" && st.ByteSize == 16 && len(st.Field) == 2 &&
				st.Field[0].Name == "tag" && st.Field[0].ByteOffset == 0 &&
				st.Field[1].Name == "value" && st.Field[1].ByteOffset == 8
		}
	}
	if !function || !param || !record || !source {
		t.Fatalf("DWARF function=%t parameter=%t record=%t source=%t", function, param, record, source)
	}
}

func writeDebugProject(write func(string, string)) {
	write("kern.mod", `{"entry":"app : one.kern"}`)
	write("app : one.kern", "module demo\nimport \"lib\"\nfunc main() { print_u64(lib.Plus(40u64)) }\n")
	write("lib/other.kern", `module lib
struct Pair { tag: u8; value: u64 }
func Plus(num: u64) -> u64 {
    data := Pair { tag: 4u8, value: num }
    answer := data.value + 2u64
    return answer
}
`)
}

// A saved build must work after the private link directory is gone.
// On Darwin the bundle and executable must also identify the same build.
func checkSavedSymbols(t *testing.T, exe string) {
	t.Helper()
	if runtime.GOOS == "darwin" {
		uuid := func(path string) string {
			t.Helper()
			f, err := macho.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := f.Close(); err != nil {
					t.Error(err)
				}
			}()
			for _, l := range f.Loads {
				b := l.Raw()
				if len(b) == 24 && f.ByteOrder.Uint32(b) == 0x1b {
					return string(b[8:])
				} // LC_UUID
			}
			t.Fatalf("missing LC_UUID in %s", path)
			return ""
		}
		if uuid(exe) != uuid(filepath.Join(exe+".dSYM", "Contents/Resources/DWARF", filepath.Base(exe))) {
			t.Fatal("stale dSYM after rebuild")
		}
	}
	r := linkedDWARF(t, exe).Reader()
	for {
		e, err := r.Next()
		if err != nil || e == nil {
			t.Fatalf("no linked demo.main: %v", err)
		}
		if e.Tag == dwarf.TagSubprogram && e.Val(dwarf.AttrName) == "demo.main" {
			return
		}
	}
}

func TestSelfhostBuildDebug(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	if err := os.Mkdir(filepath.Join(dir, "lib"), 0700); err != nil {
		t.Fatal(err)
	}
	writeDebugProject(write)
	const name = "result with spaces"
	exe := filepath.Join(dir, name)
	build := func(extra ...string) {
		t.Helper()
		args := append([]string{"build", "--debug", "-o", name}, extra...)
		if b := sourceCommand(t, dir, nil, 0, args...); len(b) > 0 {
			t.Fatalf("debug build: %s", b)
		}
		checkSavedSymbols(t, exe)
	}
	build("--emit-llvm=saved.ll")
	checkKernDWARF(t, exe)
	ir, err := os.ReadFile(filepath.Join(dir, "saved.ll"))
	if err != nil || !strings.Contains(string(ir), "!DICompileUnit(") {
		t.Fatalf("missing metadata: %v", err)
	}
	if runtime.GOOS == "darwin" {
		write(name+".dSYM/keep", "unrelated")
		ds := run(2, nil, "build", "--debug", "-o", name, "--emit-llvm="+name+".dSYM")
		if ds[0].Code != "CLI_INVALID_FLAGS" {
			t.Fatal(ds)
		}
	}
	write("app : one.kern", "module demo\nimport \"lib\"\nfunc main() { print_u64(lib.Plus(44u64)) }\n")
	build("--opt=release", "--cache=objects")
	if _, err := os.Stat(filepath.Join(dir, "objects")); !os.IsNotExist(err) {
		t.Fatalf("debug build used object cache: %v", err)
	}
	if runtime.GOOS == "darwin" {
		if b, err := os.ReadFile(exe + ".dSYM/keep"); err != nil || string(b) != "unrelated" {
			t.Fatalf("bundle refresh: %s %v", b, err)
		}
		write("blocked", "keep")
		if err := os.Symlink("blocked", filepath.Join(dir, "other.dSYM")); err != nil {
			t.Fatal(err)
		}
		write("other", "original")
		ds := run(2, nil, "build", "--debug", "-o", "other")
		if ds[0].Code != "CLI_INVALID_FLAGS" || !strings.Contains(ds[0].Message, ".dSYM") {
			t.Fatal(ds)
		}
		if b, err := os.ReadFile(filepath.Join(dir, "other")); err != nil || string(b) != "original" {
			t.Fatalf("replaced previous output: %s %v", b, err)
		}
	}
	write("app_test.kern", "module demo\nfunc test_math() { expect(2u64+2u64 == 4u64); print_str(\"ran\") }\n")
	if got := sourceCommand(t, dir, nil, 0, "build", "--debug", "--tests", "-o", "runner"); len(got) != 0 {
		t.Fatalf("debug test build: %s", got)
	}
	if got, err := exec.Command(filepath.Join(dir, "runner")).Output(); err != nil || !strings.Contains(string(got), "ran") {
		t.Fatalf("debug test runner: %s %v", got, err)
	}
	write("app : one.kern", "module demo\nfunc broken(")
	run(2, nil, "build", "--debug", "-o", name)
	checkSavedSymbols(t, exe)
	if got, err := exec.Command(exe).Output(); err != nil || string(got) != "46" {
		t.Fatalf("saved program: %s %v", got, err)
	}
}

func TestSelfhostDebug(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	dir, write, _ := selfhostJSONProject(t)
	bin := frontBinary(t)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	tools := filepath.Join(dir, "tools")
	scratch := filepath.Join(dir, "debug scratch")
	for _, path := range []string{tools, scratch, filepath.Join(dir, "lib")} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	writeDebugProject(write)
	// Isolate tool discovery without taking the platform linker and
	// dsymutil away from clang.
	tool := func(name, src string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(tools, name), []byte("#!/bin/sh\nset -eu\n"+src+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	tool("clang", `export PATH="$TOOL_PATH"
exec clang "$@"`)
	run := func(code int, args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, append([]string{"debug"}, args...)...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "KERN_ROOT="+root, "KERN_ALLOC_REPORT=0", "TMPDIR="+scratch, "TOOL_PATH="+os.Getenv("PATH"), "PATH="+tools)
		out, err := cmd.CombinedOutput()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code || strings.Contains(string(out), "invalid debug") {
			t.Fatalf("debug %q: %v %s", args, err, out)
		}
		return string(out)
	}
	saved := func(out string) string {
		t.Helper()
		parts := strings.Split(strings.TrimSpace(out), "\n")
		if len(parts) != 2 || !strings.HasPrefix(parts[0], "lldb not found; debug binary: ") || !strings.HasPrefix(parts[1], "lldb command file: ") {
			t.Fatal(out)
		}
		exe := strings.TrimPrefix(parts[0], "lldb not found; debug binary: ")
		cmds := strings.TrimPrefix(parts[1], "lldb command file: ")
		if data, err := os.ReadFile(cmds); err != nil || !strings.Contains(string(data), "kern_lldb.py") {
			t.Fatalf("LLDB commands: %s %v", data, err)
		}
		return exe
	}
	exe := saved(run(0))
	checkKernDWARF(t, exe)
	if data, err := exec.Command(exe).Output(); err != nil || string(data) != "42" {
		t.Fatalf("debug executable: %s %v", data, err)
	}
	var config struct {
		Files    map[string]int
		Compiler string
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(exe), "kern-debug.json"))
	if err != nil || json.Unmarshal(data, &config) != nil || config.Compiler != bin || len(config.Files) != 2 {
		t.Fatalf("bad debug project: %s %v", data, err)
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	imported, ok := config.Files[filepath.Join(real, "lib", "other.kern")]
	main, found := config.Files[filepath.Join(real, "app : one.kern")]
	if !ok || !found || imported == main {
		t.Fatalf("bad debug project: %s %v", data, err)
	}
	// A small release entry used to disappear into the synthetic runtime
	// thunk, taking every Kern line with it. Check the final executable.
	for _, body := range []string{"func main() { print_u64(42u64) }", "func main() -> i32 { return 7i32 }"} {
		write("small.kern", "module demo\n"+body+"\n")
		optimized := saved(run(0, "--opt=release", "small.kern"))
		r := linkedDWARF(t, optimized).Reader()
		for {
			e, err := r.Next()
			if err != nil || e == nil {
				t.Fatalf("no optimized demo.main: %v", err)
			}
			if e.Tag == dwarf.TagSubprogram && e.Val(dwarf.AttrName) == "demo.main" {
				break
			}
		}
	}
	// A launched debugger owns no persistent artifacts. Preserve every
	// argument boundary and propagate its exit code after cleanup.
	tool("lldb", `test "$1" = "-s"
test -f "$2"
test "$3" = "--"
test -x "$4"
test "$5" = "one two"
test "$6" = "--flag"
test "$#" = 6
"$4"
exit 17`)
	if got := run(17, "--opt=release", "--", "one two", "--flag"); got != "42" {
		t.Fatal(got)
	}
	run(2, "--target=wasm64")
	tool("clang", "exit 13")
	if got := run(1, "--human"); !strings.Contains(got, "BUILD_LINK") {
		t.Fatal(got)
	}
	if got := run(3); !strings.Contains(got, `"code":"INTERNAL"`) || !strings.Contains(got, "BUILD_LINK") {
		t.Fatal(got)
	}
	if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 3 {
		t.Fatalf("debug cleanup: %v %v", entries, err)
	}
}
