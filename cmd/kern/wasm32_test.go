package main

import (
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/target"
)

func TestWasm32CLIWidths(t *testing.T) {
	const src = `module m
struct Slot { p: RawPtr[u8]; tag: u32 }
extern "C" func width() -> usize { return size_of[Slot]() }
`
	inProject(t, map[string]string{"m.kern": src, "kern.mod": strings.ReplaceAll(wasmManifest, "wasm64", "wasm32")})
	t.Setenv("PATH", t.TempDir())
	for _, triple := range []string{"", "wasm64", target.Wasm32, "wasm32", target.Wasm64} {
		flags := []string{}
		if triple != "" {
			flags = append(flags, "--target="+triple)
		}
		name, size, offset := target.Wasm32, "8", "4"
		if target.Canonical(triple) == target.Wasm64 {
			name, size, offset = target.Wasm64, "16", "8"
		}
		for i := 0; i < 2; i++ {
			wasmOK(t, "", append([]string{"check", "--cache=cache"}, flags...)...)
		}
		report := wasmOK(t, "", append([]string{"show-layout"}, flags...)...)
		for _, want := range []string{`"target":"` + name + `"`, `"size":` + size + `,`, `"name":"tag","offset":` + offset + `,`} {
			if !strings.Contains(report, want) {
				t.Fatalf("missing %s in %s", want, report)
			}
		}
	}
	req := `{"schema_version":"0.2","files":["m.kern"],"target":"wasm32"}`
	wasmOK(t, req, "check", "--target="+target.Wasm32)
	wasmReject(t, "API_TARGET_CONFLICT", req, "check", "--target=wasm64")
	for _, cmd := range []string{"run", "test", "debug"} {
		wasmReject(t, "CLI_INVALID_FLAGS", "", cmd, "--target=wasm32", "m.kern")
		wasmReject(t, "CLI_INVALID_FLAGS", "", cmd, "m.kern")
	}
	wasmWrite(t, "m.kern", src+"const large: usize = 4294967296usize\n")
	for _, cmd := range []string{"check", "show-layout", "show-copies", "emit-ir"} {
		wasmOK(t, "", cmd, "--target=wasm64")
		wasmReject(t, "TYPE_MISMATCH", "", cmd, "--target=wasm32")
	}
	wasmOK(t, "", "check", "--target=wasm64", "--cache=cache")
	wasmReject(t, "TYPE_MISMATCH", "", "check", "--cache=cache")
}

func TestWasmEditTarget(t *testing.T) {
	inProject(t, map[string]string{
		"lib.kern": "module lib\n",
		"kern.mod": `{"entry":"lib.kern","target":"wasm32"}`,
	})
	t.Setenv("PATH", t.TempDir())
	const request = `{"schema_version":"0.6","edit":{"ops":[{"op":"insert","file":"lib.kern","at":11,"text":"const bad: usize = 4294967296usize\n"}]}}`
	narrow := response(t, wasmOK(t, request, "apply-structured-edit"))
	if len(narrow.Diagnostics) != 1 || narrow.Diagnostics[0].Code != "TYPE_MISMATCH" ||
		narrow.Diagnostics[0].Span.Start != 30 || narrow.Diagnostics[0].Span.End != 45 {
		t.Fatalf("missing Wasm32 preview diagnostic: %+v", narrow)
	}
	wide := response(t, wasmOK(t, request, "apply-structured-edit", "--target=wasm64"))
	if len(wide.Diagnostics) != 0 {
		t.Fatalf("Wasm64 preview: %+v", wide)
	}
}
