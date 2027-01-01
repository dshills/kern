// A shadow map for one directional light. This file places the map over the
// scene and holds the shader code that reads it. The backends own the GPU
// resources. See shadow.md.
//
// Light space has its z axis toward the sun and one scale for all three axes.
// The map covers x and y from -1 to 1. Stored depth is offset-scale*z, which
// is 0 next to the sun and 1 behind everything.
import {cross} from './scene.mjs';

const dot = (a,b) => a[0]*b[0]+a[1]*b[1]+a[2]*b[2];
const unit = v => { const length = Math.hypot(...v); return v.map(x => x/length); };

// The filter weighs texels whose centers are less than this many texels away
// along each axis.
const REACH = 3;
// Texels around the covered sphere: the filter, the largest bias on a plane,
// which is 3*sqrt(2), and half a texel of snapping all fit.
const MARGIN = 8;
const STEPS = 8; // Automatic map scales per doubling

// Boxes are [center, half extent]. Geometry records and instance matrices are
// immutable, so their boxes are computed once.
const shapes = new WeakMap(), batches = new WeakMap();
const empty = () => [[Infinity,Infinity,Infinity],[-Infinity,-Infinity,-Infinity]];
function include([low,high], [center,half]) {
  for (let k = 0; k < 3; k++) {
    low[k] = Math.min(low[k],center[k]-half[k]);
    high[k] = Math.max(high[k],center[k]+half[k]);
  }
}
const box = ([low,high]) => [low.map((x,k) => (x+high[k])/2),low.map((x,k) => (high[k]-x)/2)];
function place(m, [c,h], at = 0) {
  const center = [0,0,0], half = [0,0,0];
  for (let k = 0; k < 3; k++) {
    const x = m[at+k], y = m[at+4+k], z = m[at+8+k];
    center[k] = x*c[0]+y*c[1]+z*c[2]+m[at+12+k];
    half[k] = Math.abs(x)*h[0]+Math.abs(y)*h[1]+Math.abs(z)*h[2];
  }
  return [center,half];
}
function shapeBox(geometry) {
  let found = shapes.get(geometry);
  if (!found) {
    const {vertices,stride} = geometry, range = empty(), point = [0,0,0], none = [0,0,0];
    for (let i = 0; i < vertices.length; i += stride) {
      for (let k = 0; k < 3; k++) point[k] = vertices[i+k];
      include(range,[point,none]);
    }
    shapes.set(geometry,found = box(range));
  }
  return found;
}
function batchBox(geometry, matrices) {
  let found = batches.get(matrices);
  if (found?.geometry !== geometry) {
    const shape = shapeBox(geometry), range = empty();
    for (let at = 0; at < matrices.length; at += 16) include(range,place(matrices,shape,at));
    batches.set(matrices,found = {geometry,box:box(range)});
  }
  return found.box;
}
// The box of all drawn instances, or undefined if there are none.
export function sceneBox(draws) {
  const range = empty();
  let any = false;
  for (const {node,geometry,instances,world} of draws) {
    if (!instances || !geometry.indices.length) continue;
    include(range,place(world,node.matrices ? batchBox(geometry,node.matrices) : shapeBox(geometry)));
    any = true;
  }
  return any ? box(range) : undefined;
}

// Options are true or {light, size, bias, bounds:{center,radius}}. Without a
// sun or anything to draw there is no shadow, and the result is undefined.
export function directionalShadow(objects, draws, options) {
  const {light, size = 2048, bias = .5, bounds} = options === true ? {} : options;
  if (!Number.isInteger(size) || size < 64 || size > 8192) throw Error('A shadow map size is an integer from 64 to 8192');
  if (!(bias >= 0 && Number.isFinite(bias))) throw Error('Invalid shadow bias');
  if (bounds && !(bounds.radius > 0 && Number.isFinite(bounds.radius) &&
    bounds.center?.length === 3 && [...bounds.center].every(Number.isFinite))) throw Error('Invalid shadow bounds');
  const suns = [...objects.values()].filter(r => r.op === 8); // In the order of collectLights
  const sun = light === undefined ? 0 : suns.findIndex(r => r.id === light);
  if (sun < 0) throw Error('No directional light has ID '+light);
  const casters = options.casters === undefined ? undefined : new Set(options.casters);
  if (casters && !draws.some(({node}) => casters.has(node.id))) return;
  const scene = sceneBox(draws);
  if (!suns.length || !scene || !scene[1].some(x => x > 0)) return;

  const z = unit(suns[sun].direction.map(x => -x));
  const x = unit(cross(Math.abs(z[1]) < .9 ? [0,1,0] : [1,0,0],z)), y = cross(z,x);
  // A sphere looks the same from every sun. Its radius moves in steps and its
  // center in whole texels, so animation does not make still edges crawl.
  const center = bounds?.center ?? scene[0];
  const radius = bounds?.radius ?? 2**(Math.ceil(STEPS*Math.log2(Math.hypot(...scene[1]))-1e-6)/STEPS);
  const half = radius*size/(size-2*MARGIN), texel = 2*half/size;
  const snap = axis => Math.round(dot(axis,center)/texel)*texel;
  const origin = [snap(x),snap(y),dot(z,center)];
  // Depth always covers the whole scene, so that casters outside of smaller
  // bounds still count.
  const middle = (dot(z,scene[0])-origin[2])/half;
  const reach = dot(z.map(Math.abs),scene[1])/half+2*MARGIN/size;
  const matrix = new Float32Array([0,1,2].flatMap(k => [x[k],y[k],z[k],0].map(v => v/half))
    .concat(origin.map(v => -v/half),1));
  const depth = [(middle+reach)/(2*reach),1/(2*reach)];
  if (![...matrix,...depth].every(v => Number.isFinite(Math.fround(v))) || !(Math.fround(1/half) > 0)) {
    throw Error('Shadow projection exceeds f32 range');
  }
  return {sun,size,bias,matrix,depth,casters};
}

