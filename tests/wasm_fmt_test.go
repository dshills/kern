package tests

import "testing"

const wasmFmtLibrary = `module lib
import "std/fmt"

// The first 32 bytes hold the output, followed by the final writer position.
// Return zero for success or the full space required by the refused field.
contract { requires "p addresses 33 writable bytes and cap is at most 32" }
func probe(p: RawPtr[u8], cap: usize, width: usize, zeros: u32, kind: u32, v: i64) -> usize {
    pad := fmt.spaces(width)
    if zeros != 0u32 { pad = fmt.zeros(width) }
    w := fmt.Writer.new()
    unsafe {
        with buf := ptr_edit_seq(p, 33usize) {
            match w.text(buf, "id=") {
                Ok(u) => {}
                Err(e) => trap()
            }
            var r: Result[(), fmt.Full] = Ok(())
            with dst := buf[0usize:cap] {
                if kind == 0u32 {
                    r = w.int(dst, v, pad)
                } else if kind == 1u32 {
                    r = w.uint(dst, 18446744073709551615u64, pad)
                } else if kind == 2u32 {
                    r = w.hex(dst, 18446744073709551615u64, pad)
                } else {
                    r = w.text_padded(dst, "-42", pad)
                }
            }
            buf[32usize] = truncate[u8](w.written())
            match r {
                Ok(u) => return 0usize
                Err(e) => return e.need
            }
        }
    }
}
extern "C" func format(p: RawPtr[u8], cap: usize, width: usize, zeros: u32, kind: u32, v: i64) -> usize {
    return probe(p, cap, width, zeros, kind, v)
}
`

const wasmFmtHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const wide = arch === "wasm64", word = wide ? BigInt : Number;
const max = (1n << (wide ? 64n : 32n)) - 1n;
const lib = openLibrary(new WebAssembly.Module(readFileSync(path)),
  {format: ["usize", "usize", "usize", "u32", "u32", "i64"]}, arch, {format: "usize"});
const base = lib.reserve(33), mem = lib.view(base, 33);
const top = (1n << 64n) - 1n;
const fields = [0n, -42n, -(1n << 63n), (1n << 63n) - 1n].map(v => [0, v, String(v)]);
fields.push([1, 0n, String(top)], [2, 0n, top.toString(16)], [3, 0n, "-42"]);

for (const [kind, v, text] of fields) for (const zeros of [0, 1]) {
  // Adding the three-byte prefix to the largest widths would wrap usize.
  for (const width of [0n, 6n, 21n, 29n, 30n, max - 3n, max - 2n, max]) {
    const need = width > BigInt(text.length) ? width : BigInt(text.length);
    const caps = [0, 2, 3, 32];
    if (need <= 29n) caps.push(Number(need) + 2, Number(need) + 3);
    for (const cap of caps) {
      const fits = 3n + need <= BigInt(cap);
      const expected = Buffer.alloc(33, 0xa5);
      expected.write("id=");
      if (fits) {
        const fill = (zeros ? "0" : " ").repeat(Number(need) - text.length);
        const field = zeros && v < 0n ? "-" + fill + text.slice(1) : fill + text;
        expected.write(field, 3);
      }
      expected[32] = fits ? 3 + Number(need) : 3;
      mem.fill(0xa5);
      const label = [kind, text, zeros, width, cap].join("/");
      const result = lib.call("format", base, word(cap), word(width), zeros, kind, v);
      assert.equal(result, word(fits ? 0n : need), label);
      assert.deepEqual(Buffer.from(mem), expected, label);
    }
  }
}
`

func TestWasmFmt(t *testing.T) {
	testWasmStdLibrary(t, wasmFmtLibrary, wasmFmtHost)
}
