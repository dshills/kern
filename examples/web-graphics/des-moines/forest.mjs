// Host side of forest/main.kern. One Wasm instance holds the trees and
// a separate output per camera, so a nested reflection pass cannot
// overwrite matrices the main pass has yet to upload.
import {openLibrary} from '../../wasm64/host.mjs';

const args = {
  forest_bytes: [],
  forest_plant: ['usize', 'usize', 'u32', 'usize', 'u32'],
  forest_cull: ['usize', 'usize', 'u32', 'usize', 'u32', 'usize', 'u32', 'usize'],
};
const results = {forest_bytes: 'u32', forest_plant: 'i32', forest_cull: 'i32'};

// Each kind is {bounds: [minimum, maximum], batches: [matrices]}, where
// bounds are six local coordinates and batches are 4 x 4 Float32Arrays.
export function openForest(bytes, kinds, cameras) {
  const sizes = kinds.map(({batches}) => batches.reduce((n, m) => n + m.length / 16, 0));
  const count = sizes.reduce((a, b) => a + b, 0);
  const library = openLibrary(new WebAssembly.Module(bytes), args, 'wasm32', results);
  const align = (n) => Math.ceil(n / 16) * 16;
  const poseBytes = count * 64;
  const header = align(kinds.length * 32);
  const state = align(library.call('forest_bytes'));
  const slot = align(128 + 16 + kinds.length * 4) + poseBytes;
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
    floats(table + k * 32, 6).set(bounds);
    words(table + k * 32 + 24, 1)[0] = sizes[k];
    for (const matrices of batches) {
      input.set(matrices, tree * 16);
      // Affine matrices leave this row free. See Pose in forest/main.kern.
      for (let i = 0; i < matrices.length / 16; i++) input[(tree + i) * 16 + 3] = i;
      tree += matrices.length / 16;
    }
  });
  const nodes = library.call('forest_plant', base, poseAt(slots[0]), count, table, kinds.length);
  if (nodes < 0) throw Error('Invalid forest');
  const firsts = kinds.map((_, k) => words(table + k * 32 + 28, 1)[0]);

  return {
    count,
    nodes,
    cameras: slots.map((at) => {
      const clip = new Float64Array(library.view(at, 128, 8).buffer, at, 16);
      const summary = words(at + 128, 4);
      const counts = words(at + 144, kinds.length);
      return {
        counts,
        // Views of the output region of each kind, valid after a query.
        poses: firsts.map((first, k) => floats(poseAt(at) + first * 64, sizes[k] * 16)),
        query(matrix, webgpu) {
          clip.set(matrix);
          const n = library.call('forest_cull', base, at, webgpu ? 1 : 0, poseAt(at), count,
            at + 144, kinds.length, at + 128);
          if (n < 0) throw Error('Forest query failed');
          return {count: summary[0], groups: summary[1], objects: summary[2], fallback: summary[3]};
        },
      };
    }),
  };
}
