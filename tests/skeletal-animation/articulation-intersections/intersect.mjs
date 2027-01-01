// Exact triangle-triangle intersection and mesh diagnostics for f32 vertex buffers.
//
// Coordinates are read as IEEE-754 float32 and scaled by 2^149 into exact
// BigInt integers, eliminating floating-point rounding and epsilon tuning in
// orientation and intersection predicates.

const f32Buf = new ArrayBuffer(4);
const f32View = new Float32Array(f32Buf);
const u32View = new Uint32Array(f32Buf);

// Converts any finite float32 value x to the exact integer x * 2^149.
export function f32ToExact(x) {
  if (!Number.isFinite(x)) throw Error(`Non-finite coordinate: ${x}`);
  f32View[0] = x;
  const u = u32View[0];
  const exp = (u >>> 23) & 0xff;
  const frac = u & 0x7fffff;
  if (exp === 255) throw Error(`Non-finite float32 coordinate: ${x}`);
  if (exp === 0 && frac === 0) return 0n;
  const sign = (u >>> 31) ? -1n : 1n;
  if (exp === 0) return sign * BigInt(frac);
  return sign * (BigInt(0x800000 | frac) << BigInt(exp - 1));
}

const sub3 = (a, b) => [a[0] - b[0], a[1] - b[1], a[2] - b[2]];
const cross3 = (u, v) => [
  u[1] * v[2] - u[2] * v[1],
  u[2] * v[0] - u[0] * v[2],
  u[0] * v[1] - u[1] * v[0],
];
const dot3 = (u, v) => u[0] * v[0] + u[1] * v[1] + u[2] * v[2];
const sgn = x => (x > 0n ? 1 : x < 0n ? -1 : 0);
const isZero3 = v => v[0] === 0n && v[1] === 0n && v[2] === 0n;
const absBig = x => (x < 0n ? -x : x);

function orient2d(ax, ay, bx, by, cx, cy) {
  return sgn((bx - ax) * (cy - ay) - (by - ay) * (cx - ax));
}

function cmpRat(a, b) {
  const diff = a[0] * b[1] - b[0] * a[1];
  return diff < 0n ? -1 : diff > 0n ? 1 : 0;
}

function coplanarClassify(t1, t2, n1) {
  const ax = absBig(n1[0]), ay = absBig(n1[1]), az = absBig(n1[2]);
  let u = 0, v = 1;
  if (ax >= ay && ax >= az) { u = 1; v = 2; }
  else if (ay >= ax && ay >= az) { u = 2; v = 0; }
  const proj = tri => {
    const p = tri.map(q => [q[u], q[v]]);
    if (orient2d(p[0][0], p[0][1], p[1][0], p[1][1], p[2][0], p[2][1]) < 0) {
      [p[1], p[2]] = [p[2], p[1]];
    }
    return p;
  };
  const p1 = proj(t1), p2 = proj(t2);
  let weaklySeparated = false;
  for (const [A, B] of [[p1, p2], [p2, p1]]) {
    for (let i = 0; i < 3; i++) {
      const a = A[i], b = A[(i + 1) % 3];
      const o0 = orient2d(a[0], a[1], b[0], b[1], B[0][0], B[0][1]);
      const o1 = orient2d(a[0], a[1], b[0], b[1], B[1][0], B[1][1]);
      const o2 = orient2d(a[0], a[1], b[0], b[1], B[2][0], B[2][1]);
      if (o0 < 0 && o1 < 0 && o2 < 0) return 'disjoint';
      if (o0 <= 0 && o1 <= 0 && o2 <= 0) weaklySeparated = true;
    }
  }
  return weaklySeparated ? 'coplanar_boundary' : 'coplanar_interior';
}

