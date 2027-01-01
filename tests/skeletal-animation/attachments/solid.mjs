// Signed distance to a posed closed shell.
const dot = (a, b) => a[0]*b[0] + a[1]*b[1] + a[2]*b[2];
const sub = (a, b) => [a[0]-b[0], a[1]-b[1], a[2]-b[2]];
const cross = (a, b) => [a[1]*b[2]-a[2]*b[1], a[2]*b[0]-a[0]*b[2], a[0]*b[1]-a[1]*b[0]];
const along = (a, d, t) => [a[0]+d[0]*t, a[1]+d[1]*t, a[2]+d[2]*t];
export const at = (vertices, i) => [vertices[i*6], vertices[i*6+1], vertices[i*6+2]];

function toEdge(p, a, b) {
  const d = sub(b, a), t = Math.min(1, Math.max(0, dot(sub(p, a), d) / dot(d, d)));
  return Math.hypot(...sub(p, along(a, d, t)));
}

// outside(p) is the distance from p to the surface, negative inside. Inside
// is where the solid angles of the triangles add up to a full turn.
export function solid(shell, vertices) {
  const faces = shell.triangles.map(({v}) => {
    const [a, b, c] = v.map(i => at(vertices, i)), n = cross(sub(b, a), sub(c, a));
    return {a, b, c, n, nn: dot(n, n)};
  });
  return p => {
    let nearest = Infinity, turn = 0;
    for (const {a, b, c, n, nn} of faces) {
      const u = sub(a, p), v = sub(b, p), w = sub(c, p);
      const lu = Math.hypot(...u), lv = Math.hypot(...v), lw = Math.hypot(...w);
      turn += Math.atan2(dot(u, cross(v, w)), lu*lv*lw + dot(u, v)*lw + dot(v, w)*lu + dot(w, u)*lv);
      const h = dot(sub(p, a), n), q = along(p, n, -h/nn);
      const within = dot(cross(sub(b, a), sub(q, a)), n) >= 0 && dot(cross(sub(c, b), sub(q, b)), n) >= 0 && dot(cross(sub(a, c), sub(q, c)), n) >= 0;
      const d = within ? Math.abs(h) / Math.sqrt(nn) : Math.min(toEdge(p, a, b), toEdge(p, b, c), toEdge(p, c, a));
      if (d < nearest) nearest = d;
    }
    return turn > Math.PI ? -nearest : nearest;
  };
}

// reaches says whether a vertex of part is inside the shell. Only one within
// the shell's bounding box can be.
export function reaches(part, shell, vertices) {
  const low = [Infinity, Infinity, Infinity], high = [-Infinity, -Infinity, -Infinity];
  for (const i of shell.vertices) at(vertices, i).forEach((x, k) => { low[k] = Math.min(low[k], x); high[k] = Math.max(high[k], x); });
  const near = [...part.vertices].map(i => at(vertices, i)).filter(p => p.every((x, k) => x >= low[k] && x <= high[k]));
  if (!near.length) return false;
  const outside = solid(shell, vertices);
  return near.some(p => outside(p) <= 0);
}
