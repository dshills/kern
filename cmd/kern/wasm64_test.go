package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/target"
)

const wasmSource = `module m
extern "C" func twice(x: i32) -> i32 { return x * 2i32 }
`

const wasmManifest = `{"entry":"m.kern","target":"wasm64","output":"module.wasm"}`

func wasmOK(t *testing.T, stdin string, args ...string) string {
	t.Helper()
	exit, out, stderr := invoke(t, stdin, args...)
	if exit != 0 || stderr != "" {
		t.Fatalf("%v: exit %d, stdout %q, stderr %q", args, exit, out, stderr)
	}
	if args[0] == "build" {
		if out != "" {
			t.Fatalf("build wrote to stdout: %s", out)
		}
	} else if !response(t, out).OK {
		t.Fatalf("%v: %s", args, out)
	}
	return out
}

func wasmReject(t *testing.T, want diag.Code, stdin string, args ...string) diag.Response {
	t.Helper()
	exit, resp, stderr := runWith(t, args, stdin)
	if exit != 2 || resp.OK || len(resp.Diagnostics) == 0 || resp.Diagnostics[0].Code != want {
		t.Fatalf("%v: want %s, got exit %d %+v %s", args, want, exit, resp, stderr)
	}
	return resp
}

func wasmWrite(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestWasmCLIExplicitTarget(t *testing.T) {
	inProject(t, map[string]string{"m.kern": "module m\nfunc helper() {}\n"})
	t.Setenv("PATH", t.TempDir())
	if code, out, _ := invoke(t, "", "--help"); code != 0 || !strings.Contains(out, "--target=wasm32") || !strings.Contains(out, "--target=wasm64") {
		t.Fatalf("missing Wasm target help: %d %s", code, out)
	}
	wasmOK(t, "", "check", "m.kern")
	wasmReject(t, "WASM_ENTRY", "", "check", "--target=wasm64", "m.kern")
	old := wasmReject(t, "WASM_ENTRY", `{"schema_version":"0.2","files":["m.kern"],"target":"wasm64"}`, "check")
	if old.SchemaVersion != "0.2" || old.Diagnostics[0].Message != "" {
		t.Fatalf("old wire version changed: %+v", old)
	}
	wasmReject(t, "CLI_INVALID_FLAGS", "", "build", "--target=wasm64", "m.kern")
	wasmReject(t, "WASM_ENTRY", "", "build", "--target=wasm64", "-o", "no-extension", "m.kern")
}

func TestWasmCLISelection(t *testing.T) {
	inProject(t, map[string]string{"m.kern": wasmSource, "kern.mod": wasmManifest})
	t.Setenv("PATH", t.TempDir())
	wasmOK(t, "", "check")
	wasmOK(t, "", "check", "--env=wasm", "--target="+target.Wasm64)
	for _, cmd := range []string{"show-layout", "show-effects", "show-copies"} {
		req := `{"schema_version":"0.6","files":["m.kern"],"target":"` + target.Wasm64 + `"}`
		for _, out := range []string{wasmOK(t, "", cmd), wasmOK(t, req, cmd, "--target=wasm64")} {
			if !strings.Contains(out, `"target":"`+target.Wasm64+`"`) {
				t.Fatalf("%s did not canonicalize target: %s", cmd, out)
			}
		}
	}
	req := `{"schema_version":"0.2","files":["m.kern"],"target":"wasm64"}`
	conflict := wasmReject(t, "API_TARGET_CONFLICT", req, "check", "--target=aarch64-apple-macosx")
	if conflict.SchemaVersion != "0.2" || conflict.Diagnostics[0].Message != "" {
		t.Fatalf("old request changed wire versions: %+v", conflict)
	}
	wasmOK(t, req, "check", "--target="+target.Wasm64)
	for _, flag := range []string{"--env=hosted", "--env=freestanding", "--target=wasm32-wasi", "--target=wasm32-unsupported", "--target=wasm64-wasi"} {
		wasmReject(t, "CLI_INVALID_FLAGS", "", "check", flag)
		wasmReject(t, "CLI_INVALID_FLAGS", "", "build", flag)
	}
	wasmWrite(t, "kern.mod", `{"entry":"m.kern","env":"hosted","target":"aarch64-apple-macosx"}`)
	wasmReject(t, "CLI_INVALID_FLAGS", "", "check", "--target=wasm64")
	wasmOK(t, "", "check", "--target=wasm64", "--env=wasm")
	wasmReject(t, "CLI_INVALID_FLAGS", "", "check", "--env=wasm")
	wasmWrite(t, "kern.mod", `{"entry":"m.kern","target":"wasm64","stack_bytes":1}`)
	wasmReject(t, "PROJECT_INVALID", "", "check")
}

func TestWasmCLIExclusions(t *testing.T) {
	inProject(t, map[string]string{"m.kern": wasmSource, "kern.mod": wasmManifest, "m_test.kern": "module m\nfunc test_ok() {}\n"})
	t.Setenv("PATH", t.TempDir())
	for _, cmd := range []string{"run", "test", "debug"} {
		d := wasmReject(t, "CLI_INVALID_FLAGS", "", cmd, "m.kern").Diagnostics[0]
		if !strings.Contains(strings.ToLower(d.Message), "host") {
			t.Fatalf("%s should explain that a host calls library exports: %s", cmd, d.Message)
		}
		wasmReject(t, "CLI_INVALID_FLAGS", "", cmd, "--target=wasm64", "m.kern")
	}
	for _, flag := range []string{"--debug", "--test-hooks", "--backtrace", "--unsafe-elide-checks", "--unsafe-no-stack-check", "--cache=objects", "--linker-script=x", "--board=x", "--startup=x", "--heap-bytes=65536", "--stack-bytes=2"} {
		wasmReject(t, "CLI_INVALID_FLAGS", "", "build", flag)
	}
	wasmReject(t, "CLI_INVALID_FLAGS", "", "build", "--", "argument")
	for _, cmd := range []string{"build", "emit-asm"} {
		wasmReject(t, "CLI_INVALID_FLAGS", "", cmd, "m_test.kern")
	}
	for _, extra := range []string{`"board":"b.c"`, `"startup":"s.S"`, `"linker_script":"s.ld"`, `"heap_bytes":65536`} {
		wasmWrite(t, "kern.mod", `{"entry":"m.kern","target":"wasm64","output":"module.wasm",`+extra+`}`)
		wasmReject(t, "CLI_INVALID_FLAGS", "", "build")
	}
}

func TestWasmCLIDiagnostics(t *testing.T) {
	// No tools are available, so equal failures prove that the source stages
	// run first. Check both cold and warm cache hits against the normal check.
	t.Setenv("PATH", t.TempDir())
	for _, tc := range []struct {
		name, body string
		want       diag.Code
	}{
		{"entry", `func main() {}`, "WASM_ENTRY"},
		{"name", `extern "C" func memory() {}`, "WASM_SYMBOL"},
		{"signature", `extern "C" func f() -> bool { return false }`, "WASM_ABI"},
		{"call", `func helper() { println() }
extern "C" func f() { helper() }`, "WASM_UNAVAILABLE"},
		{"declaration", `extern "C" func imported()`, "WASM_ENTRY"},
		{"no export", `func helper() {}`, "WASM_ENTRY"},
		{"type error", `extern "C" func f() -> i32 { return false }`, "TYPE_MISMATCH"},
		{"budget", `budget { bounds_checks 0 }
func pick(s: view[]u64, i: usize) -> u64 { return s[i] }
extern "C" func f(i: usize) -> u64 {
    println()
    a := [1u64, 2u64, 3u64]
    return pick(a[0usize:3usize], i)
}`, "BUDGET_EXCEEDED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inProject(t, map[string]string{"kern.mod": wasmManifest, "m.kern": "module m\n" + tc.body + "\n"})
			for _, opt := range []string{"--opt=debug", "--opt=release"} {
				want := wasmReject(t, tc.want, "", "check", opt).Diagnostics
				for _, args := range [][]string{{"check", opt, "--cache=cache"}, {"check", opt, "--cache=cache"}, {"build", opt, "--emit-llvm=out.ll"}, {"emit-asm", opt}} {
					if got := wasmReject(t, tc.want, "", args...).Diagnostics; !reflect.DeepEqual(got, want) {
						t.Fatalf("%v disagrees with check: %+v vs %+v", args, got, want)
					}
				}
			}
			if code, out, _ := invoke(t, "", "check", "--human"); code != 2 || !strings.Contains(out, string(tc.want)) {
				t.Fatalf("human diagnostic: %d %q", code, out)
			}
			for _, path := range []string{"out.ll", "module.wasm"} {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatalf("failure left %s: %v", path, err)
				}
			}
		})
	}
}

