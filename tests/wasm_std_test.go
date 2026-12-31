package tests

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func testWasmStdLibrary(t *testing.T, library, host string) {
	for _, arch := range []string{"wasm32", "wasm64"} {
		t.Run(arch, func(t *testing.T) {
			t.Parallel()
			testWasmStdTarget(t, arch, library, host)
		})
	}
}

func testWasmStdTarget(t *testing.T, arch, library, host string) {
	dir, write, run := selfhostJSONProject(t)
	write("lib.kern", library)
	write("kern.mod", `{"entry":"lib.kern","target":"`+arch+`"}`)
	// Availability is a check of the source and needs no Wasm toolchain.
	run(0, new(any), "check")

	node, engine := wasmTestTools(t, arch, wasmMemoryAPI)
	for _, opt := range []string{"debug", "release"} {
		module := filepath.Join(dir, opt+".wasm")
		sourceCommand(t, dir, nil, 0, "build", "--opt="+opt, "-o", module)
		if !engine {
			continue
		}
		if out, err := exec.CommandContext(t.Context(), node, "--input-type=module", "-e", host, module, arch).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", opt, err, out)
		}
	}
	if !engine {
		t.Skipf("%s debug and release built but not run without a compatible Node.js engine", arch)
	}
}

// Trap offsets are byte offsets, including when the source contains UTF-8.
const wasmCallerCheck = `
import {dirname, join} from "node:path";
const source = readFileSync(join(dirname(process.argv[1]), "lib.kern"));
function checkCaller(err, expected) {
  assert.equal(err.kind, "explicit");
  assert.match(err.file, /(?:^|\/)lib\.kern$/);
  assert.ok(0n <= err.start && err.start < err.end && err.end <= source.length);
  assert.equal(source.subarray(Number(err.start), Number(err.end)).toString(), expected);
  return true;
}
`
