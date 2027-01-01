// Small scenes in front of a camera at the origin that looks along -Z, with
// the near plane, far plane and field of view of City Block Study. What each
// picker must answer was worked out by hand, not copied from a run.
//
// Every scene is a frame of the scene protocol, so the host's own decoder
// checks it. Meshes are numbered from 1, in order.

export const LENS = {fov: Math.fround(0.66), near: 0.5, far: 140};
const WIDE = {aspect: 1.6, zoom: 1}, AHEAD = {eye: [0, 0, 0], target: [0, 0, -1]};

// A frame of the protocol: a camera and meshes of {vertices, indices} and,
// for a batch, {matrices}. vertices has 3 numbers each.
export function frame(meshes, {eye, target} = AHEAD, {fov, near, far} = LENS) {
  const records = [];
  const add = (op, id, ...fields) => records.push({op, id, fields}), u = n => ({u: n});
  add(9, 1000, ...eye, ...target, fov, near, far);
  add(3, 1001, 1, 1, 1, 1, 0);
  meshes.forEach(({vertices, indices, matrices}, i) => {
    const points = [];
    for (let k = 0; k < vertices.length; k += 3) points.push(...vertices.slice(k, k + 3), 0, 0, 1); // the normal is not used
    add(2, 2000 + i, u(vertices.length / 3), u(indices.length), ...points, ...indices.map(u));
    add(matrices ? 5 : 4, i + 1, u(0), u(2000 + i), u(1001), ...(matrices ? [u(matrices.length), ...matrices.flat()] : []));
  });
  const size = 16 + records.reduce((n, r) => n + 16 + 4*r.fields.length, 0);
  const view = new DataView(new ArrayBuffer(size));
  let at = 0;
  const word = n => { view.setUint32(at, n, true); at += 4; };
  [0x4e43534b, 1, size, records.length].forEach(word);
  for (const {op, id, fields} of records) {
    [op, 16 + 4*fields.length, id, 0].forEach(word);
    for (const f of fields) if (typeof f === 'number') { view.setFloat32(at, f, true); at += 4; } else word(f.u);
  }
  return new Uint8Array(view.buffer);
}

// A square that faces the camera, or away from it. Its depth grows by tilt
// for each unit to the right.
export function square(depth, {half = 1.5 * Math.abs(depth), x = 0, back = false, tilt = 0} = {}) {
  const corner = (sx, sy) => [x + sx*half, sy*half, -(depth + tilt*sx*half)];
  return {vertices: [corner(-1, -1), corner(1, -1), corner(1, 1), corner(-1, 1)].flat(),
    indices: back ? [0, 2, 1, 0, 3, 2] : [0, 1, 2, 0, 2, 3]};
}

// A closed box around the axis, with its faces outward.
function box(near, far, half) {
  const vertices = [];
  for (let i = 0; i < 8; i++) vertices.push(i & 1 ? half : -half, i & 2 ? half : -half, i & 4 ? -near : -far);
  const faces = [[4, 5, 7, 6], [1, 0, 2, 3], [5, 1, 3, 7], [0, 4, 6, 2], [6, 7, 3, 2], [0, 1, 5, 4]];
  return {vertices, indices: faces.flatMap(([a, b, c, d]) => [a, b, c, a, c, d])};
}

const moved = z => [1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, z, 1];
export const MIRRORED = frame([{...square(1), matrices: [[-1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1]]}]);

// The answers are mesh numbers, 0 for nothing. see is right: it is for the
// host, clip_pick and the moved origin. The others are for
//
//     forward   city_pick from the eye, fronts only
//     dropped   the same, its answer dropped if outside the planes
//     radial    near and far taken for distances from the eye, not depths
//     both      as the moved origin, but backs count
//
// and are see where left out.
const some = [0.1, 0.05], corner = [0.98, 0.96], building = square(10);
export const CASES = [
  {name: 'before the near plane, a building behind', meshes: [square(0.3), building], see: 2, forward: 1, dropped: 0},
  {name: 'before the near plane, nothing behind', meshes: [square(0.3)], see: 0, forward: 1},
  {name: 'past the far plane', meshes: [square(150)], see: 0, forward: 1},
  {name: 'behind the eye', meshes: [square(-5, {back: true})], see: 0},
  // in this corner, distance is 1.18 times depth
  {name: 'corner: depth 0.45, distance 0.53', at: corner, meshes: [square(0.45), building], see: 2, forward: 1, dropped: 0, radial: 1},
  {name: 'corner: depth 130, distance 154', at: corner, meshes: [square(130)], see: 1, radial: 0},
  {name: 'a wall through the near plane, where it is cut', at: [-0.5, 0.05], meshes: [square(0.5, {half: 0.45, tilt: 1}), building],
    see: 2, forward: 1, dropped: 0},
  {name: 'the same wall, where it is left', at: [0.5, 0.05], meshes: [square(0.5, {half: 0.45, tilt: 1}), building], see: 1},
  {name: 'on the near plane', at: [0, 0.05], meshes: [square(0.5), building], see: 1, edge: true},
  {name: 'on the far plane', at: [0, 0.05], meshes: [square(140)], see: 1, edge: true},
  {name: 'a back, a building behind', meshes: [square(5, {back: true}), building], see: 2, both: 1},
  {name: 'a back, nothing behind', meshes: [square(5, {back: true})], see: 0, both: 1},
  {name: 'a back, and a front past the far plane', meshes: [square(5, {back: true}), square(150)], see: 0, forward: 2, both: 1},
  {name: 'inside a building', meshes: [box(-3, 3, 3), building], see: 2, both: 1},
  {name: 'against a wall: its front cut, its inside a back', meshes: [box(0.3, 4, 3), building], see: 2, forward: 1, dropped: 0, both: 1},
  {name: 'two of a batch, the first cut', meshes: [{...square(1, {half: 20}), matrices: [moved(0.7), moved(-9)]}], see: 1, instance: 1,
    forward: 1, forwardInstance: 0, dropped: 0},
  {name: 'a portrait canvas, which zooms out', lens: {aspect: 0.5, zoom: 0.5}, at: [0.9, 0.02], meshes: [square(10, {half: 0.2, x: 3.085})], see: 1},
].map(c => ({at: some, lens: WIDE, ...c}));