func TestWasmCLITestFiles(t *testing.T) {
	inProject(t, map[string]string{"kern.mod": wasmManifest, "m.kern": wasmSource + "func unused() { println() }\n"})
	t.Setenv("PATH", t.TempDir())
	wasmOK(t, "", "check")
	for _, tc := range []struct {
		body string
		code diag.Code
	}{
		{`func test_bad(x: i32) {}`, "TEST_SIGNATURE"},
		{`budget { bounds_checks 0 }
func pick(s: view[]u64, i: usize) -> u64 { return s[i] }`, "BUDGET_EXCEEDED"},
	} {
		wasmWrite(t, "m_test.kern", "module m\n"+tc.body+"\n")
		wasmReject(t, tc.code, "", "check", "--cache=cache")
		for _, cmd := range []string{"build", "emit-asm"} {
			wasmReject(t, "WASM_TOOLCHAIN", "", cmd)
		}
	}
}

func TestWasmCLICacheAndPolicy(t *testing.T) {
	inProject(t, map[string]string{"kern.mod": wasmManifest, "m.kern": wasmSource})
	t.Setenv("PATH", t.TempDir())
	wasmOK(t, "", "check", "--cache=cache")
	wasmWrite(t, "kern.mod", `{"target":"wasm64","entry":"m.kern","output":"module.wasm","caps":{"m":[]}}`)
	for _, args := range [][]string{{"check", "--cache=cache"}, {"build"}, {"emit-asm"}} {
		wasmReject(t, "CAP_DENIED", "", args...)
	}
	wasmWrite(t, "kern.mod", wasmManifest)
	wasmOK(t, "", "check", "--cache=cache")
	// A cached native module without any export cannot supply one through tests.
	wasmWrite(t, "m.kern", "module m\nfunc helper() {}\n")
	wasmWrite(t, "m_test.kern", wasmSource)
	wasmOK(t, "", "check", "--cache=cache", "--target=x86_64-unknown-linux-gnu")
	wasmReject(t, "WASM_ENTRY", "", "check", "--cache=cache")
	wasmReject(t, "WASM_ENTRY", "", "build")
	wasmOK(t, "", "emit-ir")
	wasmOK(t, "", "show-layout")
	wasmOK(t, "", "format")
}