// Everything that the depth pass reads. A map with the same content needs no new
// depth pass. Arrays in the scene are immutable and compare by identity. Numbers
// are copied. The camera, materials, the bias and the light's color are absent,
// because only the color pass reads them.
export function mapContent({draws, shadow:{matrix, depth, casters}}) {
  const cast = casters ? draws.filter(({node}) => casters.has(node.id)) : draws;
  const arrays = [], numbers = new Float64Array(18+18*cast.length);
  numbers.set(matrix);
  numbers.set(depth,16);
  let at = 18;
  for (const {node,geometry,instances,world} of cast) {
    arrays.push(geometry.vertices,geometry.indices,node.matrices);
    numbers[at++] = geometry.stride;
    numbers[at++] = instances;
    for (let k = 0; k < 16; k++) numbers[at++] = world[k];
  }
  return {arrays,numbers};
}
const equal = (a, b) => a.length === b.length && a.every((x,i) => x === b[i]);
export const sameContent = (a, b) => !!a && equal(a.numbers,b.numbers) && equal(a.arrays,b.arrays);

// How the shaders read the map. They set visibility first, and then lit(i)
// replaces the light of sun i. Keep the two languages in step.
//
// Bias: on a flat receiver, a texel d away in light space holds a depth that
// differs by d*tan(t), where t is the angle between the sun and the normal.
// Moving the receiver by s along its normal gains s/cos(t). So s = d*sin(t) is
// just enough, and sin(t) is the length of the normal's xy in light space. For
// a square filter, d*sin(t) is REACH*(|x|+|y|). The normal is that of the
// triangle, because shading normals would be wrong on coarse meshes.
//
// Filter: nine bilinear comparisons weigh 5 by 5 texels as 1 3 4 3 1 along
// each axis when the receiver is at a texel center. In between, the weights
// change smoothly. (Ignacio Castano, Shadow Mapping Summary.)
export const glslShadow = `
in vec3 inLight;
uniform highp sampler2DShadow shadowMap;
uniform vec4 shadow; // depth offset and scale, map size, bias
uniform int shadowSun;
float visibility;
vec3 lit(int i) { return i == shadowSun ? sun[i]*visibility : sun[i]; }
float seen() {
  vec3 n = cross(dFdx(inLight),dFdy(inLight));
  n /= max(max(abs(n.x),max(abs(n.y),abs(n.z))),1e-30);
  n /= max(length(n),.5);
  vec3 p = inLight+n*((${REACH}.*(abs(n.x)+abs(n.y))+shadow.w)*2./shadow.z);
  if (max(abs(p.x),abs(p.y)) > 1.) return 1.;
  float depth = min(shadow.x-shadow.y*p.z,1.);
  vec2 at = (.5+.5*p.xy)*shadow.z+.5, corner = floor(at), s = at-corner;
  vec3 wx = vec3(4.-3.*s.x,7.,1.+3.*s.x), wy = vec3(4.-3.*s.y,7.,1.+3.*s.y);
  vec3 x = (corner.x-.5+vec3((3.-2.*s.x)/wx.x-2.,(3.+s.x)/7.,s.x/wx.z+2.))/shadow.z;
  vec3 y = (corner.y-.5+vec3((3.-2.*s.y)/wy.x-2.,(3.+s.y)/7.,s.y/wy.z+2.))/shadow.z;
  float sum = 0.;
  for (int j = 0; j < 3; j++) for (int i = 0; i < 3; i++) {
    sum += wx[i]*wy[j]*textureLod(shadowMap,vec3(x[i],y[j],depth),0.);
  }
  return sum/144.;
}
`;
export const wgslShadow = `
struct Shadow { toLight: mat4x4f, settings: vec4f, sun: f32 } // depth offset and scale, map size, bias
@group(1) @binding(0) var<uniform> shadow: Shadow;
@group(2) @binding(0) var shadowMap: texture_depth_2d;
@group(2) @binding(1) var shadowSampler: sampler_comparison;
var<private> visibility: f32;
fn lit(i: i32) -> vec3f { return frame.sun[i].xyz*select(1,visibility,i == i32(shadow.sun)); }
fn seen(inLight: vec3f) -> f32 {
  // Pixel rows run downward here, and upward in GLSL.
  var n = cross(dpdy(inLight),dpdx(inLight));
  n /= max(largest(n),1e-30);
  n /= max(length(n),.5);
  let size = shadow.settings.z;
  let p = inLight+n*((${REACH}*(abs(n.x)+abs(n.y))+shadow.settings.w)*2/size);
  if (max(abs(p.x),abs(p.y)) > 1) { return 1; }
  let depth = min(shadow.settings.x-shadow.settings.y*p.z,1);
  let at = (.5+vec2f(.5,-.5)*p.xy)*size+.5; let corner = floor(at); let s = at-corner;
  let wx = vec3f(4-3*s.x,7,1+3*s.x); let wy = vec3f(4-3*s.y,7,1+3*s.y);
  let x = (corner.x-.5+vec3f((3-2*s.x)/wx.x-2,(3+s.x)/7,s.x/wx.z+2))/size;
  let y = (corner.y-.5+vec3f((3-2*s.y)/wy.x-2,(3+s.y)/7,s.y/wy.z+2))/size;
  var sum = 0f;
  for (var j = 0; j < 3; j++) { for (var i = 0; i < 3; i++) {
    sum += wx[i]*wy[j]*textureSampleCompareLevel(shadowMap,shadowSampler,vec2f(x[i],y[j]),depth);
  } }
  return sum/144;
}
`;