function planeInterval(tri, d, axis) {
  const pts = [];
  for (let i = 0; i < 3; i++) {
    if (d[i] === 0n) pts.push([tri[i][axis], 1n]);
    const j = (i + 1) % 3;
    if ((d[i] > 0n && d[j] < 0n) || (d[i] < 0n && d[j] > 0n)) {
      let num = d[i] * tri[j][axis] - d[j] * tri[i][axis];
      let den = d[i] - d[j];
      if (den < 0n) { num = -num; den = -den; }
      pts.push([num, den]);
    }
  }
  let lo = pts[0], hi = pts[0];
  for (let i = 1; i < pts.length; i++) {
    if (cmpRat(pts[i], lo) < 0) lo = pts[i];
    if (cmpRat(pts[i], hi) > 0) hi = pts[i];
  }
  return [lo, hi];
}

export function makeExactTriangle(p0, p1, p2) {
  const p = [p0, p1, p2].map(v => [f32ToExact(v[0]), f32ToExact(v[1]), f32ToExact(v[2])]);
  const n = cross3(sub3(p[1], p[0]), sub3(p[2], p[0]));
  return {p, n, degenerate: isZero3(n)};
}

// Classifies the exact set-theoretic intersection of two non-degenerate 3D
// triangles whose vertices are exact scaled BigInt triples.
export function classifyTrianglePair(f1, f2) {
  if (f1.degenerate || f2.degenerate) return 'degenerate';
  const d2 = f2.p.map(q => dot3(f1.n, sub3(q, f1.p[0])));
  const s2 = d2.map(sgn);
  if ((s2[0] > 0 && s2[1] > 0 && s2[2] > 0) || (s2[0] < 0 && s2[1] < 0 && s2[2] < 0)) return 'disjoint';
  if (s2[0] === 0 && s2[1] === 0 && s2[2] === 0) return coplanarClassify(f1.p, f2.p, f1.n);

  const d1 = f1.p.map(q => dot3(f2.n, sub3(q, f2.p[0])));
  const s1 = d1.map(sgn);
  if ((s1[0] > 0 && s1[1] > 0 && s1[2] > 0) || (s1[0] < 0 && s1[1] < 0 && s1[2] < 0)) return 'disjoint';

  const dir = cross3(f1.n, f2.n);
  const ax = absBig(dir[0]), ay = absBig(dir[1]), az = absBig(dir[2]);
  const axis = ax >= ay && ax >= az ? 0 : ay >= az ? 1 : 2;
  const [lo1, hi1] = planeInterval(f1.p, d1, axis);
  const [lo2, hi2] = planeInterval(f2.p, d2, axis);
  const lo = cmpRat(lo1, lo2) >= 0 ? lo1 : lo2;
  const hi = cmpRat(hi1, hi2) <= 0 ? hi1 : hi2;
  const cmp = cmpRat(lo, hi);
  if (cmp > 0) return 'disjoint';
  const span1 = s1.includes(1) && s1.includes(-1);
  const span2 = s2.includes(1) && s2.includes(-1);
  if (cmp < 0 && span1 && span2) return 'transverse_interior';
  return cmp < 0 ? 'boundary_segment' : 'boundary_point';
}

// Checks whether the segment (p, q) strictly crosses the plane of triangle
// (a, b, c) and pierces its open interior or boundary.
function edgePiercesTriangle(p, q, tri) {
  const dp = sgn(dot3(tri.n, sub3(p, tri.p[0])));
  const dq = sgn(dot3(tri.n, sub3(q, tri.p[0])));
  if (dp === 0 || dq === 0 || dp === dq) return null;
  const pq = sub3(q, p);
  const signs = [0, 1, 2].map(i =>
    sgn(dot3(pq, cross3(sub3(tri.p[i], p), sub3(tri.p[(i + 1) % 3], p)))));
  const allPos = signs.every(s => s >= 0) && signs.some(s => s > 0);
  const allNeg = signs.every(s => s <= 0) && signs.some(s => s < 0);
  if (!allPos && !allNeg) return null;
  return signs.includes(0) ? 'boundary' : 'interior';
}

