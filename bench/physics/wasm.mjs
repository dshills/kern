// The wasm32 side of the benchmark. bench.mjs imports open for correctness
// and runs this file as a fresh process for each block of timing:
//
//     node wasm.mjs HAND LIB INPUT EXPECTED forces|points CALLS WARMUP PAIRS
//
// INPUT is a fixture with 4-byte link ids. EXPECTED is what the output must
// hold after every batch. It prints rows as native.kern does, as JSON.
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {openLibrary} from '../../examples/wasm64/host.mjs';
import {filler} from './fixture.mjs';

const P = 'usize';
const signatures = {
  forces: [P, P, P, P, P, P, P, P, P],
  points: [P, P, P, P, 'f64', P],
};

// open places a fixture after the library's own memory.
export function open(bytes, side, kernel, file) {
  const head = [0, 1, 2, 3].map(i => Number(file.readBigUInt64LE(8 * i)));
  const [nodes, links, flags, capacity] = head, seconds = file.readDoubleLE(32);
  const at = {links: 24 * nodes};
  at.broken = at.links + 32 * links;
  at.v = at.broken + Math.ceil(flags / 8) * 8;
  at.a = at.v + 24 * nodes;
  const body = file.subarray(64), size = body.length, name = side + '_' + kernel;
  const lib = openLibrary(bytes, {[name]: signatures[kernel]}, 'wasm32', {[name]: 'u64'});
  const room = 24 * (capacity + 2), base = lib.reserve(size + room), out = base + size;
  const input = size ? lib.view(base, size, 8) : new Uint8Array(0), force = lib.view(out, room, 8);
  const pages = force.buffer.byteLength / 65536;
  return {
    reset() { input.set(body); force.fill(filler); },
    run: kernel === 'forces'
      ? calls => lib.call(name, base, nodes, base + at.links, links, base + at.broken, flags, out, capacity, calls)
      : calls => lib.call(name, base, base + at.v, base + at.a, nodes, seconds, calls),
    // The output: force and its guards, or positions then velocities.
    parts: kernel === 'forces' ? [force] : [input.subarray(0, 24 * nodes), input.subarray(at.v, at.a)],
    // What the kernel may not write.
    intact: () => kernel === 'forces' ? Buffer.compare(input, body) === 0
      : Buffer.compare(input.subarray(at.links, at.v), body.subarray(at.links, at.v)) === 0 && Buffer.compare(input.subarray(at.a), body.subarray(at.a)) === 0,
    pages, grown: () => force.buffer.byteLength / 65536 !== pages,
  };
}

if (process.argv[1] === import.meta.filename) {
  const [hand, lib, input, expected, kernel, ...numbers] = process.argv.slice(2);
  const [calls, warmup, pairs] = numbers.map(Number);
  const file = readFileSync(input), want = readFileSync(expected);
  const sides = [['hand', hand], ['lib', lib]].map(([side, path]) => open(readFileSync(path), side, kernel, file));
  const cpu = () => { const t = process.threadCpuUsage(); return 1000 * (t.user + t.system); };
  const rows = [];
  for (let pair = 0; pair < warmup + pairs; pair++) for (let place = 0; place < 2; place++) {
    const side = (pair + place) % 2, s = sides[side];
    s.reset();
    const c = cpu(), t = performance.now(), code = s.run(calls), wall = 1e6 * (performance.now() - t), used = cpu() - c;
    assert.equal(code, 0n);
    assert.equal(Buffer.compare(Buffer.concat(s.parts), want), 0, 'wrong output from ' + ['hand', 'lib'][side]);
    assert(s.intact() && !s.grown());
    if (pair >= warmup) rows.push([pair - warmup, side, place, Math.round(wall), used]);
  }
  console.log(JSON.stringify(rows));
}
