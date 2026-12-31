package tests

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

// The library checks must run before any attempt to find a linker. Check
// the exact user span in both modes, including calls reached through glue.
func TestSelfhostWasmDiagnostics(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"m.kern","target":"wasm64","output":"m.wasm"}`)
	write("m.wasm", "previous")
	t.Setenv("PATH", t.TempDir())
	for _, tc := range []struct {
		code      diag.Code
		src, span string
	}{
		{"WASM_ENTRY", "func main() {}", "func main() {}"},
		{"WASM_ENTRY", `extern "C" func imported()`, ""},
		{"WASM_SYMBOL", `extern "C" func memory(x: u8) { println() }`, "memory"},
		{"WASM_SYMBOL", `extern "C" func kern_trap() {}`, "kern_trap"},
		{"WASM_ABI", `extern "C" func f(x: u8) { println() }`, "u8"},
		{"WASM_ABI", `extern "C" func f() -> i16 { return 0i16 }`, "i16"},
		{"WASM_UNAVAILABLE", `extern "C" func f() { if false { println() } }`, "println()"},
		{"WASM_UNAVAILABLE", `thread_local hits: u64 = 0u64
extern "C" func f() -> u64 { return hits }`, "hits"},
		{"WASM_UNAVAILABLE", `import "std/time"
extern "C" func f() -> u64 { return time.wall_nanos() }`, "time.wall_nanos()"},
		{"WASM_UNAVAILABLE", `func apply(f: func() -> u64) -> u64 { return f() }
func clean() -> u64 { return 0u64 }
func stamp() -> u64 { return now_ns() }
func unused() -> u64 { return apply(stamp) }
extern "C" func f() -> u64 { return apply(clean) }`, "now_ns()"},
		{"WASM_UNAVAILABLE", `struct Token nocopy { id: u64 }
impl Token { destructor(edit self) { println() } }
extern "C" func f() { t := Token { id: 1u64 } }`, "println()"},
	} {
		src := "module m\n" + tc.src + "\n"
		write("m.kern", src)
		for _, opt := range []string{"debug", "release"} {
			for _, command := range []string{"check", "emit-asm", "build"} {
				var result any
				if command == "check" {
					result = new(any)
				}
				ds := run(2, result, command, "--opt="+opt)
				if len(ds) != 1 || ds[0].Code != tc.code || ds[0].File != "m.kern" || src[ds[0].Span.Start:ds[0].Span.End] != tc.span {
					t.Fatalf("%s %s: want %s at %q in %s, got %+v", command, opt, tc.code, tc.span, src, ds)
				}
			}
		}
	}
	// The first entry module alone determines exports. An uncalled
	// dependency definition may use a reserved name or a hosted operation.
	if err := os.Mkdir(filepath.Join(dir, "lib"), 0700); err != nil {
		t.Fatal(err)
	}
	write("lib/lib.kern", `module lib
extern "C" func Same() {}
extern "C" func memory() { println() }
`)
	write("m.kern", `module m
import "lib"
extern "C" func Call() { lib.Same() }
`)
	run(0, new(any), "check")
	write("m.kern", `module m
import "lib"
extern "C" func Same() { lib.Same() }
`)
	if ds := run(2, new(any), "check"); len(ds) != 1 || ds[0].Code != "WASM_SYMBOL" || ds[0].File != "m.kern" || !strings.Contains(ds[0].Message, "lib/lib.kern:") {
		t.Fatalf("cross-module duplicate: %v", ds)
	}
	write("m.kern", `module m
