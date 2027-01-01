// The 8 m survey grid is coarser than the 6 m promenade, so the raw bank cuts
// through its coping. Lower the bank below the emitted coping before embedding
// it. The survey file itself stays as measured.
export const terrainWidth = 768;
const origin = [-3070, -2046],
  cell = 8;
// Highest ground allowed under the coping, in decimetres. Its top is at 28.1.
export const gradeLimit = 27;

// Top faces of a Kern ribbon, with corners in grid units.
function topFaces({vertices: v, indices}) {
  const faces = [];
  for (let i = 0; i < indices.length; i += 3) {
    const at = Array.from(indices.subarray(i, i + 3), (k) => k * 6);
    if (at.some((k) => v[k + 4] < 0.999)) continue;
    faces.push(at.map((k) => [(v[k] - origin[0]) / cell, (v[k + 2] - origin[1]) / cell]));
  }
  return faces;
}

// Convex intersection of two triangles (Sutherland-Hodgman).
function clip(subject, mask) {
  const side = ([ax, az], [bx, bz], [x, z]) => (bx - ax) * (z - az) - (bz - az) * (x - ax);
  const facing = Math.sign(side(...mask));
  let shape = subject;
  for (let e = 0; e < 3; e++) {
    const inside = (p) => facing * side(mask[e], mask[(e + 1) % 3], p);
    shape = shape.flatMap((p, i) => {
      const q = shape[(i + 1) % shape.length];
      const s = inside(p),
        t = inside(q);
      const kept = s >= 0 ? [p] : [];
      if (s * t < 0) kept.push(p.map((c, k) => c + ((q[k] - c) * s) / (s - t)));
      return kept;
    });
  }
  return shape;
}

// Both surfaces are flat within each overlap of a terrain triangle and a
// coping triangle, so limiting the ground at the corners limits all of it.
function footprint(faces) {
  const limits = [];
  for (const face of faces) {
    const [[west, east], [north, south]] = [0, 1].map((k) => {
      const c = face.map((p) => p[k]);
      return [Math.floor(Math.min(...c)), Math.floor(Math.max(...c))];
    });
    for (let j = north; j <= south; j++)
      for (let i = west; i <= east; i++)
        for (const far of [0, 1]) {
          const corners = [[i + far, j + far], [i + 1, j], [i, j + 1]];
          for (const [x, z] of clip(corners, face)) {
            const u = x - i,
              v = z - j;
            limits.push({
              at: corners.map(([a, b]) => b * terrainWidth + a),
              weights: far ? [u + v - 1, 1 - v, 1 - u] : [1 - u - v, u, v],
              pull: 0,
            });
          }
        }
  }
  return limits;
}

// Find the smallest least-squares change that meets every limit (Hildreth's
// method). Flattening whole cells instead would undercut the bridge landings.
// Returns a copy of the unpacked survey with the terrain heights replaced.
export function gradeTerrain(survey, copings) {
  const offset = (k) => 10 + k * 6;
  const limits = footprint(copings.flatMap(topFaces));
  if (!limits.length) throw Error('Missing promenade coping');
  const heights = new Map();
  for (const {at} of limits) for (const k of at) heights.set(k, survey.readInt16LE(offset(k)));
  let change = Infinity;
  for (let pass = 0; change > 0.001; pass++) {
    if (pass === 5000) throw Error('Promenade grading did not settle');
    change = 0;
    for (const limit of limits) {
      const {at, weights} = limit;
      let excess = -gradeLimit,
        norm = 0;
      for (let k = 0; k < 3; k++) {
        excess += heights.get(at[k]) * weights[k];
        norm += weights[k] ** 2;
      }
      const step = Math.max(excess / norm, -limit.pull);
      limit.pull += step;
      change = Math.max(change, Math.abs(step));
      for (let k = 0; k < 3; k++) heights.set(at[k], heights.get(at[k]) - step * weights[k]);
    }
  }
  const graded = Buffer.from(survey);
  // Round down to whole decimetres, but ignore the solver's own tolerance.
  for (const [k, h] of heights)
    graded.writeInt16LE(Math.min(survey.readInt16LE(offset(k)), Math.floor(h + 0.01)), offset(k));
  return graded;
}