func TestWasmCLIMultiModule(t *testing.T) {
	inProject(t, map[string]string{
		"kern.mod": wasmManifest,
		"m.kern": `module m
import "lib"
extern "C" func twice(x: i32) -> i32 { return lib.Double(x) }
`,
		"m_test.kern":  "module m\nfunc test_twice() { println() }\n",
		"lib/lib.kern": "module lib\nfunc Double(x: i32) -> i32 { return x+x }\n",
	})
	t.Setenv("PATH", t.TempDir())
	wasmOK(t, "", "check")
	for _, args := range [][]string{{"emit-ir"}, {"show-effects"}, {"show-reach", "--root=m.twice"}, {"gate", "--target=wasm64", "--update", "--root=m.twice"}, {"gate"}} {
		if out := wasmOK(t, "", args...); !strings.Contains(out, "m.twice") {
			t.Fatalf("entry root lost by %v: %s", args, out)
		}
	}
	wasmWrite(t, "lib/lib.kern", "module lib\nfunc Double(x: i32) -> i32 { println(); return x+x }\n")
	for _, cmd := range []string{"check", "build", "emit-asm"} {
		d := wasmReject(t, "WASM_UNAVAILABLE", "", cmd).Diagnostics[0]
		if d.File != "lib/lib.kern" || !strings.Contains(d.Message, "println") {
			t.Fatalf("wrong dependency attribution: %+v", d)
		}
	}
}

func TestWasmCLIToolAndOutputErrors(t *testing.T) {
	inProject(t, map[string]string{"m.kern": wasmSource, "kern.mod": wasmManifest, "module.wasm": "previous", "module.ll": "previous"})
	t.Setenv("PATH", t.TempDir())
	for _, path := range []string{"m.kern", "kern.mod", "module.ll"} {
		wasmReject(t, "WASM_OUTPUT", "", "build", "--emit-llvm=module.ll", "-o", path)
	}
	for _, cmd := range []string{"build", "emit-asm"} {
		d := wasmReject(t, "WASM_TOOLCHAIN", "", cmd).Diagnostics[0]
		if !strings.Contains(d.Message, "clang") || !strings.Contains(d.Message, target.Wasm64) {
			t.Fatalf("%+v", d)
		}
	}
	for _, path := range []string{"module.wasm", "module.ll"} {
		if b, err := os.ReadFile(path); err != nil || string(b) != "previous" {
			t.Fatalf("corrupted %s: %v", path, err)
		}
	}
}

