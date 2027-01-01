// A shadow map for each directional light that casts. This file places the maps
// over the scene and holds the shader code that reads them. The backends own the
// GPU resources. See shadow.md.
//
// Light space has its z axis toward the sun and one scale for all three axes.
// The map covers x and y from -1 to 1. Stored depth is offset-scale*z, which
// is 0 next to the sun and 1 behind everything.
import {affineBounds, posedBounds} from './palette-bounds.mjs';
import {cross} from './scene.mjs';

const dot = (a,b) => a[0]*b[0]+a[1]*b[1]+a[2]*b[2];
const unit = v => { const length = Math.hypot(...v); return v.map(x => x/length); };

// The filter weighs texels whose centers are less than this many texels away
// along each axis.
const REACH = 3;
// Texels around the covered sphere: the filter, the largest bias on a plane,
// which is 3*sqrt(2), and half a texel of snapping all fit.
const MARGIN = 8;
// The soft filter: comparisons along each axis, which are also the texels that
// it reaches at most, then the slope of its bias in every direction, and the
// least sine of the sun's elevation that its bias follows. See glslSoft.
const TAPS = 7, CONE = 4, GRAZE = '.2';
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
// Only the model box is shared. Apply the current ancestor transform in
// shader precision, transposing its column-major matrix to affine rows.
function posedWorldBox(skin, geometry, palette, world) {
  const rows = new Float32Array(12);
  for (let k = 0; k < 3; k++) {
    for (let j = 0; j < 4; j++) rows[4*k+j] = world[4*j+k];
  }
  const {min,max} = affineBounds(posedBounds(skin,geometry,palette),rows);
  return box([min,max]);
}
// The box of all drawn instances, or undefined if there are none.
export function sceneBox(draws) {
  const range = empty();
  let any = false;
  for (const {node,geometry,instances,world,skin,palette} of draws) {
    if (!instances || !geometry.indices.length) continue;
    if (skin) include(range,posedWorldBox(skin,geometry,palette,world));
    else include(range,place(world,node.matrices ? batchBox(geometry,node.matrices) : shapeBox(geometry)));
    any = true;
  }
  return any ? box(range) : undefined;
}

// Options are true or {casters, light, size, bias, softness,
// bounds:{center,radius}}. Without a sun or anything to draw there is no shadow,
// and the result is undefined. Callers with several lights share one scene box.
export function directionalShadow(objects, draws, options, wholeScene = () => sceneBox(draws)) {
  const {light, size = 2048, bias = .5, softness = 0, bounds} = options === true ? {} : options;
  if (!Number.isInteger(size) || size < 64 || size > 8192) throw Error('A shadow map size is an integer from 64 to 8192');
  if (!(bias >= 0 && Number.isFinite(bias))) throw Error('Invalid shadow bias');
  if (!(softness >= 0 && Number.isFinite(softness))) throw Error('Invalid shadow softness');
  if (bounds && !(bounds.radius > 0 && Number.isFinite(bounds.radius) &&
    bounds.center?.length === 3 && [...bounds.center].every(Number.isFinite))) throw Error('Invalid shadow bounds');
  const suns = [...objects.values()].filter(r => r.op === 8); // In the order of collectLights
  const sun = light === undefined ? 0 : suns.findIndex(r => r.id === light);
  if (sun < 0) throw Error('No directional light has ID '+light);
  const casters = options.casters === undefined ? undefined : new Set(options.casters);
  if (casters && !draws.some(({node}) => casters.has(node.id))) return;
  const scene = wholeScene();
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
  // The softness is the width of a penumbra in the world. Shaders take half of
  // it in texels, and no less than the default filter reaches.
  return {sun,size,bias,matrix,depth,casters,
    ...softness && {softness:Math.min(Math.max(softness/(2*texel),REACH),TAPS)}};
}

// A list of options gives each light a map of its own. The result is undefined,
// one shadow as above, or a list of at least two in the order of the lights. One
// shadow in a list thus draws exactly like one without.
export function directionalShadows(objects, draws, options) {
  if (!Array.isArray(options)) return directionalShadow(objects, draws, options);
  let scene, known = false;
  const once = () => { if (!known) { known = true; scene = sceneBox(draws); } return scene; };
  const cast = options.map(o => directionalShadow(objects, draws, o, once)).filter(Boolean).sort((a,b) => a.sun-b.sun);
  if (cast.some(({sun},i) => i && sun === cast[i-1].sun)) throw Error('Two shadows of one directional light');
  return cast.length > 1 ? cast : cast[0];
}
export const shadowList = shadow => Array.isArray(shadow) ? shadow : shadow ? [shadow] : [];

// The program variant that a frame needs: false, 'hard' or 'soft' for one
// shadow, and a list such as 'hard+soft' for more.
export const shadowFilter = shadow => shadowList(shadow).map(s => s.softness ? 'soft' : 'hard').join('+') || false;

