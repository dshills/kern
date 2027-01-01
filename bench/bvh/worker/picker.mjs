// One instance of ../wasm/pick.kern with its storage, for whichever thread
// holds it. It uses nothing of Node, so a browser could load it too.
import {openLibrary} from '../../../examples/wasm64/host.mjs';

const pointers = n => Array(n).fill('usize');
const SIGNATURES = {
  city_node_bytes: [], city_triangle_bytes: [], city_answer_bytes: [],
  city_build: pointers(6), city_pick: [...pointers(6), 'u32', 'usize'],
};
const RESULTS = {city_node_bytes: 'u32', city_triangle_bytes: 'u32', city_answer_bytes: 'u32', city_build: 'i32', city_pick: 'u32'};
const RAY = 48, MISS = 0xffffffff;

export class Picker {
  #library; #count; #sizes; #nodes; #triangles; #ray; #answer; #used = 0;
  #rayIn; #ids; #floats; // views of the one ray and answer of pick

  // bytes is the module, count the number of triangles.
  constructor(bytes, count) {
    this.#library = openLibrary(bytes, SIGNATURES, 'wasm32', RESULTS);
    this.#count = count;
    this.#sizes = Object.fromEntries(['node', 'triangle', 'answer'].map(x => [x, this.#library.call(`city_${x}_bytes`)]));
    const {node, triangle, answer} = this.#sizes;
    // all three are multiples of 8, so every part stays aligned
    this.#nodes = this.#library.reserve((node + triangle) * count + RAY + answer);
    this.#triangles = this.#nodes + node * count;
    this.#ray = this.#triangles + triangle * count;
    this.#answer = this.#ray + RAY;
    this.#refresh();
  }

  // Growing memory detaches every view.
  #refresh() {
    const ray = this.#library.view(this.#ray, RAY, 8), answer = this.#library.view(this.#answer, this.#sizes.answer, 8);
    this.#rayIn = new Float64Array(ray.buffer, ray.byteOffset, 6);
    this.#ids = new Uint32Array(answer.buffer, answer.byteOffset, 2);
    this.#floats = new Float64Array(answer.buffer, answer.byteOffset + 8, 4);
  }

  // Copies the mesh into the module. Returns where build finds it.
  load(positions, indices) {
    const at = this.#library.reserve(positions.byteLength + indices.byteLength);
    this.#library.view(at, positions.byteLength, 8).set(new Uint8Array(positions.buffer, positions.byteOffset, positions.byteLength));
    this.#library.view(at + positions.byteLength, indices.byteLength).set(new Uint8Array(indices.buffer, indices.byteOffset, indices.byteLength));
    this.#refresh();
    return [at, positions.length / 3, at + positions.byteLength];
  }

  build(mesh) {
    this.#used = this.#library.call('city_build', ...mesh, this.#count, this.#nodes, this.#triangles);
    if (this.#used < 1) throw Error('the build failed');
  }

  // A copy of the tree in buffers of its own, which can be transferred. It
  // holds indices and no addresses, so it works at any place in any module.
  tree() {
    return {nodes: this.#library.view(this.#nodes, this.#sizes.node * this.#used).slice(),
      triangles: this.#library.view(this.#triangles, this.#sizes.triangle * this.#count).slice()};
  }

  // Takes the tree of another Picker of the same module and mesh.
  adopt({nodes, triangles}) {
    const used = nodes.length / this.#sizes.node;
    if (!Number.isInteger(used) || used < 1 || used > this.#count || triangles.length !== this.#sizes.triangle * this.#count)
      throw Error('not a tree of this mesh');
    this.#library.view(this.#nodes, nodes.length).set(nodes);
    this.#library.view(this.#triangles, triangles.length).set(triangles);
    this.#used = used;
  }

  // ray is six numbers. Returns null for a miss.
  pick(ray, fronts) {
    this.#rayIn.set(ray);
    this.#library.call('city_pick', this.#nodes, this.#used, this.#triangles, this.#count, this.#ray, 1, fronts, this.#answer);
    if (this.#ids[0] === MISS) return null;
    const [t, a, b, c] = this.#floats;
    return {triangle: this.#ids[0], front: this.#ids[1], t, a, b, c};
  }

  // The answers to all rays as the module writes them, both sides then fronts.
  pickAll(rays) {
    const n = rays.length / 6, size = this.#sizes.answer * n;
    const at = this.#library.reserve(rays.byteLength + 2 * size), answers = at + rays.byteLength;
    this.#refresh();
    this.#library.view(at, rays.byteLength, 8).set(new Uint8Array(rays.buffer, rays.byteOffset, rays.byteLength));
    for (const fronts of [0, 1])
      this.#library.call('city_pick', this.#nodes, this.#used, this.#triangles, this.#count, at, n, fronts, answers + fronts * size);
    return this.#library.view(answers, 2 * size).slice();
  }
}

// An answer of pick as the 40 bytes the module writes.
export function encode(answer) {
  const bytes = new DataView(new ArrayBuffer(40));
  bytes.setUint32(0, answer ? answer.triangle : MISS, true);
  if (answer) {
    bytes.setUint32(4, answer.front, true);
    ['t', 'a', 'b', 'c'].forEach((k, i) => bytes.setFloat64(8 + 8 * i, answer[k], true));
  }
  return new Uint8Array(bytes.buffer);
}