func TestWasmCLIBuildAndAssembly(t *testing.T) {
	for _, tc := range []struct{ arch, triple, abi string }{
		{"wasm64", target.Wasm64, "kern.abi\x01"}, {"wasm32", target.Wasm32, "kern.abi\x02"},
	} {
		t.Run(tc.arch, func(t *testing.T) {

			targets, err := exec.Command("clang", "--print-targets").Output()
			_, linkErr := exec.LookPath("wasm-ld")
			if err != nil || !bytes.Contains(targets, []byte(tc.arch)) || linkErr != nil {
				if os.Getenv("KERN_REQUIRE_"+strings.ToUpper(tc.arch)) == "1" {
					t.Fatal("required Wasm Clang/LLD missing")
				}
				t.Skip("needs Clang with WebAssembly and wasm-ld")
			}
			dir := inProject(t, map[string]string{"m.kern": wasmSource + "func unused() { println() }\n", "kern.mod": strings.ReplaceAll(wasmManifest, "wasm64", tc.arch), "child/empty": ""})
			t.Chdir(filepath.Join(dir, "child"))
			t.Setenv("KERN_STACK_BYTES", "524288")
			for _, opt := range []string{"--opt=debug", "--opt=release"} {
				args := []string{"build", opt, "--emit-llvm=artifact.ll", "--stack-bytes=65537"}
				output := "../module.wasm"
				if opt == "--opt=release" {
					output = "override"
					args = append(args, "-o", output)
				}
				wasmOK(t, "", args...)
				b, err := os.ReadFile(output)
				if err != nil || !bytes.HasPrefix(b, []byte("\x00asm\x01\x00\x00\x00")) || !bytes.Contains(b, []byte(tc.abi)) {
					t.Fatalf("invalid artifact: %v", err)
				}
				ir, err := os.ReadFile("artifact.ll")
				if err != nil || !bytes.Contains(ir, []byte(`target triple = "`+tc.triple+`"`)) || bytes.Contains(ir, []byte("kern_run_main")) {
					t.Fatalf("wrong LLVM output: %v\n%s", err, ir)
				}
				out := wasmOK(t, "", "emit-asm", opt)
				var result struct{ Result diag.EmitAsmResult }
				if err := json.Unmarshal([]byte(out), &result); err != nil || result.Result.Target != tc.triple || !strings.Contains(result.Result.Asm, "twice") {
					t.Fatalf("assembly response: %v %s", err, out)
				}
				cmd := exec.Command("clang", "--target="+tc.triple, "-x", "assembler", "-c", "-", "-o", "assembled.o")
				cmd.Stdin = strings.NewReader(result.Result.Asm)
				if log, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("assembly: %v\n%s", err, log)
				}
			}
		})
	}
}

func TestWasmDevProject(t *testing.T) {
	dir := inProject(t, map[string]string{"kern.mod": wasmManifest, "m.kern": wasmSource})
	s := devSession{cwd: dir, devOptions: devOptions{json: true, out: "test.wasm"}}
	t.Setenv("PATH", t.TempDir())
	devRequest(t, &s, "check", 0)
	for _, mode := range []string{"test", "run", "build"} {
		if d := devRequest(t, &s, mode, 2).Diagnostics[0]; d.Code != "CLI_INVALID_FLAGS" || !strings.Contains(d.Message, "host") {
			t.Fatal(d)
		}
	}
	devWrite(t, "kern.mod", `{"entry":"m.kern","target":"wasm64","caps":{"m":[]}}`)
	if d := devRequest(t, &s, "check", 2).Diagnostics[0]; d.Code != "CAP_DENIED" {
		t.Fatal(d)
	}
	devWrite(t, "m.kern", "module m\nfunc helper() {}\n")
	devWrite(t, "kern.mod", `{"entry":"m.kern"}`)
	devRequest(t, &s, "check", 0)
	devWrite(t, "kern.mod", wasmManifest)
	if d := devRequest(t, &s, "check", 2).Diagnostics[0]; d.Code != "WASM_ENTRY" {
		t.Fatal(d)
	}
}
