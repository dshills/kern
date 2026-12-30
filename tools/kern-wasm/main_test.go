package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func sourceFile(t *testing.T, code string) string {
	t.Helper()
	name := filepath.Join(t.TempDir(), "test.kern")
	if err := os.WriteFile(name, []byte("module sample\n"+code+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return name
}

func TestLibraryOnly(t *testing.T) {
	for _, tc := range []struct{ code, want string }{
		{`func main() {}`, "without main"},
		{`func helper() {}`, "extern"},
		{`extern "C" func imported()`, "extern"},
		{`extern "C" func bad() -> i32 { return false }`, "TYPE_MISMATCH"},
	} {
		if _, _, err := compile([]string{sourceFile(t, tc.code)}); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: expected %q, got %v", tc.code, tc.want, err)
		}
	}
}

func TestWasm(t *testing.T) {
	for _, tool := range []string{"clang", "wasm-ld"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(err)
		}
	}
	targets, err := exec.Command("clang", "--print-targets").Output()
	if err != nil || !strings.Contains(string(targets), "wasm64") {
		t.Skip("clang lacks wasm64")
	}
	out := filepath.Join(t.TempDir(), "test.wasm")
	t.Run("no implicit runtime", func(t *testing.T) {
		file := sourceFile(t, `extern "C" func say() { println() }`)
		if err := build([]string{file}, out); err == nil || !strings.Contains(err.Error(), "println") {
			t.Fatalf("expected an unresolved println, got %v", err)
		}
	})
	if err := run("node", "-e", `new WebAssembly.Memory({address:"i64", initial:1n})`); err != nil {
		t.Skipf("need Node with Memory64: %v", err)
	}
	t.Run("packet parser", func(t *testing.T) {
		if err := build([]string{"testdata/packet.kern", "../../examples/packet_parser/parser.kern"}, out); err != nil {
			t.Fatal(err)
		}
		if err := run("node", "packet.mjs", out); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("pointer layout", func(t *testing.T) {
		if err := build([]string{"testdata/slot.kern"}, out); err != nil {
			t.Fatal(err)
		}
		if err := run("node", "-e", `
const assert = require('node:assert/strict');
const mod = new WebAssembly.Module(require('node:fs').readFileSync(process.argv[1]));
const e = new WebAssembly.Instance(mod).exports;
const base = e.memory.buffer.byteLength;
e.memory.grow(1n);
e.store_slot(BigInt(base));
const view = new DataView(e.memory.buffer, base);
assert.equal(e.reported(), 16n);
assert.equal(view.getBigUint64(0, true), BigInt(base));
assert.equal(view.getUint32(8, true), 42);
`, out); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("exports and checked arithmetic", func(t *testing.T) {
		file := sourceFile(t, `
func helper(x: i32) -> i32 { return x * 2i32 }
extern "C" func twice(x: i32) -> i32 { return helper(x) }
extern "C" func half(x: f64) -> f64 { return x / 2.0f64 }`)
		if err := build([]string{file}, out); err != nil {
			t.Fatal(err)
		}
		if err := run("node", "-e", `
const assert = require('node:assert/strict');
const mod = new WebAssembly.Module(require('node:fs').readFileSync(process.argv[1]));
const e = new WebAssembly.Instance(mod, {env: {
  kern_trap(kind, start, end, file) {
    assert.equal(kind, 1);
    assert.ok(end > start && file > 0n);
    throw new Error('checked overflow');
  }
}}).exports;
assert.deepEqual(Object.keys(e).sort(), ['half','memory','twice']);
assert.equal(e.half(5), 2.5);
assert.equal(e.twice(21), 42);
assert.throws(() => e.twice(2**30), /checked overflow/);
`, out); err != nil {
			t.Fatal(err)
		}
	})
}
