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
