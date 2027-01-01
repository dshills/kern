// Runs mesh.kern as a wasm32 library, on the file that native.kern writes.
//
//     node mesh.mjs MODULE INPUT OUTPUT ROUNDS CALLS FIRST
//
// OUTPUT and the sizes and mesh records are those of native.kern. It also
// prints
//
//     first KIND NS
//     memory INITIAL TOTAL     bytes
//
// FIRST is the number of a kind. Its mesh is the first call into the module,
// which still runs the engine's quick code, and compiles it where the engine
// waits with that. memory is the module's own stack and data, and all of its
// memory with the reservation. Times are processor time of this thread, to a
// microsecond.
import {readFileSync, writeFileSync} from 'node:fs';
import {setTimeout as sleep} from 'node:timers/promises';
import {openLibrary} from '../../../examples/wasm64/host.mjs';

// numbered as in mesh.kern and ../sweeping.kern
const KINDS = ['plain', 'uniform-one', 'axes-one', 'uniform', 'axes-equal', 'axes'];
const FILLER = 165; // as in native.kern
const [module, input, output, ...numbers] = process.argv.slice(2);
const [rounds, calls, first] = numbers.map(Number);
if (!(rounds >= 0 && calls >= 1 && KINDS[first])) throw Error('usage: mesh.mjs MODULE INPUT OUTPUT ROUNDS CALLS FIRST');

const now = () => { const {user, system} = process.threadCpuUsage(); return 1000 * (user + system); };
const print = (...fields) => console.log(fields.join(' '));
const file = readFileSync(input);
const [stations, corners, , , , vertices, indices, scratch] = Array.from({length: 8}, (_, i) => Number(file.readBigUInt64LE(8 * i)));
if (file.length !== 104 + 168*stations + 16*corners) throw Error('not an input file');

const library = openLibrary(readFileSync(module), {
  mesh_frame_bytes: [], mesh_vertex_bytes: [], mesh_uv_bytes: [],
  mesh_make: ['usize', 'u32', 'usize', 'usize'], mesh_refuse: ['usize', 'u32', 'usize', 'u32'],
}, 'wasm32', {
  mesh_frame_bytes: 'u32', mesh_vertex_bytes: 'u32', mesh_uv_bytes: 'u32', mesh_make: 'f64', mesh_refuse: 'u32',
});

// One reservation, the input and then the output block.
const size = 32*(vertices + 1) + 4*(indices + 1), block = size + 4*scratch;
const base = library.reserve(file.length + block), at = base + file.length;
library.view(base, file.length, 8).set(file);
const made = library.view(at, block, 8);
const bytes = Buffer.from(made.buffer, at, block);
made.fill(FILLER);

// The sum that mesh_make returns, from the vertices of a finished mesh.
function sumOf(mesh, n) {
  let sum = 0;
  for (let call = 0; call < n; call++) sum += mesh.readFloatLE(24 * (call % vertices));
  return sum;
}
const make = (kind, n) => library.call('mesh_make', base, kind, at, n);

const begun = now();
const sum = make(first, 1);
print('first', KINDS[first], now() - begun);
if (sum !== sumOf(bytes, 1)) throw Error('the first sweep failed');
const early = Buffer.from(bytes);

print('sizes', ...['frame', 'vertex', 'uv'].map(x => library.call(`mesh_${x}_bytes`)));
print('memory', base, made.buffer.byteLength);
const meshes = KINDS.map((name, kind) => {
  made.fill(FILLER);
  for (const short of scratch ? [1, 2, 3, 4] : [2, 3, 4])
    if (library.call('mesh_refuse', base, kind, at, short) !== 1) throw Error(name + ': a short list was not refused');
  if (bytes.some(b => b !== FILLER)) throw Error(name + ': a refused sweep wrote something');
  if (make(kind, 1) !== sumOf(bytes, 1)) throw Error(name + ': a sweep failed');
  return Buffer.from(bytes);
});
if (!early.equals(meshes[first])) throw Error('the first sweep differs');

if (rounds) for (let i = 0; i < 2; i++) {
  for (const kind of KINDS.keys()) make(kind, calls);
  // let the engine's background compiler hand over its better code
  await sleep(200);
}
for (let round = 0; round < rounds; round++) for (let i = 0; i < KINDS.length; i++) {
  // the order of ../sweeping.kern
  const kind = (round + (round % 2 ? KINDS.length - i : i)) % KINDS.length;
  // new contents, and one call outside the clock for the caches
  made.fill(FILLER);
  make(kind, 1);
  const begun = now();
  const sum = make(kind, calls);
  const spent = now() - begun;
  if (sum !== sumOf(meshes[kind], calls) || !bytes.equals(meshes[kind])) throw Error('a timed sweep differs');
  print('mesh', KINDS[kind], round, spent);
}
if (!Buffer.from(library.view(base, file.length)).equals(file)) throw Error('the input was changed');
writeFileSync(output, Buffer.concat(meshes.map(m => m.subarray(0, size))));
print('done');
