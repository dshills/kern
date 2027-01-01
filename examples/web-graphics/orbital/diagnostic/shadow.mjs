// Shadow maps for ?shading=pbr&shadows=1. Each vehicle, a direct child of the
// scene root, gets one layer that fits it and moves with it. Its texels stay
// put on its own hardware, so its shadows do not crawl as it flies. A vehicle
// samples only its own layer, which also holds whatever stands sunward of it.
import {identity, cross, multiply, local} from './scene.mjs';

export const LAYERS = 2, MAP_SIZE = 2048;
// The full host's plumes are light, so they neither cast nor catch shadows.
const PLUME = 32;
// Filtering reaches two texels each way, and the offset under two more.
const MARGIN = 4, TEXELS = MAP_SIZE-2*MARGIN;

// In the GLSL that pbr.mjs can translate. 'tap' is a filtered comparison,
// which each API declares for itself.
export const receiverSource = `
// Move a receiver off its surface far enough that the filter, at most 2*sqrt(2)
// texels from the center to a corner, never meets the surface's own plane.
vec3 receiver(vec3 p, vec3 n, vec3 l, float texel) {
  float c = dot(n,l);
  return p+n*(2.83*texel*sqrt(max(1.-c*c,0.)))+l*(.5*texel);
}`;
export const sunlightSource = `
// The sun is half a degree wide, which blurs a shadow cast from 8 m by 7 cm.
// The station's texels are 2.5 cm, so these samples blur about as much.
float sunlight(vec3 q, float layer) {
  float sum = 0.;
  for (int y = -1; y < 2; y++) {
    for (int x = -1; x < 2; x++) {
      sum += tap(vec3(q.xy+vec2(float(x),float(y))/${MAP_SIZE}.,q.z),layer);
    }
  }
  return sum/9.;
}`;

const empty = () => ({low:[Infinity,Infinity,Infinity],high:[-Infinity,-Infinity,-Infinity]});
function include(box, p) {
  for (let k = 0; k < 3; k++) {
    box.low[k] = Math.min(box.low[k],p[k]);
    box.high[k] = Math.max(box.high[k],p[k]);
  }
}
const turned = (m,[x,y,z]) => [0,1,2].map(r => m[r]*x+m[r+4]*y+m[r+8]*z);
const moved = (m,p) => turned(m,p).map((x,k) => x+m[12+k]);
const corners = ({low,high}) => Array.from({length:8},(_,i) => low.map((x,k) => i>>k&1 ? high[k] : x));

// Records are replaced when they change, so their identity keys each box.
const shapes = new WeakMap(), batches = new WeakMap();
function shapeBox(geometry) {
  let box = shapes.get(geometry);
  if (!box) {
    shapes.set(geometry,box = empty());
    const {vertices,stride} = geometry;
    for (let i = 0; i < vertices.length; i += stride) include(box,vertices.subarray(i,i+3));
  }
  return box;
}
function nodeBox(node, geometry) {
  if (!node.matrices) return shapeBox(geometry);
  let item = batches.get(node);
  if (item?.geometry !== geometry) {
    batches.set(node,item = {geometry,box:empty()});
    const points = corners(shapeBox(geometry));
    for (let i = 0; i < node.matrices.length; i += 16) {
      const m = node.matrices.subarray(i,i+16);
      for (const p of points) include(item.box,moved(m,p));
    }
  }
  return item.box;
}

// The layers to draw this frame. 'matrix' takes world space to texture
// coordinates and depth, all from 0 to 1, with depth growing away from the sun.
// 'layerOf' gives each draw's layer, or -1 if it is always lit.
export function collectShadows(objects, draws, {toSun, sun}) {
  // The brightest light is the sun. The other stands in for broad planetshine.
  const power = i => sun[3*i]+sun[3*i+1]+sun[3*i+2];
  let key = 0;
  for (let i = 1; 3*i < sun.length; i++) if (power(i) > power(key)) key = i;
  if (!power(key)) return {key,layers:[],layerOf:draws.map(() => -1)};
  const toward = [...toSun.subarray(3*key,3*key+3)];
  const aside = Math.abs(toward[1]) < .9 ? [0,1,0] : [1,0,0];
  const u = cross(aside,toward), size = Math.hypot(...u), right = u.map(x => x/size), up = cross(toward,right);
  const axes = [right,up,toward], along = (axis,p) => axis[0]*p[0]+axis[1]*p[1]+axis[2]*p[2];

  const vehicles = new Map(), places = new Map([[0,{relative:identity}]]);
  const vehicleOf = draws.map(() => undefined), indexOf = new Map(draws.map(({node},i) => [node,i]));
  for (const r of objects.values()) { // Parents precede children.
    if (r.parent === undefined) continue;
    const parent = places.get(r.parent), own = r.transform ? local(r.transform) : identity;
    const place = r.parent ? {root:parent.root,relative:multiply(parent.relative,own)} : {root:{id:r.id,world:own},relative:identity};
    places.set(r.id,place);
    const index = indexOf.get(r);
    if (index === undefined || r.material === PLUME) continue;
    let vehicle = vehicles.get(place.root.id);
    if (!vehicle) vehicles.set(place.root.id,vehicle = {world:place.root.world,box:empty(),draws:[]});
    for (const p of corners(nodeBox(r,draws[index].geometry))) include(vehicle.box,moved(place.relative,p));
    vehicle.draws.push(draws[index]);
    vehicleOf[index] = vehicle;
  }
  const list = [...vehicles.values()];
  if (list.length > LAYERS) throw Error('The diagnostic shadows support '+LAYERS+' vehicles');
  for (const vehicle of list) {
    // Turn first and translate last, so moving never changes the layer's size.
    const box = empty(), m = vehicle.world;
    for (const p of corners(vehicle.box)) include(box,axes.map(axis => along(axis,turned(m,p))));
    const at = axes.map(axis => along(axis,m.slice(12,15)));
    vehicle.texel = Math.max(box.high[0]-box.low[0],box.high[1]-box.low[1])/TEXELS;
    vehicle.center = [0,1].map(k => at[k]+(box.low[k]+box.high[k])/2);
    vehicle.low = box.low.map((x,k) => x+at[k]);
    vehicle.high = box.high.map((x,k) => x+at[k]);
  }
  const layers = list.map(vehicle => {
    const {texel,center,low} = vehicle, half = texel*MAP_SIZE/2;
    // Another vehicle matters if it covers part of the layer from the sunny side.
    const casters = list.filter(other => other === vehicle || other.high[2] > low[2] &&
      [0,1].every(k => other.low[k] < center[k]+half && other.high[k] > center[k]-half));
    const top = Math.max(...casters.map(c => c.high[2]))+MARGIN*texel, bottom = low[2]-MARGIN*texel;
    const matrix = new Float32Array(16);
    const row = (r, axis, scale, offset) => [...axis.map(x => x*scale),offset].forEach((x,c) => { matrix[4*c+r] = x; });
    row(0,right,.5/half,.5-center[0]*.5/half);
    row(1,up,.5/half,.5-center[1]*.5/half);
    row(2,toward,-1/(top-bottom),top/(top-bottom));
    matrix[15] = 1;
    return {matrix,texel,draws:casters.flatMap(c => c.draws)};
  });
  return {key,layers,layerOf:vehicleOf.map(vehicle => list.indexOf(vehicle))};
}

// Casters are drawn again, from buffers already uploaded.
export function countShadows({layers}, stats) {
  for (const {draws} of layers) for (const {geometry,instances} of draws) {
    stats.draws++;
    stats.instances += instances;
    stats.triangles += instances*geometry.indices.length/3;
  }
}
