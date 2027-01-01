// Picks in City Block Study as the web graphics host does, for raycaster.py
// to compare with std/bvh.
//
//     node raycaster.mjs THREE SCENE.WASM CITY.BIN RAYS.BIN PART PARTS
//
// THREE is the directory of an installed three package. CITY.BIN is the file
// of extract.mjs, with the mesh that std/bvh gets. The scene itself is not
// read from it: the module runs again, and the host's own view, made by
// examples/web-graphics/scene-view.mjs, holds the geometry, the instances and
// the camera. Every PARTS-th view is done, from view PART on.
//
// RAYS.BIN gets two rays for each pick, little-endian 64-bit floats: origin,
// direction, and the least and greatest t the camera shows. The first follows
// the formula of extract.mjs, the second is the Raycaster's own.
//
// It prints one line of JSON for the part, then one for each pick.
import {readFileSync, writeFileSync} from 'node:fs';
import {registerHooks} from 'node:module';
import {join, resolve} from 'node:path';
import {pathToFileURL} from 'node:url';
import {openScene} from '../../../examples/web-graphics/scene-session.mjs';

const WIDTH = 1440, HEIGHT = 900, LOOP = 64, DELTA = 0.1; // as in extract.mjs
const PIXELS = 256, SEAMS = 256; // in each view
const NEAR_TIE = 1e-3; // hits this close to the nearest are reported with it

// Eyes that the flight does not visit, but a visitor can: the host's orbit
// has no limits, so a drag and a zoom lead anywhere around the target. Three
// of them lie on the line from a view of the flight to its target, this far
// beyond the first wall there.
const VISITS = [
  ['below', {eye: [14, -9, 17]}],       // under the ground, looking up
  ['inside', {flight: 2, beyond: 0.5}], // just inside a building
  ['deep', {flight: 7, beyond: 2}],     // farther inside another
  ['cut', {flight: 12, beyond: -0.3}],  // before a wall that the near plane cuts
];

const [three, wasm, cityFile, output, part, parts] = process.argv.slice(2);
if (!parts) throw Error('usage: raycaster.mjs THREE SCENE.WASM CITY.BIN RAYS.BIN PART PARTS');

// The host's files import three by name. Give them the one asked for,
// wherever it is, and nothing else.
const parentURL = pathToFileURL(join(resolve(three), 'package.json')).href;
registerHooks({resolve(specifier, context, next) {
  return next(specifier, /^three(\/|$)/.test(specifier) ? {...context, parentURL} : context);
}});
const T = await import('three/webgpu');
const {createSceneView} = await import('../../../examples/web-graphics/scene-view.mjs');

// ---- the city as std/bvh gets it ----

const file = readFileSync(cityFile), words = new DataView(file.buffer, file.byteOffset, file.length);
const [, positions, indices, VIEWS, EACH] = Array.from({length: 5}, (_, i) => Number(words.getBigUint64(8*i, true)));
const SIDE = Math.sqrt(EACH), AT = 56; // after the header, near and far
const number = i => words.getFloat64(AT + 8*i, true);
const corner = i => { // of triangle i/3, in world space
  const p = Number(words.getBigUint64(AT + 8*(3*positions + i), true));
  return [number(3*p), number(3*p + 1), number(3*p + 2)];
};
const given = i => Array.from({length: 6}, (_, k) => number(3*positions + indices + 6*i + k));

// ---- the scene as the host holds it ----

const session = openScene(readFileSync(wasm), {target: 'wasm32'}), view = createSceneView();
function step(frame) {
  const staged = session.step({width: WIDTH, height: HEIGHT, ...frame});
  view.apply(staged.records);
  staged.commit();
}
step({});
view.camera.aspect = WIDTH / HEIGHT; // the host does this when it sizes the canvas
view.camera.updateProjectionMatrix();
view.scene.updateMatrixWorld();

// Where each object's triangles start in the city. extract.mjs writes them in
// this order; the corners must be the same points.
const nodes = new Map();
let count = 0, apart = 0;
const p = new T.Vector3(), m = new T.Matrix4();
for (const r of session.registry.objects.values()) {
  if (r.op !== 4 && r.op !== 5) continue;
  const mesh = view.get(r.id), index = mesh.geometry.index, size = index.count / 3;
  nodes.set(mesh, {id: r.id, first: count, size});
  for (let k = 0; k < (mesh.isInstancedMesh ? mesh.count : 1); k++) {
    if (mesh.isInstancedMesh) { mesh.getMatrixAt(k, m); m.premultiply(mesh.matrixWorld); } else m.copy(mesh.matrixWorld);
    for (let i = 0; i < index.count; i++) {
      const q = corner(3*count + i);
      p.fromBufferAttribute(mesh.geometry.attributes.position, index.getX(i)).applyMatrix4(m);
      apart = Math.max(apart, Math.abs(p.x - q[0]), Math.abs(p.y - q[1]), Math.abs(p.z - q[2]));
    }
    count += size;
  }
}
if (3*count !== indices) throw Error('the city file is of another scene');
const meshes = [...nodes.keys()], materials = new Set(meshes.map(mesh => mesh.material));

// ---- picks ----

const ray = new T.Raycaster(), ahead = new T.Vector3();
const sub = (a, b) => a.map((x, i) => x - b[i]);
const cross = (a, b) => [a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]];
const unit = a => a.map(x => x / Math.hypot(...a));

