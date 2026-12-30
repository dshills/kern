import assert from "node:assert/strict";
import {readFileSync} from "node:fs";

const mod = new WebAssembly.Module(readFileSync(process.argv[2]));
assert.deepEqual(WebAssembly.Module.imports(mod), [
  {module: "env", name: "kern_trap", kind: "function"}
]);
const e = new WebAssembly.Instance(mod, {env: {
  kern_trap(kind) { throw new Error("trap " + kind); }
}}).exports;
const edge = 1n << 63n;
const values = [0n, 1n, -1n, 2n, -2n, edge, edge-1n, -edge+1n,
                0xffffffffn, 0x100000000n, 3037000499n, 3037000500n];
for (const x of values) for (const y of values) {
  for (const [convert, overflow] of [[BigInt.asIntN, e.signed_overflow],
                                      [BigInt.asUintN, e.unsigned_overflow]]) {
    const product = convert(64, x) * convert(64, y);
    assert.equal(overflow(x,y), Number(convert(64, product) !== product));
  }
}
const floats = [0, -0, Infinity, -Infinity, NaN, 1, -1, 3.125, -3.25,
                Number.MAX_VALUE, Number.MIN_VALUE, 2**-149, 2**-126, 2**127];
for (const x of floats) for (const y of floats) {
  assert.equal(e.rem64(x,y), x % y);
  assert.equal(e.rem32(x,y), Math.fround(Math.fround(x) % Math.fround(y)));
}
const base = BigInt(e.memory.buffer.byteLength);
e.memory.grow(1n);
const data = new Uint8Array(e.memory.buffer, Number(base));
for (const [a,b] of [[0,3],[3,0]]) {
  for (let i=0;i<data.length;i++) data[i] = i;
  const expected = data.slice().copyWithin(a,b,b+60000);
  e.memmove(base+BigInt(a), base+BigInt(b), 60000n);
  assert.deepEqual(data,expected);
}
assert.equal(e.frame(0, 255n), 65552n-256n);
assert.equal(e.frame(255, 0n), 16n+255n*42n);
assert.equal(e.frame(0, 0n), 65552n-256n);
assert.throws(() => e.frame(256, 255n), /trap 10/);
assert.deepEqual(new Uint8Array(e.memory.buffer,0,16), new Uint8Array(16));
console.log("stack, overflow, remainder and memory probes passed");
