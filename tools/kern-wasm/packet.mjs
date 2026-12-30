// Run with Node on the module built from testdata/packet.kern and parser.kern.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const bytes = readFileSync(process.argv[2]);
const mod = new WebAssembly.Module(bytes);
assert.deepEqual(WebAssembly.Module.imports(mod), [
  { module: 'env', name: 'kern_trap', kind: 'function' },
]);
const { memory, packet_sum } = new WebAssembly.Instance(mod, {
  env: {
    kern_trap(kind, start, end) {
      throw new Error(`Kern trap ${kind} at bytes ${start}..${end}`);
    },
  },
}).exports;

// Reserve two new pages for a six-byte header and at most 65535 data bytes.
// Taking the view after grow keeps it attached to the current buffer.
const offset = memory.buffer.byteLength;
memory.grow(2n);
const input = new Uint8Array(memory.buffer, offset);
function sum(packet) {
  input.set(packet);
  return packet_sum(BigInt(offset), packet.length);
}

const packet = [0, 1, 0, 2, 0, 3, 10, 20, 12];
assert.equal(sum(packet), 42n);
assert.equal(sum([...packet, 123]), 42n); // Ignore bytes beyond the payload.
for (let n = 0; n < packet.length; n++) {
  assert.equal(sum(packet.slice(0, n)), n < 6 ? -1n : -2n);
}
assert.equal(sum([0, 1, 0, 2, 0, 0]), 0n);
assert.equal(sum(new Uint8Array(65541).fill(255)), 65535n * 255n);
console.log(`${bytes.length} bytes. Packet sum 42. All packet checks passed.`);