extern "C" func twice(n: u64) -> u64 { return n * 2u64 }
func unused() { println() }
`)
	run(0, new(any), "check", "--env=wasm", "--target=wasm64-unknown-unknown")
	for _, flags := range [][]string{{"run"}, {"test"}, {"build", "--cache=cache"}, {"build", "--debug"}, {"build", "--env=hosted"}, {"check", "--env=freestanding"}} {
		if ds := run(2, nil, flags...); len(ds) != 1 || ds[0].Code != "CLI_INVALID_FLAGS" {
			t.Fatalf("%v: %v", flags, ds)
		}
	}
	for _, tc := range []struct {
		flags []string
		code  diag.Code
	}{
		{[]string{"build", "-o", "m.kern"}, "WASM_OUTPUT"},
		{[]string{"build", "--emit-llvm=kern.mod"}, "WASM_OUTPUT"},
		{[]string{"build", "--emit-llvm=m.wasm"}, "WASM_OUTPUT"},
		{[]string{"build"}, "WASM_TOOLCHAIN"},
	} {
		if ds := run(2, nil, tc.flags...); len(ds) != 1 || ds[0].Code != tc.code {
			t.Fatalf("%v: %v", tc.flags, ds)
		}
	}
	if got, err := os.ReadFile(filepath.Join(dir, "m.wasm")); err != nil || string(got) != "previous" {
		t.Fatalf("replaced module after failure: %v", err)
	}
}

func TestSelfhostWasmWidths(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"m.kern","target":"wasm32","output":"m.wasm"}`)
	const slot = `module m
struct Slot { p: RawPtr[u8]; tag: u32 }
extern "C" func width() -> usize { return size_of[Slot]() }
`
	write("m.kern", slot)
	for _, tc := range []struct{ arch, offset string }{{"wasm32", "4"}, {"wasm64", "8"}} {
		data := sourceCommand(t, dir, nil, 0, "show-layout", "--target="+tc.arch)
		for _, want := range []string{`"target":"` + tc.arch + `-unknown-unknown"`, `"name":"tag","offset":` + tc.offset + ","} {
			if !bytes.Contains(data, []byte(want)) {
				t.Fatalf("missing %s in %s", want, data)
			}
		}
	}
	write("m.kern", slot+"const large: usize = 4294967296usize\n")
	if ds := run(2, new(any), "check"); len(ds) != 1 || ds[0].Code != "TYPE_MISMATCH" {
		t.Fatalf("oversized usize: %v", ds)
	}
	run(0, new(any), "check", "--target=wasm64")

	write("m.kern", `module m
func read(buf: view[]u8, i: usize) -> usize { return load_le[usize](buf, i) }
func write(buf: edit[]u8, i: usize, v: isize) { store_be[isize](buf, i, v) }
func fixed(buf: view[]u8, i: usize) -> u64 { return load_be[u64](buf, i) }
extern "C" func f(i: usize) -> u64 {
    a := zero[[64]u8]()
    write(a, i, 2isize)
    return fixed(a, i) + u64(read(a, i))
}
`)
	for _, tc := range []struct {
		arch          string
		fourByteHints int
	}{{"wasm32", 2}, {"wasm64", 0}} {
		data := sourceCommand(t, dir, nil, 0, "show-bounds-checks", "--target="+tc.arch)
		if bytes.Count(data, []byte("i + 3usize < len(buf)")) != tc.fourByteHints ||
			bytes.Count(data, []byte("i + 7usize < len(buf)")) != 3-tc.fourByteHints {
			t.Fatalf("%s bounds hints: %s", tc.arch, data)
		}
	}

	// A valid usize can still exceed LLVM's signed stack object limit.
	// Clang 18 at -O2 used to remove the array and return zero even for i == j.
	const frame = `module m
extern "C" func frame(i: usize, j: usize) -> u32 {
    a := zero[[4294967295]u8]()
    a[i] = 42u8
    return u32(a[j])
}
`
	write("m.kern", frame)
	write("m.wasm", "previous")
	run(0, new(any), "check")
	for _, opt := range []string{"debug", "release"} {
		ds := run(2, nil, "build", "--opt="+opt)
		if len(ds) != 1 || ds[0].Code != "WASM_TOOLCHAIN" || !strings.Contains(ds[0].Message, "4294967295") {
			t.Fatalf("%s oversized stack slot: %+v", opt, ds)
		}
	}
	if got, err := os.ReadFile(filepath.Join(dir, "m.wasm")); err != nil || string(got) != "previous" {
		t.Fatalf("replaced module after stack error: %v", err)
	}

	// The generic layout only exists after specialization. Even a folded
	// intrinsic must report the source use, but only for reachable code.
	const block = "module m\nstruct Block[T] { contents: [1073741824]T }\n"
	for _, op := range []string{"size_of", "align_of", "needs_drop"} {
		call := op + "[Block[u32]]()"
		body := "func probe() { x := " + call + " }\n"
		write("m.kern", block+body+`extern "C" func entry() {}`+"\n")
		run(0, new(any), "check")
		src := block + `extern "C" ` + body
		write("m.kern", src)
		ds := run(2, new(any), "check", "--target=wasm32-unknown-unknown")
		if len(ds) != 1 || ds[0].Code != "WASM_ABI" || src[ds[0].Span.Start:ds[0].Span.End] != call ||
			!strings.Contains(ds[0].Message, "4294967296") || !strings.Contains(ds[0].Message, "Block[u32]") {
			t.Fatalf("oversized %s: %+v", call, ds)
		}
		run(0, new(any), "check", "--target=wasm64")
	}
}

