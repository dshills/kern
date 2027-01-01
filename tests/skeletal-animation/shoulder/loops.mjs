// The closed curves along which two closed shells cross.
//
// Two balls that overlap in one ball join without a hole. Their surfaces then
// cross in one loop. No loop means that they came apart, or that one
// swallowed the other, and more than one that they also meet somewhere else,
// which can leave a hole between them.
import {at} from '../attachments/solid.mjs';

const sub = (a, b) => [a[0]-b[0], a[1]-b[1], a[2]-b[2]];
const side = (a, b, c, d) => {
  const [u, v, w] = [sub(b, a), sub(c, a), sub(d, a)];
  return w[0]*(u[1]*v[2]-u[2]*v[1]) + w[1]*(u[2]*v[0]-u[0]*v[2]) + w[2]*(u[0]*v[1]-u[1]*v[0]) > 0;
};

// pierced names the edges of one triangle that pass through the other.
const pierced = (from, face, tag) => [[0, 1], [1, 2], [2, 0]].flatMap(([i, j]) => {
  if (from.g[i] > from.g[j]) [i, j] = [j, i];
  const p = from.q[i], q = from.q[j];
  if (side(...face.q, p) === side(...face.q, q)) return [];
  const turns = [[0, 1], [1, 2], [2, 0]].map(([m, n]) =>
    face.g[m] < face.g[n] ? side(p, q, face.q[m], face.q[n]) : !side(p, q, face.q[n], face.q[m]));
  return turns[0] === turns[1] && turns[1] === turns[2] ? [`${tag}${from.g[i]}-${from.g[j]}-${face.id}`] : [];
});

// loops counts them. group welds the vertices of a shell. Every edge is taken
// in one direction, so that the triangles beside it agree on each crossing.
export function loops(a, b, vertices, group) {
  const bounds = shell => {
    let lx = Infinity, ly = Infinity, lz = Infinity, hx = -Infinity, hy = -Infinity, hz = -Infinity;
    for (const i of shell.vertices) {
      const k = group[i] * 6, x = vertices[k], y = vertices[k + 1], z = vertices[k + 2];
      if (x < lx) lx = x; if (x > hx) hx = x;
      if (y < ly) ly = y; if (y > hy) hy = y;
      if (z < lz) lz = z; if (z > hz) hz = z;
    }
    return {lx, ly, lz, hx, hy, hz};
  };
  const ba = bounds(a), bb = bounds(b);
  if (ba.lx > bb.hx || bb.lx > ba.hx || ba.ly > bb.hy || bb.ly > ba.hy || ba.lz > bb.hz || bb.lz > ba.hz) return 0;

  const faces = (shell, clip) => {
    const out = [];
    for (let id = 0; id < shell.triangles.length; id++) {
      const {v} = shell.triangles[id];
      const g0 = group[v[0]], g1 = group[v[1]], g2 = group[v[2]];
      const q0 = at(vertices, g0), q1 = at(vertices, g1), q2 = at(vertices, g2);
      const lx = Math.min(q0[0], q1[0], q2[0]), hx = Math.max(q0[0], q1[0], q2[0]);
      if (lx > clip.hx || clip.lx > hx) continue;
      const ly = Math.min(q0[1], q1[1], q2[1]), hy = Math.max(q0[1], q1[1], q2[1]);
      if (ly > clip.hy || clip.ly > hy) continue;
      const lz = Math.min(q0[2], q1[2], q2[2]), hz = Math.max(q0[2], q1[2], q2[2]);
      if (lz > clip.hz || clip.lz > hz) continue;
      out.push({id, g: [g0, g1, g2], q: [q0, q1, q2], lx, ly, lz, hx, hy, hz});
    }
    return out;
  };

  const parent = new Map(), degree = new Map();
  const find = k => { while (parent.get(k) !== k) k = parent.get(k); return k; };
  const xs = faces(a, bb), ys = faces(b, ba);
  for (const x of xs) for (const y of ys) {
    if (x.lx > y.hx || y.lx > x.hx || x.ly > y.hy || y.ly > x.hy || x.lz > y.hz || y.lz > x.hz) continue;
    const ends = [...pierced(x, y, 'a'), ...pierced(y, x, 'b')];
    if (!ends.length) continue;
    if (ends.length !== 2) throw Error(`two triangles cross at ${ends.length} points`);
    for (const k of ends) {
      if (!parent.has(k)) parent.set(k, k);
      degree.set(k, (degree.get(k) ?? 0) + 1);
    }
    parent.set(find(ends[0]), find(ends[1]));
  }
  // An open curve would mean an open shell, or a vertex exactly on a face.
  for (const [k, n] of degree) if (n !== 2) throw Error(`the curve is open at ${k}`);
  return [...parent].filter(([k, p]) => k === p).length;
}

// selfCrossings counts the pairs of triangles that pass through each other.
// Triangles that share a welded vertex meet there and are not compared.
export function selfCrossings(triangles, vertices, group) {
  const faces = triangles.map(({v}, id) => {
    const g = v.map(i => group[i]), q = g.map(i => at(vertices, i));
    const reach = f => [0, 1, 2].map(k => f(q[0][k], q[1][k], q[2][k]));
    return {id, g, q, low: reach(Math.min), high: reach(Math.max)};
  });
  let n = 0;
  for (const [i, a] of faces.entries()) for (const b of faces.slice(i + 1)) {
    if ([0, 1, 2].some(k => a.low[k] > b.high[k] || b.low[k] > a.high[k]) || a.g.some(k => b.g.includes(k))) continue;
    if (pierced(a, b, 'a').length || pierced(b, a, 'b').length) n++;
  }
  return n;
}
