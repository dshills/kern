package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

func TestSelfhostDevWasmEdits(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	const src = `module app
func helper() -> usize { return 1usize }
extern "C" func width() -> usize { return helper() }
`
	const narrow = `{"entry":"app.kern","target":"wasm32"}`
	write("kern.mod", narrow)
	write("app.kern", src)
	write("app_test.kern", "module app\nfunc test_host() { println() }\n")
	t.Setenv("KERN_FRONT", frontBinaryAt(t, "debug"))
	t.Setenv("PATH", t.TempDir())
	dev := nativeDev(t, dir, "--stdio", "-o", "lib.wasm")
	check := func(action string, code diag.Code) devReply {
		t.Helper()
		r := dev(action)
		if r.Result == nil || r.Result.Run != nil || r.Result.Tests != nil || r.Result.Reused ||
			(code == "" && (!r.OK || len(r.Diagnostics) != 0)) ||
			(code != "" && (r.OK || len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != code)) {
			t.Fatalf("%s: want %s, got %+v %v", action, code, r.Result, r.Diagnostics)
		}
		return r
	}
	check("check", "")
	if r := check("check", ""); r.Result.Hits != 1 {
		t.Fatalf("unchanged library missed cache: %+v", r.Result)
	}
	for _, action := range []string{"run", "test", "build"} {
		if r := check(action, "CLI_INVALID_FLAGS"); !strings.Contains(r.Diagnostics[0].Message, "host") {
			t.Fatal(r.Diagnostics)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "lib.wasm")); !os.IsNotExist(err) {
		t.Fatalf("unexpected output: %v", err)
	}
	traced := nativeDev(t, dir, "--stdio", "--backtrace")
	if r := traced("check"); r.OK || len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != "CLI_INVALID_FLAGS" {
		t.Fatalf("accepted Wasm backtrace: %v", r.Diagnostics)
	}

	// Only a callee changed. Re-evaluate library eligibility from the
	// unchanged export, even after a prior check failed.
	write("app.kern", strings.Replace(src, "return 1usize", "println(); return 1usize", 1))
	check("check", "WASM_UNAVAILABLE")
	check("check", "WASM_UNAVAILABLE")
	write("app.kern", strings.Replace(src, "1usize", "4294967296usize", 1))
	check("check", "TYPE_MISMATCH")
	write("kern.mod", `{"entry":"app.kern","target":"wasm64-unknown-unknown","env":"wasm","opt":"release"}`)
	check("check", "")
	write("kern.mod", narrow)
	check("check", "TYPE_MISMATCH")
	write("app.kern", src)
	write("kern.mod", `{"entry":"app.kern","target":"wasm32","caps":{"app":[]}}`)
	check("check", "CAP_DENIED")
	write("kern.mod", narrow)
	write("app_test.kern", "module app\nfunc test_bad() { x := missing() }\n")
	check("check", "NAME_UNRESOLVED")
	write("app_test.kern", "module app\nextern \"C\" func extra_export() {}\n")
	write("app.kern", "module app\nfunc helper() {}\n")
	check("check", "WASM_ENTRY")
	write("kern.mod", `{"entry":"app.kern"}`)
	check("check", "")
}

func TestSelfhostDevWasmManifest(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	write("app.kern", "module app\nextern \"C\" func f() {}\n")
	t.Setenv("PATH", t.TempDir())
	for _, flag := range []string{"--target=wasm32", "--env=wasm", "--env=hosted"} {
		if ds := run(2, nil, "dev", "--json", "--once", "--check-only", flag, "app.kern"); len(ds) != 1 || ds[0].Code != "CLI_INVALID_FLAGS" {
			t.Fatalf("dev flag %s: %v", flag, ds)
		}
	}
	for _, fields := range []string{
		`"target":"wasm32"`, `"target":"wasm64","env":"wasm"`,
		`"target":"wasm32-unknown-unknown","opt":"release"`,
	} {
		write("kern.mod", `{"entry":"app.kern",`+fields+`}`)
		run(0, new(any), "dev", "--json", "--once", "--check-only")
	}
	for _, tc := range []struct {
		fields string
		code   diag.Code
	}{
		{`"target":"wasm32-wasi"`, "CLI_INVALID_FLAGS"},
		{`"target":"wasm64","env":"hosted"`, "CLI_INVALID_FLAGS"},
		{`"target":"wasm32","env":"freestanding"`, "CLI_INVALID_FLAGS"},
		{`"target":"wasm64","board":"board.json"`, "CLI_INVALID_FLAGS"},
		{`"env":"wasm"`, "CLI_INVALID_FLAGS"},
		{`"target":"wasm64","heap_bytes":true`, "PROJECT_INVALID"},
		{`"target":"wasm32","env":"unknown"`, "PROJECT_INVALID"},
	} {
		write("kern.mod", `{"entry":"app.kern",`+tc.fields+`}`)
		if ds := run(2, new(any), "dev", "--json", "--once", "--check-only"); len(ds) != 1 || ds[0].Code != tc.code {
			t.Fatalf("%s: %v", tc.fields, ds)
		}
	}
}