// Groups vertex indices that share exact (x, y, z) coordinates in a stride-6
// [x, y, z, nx, ny, nz] vertex buffer (e.g. duplicated hard-normal end rims).
export function weldByPosition(vertices) {
  const count = vertices.length / 6;
  const group = new Int32Array(count);
  const byPos = new Map();
  for (let i = 0; i < count; i++) {
    const k = i * 6;
    const key = `${vertices[k]},${vertices[k + 1]},${vertices[k + 2]}`;
    let rep = byPos.get(key);
    if (rep === undefined) {
      rep = i;
      byPos.set(key, rep);
    }
    group[i] = rep;
  }
  return {group, uniqueCount: byPos.size};
}

export function identityGroup(vertexCount) {
  const group = new Int32Array(vertexCount);
  for (let i = 0; i < vertexCount; i++) group[i] = i;
  return group;
}

// Euclidean distance helpers (f64) for non-intersecting clearance reporting.
const fsub = (a, b) => [a[0] - b[0], a[1] - b[1], a[2] - b[2]];
const fdot = (a, b) => a[0] * b[0] + a[1] * b[1] + a[2] * b[2];
const fcross = (a, b) => [
  a[1] * b[2] - a[2] * b[1],
  a[2] * b[0] - a[0] * b[2],
  a[0] * b[1] - a[1] * b[0],
];
const fdist2 = (a, b) => {
  const dx = a[0] - b[0], dy = a[1] - b[1], dz = a[2] - b[2];
  return dx * dx + dy * dy + dz * dz;
};

function pointTriangleDist2(p, a, b, c) {
  const ab = fsub(b, a), ac = fsub(c, a), ap = fsub(p, a);
  const d1 = fdot(ab, ap), d2 = fdot(ac, ap);
  if (d1 <= 0 && d2 <= 0) return fdist2(p, a);
  const bp = fsub(p, b), d3 = fdot(ab, bp), d4 = fdot(ac, bp);
  if (d3 >= 0 && d4 <= d3) return fdist2(p, b);
  const vc = d1 * d4 - d3 * d2;
  if (vc <= 0 && d1 >= 0 && d3 <= 0) {
    const v = d1 / (d1 - d3);
    return fdist2(p, [a[0] + v * ab[0], a[1] + v * ab[1], a[2] + v * ab[2]]);
  }
  const cp = fsub(p, c), d5 = fdot(ab, cp), d6 = fdot(ac, cp);
  if (d6 >= 0 && d5 <= d6) return fdist2(p, c);
  const vb = d5 * d2 - d1 * d6;
  if (vb <= 0 && d2 >= 0 && d6 <= 0) {
    const w = d2 / (d2 - d6);
    return fdist2(p, [a[0] + w * ac[0], a[1] + w * ac[1], a[2] + w * ac[2]]);
  }
  const va = d3 * d6 - d5 * d4;
  if (va <= 0 && (d4 - d3) >= 0 && (d5 - d6) >= 0) {
    const w = (d4 - d3) / ((d4 - d3) + (d5 - d6));
    return fdist2(p, [b[0] + w * (c[0] - b[0]), b[1] + w * (c[1] - b[1]), b[2] + w * (c[2] - b[2])]);
  }
  const denom = 1 / (va + vb + vc);
  const v = vb * denom, w = vc * denom;
  return fdist2(p, [a[0] + ab[0] * v + ac[0] * w, a[1] + ab[1] * v + ac[1] * w, a[2] + ab[2] * v + ac[2] * w]);
}

