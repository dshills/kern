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

func needToolchain(t *testing.T, triple string) {
	arch, _, _ := strings.Cut(triple, "-")
	t.Helper()
	clang, err := exec.Command("clang", "--print-targets").Output()
	_, ld := exec.LookPath("wasm-ld")
	if err != nil || !strings.Contains(string(clang), arch) || ld != nil {
		if os.Getenv("KERN_REQUIRE_"+strings.ToUpper(arch)) == "1" {
			t.Fatalf("require %s Clang and wasm-ld", arch)
		}
		t.Skipf("requires %s Clang and wasm-ld", arch)
	}
}

func TestLibrary(t *testing.T) {
	for _, triple := range []string{target.Wasm32, target.Wasm64} {
		a, err := abiFor(triple)
		if err != nil {
			t.Fatal(err)
		}
		ir := strings.Replace(twiceIR, target.Wasm64, triple, 1)
		for _, opt := range []string{"debug", "release"} {
			t.Run(triple+"/"+opt, func(t *testing.T) {
				needToolchain(t, triple)
				dir := t.TempDir()
				opts := Options{Triple: triple, Opt: opt, StackBytes: 65552, Out: filepath.Join(dir, "example module"), EmitLLVM: filepath.Join(dir, "module.ll")}
				ds, err := Build(ir, twiceExports(), opts)
				if err != nil || len(ds) != 0 {
					t.Fatalf("build: %v %v", ds, err)
				}
				if read(t, opts.EmitLLVM) != ir {
					t.Fatal("published LLVM differs from input")
				}
				if err := a.inspect([]byte(read(t, opts.Out)), twiceExports(), 65568); err != nil {
					t.Fatal(err)
				}
				asm, ds, err := Assembly(ir, opts)
				if err != nil || len(ds) != 0 || !strings.Contains(asm, ".functype") {
					t.Fatalf("assembly: %v %v\n%s", ds, err, asm)
				}
				if _, err := a.clang([]byte(asm), "-c", "-x", "assembler", "-", "-o", filepath.Join(dir, "test.o")); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

// Exercise the actual lowering of llvm.umul.with.overflow. Plain i32
// arithmetic never references __multi3, so it cannot catch ABI drift.
func TestCheckedMultiplyLink(t *testing.T) {
	const body = `
declare {i64, i1} @llvm.umul.with.overflow.i64(i64, i64)
define i32 @overflow(i64 %x, i64 %y) {
  %pair = call {i64, i1} @llvm.umul.with.overflow.i64(i64 %x, i64 %y)
  %flag = extractvalue {i64, i1} %pair, 1
  %result = zext i1 %flag to i32
  ret i32 %result
}
`
	exports := []target.Export{{Name: "overflow", Params: []byte{0x7e, 0x7e}, Results: []byte{0x7f}}}
	for _, triple := range []string{target.Wasm32, target.Wasm64} {
		t.Run(triple, func(t *testing.T) {
			needToolchain(t, triple)
			ir := `target triple = "` + triple + `"` + body
			for _, level := range []string{"debug", "release"} {
				opts := Options{Triple: triple, Opt: level, StackBytes: 65536, Out: filepath.Join(t.TempDir(), "overflow.wasm")}
				if ds, err := Build(ir, exports, opts); err != nil || len(ds) != 0 {
					t.Fatalf("%s: %v %v", level, ds, err)
				}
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
	needToolchain(t, target.Wasm64)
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

func TestRejectTargetMismatch(t *testing.T) {
	needToolchain(t, target.Wasm32)
	opts := Options{Triple: target.Wasm32, StackBytes: 65536, Out: filepath.Join(t.TempDir(), "module.wasm")}
	write(t, opts.Out, "previous")
	ds, err := Build(twiceIR, twiceExports(), opts)
	if err != nil || len(ds) != 1 || ds[0].Code != "WASM_TOOLCHAIN" || !strings.Contains(ds[0].Message, target.Wasm32) {
		t.Fatalf("accepted llvm target mismatch: %v %v", ds, err)
	}
	if read(t, opts.Out) != "previous" {
		t.Fatal("overwrote existing output")
	}
	opts.Triple = "wasm32-wasi"
	if _, err := Build(twiceIR, twiceExports(), opts); err == nil {
		t.Fatal("accepted non-library target")
	}
}

func TestRejectWrappingFrame(t *testing.T) {
	needToolchain(t, target.Wasm32)
	// A single representable array can round up to a full 4 GiB frame.
	// Force the alloca to survive optimization, without executing the IR.
	const huge = `target triple = "wasm32-unknown-unknown"
define i32 @twice(i32 %idx) noredzone "warn-stack-size"="2147483647" {
  %a = alloca [4294967295 x i8], align 16
  %p = getelementptr i8, ptr %a, i32 %idx
  store volatile i8 42, ptr %p
  %x = load volatile i8, ptr %p
  %z = zext i8 %x to i32
  ret i32 %z
}
`
	for _, level := range []string{"debug", "release"} {
		opts := Options{Triple: target.Wasm32, Opt: level, StackBytes: 65536, Out: filepath.Join(t.TempDir(), "module.wasm")}
		write(t, opts.Out, "previous")
		ds, err := Build(huge, twiceExports(), opts)
		if err != nil || len(ds) != 1 || ds[0].Code != "WASM_TOOLCHAIN" || !strings.Contains(ds[0].Message, "stack frame size") {
			t.Fatalf("%s: expected a stack frame diagnostic: %v %v", level, ds, err)
		}
		if read(t, opts.Out) != "previous" {
			t.Fatal("overwrote existing output")
		}
	}
}