// Which of the kept maps each shadow takes over: one that already shows its
// content if possible, or else any of the same size. The rest is no longer
// needed. Turning off one light or adding another leaves the other maps alone.
export function reuseMaps(maps, shadows, contents) {
  const free = new Set(maps), taken = [];
  const take = fits => shadows.forEach(({size},i) => {
    if (taken[i]) return;
    for (const map of free) if (map.size === size && fits(map,i)) { taken[i] = map; free.delete(map); return; }
  });
  take((map,i) => sameContent(map.content,contents[i]));
  take(() => true);
  return {taken,unused:[...free]};
}

// Everything that the depth pass reads. A map with the same content needs no new
// depth pass. Arrays in the scene are immutable and compare by identity. Numbers
// are copied. The camera, materials, the bias, the softness and the light's color
// are absent, because only the color pass reads them.
export function mapContent({draws, shadow:{matrix, depth, casters}}) {
  const cast = casters ? draws.filter(({node}) => casters.has(node.id)) : draws;
  const arrays = [], numbers = new Float64Array(18+18*cast.length);
  numbers.set(matrix);
  numbers.set(depth,16);
  let at = 18;
  for (const {node,geometry,instances,world,skin,palette} of cast) {
    arrays.push(geometry.vertices,geometry.indices,node.matrices);
    // Different poses can fit exactly the same light projection.
    if (skin) arrays.push(node.id,skin,palette.revision);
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
const glslHard = head => `${head}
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
// The soft filter. Its tent weighs each texel by its distance from the receiver
// and reaches softness texels along each axis. One bilinear comparison covers
// two texels, so TAPS by TAPS of them cover every texel of the largest tent
// exactly, without noise or gaps.
//
// Bias: each comparison has its own depth. It follows the receiver's plane
// toward the sun, plus a clearance for the bilinear texels, which are at most
// one away along each axis. Nothing moves along the normal, because that would
// move the edge of the shadow. On top, the depth rises by CONE texels per texel
// in every direction. Without this, the lit sides of a crease shade each other,
// and the facets of a finely curved mesh show. The plane of a facet almost along
// the light would reach over the next fold, so GRAZE limits its slope. A flat
// floor therefore shades itself a little if the sun is less than 6 degrees high.
//
// The blur fades out over the last TAPS texels of the map. There it would need
// texels from outside. These all lie in the margin around the covered sphere.
const glslSoft = head => `vec2 tent(float near) { // the weight of two texels, and where to read both
  float a = max(1.-abs(near)/softness,0.), b = max(1.-abs(near+1.)/softness,0.);
  return vec2(a+b,near+b/max(a+b,1e-6));
}
${head}
  n /= max(max(abs(n.x),max(abs(n.y),abs(n.z))),1e-30);
  n /= max(length(n),.5);
  float texel = 2./shadow.z;
  float border = (1.-max(abs(inLight.x),abs(inLight.y)))/texel;
  if (border <= 0.) return 1.;
  vec3 plane = vec3(-n.xy,abs(n.x)+abs(n.y)+shadow.w)/max(n.z,${GRAZE}); // slope and clearance
  vec2 at = (.5+.5*inLight.xy)*shadow.z, first = floor(at-.5)-${TAPS-1}.+.5-at;
  float sum = 0., total = 0.;
  for (int j = 0; j < ${TAPS}; j++) {
    vec2 y = tent(first.y+float(2*j));
    if (y.x <= 0.) continue;
    for (int i = 0; i < ${TAPS}; i++) {
      vec2 x = tent(first.x+float(2*i));
      vec2 d = vec2(x.y,y.y);
      float z = inLight.z+texel*(plane.z+max(dot(plane.xy,d),0.)+${CONE}.*length(d));
      sum += x.x*y.x*textureLod(shadowMap,vec3((at+d)/shadow.z,min(shadow.x-shadow.y*z,1.)),0.);
      total += x.x*y.x;
    }
  }
  return mix(1.,sum/total,min(border/${TAPS}.,1.));
}
`;
export const glslShadow = soft => `
in vec3 inLight;
uniform highp sampler2DShadow shadowMap;
uniform vec4 shadow; // depth offset and scale, map size, bias
uniform int shadowSun;
${soft ? 'uniform float softness; // reach of the filter in texels\n' : ''}float visibility;
vec3 lit(int i) { return i == shadowSun ? sun[i]*visibility : sun[i]; }
${(soft ? glslSoft : glslHard)(`float seen() {
  vec3 n = cross(dFdx(inLight),dFdy(inLight));`)}`;
const wgslHard = head => `${head}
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
const wgslSoft = head => `fn tent(near: f32) -> vec2f { // the weight of two texels, and where to read both
  let a = max(1-abs(near)/shadow.softness,0); let b = max(1-abs(near+1)/shadow.softness,0);
  return vec2f(a+b,near+b/max(a+b,1e-6));
}
${head}
  n /= max(largest(n),1e-30);
  n /= max(length(n),.5);
  let size = shadow.settings.z; let texel = 2/size;
  let border = (1-max(abs(inLight.x),abs(inLight.y)))/texel;
  if (border <= 0) { return 1; }
  // Map rows run downward, so y changes its sign.
  let plane = vec3f(-n.x,n.y,abs(n.x)+abs(n.y)+shadow.settings.w)/max(n.z,${GRAZE}); // slope and clearance
  let at = (.5+vec2f(.5,-.5)*inLight.xy)*size; let first = floor(at-.5)-${TAPS-1}+.5-at;
  var sum = 0f; var total = 0f;
  for (var j = 0; j < ${TAPS}; j++) {
    let y = tent(first.y+f32(2*j));
    if (y.x <= 0) { continue; }
    for (var i = 0; i < ${TAPS}; i++) {
      let x = tent(first.x+f32(2*i));
      let d = vec2f(x.y,y.y);
      let z = inLight.z+texel*(plane.z+max(dot(plane.xy,d),0)+${CONE}*length(d));
      sum += x.x*y.x*textureSampleCompareLevel(shadowMap,shadowSampler,(at+d)/size,min(shadow.settings.x-shadow.settings.y*z,1));
      total += x.x*y.x;
    }
  }
  return mix(1,sum/total,min(border/${TAPS},1));
}
`;
export const wgslShadow = soft => `
struct Shadow { toLight: mat4x4f, settings: vec4f, sun: f32${soft ? ', softness: f32' : ''} } // depth offset and scale, map size, bias
@group(1) @binding(0) var<uniform> shadow: Shadow;
@group(2) @binding(0) var shadowMap: texture_depth_2d;
@group(2) @binding(1) var shadowSampler: sampler_comparison;
var<private> visibility: f32;
fn lit(i: i32) -> vec3f { return frame.sun[i].xyz*select(1,visibility,i == i32(shadow.sun)); }
${soft ? wgslSoft(`fn seen(inLight: vec3f) -> f32 {
  var n = cross(dpdy(inLight),dpdx(inLight));`) : wgslHard(`fn seen(inLight: vec3f) -> f32 {
  // Pixel rows run downward here, and upward in GLSL.
  var n = cross(dpdy(inLight),dpdx(inLight));`)}`;

// Several shadows use the same filters, once for each light. The names of light
// k end in k. Each filter starts from the cross product of the derivatives of
// its light space position, which main takes before anything branches, and it
// reads no texels for a surface that faces away from its light.
const numbered = (text, k) => text.replace(/(?<![.\w])(shadow|shadowMap|shadowSun|softness|seen|tent|inLight)\b/g,'$1'+k);
const filters = filter => filter.split('+').map(f => f === 'soft');
export const glslShadows = filter => `
${filters(filter).map((soft,k) => numbered(`in vec3 inLight;
uniform highp sampler2DShadow shadowMap;
uniform vec4 shadow;
uniform int shadowSun;
${soft ? 'uniform float softness;\n' : ''}`,k)).join('')}vec4 visibility;
vec3 lit(int i) { return sun[i]*visibility[i]; }
${filters(filter).map((soft,k) => numbered((soft ? glslSoft : glslHard)(`float seen(vec3 n) {
  if (dot(shadingNormal,toSun[shadowSun]) <= 0.) return 1.;`),k)).join('')}void look() {
${filters(filter).map((_,k) => `  vec3 n${k} = cross(dFdx(inLight${k}),dFdy(inLight${k}));\n`).join('')}  visibility = vec4(1.);
${filters(filter).map((_,k) => `  visibility[shadowSun${k}] = seen${k}(n${k});\n`).join('')}}
`;
export const wgslShadows = filter => `
struct Shadow { toLight: mat4x4f, settings: vec4f, sun: f32, softness: f32 }
${filters(filter).map((_,k) => `@group(1) @binding(${k}) var<uniform> shadow${k}: Shadow;
@group(2) @binding(${k}) var shadowMap${k}: texture_depth_2d;
`).join('')}@group(2) @binding(${filters(filter).length}) var shadowSampler: sampler_comparison;
var<private> visibility: vec4f;
fn lit(i: i32) -> vec3f { return frame.sun[i].xyz*visibility[i]; }
${filters(filter).map((soft,k) => numbered((soft ? wgslSoft : wgslHard)(`fn seen(inLight: vec3f, facet: vec3f, normal: vec3f) -> f32 {
  if (dot(normal,frame.toSun[i32(shadow.sun)].xyz) <= 0) { return 1; }
  var n = facet;`),k)).join('')}fn look(in: Varyings) {
  // Pixel rows run downward here, and upward in GLSL.
${filters(filter).map((_,k) => `  let n${k} = cross(dpdy(in.inLight${k}),dpdx(in.inLight${k}));\n`).join('')}  visibility = vec4f(1);
${filters(filter).map((_,k) => `  visibility[i32(shadow${k}.sun)] = seen${k}(in.inLight${k},n${k},in.normal);\n`).join('')}}
`;