func TestSelfhostWasmLibrary(t *testing.T) {
	for _, arch := range []string{"wasm32", "wasm64"} {
		t.Run(arch, func(t *testing.T) { testSelfhostWasmLibrary(t, arch) })
	}
}

func testSelfhostWasmLibrary(t *testing.T, arch string) {
	node, engine := wasmTestTools(t, arch, wasmMemoryAPI)
	t.Run("relocation", func(t *testing.T) { testWasmRelocation(t, arch) })
	dir := t.TempDir()
	marker := byte(2)
	if arch == "wasm64" {
		marker = 1
	}
	for _, opt := range []string{"debug", "release"} {
		module := filepath.Join(dir, opt+".wasm")
		llvm := filepath.Join(dir, opt+".ll")
		sourceCommand(t, ".", nil, 0, "build", "--target="+arch, "--stack-bytes=65536", "--opt="+opt, "--emit-llvm="+llvm, "-o", module, "wasm64/suite.kern")
		if data, err := os.ReadFile(module); err != nil || !bytes.HasSuffix(data, append([]byte("\x00\x0a\x08kern.abi"), marker)) {
			t.Fatalf("missing ABI marker for %s: %v", opt, err)
		}
		if data, err := os.ReadFile(llvm); err != nil || !strings.Contains(string(data), `target triple = "`+arch+`-unknown-unknown"`) {
			t.Fatalf("invalid %s LLVM: %v", opt, err)
		}
		if engine {
			script := `import {testSuite} from "./wasm64/suite.mjs"; import {readFileSync} from "node:fs"; testSuite(readFileSync(process.argv[1]),process.argv[2])`
			if out, err := exec.CommandContext(t.Context(), node, "--input-type=module", "-e", script, module, arch).CombinedOutput(); err != nil {
				t.Fatalf("%s: %v\n%s", opt, err, out)
			}
		}
	}
	if !engine {
		t.Skipf("%s debug and release built but not run without a compatible Node.js engine", arch)
	}
}

// The same manifest-based scene is built both in place and as a copied
// starter. A trap must identify the source without depending on either
// the location of the project or the install directory of the compiler.
func testWasmRelocation(t *testing.T, arch string) {
	root := t.TempDir()
	read := func(path string) []byte {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	var first []byte
	for _, name := range []string{"original", "a longer location"} {
		project := filepath.Join(root, name)
		std := filepath.Join(root, name+" kit", "library")
		for _, dir := range []string{project, std} {
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
		}
		for _, path := range []string{"main.kern", "kern.mod", "scene.kern", "core.kern"} {
			src, dst := filepath.Join("..", "examples", "web-graphics", "box"), project
			if path == "scene.kern" || path == "core.kern" {
				src, dst = filepath.Join("..", "std"), std
			}
			if err := os.WriteFile(filepath.Join(dst, path), read(filepath.Join(src, path)), 0600); err != nil {
				t.Fatal(err)
			}
		}
		sourceCommand(t, project, nil, 0, "build", "--target="+arch, "--opt=release", "--std", std, "-o", "box.wasm")
		wasm := read(filepath.Join(project, "box.wasm"))
		if bytes.Contains(wasm, []byte(root)) || !bytes.Contains(wasm, []byte("main.kern")) || bytes.Contains(wasm, []byte("std/scene.kern")) {
			t.Fatal("expected scene traps to reference only the portable caller path")
		}
		if first != nil && !bytes.Equal(first, wasm) {
			t.Fatal("relocating the scene and standard library changed the module")
		}
		first = wasm
	}
}

const wasmMemoryAPI = `new WebAssembly.Memory({address:"i64",initial:1n}).grow(1n)`

// Optional local runs still build both optimization levels without Node.
// A required target must execute as well as compile.
func wasmTestTools(t *testing.T, arch, probe64 string) (string, bool) {
	t.Helper()
	flag := "KERN_REQUIRE_" + strings.ToUpper(arch)
	required := os.Getenv(flag) == "1"
	targets, err := exec.CommandContext(t.Context(), "clang", "--print-targets").Output()
	_, ld := exec.LookPath("wasm-ld")
	if err != nil || !bytes.Contains(targets, []byte(arch)) || ld != nil {
		if required {
			t.Fatalf("missing %s Clang or wasm-ld", arch)
		}
		t.Skipf("requires %s Clang and wasm-ld", arch)
	}
	node, err := exec.LookPath("node")
	if err == nil && arch == "wasm64" {
		err = exec.CommandContext(t.Context(), node, "-e", probe64).Run()
	}
	if err != nil && required {
		t.Fatalf("%s=1 requires Node.js with %s support: %v", flag, arch, err)
	}
	return node, err == nil
}
