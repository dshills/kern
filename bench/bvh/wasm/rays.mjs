// Writes the mesh and the rays that both programs read, from the file of
// ../block/extract.mjs.
//
//     node rays.mjs city.bin input.bin
//
// All of it is little-endian and every part starts at a multiple of 8:
//
//     u64: triangles, positions, rays
//     positions, 3 f64 each
//     rays, 6 f64 each: origin and direction
//     indices, u32
//
// It prints the sets of rays, in order, as one line of JSON.
import {readFileSync, writeFileSync} from 'node:fs';

const [input, output] = process.argv.slice(2);
if (!output) throw Error('usage: rays.mjs CITY.BIN INPUT.BIN');
const file = readFileSync(input);
const bytes = file.buffer.slice(file.byteOffset, file.byteOffset + file.length);
const words = new BigUint64Array(bytes), floats = new Float64Array(bytes);
const [magic, positions, indices, views, each] = Array.from(words.subarray(0, 5), Number);
if (magic !== 0x4b434f4c42 || each !== 64 || words.length !== 7 + 3*positions + indices + 12*views*each) throw Error('not a city file');
const mesh = 7 + 3*positions, first = mesh + indices;
const picture = floats.subarray(first, first + 6*views*each), pointer = floats.subarray(first + 6*views*each);

// Rays of a view are 8 x 8 at the middles of equal parts of a 1440 x 900
// picture. A direction is linear in x and y, so three corners give any other.
const pixels = [], forward = [], below = [];
for (let view = 0; view < views; view++) {
  const ray = i => picture.subarray(6*(64*view + i), 6*(64*view + i) + 6);
  const eye = [...ray(0).subarray(0, 3)];
  const d = ray(0).subarray(3), right = ray(7).subarray(3).map((x, k) => (x - d[k]) / 1260), down = ray(56).subarray(3).map((x, k) => (x - d[k]) / 787.5);
  const through = (x, y) => [0, 1, 2].map(k => d[k] + (x - 90)*right[k] + (y - 56.25)*down[k]);
  // the middle of every 20th pixel, both ways
  for (let y = 10.5; y < 900; y += 20) for (let x = 10.5; x < 1440; x += 20) pixels.push(...eye, ...through(x, y));
  // the picture from farther along the way the camera looks, in the city
  const ahead = through(720, 450), step = 20 + 2*view;
  for (let i = 0; i < 64; i++) {
    const to = ray(i).subarray(3);
    forward.push(...eye.map((x, k) => x + step*ahead[k]), ...to);
    // and its mirror image under the ground, looking up
    below.push(eye[0], -eye[1], eye[2], to[0], -to[1], to[2]);
  }
}

const sets = Object.entries({picture, pointer, forward, below, pixels});
const rays = Float64Array.from(sets.flatMap(([, list]) => Array.from(list)));
writeFileSync(output, Buffer.concat([
  BigUint64Array.of(...[indices / 3, positions, rays.length / 6].map(BigInt)), floats.subarray(7, mesh), rays,
  Uint32Array.from(words.subarray(mesh, first), Number),
].map(a => new Uint8Array(a.buffer, a.byteOffset, a.byteLength))));
console.log(JSON.stringify(Object.fromEntries(sets.map(([name, list]) => [name, list.length / 6]))));
