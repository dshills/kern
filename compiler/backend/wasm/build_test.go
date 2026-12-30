package wasm

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/target"
)

const twiceIR = `target triple = "wasm64-unknown-unknown"
define i32 @twice(i32 %n) {
  %result = add i32 %n, %n
  ret i32 %result
}
`

func twiceExports() []target.Export {
	return []target.Export{{Name: "twice", Params: []byte{0x7f}, Results: []byte{0x7f}}}
}

func read(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func write(t *testing.T, name, value string) {
	t.Helper()
	if err := os.WriteFile(name, []byte(value), 0700); err != nil {
		t.Fatal(err)
	}
}

func needToolchain(t *testing.T) {
	t.Helper()
	clang, err := exec.Command("clang", "--print-targets").Output()
	_, ld := exec.LookPath("wasm-ld")
	if err != nil || !strings.Contains(string(clang), "wasm64") || ld != nil {
		if os.Getenv("KERN_REQUIRE_WASM64") == "1" {
			t.Fatal("require wasm64 Clang and wasm-ld")
		}
		t.Skip("requires wasm64 Clang and wasm-ld")
	}
}

func TestLibrary(t *testing.T) {
	needToolchain(t)
	for _, opt := range []string{"debug", "release"} {
		t.Run(opt, func(t *testing.T) {
			dir := t.TempDir()
			opts := Options{Opt: opt, StackBytes: 65552, Out: filepath.Join(dir, "example module"), EmitLLVM: filepath.Join(dir, "module.ll")}
			ds, err := Build(twiceIR, twiceExports(), opts)
			if err != nil || len(ds) != 0 {
				t.Fatalf("build: %v %v", ds, err)
			}
			if read(t, opts.EmitLLVM) != twiceIR {
				t.Fatal("published LLVM differs from input")
			}
			if err := inspect([]byte(read(t, opts.Out)), twiceExports(), 65568); err != nil {
				t.Fatal(err)
			}
			asm, ds, err := Assembly(twiceIR, opts)
			if err != nil || len(ds) != 0 || !strings.Contains(asm, ".functype") {
				t.Fatalf("assembly: %v %v\n%s", ds, err, asm)
			}
			if _, err := clang([]byte(asm), "-c", "-x", "assembler", "-", "-o", filepath.Join(dir, "test.o")); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestFailedPublication(t *testing.T) {
	dir := t.TempDir()
	opts := Options{Out: filepath.Join(dir, "lib"), EmitLLVM: filepath.Join(dir, "lib.ll")}
	for _, failed := range []string{opts.EmitLLVM, opts.Out} {
		write(t, opts.Out, "old")
		write(t, opts.EmitLLVM, "old IR")
		err := publish(opts, []byte("new"), []byte("new IR"), func(from, to string) error {
			if to == failed {
				return errors.New("injected failure")
			}
			return os.Rename(from, to)
		})
		if err == nil || !strings.Contains(err.Error(), failed) || read(t, opts.Out) != "old" {
			t.Fatalf("failure publishing %s: %v", failed, err)
		}
		want := "old IR"
		if failed == opts.Out {
			want = "new IR"
		}
		if read(t, opts.EmitLLVM) != want {
			t.Fatalf("expected %q", want)
		}
		if names, err := os.ReadDir(dir); err != nil || len(names) != 2 {
			t.Fatalf("leftovers: %v %v", names, err)
		}
	}
}

func TestPaths(t *testing.T) {
	dir := t.TempDir()
	path := func(name string) string { return filepath.Join(dir, name) }
	write(t, path("source"), "source bytes")
	if err := os.Link(path("source"), path("alias")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, path("other")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	for _, opts := range []Options{
		{Out: path("source")}, {Out: path("alias")}, {Out: dir},
		{Out: path("mod"), EmitLLVM: path("alias")},
		{Out: path("source"), EmitLLVM: path("alias")},
		{Out: path("mod"), EmitLLVM: path("other/mod")},
		{Out: path("missing/mod")},
	} {
		opts.Inputs = []string{path("source")}
		ds, err := Build(twiceIR, twiceExports(), opts)
		if err != nil || len(ds) != 1 || ds[0].Code != "WASM_OUTPUT" {
			t.Fatalf("options %+v: %v %v", opts, ds, err)
		}
		if read(t, path("source")) != "source bytes" {
			t.Fatal("overwrote input")
		}
	}
}

func TestMissingTools(t *testing.T) {
	dir := t.TempDir()
	opts := Options{StackBytes: 65536, Out: filepath.Join(dir, "module.wasm")}
	t.Setenv("PATH", dir)
	for _, tool := range []string{"clang", "wasm-ld"} {
		if tool == "wasm-ld" {
			write(t, filepath.Join(dir, "clang"), "#!/bin/sh\n/bin/cat >/dev/null\n")
		}
		ds, err := Build(twiceIR, twiceExports(), opts)
		if err != nil || len(ds) != 1 || ds[0].Code != "WASM_TOOLCHAIN" ||
			!strings.Contains(ds[0].Message, tool) || !strings.Contains(ds[0].Message, target.Wasm64) {
			t.Fatalf("%s: %v %v", tool, ds, err)
		}
		if _, err := os.Stat(opts.Out); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("output created")
		}
	}
}

func TestRejectCompilerFailures(t *testing.T) {
	needToolchain(t)
	dir := t.TempDir()
	opts := Options{StackBytes: 65536, Out: filepath.Join(dir, "module.wasm"), EmitLLVM: filepath.Join(dir, "module.ll")}
	write(t, opts.Out, "old")
	write(t, opts.EmitLLVM, "old IR")
	assertFailure := func(ir string, exports []target.Export, want string) {
		t.Helper()
		ds, err := Build(ir, exports, opts)
		if err == nil || !strings.Contains(err.Error(), want) || len(ds) != 0 {
			t.Fatalf("expected internal failure containing %s: %v %v", want, ds, err)
		}
		if read(t, opts.Out) != "old" || read(t, opts.EmitLLVM) != "old IR" {
			t.Fatal("output replaced")
		}
	}
	wrong := twiceExports()
	wrong[0].Results = nil
	assertFailure(twiceIR, wrong, "signature")
	assertFailure(`target triple = "wasm64-unknown-unknown"
declare i32 @missing_helper(i32)
define i32 @twice(i32 %n) {
  %r = call i32 @missing_helper(i32 %n)
  ret i32 %r
}
`, twiceExports(), "missing_helper")
	// Let the capability probe succeed and corrupt only the real link.
	ld, err := exec.LookPath("wasm-ld")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("REAL_WASM_LD", ld)
	write(t, filepath.Join(dir, "wasm-ld"), `#!/bin/sh
for arg in "$@"; do
  case "$arg" in
    */library.wasm) printf 'invalid' > "$arg"; exit 0 ;;
  esac
done
exec "$REAL_WASM_LD" "$@"
`)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	assertFailure(twiceIR, twiceExports(), "header")
}
