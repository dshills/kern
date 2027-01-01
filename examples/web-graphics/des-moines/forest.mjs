// Host side of forest/main.kern. One Wasm instance holds the trees and
// a separate output per camera, so a nested reflection pass cannot
// overwrite matrices the main pass has yet to upload.
import {openLibrary} from '../../wasm64/host.mjs';

const args = {
  forest_bytes: [],
  forest_plant: ['usize', 'usize', 'u32', 'usize', 'u32'],
  forest_cull: ['usize', 'usize', 'u32', 'usize', 'u32', 'usize', 'u32', 'usize', 'usize', 'u32', 'u32'],
};
const results = {forest_bytes: 'u32', forest_plant: 'i32', forest_cull: 'i32'};

// Each kind is {bounds: [minimum, maximum], batches: [matrices], level,
// variant}, where bounds are six local coordinates and batches are 4 x 4
// Float32Arrays. Level 0 is the finest mesh of a variant. With lod on, a
// tree may use any mesh of its variant that is no finer than its own.
export function openForest(bytes, kinds, cameras, lod = false) {
  const sizes = kinds.map(({batches}) => batches.reduce((n, m) => n + m.length / 16, 0));
  const count = sizes.reduce((a, b) => a + b, 0);
  const library = openLibrary(new WebAssembly.Module(bytes), args, 'wasm32', results);
  const coarser = kinds.map(({level, variant}, k) => {
    if (!lod) return k;
    const next = kinds.findIndex((o) => o.variant === variant && o.level === level + 1);
    return next < 0 ? k : next;
  });
  // Each kind has room for its own trees and all those that can coarsen to it.
  const room = kinds.map(() => 0);
  sizes.forEach((n, k) => {
    room[k] += n;
    for (; coarser[k] !== k; room[k] += n) k = coarser[k];
  });
  const most = room.reduce((a, b) => a + b, 0);
  const align = (n) => Math.ceil(n / 16) * 16;
  const poseBytes = most * 64;
  const header = align(kinds.length * 40);
  const state = align(library.call('forest_bytes'));
  // Camera, statistics, counts, one std/lod track per tree, then poses.
  const tracks = align(272 + 16 + kinds.length * 4);
  const slot = tracks + align(count * 12) + poseBytes;
  // The input matrices are only read once. The first camera reuses them.
  const base = library.reserve(state + header + cameras * slot);
  const floats = (at, n) => new Float32Array(library.view(at, n * 4, 4).buffer, at, n);
  const words = (at, n) => new Uint32Array(library.view(at, n * 4, 4).buffer, at, n);
  const table = base + state;
  const slots = Array.from({length: cameras}, (_, i) => table + header + i * slot);
  const poseAt = (at) => at + slot - poseBytes;

  const input = floats(poseAt(slots[0]), count * 16);
  let tree = 0;
  kinds.forEach(({bounds, batches}, k) => {
    floats(table + k * 40, 6).set(bounds);
    words(table + k * 40 + 24, 4).set([sizes[k], 0, kinds[k].level, coarser[k]]);
    for (const matrices of batches) {
      input.set(matrices, tree * 16);
      // Affine matrices leave this row free. See Pose in forest/main.kern.
      for (let i = 0; i < matrices.length / 16; i++) input[(tree + i) * 16 + 3] = i;
      tree += matrices.length / 16;
    }
  });
  const nodes = library.call('forest_plant', base, poseAt(slots[0]), count, table, kinds.length);
  if (nodes < 0) throw Error('Invalid forest');
  const firsts = kinds.map((_, k) => words(table + k * 40 + 28, 1)[0]);

  return {
    count,
    nodes,
    cameras: slots.map((at) => {
      const camera = new Float64Array(library.view(at, 272, 8).buffer, at, 34);
      const summary = words(at + 272, 4);
      const counts = words(at + 288, kinds.length);
      let frame = 0;
      return {
        counts,
        // Views of the output region of each kind, valid after a query.
        poses: firsts.map((first, k) => floats(poseAt(at) + first * 64, room[k] * 16)),
        // Forget the levels in use, so that the next query depends on its
        // camera alone. Call this when the view jumps.
        cut() {
          frame++;
        },
        // Takes the matrices of a Three.js camera in column-major order. Near
        // is its distance before any oblique clipping.
        query({clip, view, projection, near}, webgpu, adaptive = true) {
          camera.set(clip);
          camera.set(view, 16);
          camera[32] = projection[5];
          camera[33] = near;
          // Orthographic shadow cameras always retain the authored detail.
          if (lod && adaptive) frame++;
          const n = library.call('forest_cull', base, at, webgpu ? 1 : 0, poseAt(at), most,
            at + 288, kinds.length, at + 272, at + tracks, count, lod && adaptive ? frame : 0);
          if (n < 0) throw Error('Forest query failed');
          const levels = [0, 0, 0];
          kinds.forEach(({level}, k) => (levels[level] += counts[k]));
          return {
            count: summary[0],
            groups: summary[1],
            objects: summary[2],
            fallback: summary[3],
            levels,
          };
        },
      };
    }),
  };
}
