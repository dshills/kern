// The depth of the nearest front of one node along a ray, by testing all of
// its triangles. It decides whether two objects that were picked in the same
// place coincide there, and shares no code with the tree or with Three.js.
const sub = (a, b) => [a[0] - b[0], a[1] - b[1], a[2] - b[2]];
const dot = (a, b) => a[0]*b[0] + a[1]*b[1] + a[2]*b[2];
const cross = (a, b) => [a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]];
const EDGE = 1e-9; // how far outside a triangle still counts

// mesh has positions, indices, and from and ids as collect.mjs makes them.
// Returns Infinity if the ray meets no front of the node.
export function depth({positions, indices, from, ids}, id, ray) {
  const origin = ray.slice(0, 3), direction = ray.slice(3), corner = i => [...positions.subarray(3 * i, 3 * i + 3)];
  let nearest = Infinity;
  for (let part = 0; part < from.length; part++) {
    if (ids[part] !== id) continue;
    const end = part + 1 < from.length ? from[part + 1] : indices.length / 3;
    for (let t = from[part]; t < end; t++) {
      const a = corner(indices[3*t]), ab = sub(corner(indices[3*t + 1]), a), ac = sub(corner(indices[3*t + 2]), a);
      const p = cross(direction, ac), volume = dot(ab, p);
      if (!(volume > 0)) continue; // a back, or edge on
      const s = sub(origin, a), u = dot(s, p) / volume, q = cross(s, ab), v = dot(direction, q) / volume, at = dot(ac, q) / volume;
      if (u >= -EDGE && v >= -EDGE && u + v <= 1 + EDGE && at > 0) nearest = Math.min(nearest, at);
    }
  }
  return nearest;
}
