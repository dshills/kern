// Only the caller supplies Three.js, the checked library and the empty geometry.
// In particular the returned adapter never owns the enclosing scene or renderer.
export const knotSignatures = {
  mesh_bytes: [],
  knot_mesh: ['usize', 'usize', 'i32', 'f32'],
};

export const rings = 384, sides = 32;
const count = rings * sides;
const size = count * 6 * 4;

function grid() {
  const indices = new Uint16Array(6 * count);
  let at = 0;
  for (let i = 0; i < rings; i++) {
    for (let j = 0; j < sides; j++) {
      const a = i * sides, b = ((i + 1) % rings) * sides, k = (j + 1) % sides;
      indices.set([a+j, b+j, b+k, a+j, b+k, a+k], at);
      at += 6;
    }
  }
  return indices;
}

export function attachKnot(THREE, library, geometry) {
  if (geometry.index || Object.keys(geometry.attributes).length)
    throw Error('Expected an empty BufferGeometry');
  const bytes = library.call('mesh_bytes');
  if (Number(bytes) !== size) throw Error('Unexpected knot layout');
  const ptr = library.reserve(size);
  const data = new THREE.InterleavedBuffer(new Float32Array(count * 6), 6);
  // Three's common renderer uploads DynamicDrawUsage attributes on every
  // frame. Use versioned needsUpdate below so an orbit leaves vertices alone.
  let previous;
  const stats = {calls: 1, meshCalls: 0, copiedBytes: 0, vertexUpdates: 0, indexUpdates: 0};

  return {
    get stats() { return {...stats}; },
    update(q, radius) {
      if (!library) throw Error('Disposed knot');
      if (![3, 5, 7].includes(q) || !Number.isFinite(radius) || radius < .04 || radius > .24)
        throw RangeError('Invalid winding or radius');
      if (previous?.q === q && previous.radius === radius) return previous;
      stats.calls++;
      stats.meshCalls++;
      if (library.call('knot_mesh', ptr, bytes, q, radius) !== count)
        throw Error('Kern rejected mesh');
      const view = library.view(ptr, size, 4);
      data.array.set(new Float32Array(view.buffer, view.byteOffset, count * 6));
      stats.copiedBytes += size;
      if (!previous) {
        geometry.setIndex(new THREE.BufferAttribute(grid(), 1));
        geometry.setAttribute('position', new THREE.InterleavedBufferAttribute(data, 3, 0));
        geometry.setAttribute('normal', new THREE.InterleavedBufferAttribute(data, 3, 3));
        stats.indexUpdates++;
      }
      data.needsUpdate = true;
      stats.vertexUpdates++;
      geometry.computeBoundingBox();
      geometry.computeBoundingSphere();
      previous = Object.freeze({q, radius, vertices: count, triangles: count * 2,
        bounds: geometry.boundingBox.clone()});
      return previous;
    },
    // Geometry storage remains valid after the producer has gone away.
    dispose() { library = null; },
  };
}
