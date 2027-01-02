package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestWasmFracture runs the fracture fixtures as Wasm libraries, which have
// no host to lean on, and sweeps the ring of specs/kern-physics/probe over
// every step size. At each tick the ring is compared with an independent
// force loop; the last two arguments are the first break and piece count.
func TestWasmFracture(t *testing.T) {
	// library replaces a fixture's main with exported functions.
	library := func(name, exports string) string {
		source, err := os.ReadFile(filepath.Join("run", name+".kern"))
		if err != nil {
			t.Fatal(err)
		}
		body, _, found := strings.Cut(string(source), "\nfunc main() -> i32 {")
		if !found {
			t.Fatalf("%s has no main", name)
		}
		_, body, found = strings.Cut(body, "\nmodule t\n")
		if !found {
			t.Fatalf("%s is not module t", name)
		}
		return "module lib\n" + body + exports
	}
	t.Run("checks", func(t *testing.T) {
		testWasmStdLibrary(t, library("fracture", `
extern "C" func checks() {
    scalars()
    thresholds()
    batches()
    constants()
    preflight()
    late_failures()
}
`), `
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";
const [path, arch] = process.argv.slice(1);
openLibrary(readFileSync(path), {checks: []}, arch, {checks: null}).call("checks");
`)
	})
	t.Run("motion", func(t *testing.T) {
		testWasmStdLibrary(t, library("fracture_motion", `
extern "C" func check_ring(strength: f64, steps: usize, first: usize, pieces: usize) {
    ring(strength, steps, first, pieces)
}
extern "C" func check_oscillator(fixed: u32, steps: usize) -> f64 {
    return oscillator(fixed == 1u32, steps)
}
`), `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";
const [path, arch] = process.argv.slice(1);
const word = arch === "wasm64" ? BigInt : Number;
const lib = openLibrary(readFileSync(path),
  {check_ring: ["f64", "usize", "usize", "usize"], check_oscillator: ["u32", "usize"]},
  arch, {check_ring: null, check_oscillator: "f64"});
for (const [strength, pieces, ticks] of [
  [1, 21, [42, 84, 168, 336]], [2, 12, [95, 189, 378, 755]], [3, 1, [0, 0, 0, 0]],
]) {
  ticks.forEach((first, i) =>
    lib.call("check_ring", strength, word(400 << i), word(first), word(pieces)));
}
for (const fixed of [0, 1]) {
  let previous = Infinity;
  for (const steps of [100, 200, 400, 800]) {
    const error = lib.call("check_oscillator", fixed, word(steps));
    assert(error > 0 && previous / error >= 3.8, steps + " steps: " + previous + " then " + error);
    previous = error;
  }
}
`)
	})
}