// The formula of extract.mjs, whose rays the picture and pointer picks are
// held to. x and y are in pixels.
function through({eye, target, fov}, x, y) {
  const ahead = unit(sub(target, eye)), right = unit(cross(ahead, [0, 1, 0])), up = cross(right, ahead);
  const tall = Math.tan(fov / 2), across = (2*x/WIDTH - 1) * tall * WIDTH/HEIGHT, above = (1 - 2*y/HEIGHT) * tall;
  return [...eye, ...ahead.map((d, k) => d + across*right[k] + above*up[k])];
}

// The nearest hit on a side and those level with it: triangle and distance.
function hits(side) {
  for (const material of materials) material.side = side;
  const found = ray.intersectObjects(meshes, false);
  return found.filter(hit => hit.distance <= found[0].distance + NEAR_TIE).map(hit => {
    const node = nodes.get(hit.object);
    return [node.first + (hit.instanceId ?? 0) * node.size + hit.faceIndex, hit.distance];
  });
}

const rays = [], picks = [];
function pick(name, set, x, y, want) {
  const {camera} = session.registry, at = [2*x/WIDTH - 1, 1 - 2*y/HEIGHT];
  // what the host answers, and then the same query with its triangles
  const {id, instance} = view.pick(...at);
  ray.setFromCamera(new T.Vector2(...at), view.camera);
  const {origin, direction} = ray.ray, cosine = direction.dot(view.camera.getWorldDirection(ahead));
  ray.near = camera.near / cosine;
  ray.far = camera.far / cosine;
  const own = through(camera, x, y);
  if (want && own.some((c, k) => c !== want[k])) throw Error('not the ray of extract.mjs');
  const front = hits(T.FrontSide), both = hits(T.DoubleSide);
  for (const material of materials) material.side = T.FrontSide; // as the view made them
  rays.push(...own, camera.near, camera.far, ...origin, ...direction, ray.near, ray.far);
  picks.push({view: name, set, at: [x, y], id, instance: instance === 0xffffffff ? null : instance, front, both});
  return front;
}

// A fixed sequence for each view, so that parts do not matter.
function random(seed) {
  return () => {
    seed = seed + 0x6d2b79f5 | 0;
    let t = Math.imul(seed ^ seed >>> 15, 1 | seed);
    t = t + Math.imul(t ^ t >>> 7, 61 | t) ^ t;
    return ((t ^ t >>> 14) >>> 0) / 4294967296;
  };
}

function look(name, number) {
  const next = random(number + 1), seen = new Set();
  const see = front => { if (front.length) seen.add(front[0][0]); };
  const flight = number < VIEWS;
  for (let row = 0; row < SIDE; row++) for (let column = 0; column < SIDE; column++) {
    const i = number*EACH + row*SIDE + column;
    see(pick(name, 'picture', (column + 0.5) * WIDTH / SIDE, (row + 0.5) * HEIGHT / SIDE, flight && given(i)));
    pick(name, 'pointer', WIDTH/2 + column - SIDE/2 + 0.5, HEIGHT/2 + row - SIDE/2 + 0.5, flight && given(VIEWS*EACH + i));
  }
  // whole pixels, as a mouse reports them
  for (let i = 0; i < PIXELS; i++) see(pick(name, 'pixels', Math.floor(next() * WIDTH), Math.floor(next() * HEIGHT)));
  // corners and middles of edges of triangles seen so far
  const pool = [...seen];
  for (let i = 0, left = SEAMS; left && pool.length && i < 20*SEAMS; i++) {
    const t = 3 * pool[Math.floor(next() * pool.length)], k = Math.floor(next() * 3);
    const a = corner(t + k), b = corner(t + (k + 1) % 3);
    p.set(...(i % 2 ? a : a.map((c, j) => (c + b[j]) / 2))).project(view.camera);
    if (Math.abs(p.x) >= 1 || Math.abs(p.y) >= 1 || Math.abs(p.z) >= 1) continue;
    pick(name, 'seams', (p.x + 1) * WIDTH / 2, (1 - p.y) * HEIGHT / 2);
    left--;
  }
}

// A place on the line to the camera's target, beyond the first front there.
function past(beyond) {
  ray.setFromCamera(new T.Vector2(0, 0), view.camera);
  ray.near = 0;
  ray.far = Infinity;
  const [hit] = ray.intersectObjects(meshes, false);
  return ray.ray.at(hit.distance + beyond, new T.Vector3()).toArray();
}

const mine = number => number % parts === Number(part);
for (let v = 0; v < VIEWS; v++) {
  if (mine(v)) look('flight ' + v, v);
  for (const [, visit] of VISITS) {
    if (visit.flight === v) Object.assign(visit, {eye: past(visit.beyond), target: session.registry.camera.target});
  }
  for (let i = 0; i < LOOP / DELTA / VIEWS; i++) {
    const {eye, target} = session.registry.camera;
    step({delta: DELTA, eye, target});
  }
}
VISITS.forEach(([name, {eye, target}], i) => {
  if (!mine(VIEWS + i)) return;
  const {camera} = session.registry, moved = {...camera, eye, target: target ?? camera.target};
  session.registry.camera = moved;
  view.apply([moved]);
  look(name, VIEWS + i);
});

const bytes = Buffer.alloc(8 * rays.length);
rays.reduce((at, x) => bytes.writeDoubleLE(x, at), 0);
writeFileSync(output, bytes);
console.log(JSON.stringify({three: T.REVISION, triangles: count, apart, picks: picks.length,
  flight: VIEWS, visits: VISITS.map(([name]) => name), nodes: [...nodes.values()].map(({id, first, size}, i) =>
    [id, first, size, meshes[i].isInstancedMesh ? meshes[i].count : 0])}));
for (const p of picks) console.log(JSON.stringify(p));
session.dispose();
view.dispose();
