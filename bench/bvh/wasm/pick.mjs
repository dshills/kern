// Runs pick.kern as a wasm32 library, on the files that native.kern reads.
//
//     node pick.mjs MODULE INPUT OUTPUT BUILDS ROUNDS SET...
//
// Arguments, records and OUTPUT are those of native.kern, without its test.
// It also prints
//
//     memory INITIAL TOTAL MESH NODES TRIANGLES     bytes
//     calls SIDE ROUND NS
//
// memory is the module's own stack and data, all of its memory after the
// reservation, and the parts for the mesh and for the tree. calls is the
// pointer rays again, each in a call of its own.
//
// Build 0 is the first call into the module, in the engine's quick code.
// Times are processor time of this thread, to a microsecond.
import {readFileSync, writeFileSync} from 'node:fs';
import {setTimeout as sleep} from 'node:timers/promises';
import {openLibrary} from '../../../examples/wasm64/host.mjs';

const REPEATS = 8, PLAIN_RAYS = 32;
const [module, input, output, ...numbers] = process.argv.slice(2);
const [builds, rounds, ...sets] = numbers.map(Number);
if (!sets.length || !(builds >= 1)) throw Error('usage: pick.mjs MODULE INPUT OUTPUT BUILDS ROUNDS SET...');

const now = () => { const {user, system} = process.threadCpuUsage(); return 1000 * (user + system); };
const print = (...fields) => console.log(fields.join(' '));
const file = readFileSync(input);
const word = i => Number(file.readBigUInt64LE(8 * i));
const count = word(0), positions = word(1), total = word(2);
if (file.length !== 24 + 24*positions + 48*total + 12*count || sets.reduce((a, b) => a + b) !== total) throw Error('not the input of these sets');

const pointers = n => Array(n).fill('usize');
const library = openLibrary(readFileSync(module), {
  city_node_bytes: [], city_triangle_bytes: [], city_answer_bytes: [], city_build: pointers(6),
  city_pick: [...pointers(6), 'u32', 'usize'], city_test: [...pointers(6), 'u32', 'usize'],
}, 'wasm32', {
  city_node_bytes: 'u32', city_triangle_bytes: 'u32', city_answer_bytes: 'u32', city_build: 'i32', city_pick: 'u32', city_test: 'u32',
});

// One reservation: the input, the nodes, the triangles, the answers for both
// sides, and a spare set. New memory is zeroed, as the contracts ask.
const [nodeBytes, triangleBytes, answerBytes] = ['node', 'triangle', 'answer'].map(x => library.call(`city_${x}_bytes`));
const sizes = [file.length, nodeBytes * count, triangleBytes * count, answerBytes * total, answerBytes * total, answerBytes * PLAIN_RAYS]
  .map(n => Math.ceil(n / 8) * 8);
const base = library.reserve(sizes.reduce((a, b) => a + b));
const places = sizes.map((_, i) => sizes.slice(0, i).reduce((a, b) => a + b, base));
const [inputAt, nodes, triangles, , , spare] = places;
const answers = places.slice(3, 5);
library.view(inputAt, file.length, 8).set(file);
const positionsAt = inputAt + 24, rays = positionsAt + 24*positions, indices = rays + 48*total;

let used = 0;
const pick = (first, n, side, into) => library.call('city_pick', nodes, used, triangles, count, rays + 48*first, n, side, into);
const plain = (first, n, side) => library.call('city_test', positionsAt, positions, indices, count, rays + 48*first, n, side, spare);
function timed(work) {
  const begun = now();
  const result = work();
  return [now() - begun, result];
}

for (let round = 0; round < builds; round++) {
  const [ns, n] = timed(() => library.call('city_build', positionsAt, positions, indices, count, nodes, triangles));
  if (n < 1 || round && n !== used) throw Error('the build failed');
  used = n;
  print('build', round, ns);
  // let the engine's background compiler hand over its better code
  await sleep(rounds ? 300 : 0);
}
print('mesh', count, positions, used);
print('memory', base, library.view(base, 1).buffer.byteLength, 24*positions + 12*count, nodeBytes * count, triangleBytes * count);
for (const side of [0, 1]) pick(0, total, side, answers[side]);
if (rounds) {
  plain(0, 1, 0);
  for (let i = 0; i < sets[1]; i++) pick(sets[0] + i, 1, 0, spare);
  await sleep(300);
}
for (let round = 0; round < rounds; round++) for (const turn of [0, 1]) {
  const side = (round + turn) % 2; // the sides take turns at going first
  let first = 0;
  for (const [s, n] of sets.entries()) {
    const into = answers[side] + answerBytes*first;
    plain(first, 1, side);
    const [after, hits] = timed(() => pick(first, n, side, into));
    const [repeated] = timed(() => {
      for (let k = 0; k < REPEATS; k++) if (pick(first, n, side, into) !== hits) throw Error('a pass differs');
    });
    print('pass', s, side, round, after, repeated);
    first += n;
  }
  print('calls', side, round, timed(() => { for (let i = 0; i < sets[1]; i++) pick(sets[0] + i, 1, side, spare); })[0]);
  print('plain', side, round, timed(() => plain(0, PLAIN_RAYS, side))[0]);
}
const part = (at, size) => library.view(at, size);
writeFileSync(output, Buffer.concat([part(nodes, nodeBytes * used), part(triangles, triangleBytes * count),
  ...answers.map(at => part(at, answerBytes * total))]));
print('done');
