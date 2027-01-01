// What both diagnostic backends draw: the lights, matrices and draw list of a
// validated scene registry. Nothing here touches a graphics API.
export const MAX_SUNS = 4;
export const background = [.13,.17,.23]; // sRGB. Dark hardware must still have an outline.

export const identity = [1,0,0,0, 0,1,0,0, 0,0,1,0, 0,0,0,1];
const cross = (a,b) => [a[1]*b[2]-a[2]*b[1], a[2]*b[0]-a[0]*b[2], a[0]*b[1]-a[1]*b[0]];
const dot = (a,b) => a[0]*b[0]+a[1]*b[1]+a[2]*b[2];
const unit = v => v.map(x => x/Math.hypot(...v));

function multiply(a, b) {
  const out = new Array(16);
  for (let c = 0; c < 16; c += 4) for (let r = 0; r < 4; r++) {
    out[c+r] = a[r]*b[c]+a[r+4]*b[c+1]+a[r+8]*b[c+2]+a[r+12]*b[c+3];
  }
  return out;
}

function local({translation, rotation, scale}) {
  const [x,y,z,w] = unit(rotation), [a,b,c] = scale;
  return [
    a*(1-2*(y*y+z*z)), a*2*(x*y+z*w), a*2*(x*z-y*w), 0,
    b*2*(x*y-z*w), b*(1-2*(x*x+z*z)), b*2*(y*z+x*w), 0,
    c*2*(x*z+y*w), c*2*(y*z-x*w), c*(1-2*(x*x+y*y)), 0,
    ...translation, 1,
  ];
}

// Inverse transpose up to a positive factor. Scene scales are positive.
function normals(m) {
  const a = m.slice(0,3), b = m.slice(4,7), c = m.slice(8,11);
  const columns = [...cross(b,c),...cross(c,a),...cross(a,b)];
  const largest = Math.max(...columns.map(Math.abs));
  return columns.map(x => x/largest);
}

// The same framing as the Three.js host, which zooms out below square. Clip
// depth runs from nearDepth to 1: WebGL starts at -1 and WebGPU at 0.
export function viewProjection({eye, target, fov, near, far}, aspect, nearDepth) {
  const z = unit(eye.map((v,i) => v-target[i])), x = unit(cross([0,1,0],z)), y = cross(z,x);
  const view = [x[0],y[0],z[0],0, x[1],y[1],z[1],0, x[2],y[2],z[2],0, -dot(x,eye),-dot(y,eye),-dot(z,eye),1];
  const f = Math.min(1,aspect)/Math.tan(fov/2), d = near-far;
  return multiply([f/aspect,0,0,0, 0,f,0,0, 0,0,(far-nearDepth*near)/d,-1, 0,0,(1-nearDepth)*far*near/d,0],view);
}

export function collectLights(objects) {
  const ambient = [0,0,0], toSun = new Float32Array(3*MAX_SUNS), sun = new Float32Array(3*MAX_SUNS);
  let n = 0;
  for (const r of objects.values()) {
    if (r.op !== 7 && r.op !== 8) continue;
    // Intensities are irradiance. A diffuse surface returns 1/pi of it.
    const light = r.color.map(x => x*r.intensity/Math.PI);
    if (r.op === 7) light.forEach((x,i) => { ambient[i] += x; });
    else {
      if (n === MAX_SUNS) throw Error('The diagnostic supports '+MAX_SUNS+' directional lights');
      sun.set(light,3*n);
      toSun.set(r.direction.map(x => -x),3*n++);
    }
  }
  return {ambient,toSun,sun};
}

// Every node in the committed registry. Nothing is culled on the CPU, so the
// draw count depends only on the scene.
export function collectDraws(objects) {
  const draws = [], stats = {draws:0,instances:0,triangles:0}, worlds = new Map([[0,identity]]);
  for (const r of objects.values()) { // Parents precede children.
    if (r.parent === undefined) continue;
    const parent = worlds.get(r.parent);
    const world = r.transform ? multiply(parent,local(r.transform)) : parent;
    if (r.op === 1) { worlds.set(r.id,world); continue; }
    if (r.op === 10) throw Error('The diagnostic does not draw model assets');
    const geometry = objects.get(r.geometry), instances = r.matrices ? r.matrices.length/16 : 1;
    draws.push({node:r,geometry,instances,world,worldNormal:normals(world),albedo:objects.get(r.material).color});
    stats.draws++;
    stats.instances += instances;
    stats.triangles += instances*geometry.indices.length/3;
  }
  return {draws,stats};
}
