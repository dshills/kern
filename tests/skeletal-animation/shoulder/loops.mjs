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

// loops counts them. group welds the vertices of a shell. Every edge is taken
// in one direction, so that the triangles beside it agree on each crossing.
export function loops(a, b, vertices, group) {
  const faces = shell => shell.triangles.map(({v}, id) => {
    const g = v.map(i => group[i]), q = g.map(i => at(vertices, i));
    return {id, g, q, low: [0, 1, 2].map(k => Math.min(q[0][k], q[1][k], q[2][k])), high: [0, 1, 2].map(k => Math.max(q[0][k], q[1][k], q[2][k]))};
  });
  const pierced = (from, face, tag) => [[0, 1], [1, 2], [2, 0]].flatMap(([i, j]) => {
    if (from.g[i] > from.g[j]) [i, j] = [j, i];
    const p = from.q[i], q = from.q[j];
    if (side(...face.q, p) === side(...face.q, q)) return [];
    const turns = [[0, 1], [1, 2], [2, 0]].map(([m, n]) =>
      face.g[m] < face.g[n] ? side(p, q, face.q[m], face.q[n]) : !side(p, q, face.q[n], face.q[m]));
    return turns[0] === turns[1] && turns[1] === turns[2] ? [`${tag}${from.g[i]}-${from.g[j]}-${face.id}`] : [];
  });

  const parent = new Map(), degree = new Map();
  const find = k => { while (parent.get(k) !== k) k = parent.get(k); return k; };
  const others = faces(b);
  for (const x of faces(a)) for (const y of others) {
    if ([0, 1, 2].some(k => x.low[k] > y.high[k] || y.low[k] > x.high[k])) continue;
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
