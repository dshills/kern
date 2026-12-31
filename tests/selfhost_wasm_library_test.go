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
	for _, flags := range [][]string{{"run"}, {"test"}, {"build", "--cache=cache"}, {"build", "--env=hosted"}, {"check", "--env=freestanding"}} {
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

func TestSelfhostWasmLibrary(t *testing.T) {
	targets, err := exec.CommandContext(t.Context(), "clang", "--print-targets").Output()
	_, ld := exec.LookPath("wasm-ld")
	if err != nil || !bytes.Contains(targets, []byte("wasm64")) || ld != nil {
		if os.Getenv("KERN_REQUIRE_WASM64") == "1" {
			t.Fatal("missing Wasm64 Clang or wasm-ld")
		}
		t.Skip("requires Wasm64 Clang and wasm-ld")
	}
	dir := t.TempDir()
	node, err := exec.LookPath("node")
	engine := err == nil && exec.CommandContext(t.Context(), node, "-e", `new WebAssembly.Memory({address:"i64",initial:1n}).grow(1n)`).Run() == nil
	for _, opt := range []string{"debug", "release"} {
		module := filepath.Join(dir, opt+".wasm")
		llvm := filepath.Join(dir, opt+".ll")
		sourceCommand(t, ".", nil, 0, "build", "--target=wasm64", "--stack-bytes=65536", "--opt="+opt, "--emit-llvm="+llvm, "-o", module, "wasm64/suite.kern")
		if data, err := os.ReadFile(module); err != nil || !bytes.HasSuffix(data, []byte("\x00\x0a\x08kern.abi\x01")) {
			t.Fatalf("missing ABI marker for %s: %v", opt, err)
		}
		if data, err := os.ReadFile(llvm); err != nil || !strings.Contains(string(data), `target triple = "wasm64-unknown-unknown"`) {
			t.Fatalf("invalid %s LLVM: %v", opt, err)
		}
		if engine {
			script := `import {testSuite} from "./wasm64/suite.mjs"; import {readFileSync} from "node:fs"; testSuite(readFileSync(process.argv[1]))`
			if out, err := exec.CommandContext(t.Context(), node, "--input-type=module", "-e", script, module).CombinedOutput(); err != nil {
				t.Fatalf("%s: %v\n%s", opt, err, out)
			}
		}
	}
}