function segmentSegmentDist2(p1, q1, p2, q2) {
  const d1 = fsub(q1, p1), d2 = fsub(q2, p2), r = fsub(p1, p2);
  const a = fdot(d1, d1), e = fdot(d2, d2), f = fdot(d2, r);
  let s, t;
  if (a <= 1e-30 && e <= 1e-30) return fdist2(p1, p2);
  if (a <= 1e-30) { s = 0; t = Math.max(0, Math.min(1, f / e)); }
  else {
    const c = fdot(d1, r);
    if (e <= 1e-30) { t = 0; s = Math.max(0, Math.min(1, -c / a)); }
    else {
      const b = fdot(d1, d2), denom = a * e - b * b;
      s = denom !== 0 ? Math.max(0, Math.min(1, (b * f - c * e) / denom)) : 0;
      t = (b * s + f) / e;
      if (t < 0) { t = 0; s = Math.max(0, Math.min(1, -c / a)); }
      else if (t > 1) { t = 1; s = Math.max(0, Math.min(1, (b - c) / a)); }
    }
  }
  return fdist2(
    [p1[0] + d1[0] * s, p1[1] + d1[1] * s, p1[2] + d1[2] * s],
    [p2[0] + d2[0] * t, p2[1] + d2[1] * t, p2[2] + d2[2] * t],
  );
}

function triangleTriangleDist2(t1, t2) {
  let best = Infinity;
  for (let i = 0; i < 3; i++) {
    best = Math.min(best, pointTriangleDist2(t1[i], t2[0], t2[1], t2[2]));
    best = Math.min(best, pointTriangleDist2(t2[i], t1[0], t1[1], t1[2]));
    for (let j = 0; j < 3; j++) {
      best = Math.min(best, segmentSegmentDist2(t1[i], t1[(i + 1) % 3], t2[j], t2[(j + 1) % 3]));
    }
  }
  return best;
}

function boxBoxDist2(a, b) {
  const dx = Math.max(0, a.lx - b.hx, b.lx - a.hx);
  const dy = Math.max(0, a.ly - b.hy, b.ly - a.hy);
  const dz = Math.max(0, a.lz - b.hz, b.lz - a.hz);
  return dx * dx + dy * dy + dz * dz;
}

