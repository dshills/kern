// The mesh that ../block/extract.mjs writes, from the records of the demo's
// first frame, in the form that a worker can be given: world space, each
// instance on its own. It also keeps which node and instance a triangle is of.
// A demo with groups or models would need more than this.
const ROOT_MESH = 4, INSTANCES = 5, GEOMETRY = 2, NO_INSTANCE = 0xffffffff;
const REFUSED = new Set([1, 6, 10, 11, 12]); // groups, transforms, models, removals, new matrices

export function collect(records) {
  const geometries = new Map(), nodes = [];
  let corners = 0, entries = 0, parts = 0;
  for (const r of records) {
    if (REFUSED.has(r.op) || r.parent) throw Error(`record ${r.op} of ID ${r.id} is not supported`);
    if (r.op === GEOMETRY) geometries.set(r.id, r);
    if (r.op !== ROOT_MESH && r.op !== INSTANCES) continue;
    const geometry = geometries.get(r.geometry), {vertices, indices, stride} = geometry, n = r.op === INSTANCES ? r.matrices.length / 16 : 1;
    nodes.push({r, geometry, n});
    corners += n * vertices.length / stride;
    entries += n * indices.length;
    parts += n;
  }
  const positions = new Float64Array(3 * corners), indices = new Uint32Array(entries);
  const from = new Uint32Array(parts), ids = new Uint32Array(parts), instances = new Uint32Array(parts);
  let at = 0, entry = 0, part = 0;
  for (const {r, geometry: {vertices, indices: list, stride}, n} of nodes) for (let i = 0; i < n; i++) {
    from[part] = entry / 3;
    ids[part] = r.id;
    instances[part++] = r.op === INSTANCES ? i : NO_INSTANCE;
    const first = at / 3;
    if (r.op === INSTANCES) {
      const [a, b, c, , d, e, f, , g, h, j, , k, l, m] = r.matrices.subarray(16 * i, 16 * i + 16);
      for (let v = 0; v < vertices.length; v += stride) {
        const x = vertices[v], y = vertices[v + 1], z = vertices[v + 2];
        positions[at++] = a*x + d*y + g*z + k;
        positions[at++] = b*x + e*y + h*z + l;
        positions[at++] = c*x + f*y + j*z + m;
      }
    } else for (let v = 0; v < vertices.length; v += stride) {
      positions[at++] = vertices[v];
      positions[at++] = vertices[v + 1];
      positions[at++] = vertices[v + 2];
    }
    for (let v = 0; v < list.length; v++) indices[entry++] = first + list[v];
  }
  return {positions, indices, triangles: entries / 3, from, ids, instances};
}

// What the demo's pick says of an answer of the tree.
export function owner({from, ids, instances}, hit) {
  if (!hit) return {id: 0, instance: NO_INSTANCE};
  let low = 0, high = from.length;
  while (high - low > 1) { const middle = (low + high) >> 1; if (from[middle] <= hit.triangle) low = middle; else high = middle; }
  return {id: ids[low], instance: instances[low]};
}
