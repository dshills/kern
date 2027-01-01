// An independent answer to "does the sun reach this pixel?" for the shadow
// tests. Rays run through the host's Three.js triangles in double precision,
// with no shadow map. Sun rays are parallel, so a flat grid seen from the sun
// finds the few triangles that each one can meet.
const dot = (a,b) => a[0]*b[0]+a[1]*b[1]+a[2]*b[2];
const cross = (a,b) => [a[1]*b[2]-a[2]*b[1],a[2]*b[0]-a[0]*b[2],a[0]*b[1]-a[1]*b[0]];
const unit = v => v.map(x => x/Math.hypot(...v));
const CELL = .08, WIDTH = 1024; // Cells wrap around, which only adds candidates.

// 'meshes' are {points, index, vehicle}, without the plumes.
export function createSunTracer(meshes, sun) {
  const right = unit(cross([0,0,1],sun)), up = cross(sun,right);
  const project = p => [dot(right,p),dot(up,p),dot(sun,p)];
  const cellOf = (x,y) => (Math.floor(y/CELL)&WIDTH-1)*WIDTH+(Math.floor(x/CELL)&WIDTH-1);
  const cells = Array.from({length:WIDTH*WIDTH}), planes = [], vehicles = [];
  for (const {points,index,vehicle} of meshes) {
    const seen = points.map(project);
    for (let i = 0; i < index.length; i += 3) {
      const [a,b,c] = [seen[index[i]],seen[index[i+1]],seen[index[i+2]]];
      const [bx,by,cx,cy] = [b[0]-a[0],b[1]-a[1],c[0]-a[0],c[1]-a[1]], area = bx*cy-by*cx;
      if (Math.abs(area) < 1e-12) continue; // Edge on to the sun.
      // Two edge weights, then the height they give.
      const id = vehicles.push(vehicle)-1;
      planes.push(a[0],a[1],cy/area,-cx/area,-by/area,bx/area,a[2],b[2]-a[2],c[2]-a[2]);
      const range = k => [Math.min(a[k],b[k],c[k]),Math.max(a[k],b[k],c[k])].map(x => Math.floor(x/CELL));
      const [x0,x1] = range(0), [y0,y1] = range(1);
      for (let y = y0; y <= y1; y++) for (let x = x0; x <= x1; x++) {
        // Skip a cell that lies wholly outside one of the triangle's edges.
        const u = (x+.5)*CELL-a[0], v = (y+.5)*CELL-a[1], s = (u*cy-v*cx)/area, t = (v*bx-u*by)/area;
        const es = CELL/2*(Math.abs(cx)+Math.abs(cy))/Math.abs(area), et = CELL/2*(Math.abs(bx)+Math.abs(by))/Math.abs(area);
        if (s < -es || t < -et || s+t > 1+es+et) continue;
        (cells[(y&WIDTH-1)*WIDTH+(x&WIDTH-1)] ??= []).push(id);
      }
    }
  }
  const facts = Float64Array.from(planes);
  // The highest surface toward the sun over (x, y).
  let blocker;
  function top(x, y) {
    let height = -Infinity;
    for (const id of cells[cellOf(x,y)] ?? []) {
      const k = 9*id, u = x-facts[k], v = y-facts[k+1];
      const s = u*facts[k+2]+v*facts[k+3], t = u*facts[k+4]+v*facts[k+5];
      if (s < 0 || t < 0 || s+t > 1) continue;
      const h = facts[k+6]+s*facts[k+7]+t*facts[k+8];
      if (h > height) { height = h; blocker = vehicles[id]; }
    }
    return height;
  }
  // A filtered map may be wrong by its blur and its offset, so judge a patch of
  // the surface's tangent plane 'reach' wide. 1 is lit throughout, 0 is dark
  // throughout by clear blockers, and undefined is an edge or a near contact.
  function visibility(point, normal, reach) {
    const [x,y,z] = project(point), n = project(normal), steps = 4;
    if (n[2] < .05) return {}; // The plane's slope is too steep to judge.
    let lit = 0, dark = 0;
    for (let j = -steps; j <= steps; j++) for (let i = -steps; i <= steps; i++) {
      const dx = reach*i/steps, dy = reach*j/steps, plane = z-(n[0]*dx+n[1]*dy)/n[2];
      const above = top(x+dx,y+dy)-plane;
      if (above < .002) lit++;
      else if (above > reach/n[2]) dark++;
      if (lit && dark || lit+dark <= (j+steps)*(2*steps+1)+i+steps) return {};
    }
    if (!dark) return {value:1};
    top(x,y);
    return {value:0,blocker};
  }
  return {visibility};
}