// Analyzes one posed mesh (stride-6 f32 vertices, u32 triangle indices, and a
// vertex weld group array). Set computeDistance=false to skip clearance queries.
export function analyzeMesh(vertices, indices, group, {computeDistance = true} = {}) {
  const vertexCount = vertices.length / 6;
  const triCount = indices.length / 3;
  let maxWeldedGap = 0;
  const ptsExact = new Array(vertexCount);
  const ptsF = new Array(vertexCount);
  for (let i = 0; i < vertexCount; i++) {
    const k = i * 6;
    const x = vertices[k], y = vertices[k + 1], z = vertices[k + 2];
    ptsF[i] = [x, y, z];
    ptsExact[i] = [f32ToExact(x), f32ToExact(y), f32ToExact(z)];
  }
  for (let i = 0; i < vertexCount; i++) {
    const rep = group[i];
    if (rep !== i) {
      const d = Math.hypot(
        ptsF[i][0] - ptsF[rep][0],
        ptsF[i][1] - ptsF[rep][1],
        ptsF[i][2] - ptsF[rep][2],
      );
      if (d > maxWeldedGap) maxWeldedGap = d;
    }
  }

  const faces = new Array(triCount);
  let degenerateTriangles = 0;
  const flippedTriangles = [];
  for (let t = 0; t < triCount; t++) {
    const a = indices[t * 3], b = indices[t * 3 + 1], c = indices[t * 3 + 2];
    const p = [ptsExact[a], ptsExact[b], ptsExact[c]];
    const q = [ptsF[a], ptsF[b], ptsF[c]];
    const n = cross3(sub3(p[1], p[0]), sub3(p[2], p[0]));
    const degenerate = isZero3(n);
    if (degenerate) degenerateTriangles++;
    const fn = fcross(fsub(q[1], q[0]), fsub(q[2], q[0]));
    const dot = fn[0] * (vertices[a * 6 + 3] + vertices[b * 6 + 3] + vertices[c * 6 + 3])
      + fn[1] * (vertices[a * 6 + 4] + vertices[b * 6 + 4] + vertices[c * 6 + 4])
      + fn[2] * (vertices[a * 6 + 5] + vertices[b * 6 + 5] + vertices[c * 6 + 5]);
    if (dot <= 0) flippedTriangles.push(t);
    faces[t] = {
      id: t,
      raw: [a, b, c],
      g: [group[a], group[b], group[c]],
      p, q, n, degenerate,
      lx: Math.min(q[0][0], q[1][0], q[2][0]), hx: Math.max(q[0][0], q[1][0], q[2][0]),
      ly: Math.min(q[0][1], q[1][1], q[2][1]), hy: Math.max(q[0][1], q[1][1], q[2][1]),
      lz: Math.min(q[0][2], q[1][2], q[2][2]), hz: Math.max(q[0][2], q[1][2], q[2][2]),
    };
  }

  const counts = {
    transverse_interior: 0,
    coplanar_interior: 0,
    coplanar_boundary: 0,
    boundary_segment: 0,
    boundary_point: 0,
    degenerate: 0,
  };
  const intersections = [];
  const oneSharedPiercings = [];
  let nonadjacentPairs = 0;
  let aabbOverlaps = 0;
  let oneSharedPairs = 0;
  let twoSharedPairs = 0;
  let minD2 = Infinity;
  let minPair = null;

  for (let i = 0; i < triCount; i++) {
    const f1 = faces[i];
    const [g10, g11, g12] = f1.g;
    for (let j = i + 1; j < triCount; j++) {
      const f2 = faces[j];
      const [g20, g21, g22] = f2.g;
      const shared = (g10 === g20 || g10 === g21 || g10 === g22 ? 1 : 0)
        + (g11 === g20 || g11 === g21 || g11 === g22 ? 1 : 0)
        + (g12 === g20 || g12 === g21 || g12 === g22 ? 1 : 0);
      if (shared === 0) {
        nonadjacentPairs++;
        const bd2 = boxBoxDist2(f1, f2);
        if (bd2 === 0) {
          aabbOverlaps++;
          const kind = classifyTrianglePair(f1, f2);
          if (kind !== 'disjoint') {
            counts[kind]++;
            intersections.push({a: i, b: j, kind});
            minD2 = 0;
            continue;
          }
        }
        if (computeDistance && bd2 < minD2) {
          const d2 = triangleTriangleDist2(f1.q, f2.q);
          if (d2 < minD2) { minD2 = d2; minPair = [i, j]; }
        }
      } else if (shared === 1) {
        oneSharedPairs++;
        if (boxBoxDist2(f1, f2) === 0 && !f1.degenerate && !f2.degenerate) {
          const s1 = f1.g.findIndex(x => x === g20 || x === g21 || x === g22);
          const s2 = f2.g.findIndex(x => x === g10 || x === g11 || x === g12);
          const r1 = edgePiercesTriangle(f1.p[(s1 + 1) % 3], f1.p[(s1 + 2) % 3], f2);
          const r2 = edgePiercesTriangle(f2.p[(s2 + 1) % 3], f2.p[(s2 + 2) % 3], f1);
          if (r1 || r2) oneSharedPiercings.push({a: i, b: j, r1, r2});
        }
      } else {
        twoSharedPairs++;
      }
    }
  }

  const involvedTriangles = new Set();
  for (const {a, b} of intersections) {
    involvedTriangles.add(a);
    involvedTriangles.add(b);
  }

  return {
    vertexCount,
    triangleCount: triCount,
    nonadjacentPairs,
    oneSharedPairs,
    twoSharedPairs,
    aabbOverlaps,
    maxWeldedGap,
    degenerateTriangles,
    flippedTriangles,
    counts,
    closedIntersections: intersections.length,
    intersections,
    involvedTriangles: [...involvedTriangles].sort((a, b) => a - b),
    oneSharedPiercings,
    minNonadjacentDistance: computeDistance ? Math.sqrt(minD2) : null,
    minNonadjacentPair: computeDistance ? minPair : null,
  };
}
