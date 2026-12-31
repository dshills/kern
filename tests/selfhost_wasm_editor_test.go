package tests

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/dshills/kern/compiler/lsp"
)

func TestSelfhostWasmSourceCommands(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	// Resolve the compiler before hiding the toolchain from source commands.
	t.Setenv("KERN_FRONT", frontBinary(t))
	write("kern.mod", `{"entry":"lib.kern","target":"wasm32"}`)
	const src = "module lib\n"
	write("lib.kern", src)
	t.Setenv("PATH", t.TempDir())
	const edit = `{"schema_version":"0.6","edit":{"ops":[{"op":"insert","file":"lib.kern","at":11,"text":"const bad: usize = 4294967296usize\n"}]}}`
	r, result := editExchange(t, dir, []byte(edit), 0)
	if result.Applied != 1 || len(result.Files) != 1 || len(r.Diagnostics) != 1 ||
		r.Diagnostics[0].Code != "TYPE_MISMATCH" || r.Diagnostics[0].Span.Start != 30 || r.Diagnostics[0].Span.End != 45 {
		t.Fatalf("Wasm32 preview: %+v %+v", result, r.Diagnostics)
	}
	wide := []byte(`{"target":"wasm64",` + edit[1:])
	if r, _ := editExchange(t, dir, wide, 0); len(r.Diagnostics) != 0 {
		t.Fatalf("Wasm64 preview: %+v", r.Diagnostics)
	}
	out := sourceCommand(t, dir, wide, 2, "apply-structured-edit", "--target=wasm32")
	if !bytes.Contains(out, []byte("API_TARGET_CONFLICT")) {
		t.Fatalf("conflicting targets: %s", out)
	}
	if out := sourceCommand(t, dir, wide, 0, "apply-structured-edit", "--target=wasm64-unknown-unknown"); !bytes.Contains(out, []byte(`"diagnostics":[]`)) {
		t.Fatalf("canonical target: %s", out)
	}
	if saved, err := os.ReadFile(filepath.Join(dir, "lib.kern")); err != nil || string(saved) != src {
		t.Fatalf("edit changed the file: %q %v", saved, err)
	}
	// Neither an export nor a passing cost budget is needed for an edit.
	write("lib.kern", src+"budget { bounds_checks 0 }\nfunc pick(a: view[]u8, i: usize) -> u8 { return a[i] }\n")
	if r, _ := editExchange(t, dir, []byte(`{"schema_version":"0.6","edit":{"ops":[]}}`), 0); len(r.Diagnostics) != 0 {
		t.Fatalf("unexpected library or budget diagnostic: %+v", r.Diagnostics)
	}
	run(0, new(any), "format", "--target=wasm32", "--env=wasm")
	for _, flag := range []string{"--target=wasm32-wasi", "--env=hosted"} {
		if ds := run(2, nil, "format", flag); len(ds) != 1 || ds[0].Code != "CLI_INVALID_FLAGS" {
			t.Fatalf("format %s: %+v", flag, ds)
		}
	}
	write("lib.kern", src+`extern "C" func Width() -> usize { return 1usize }`+"\n")
	run(0, new(any), "gate", "--update", "--root=lib.Width")
	run(0, new(any), "gate", "--target=wasm32-unknown-unknown")
	write("lib.kern", src+`extern "C" func Width() -> usize { return 4294967296usize }`+"\n")
	if ds := run(2, nil, "gate"); len(ds) != 1 || ds[0].Code != "TYPE_MISMATCH" {
		t.Fatalf("gate ignored manifest width: %+v", ds)
	}
	run(0, new(any), "gate", "--target=wasm64")
}

func TestSelfhostLSPWasmTargetChange(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	const src = "module lib\nconst bad: usize = 4294967296usize\n"
	uri := lsp.URIOf(filepath.Join(dir, "lib.kern"))
	write("kern.mod", `{"target":"wasm64"}`)
	c := openNavigation(t, dir, uri, src)
	for i, target := range []string{"wasm32", "wasm64", "wasm32-unknown-unknown"} {
		write("kern.mod", fmt.Sprintf(`{"target":%q}`, target))
		version := i + 2
		c.write(lspFrame(fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":%q,"version":%d},"contentChanges":[{"text":%q}]}}`, uri, version, src)))
		ds := c.publication(uri, version)
		if target == "wasm64" {
			if len(ds) != 0 {
				t.Fatalf("stale Wasm32 error: %+v", ds)
			}
		} else if len(ds) != 1 || ds[0].Code != "TYPE_MISMATCH" || ds[0].Range.Start != (lsp.Position{Line: 1, Character: 19}) {
			t.Fatalf("%s: %+v", target, ds)
		}
	}
	c.stopNavigation()
}
