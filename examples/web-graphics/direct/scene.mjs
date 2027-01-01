// Backend-independent transforms, draw lists and lighting for a committed
// scene registry. The application supplies camera projection separately.
export const MAX_SUNS = 4;
export const background = [.13,.17,.23]; // sRGB. Dark hardware must still have an outline.

// How much uniform light a GGX surface with height-correlated Smith masking
// reflects in one bounce. Both are cubics in roughness r and in
// s = c/(c+1.2*r*r+.002), where c is the cosine of the view angle. Each row
// holds the powers of s for one power of r, which is a mat4 column.
// ggxTotal is for a surface with Fresnel reflectance 1. It is fitted 2% high,
// so that the error loses energy and does not create it. ggxEdge, times
// (1-c)^5, is the part that Schlick's Fresnel term adds at grazing angles.
// The fit covers r from .05, and direct-material.test.mjs integrates both.
export const MIN_ROUGHNESS = .05;
export const ggxTotal = [
  1.1084, -1.6691, 3.3270, -1.6697,
  -0.6527, 7.3442, -14.5027, 6.2824,
  1.2328, -10.9558, 14.5301, 2.5422,
  -0.7192, 2.6081, 0.8656, -10.5595];
export const ggxEdge = [
  1.2750, -1.9399, 3.2699, -1.5722,
  -4.2267, 12.8437, -13.5784, 4.6022,
  5.1477, -20.4280, -0.8193, 14.5263,
  -2.1604, 9.2934, 10.8801, -1.7442];

export const identity = [1,0,0,0, 0,1,0,0, 0,0,1,0, 0,0,0,1];
export const cross = (a,b) => [a[1]*b[2]-a[2]*b[1], a[2]*b[0]-a[0]*b[2], a[0]*b[1]-a[1]*b[0]];
const unit = v => v.map(x => x/Math.hypot(...v));

export function multiply(a, b) {
  const out = new Array(16);
  for (let c = 0; c < 16; c += 4) for (let r = 0; r < 4; r++) {
    out[c+r] = a[r]*b[c]+a[r+4]*b[c+1]+a[r+8]*b[c+2]+a[r+12]*b[c+3];
  }
  return out;
}

export function local({translation, rotation, scale}) {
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

export function collectLights(objects) {
  const ambient = [0,0,0], toSun = new Float32Array(3*MAX_SUNS), sun = new Float32Array(3*MAX_SUNS);
  let n = 0;
  for (const r of objects.values()) {
    if (r.op !== 7 && r.op !== 8) continue;
    // Intensities are irradiance. A diffuse surface returns 1/pi of it.
    const light = r.color.map(x => x*r.intensity/Math.PI);
    if (r.op === 7) light.forEach((x,i) => { ambient[i] += x; });
    else {
      if (n === MAX_SUNS) throw Error('The direct renderer supports '+MAX_SUNS+' directional lights');
      sun.set(light,3*n);
      toSun.set(r.direction.map(x => -x),3*n++);
    }
  }
  return {ambient,toSun,sun};
}

// Whether a buffer that holds the indices a can also serve b. A scene sends
// whole meshes, so new vertices often come with the same indices. Both arrays
// must be as they were when uploaded, which the registry guarantees.
export function sameIndices(a, b) {
  if (a === b) return true;
  const n = b.length;
  if (a?.length !== n) return false;
  // Compare four u32s per iteration. BigUint64Array reads are expensive
  // in JavaScriptCore, and these views need only four-byte alignment.
  const end = n - n%4;
  for (let i = 0; i < end; i += 4) {
    if ((a[i]^b[i]) | (a[i+1]^b[i+1]) | (a[i+2]^b[i+2]) | (a[i+3]^b[i+3])) return false;
  }
  for (let i = end; i < n; i++) if (a[i] !== b[i]) return false;
  return true;
}

// Every node in the committed registry. Nothing is culled on the CPU, so the
// draw count depends only on the scene.
export function collectDraws(objects, posed) {
  const draws = [], stats = {draws:0,instances:0,triangles:0}, worlds = new Map([[0,identity]]);
  for (const r of objects.values()) { // Parents precede children.
    if (r.parent === undefined) continue;
    const parent = worlds.get(r.parent);
    const world = r.transform ? multiply(parent,local(r.transform)) : parent;
    if (r.op === 1) { worlds.set(r.id,world); continue; }
    if (r.op === 10) throw Error('The direct renderer does not draw model assets');
    const pose = r.op === 20 ? posed?.get(r.id) : undefined;
    if (r.op === 20 && !pose) throw Error('Skinned mesh requires PAL1 preflight');
    const geometry = pose ? pose.geometry : objects.get(r.geometry);
    const instances = r.matrices ? r.matrices.length/16 : 1;
    const {color:albedo,metalness,roughness} = objects.get(r.material);
    if (pose) draws.push({...pose,instances,albedo,metalness,roughness});
    else draws.push({node:r,geometry,instances,world,worldNormal:normals(world),albedo,metalness,roughness});
    stats.draws++;
    stats.instances += instances;
    stats.triangles += instances*geometry.indices.length/3;
  }
  return {draws,stats};
}
