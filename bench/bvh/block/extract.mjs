// Takes the geometry and the camera of City Block Study from its wasm32
// module, as the web graphics host gets them, and writes them for block.kern.
//
//     node extract.mjs scene.wasm city.bin
//
// The file is little-endian 64-bit words, floats unless it says integer:
//
//     integers: magic, positions, indices, views, rays in each view
//     the camera's nearest and farthest depth
//     positions, 3 words each
//     indices, integers
//     the "picture" rays, then the "pointer" rays: origin and direction
//
// It prints one line of JSON about what it wrote. Everything is in world
// space. Three.js is not needed: nothing here draws.
import {createHash} from 'node:crypto';
import {readFileSync, writeFileSync} from 'node:fs';
import {openScene} from '../../../examples/web-graphics/scene-session.mjs';

const MAGIC = 0x4b434f4c42n; // "BLOCK"
const WIDTH = 1440, HEIGHT = 900;
const LOOP = 64, VIEWS = 16, DELTA = 0.1; // seconds of the flight, and a frame
const SIDE = 8; // rays in a view are SIDE x SIDE

const sub = (a, b) => a.map((x, i) => x - b[i]);
const cross = (a, b) => [a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]];
const unit = a => a.map(x => x / Math.hypot(...a));

const [input, output] = process.argv.slice(2);
if (!output) throw Error('usage: extract.mjs SCENE.WASM OUTPUT');
const wasm = readFileSync(input);
const session = openScene(wasm, {target: 'wasm32'});

// ---- the mesh ----

const setup = session.step({width: WIDTH, height: HEIGHT});
setup.commit();
const positions = [], indices = [];

// Adds a geometry once, moved by a column-major matrix if there is one.
function add({vertices, indices: list, stride}, m) {
  const first = positions.length / 3;
  for (let i = 0; i < vertices.length; i += stride) {
    const [x, y, z] = vertices.subarray(i, i + 3);
    if (m) for (let k = 0; k < 3; k++) positions.push(m[k]*x + m[k+4]*y + m[k+8]*z + m[k+12]);
    else positions.push(x, y, z);
  }
  for (const i of list) indices.push(first + i);
}

let meshes = 0, instances = 0;
for (const r of session.registry.objects.values()) {
  if (r.op !== 4 && r.op !== 5) continue;
  // The demo places nothing in groups. If that changes, so must this.
  if (r.parent || r.transform) throw Error('node ' + r.id + ' is not at the root');
  const geometry = session.registry.objects.get(r.geometry);
  if (r.op === 4) { add(geometry); meshes++; continue; }
  for (let i = 0; i < r.matrices.length; i += 16) { add(geometry, r.matrices.subarray(i, i + 16)); instances++; }
}

// ---- the rays ----

// The ray through a place in the picture, x and y in pixels from the top
// left, as Three.js' Raycaster.setFromCamera aims it. Along the camera's axis
// the direction measures 1, so t is the depth in front of the eye.
function through({eye, target, fov}, x, y) {
  const ahead = unit(sub(target, eye)), right = unit(cross(ahead, [0, 1, 0])), up = cross(right, ahead);
  const tall = Math.tan(fov / 2), across = (2*x/WIDTH - 1) * tall * WIDTH/HEIGHT, above = (1 - 2*y/HEIGHT) * tall;
  return [...eye, ...ahead.map((d, k) => d + across*right[k] + above*up[k])];
}

const picture = [], pointer = [];
const steps = LOOP / DELTA / VIEWS;
let camera = session.registry.camera;
for (let view = 0; view < VIEWS; view++) {
  for (let row = 0; row < SIDE; row++) for (let column = 0; column < SIDE; column++) {
    // all over the picture, and neighbouring pixels at its middle
    picture.push(...through(camera, (column + 0.5) * WIDTH / SIDE, (row + 0.5) * HEIGHT / SIDE));
    pointer.push(...through(camera, WIDTH/2 + column - SIDE/2 + 0.5, HEIGHT/2 + row - SIDE/2 + 0.5));
  }
  for (let i = 0; i < steps; i++) {
    session.step({width: WIDTH, height: HEIGHT, delta: DELTA, eye: camera.eye, target: camera.target}).commit();
    camera = session.registry.camera;
  }
}
const {near, far} = camera;
session.dispose();

// ---- the file ----

const header = [MAGIC, ...[positions.length / 3, indices.length, VIEWS, SIDE * SIDE].map(BigInt)];
const bytes = Buffer.alloc(8 * (header.length + 2 + positions.length + indices.length + picture.length + pointer.length));
let at = 0;
for (const n of header) at = bytes.writeBigUInt64LE(n, at);
for (const x of [near, far]) at = bytes.writeDoubleLE(x, at);
for (const x of positions) at = bytes.writeDoubleLE(x, at);
for (const n of indices) at = bytes.writeBigUInt64LE(BigInt(n), at);
for (const list of [picture, pointer]) for (const x of list) at = bytes.writeDoubleLE(x, at);
writeFileSync(output, bytes);
const sha256 = data => createHash('sha256').update(data).digest('hex');
console.log(JSON.stringify({
  wasm_sha256: sha256(wasm), data_sha256: sha256(bytes), triangles: indices.length / 3, positions: positions.length / 3,
  meshes, instances, width: WIDTH, height: HEIGHT, views: VIEWS, rays: VIEWS * SIDE * SIDE, near, far,
}));
