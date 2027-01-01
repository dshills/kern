// A double precision reference for &surfaces=1. It finds each pixel's place on
// its part from the host's Three.js matrices and samples Kern's tiles itself,
// at full size. It shares no code with the shaders or with surface.mjs.
import {openLibrary} from '../../../examples/wasm64/host.mjs';

const SOLAR = 24, FOIL = 23, BOX = 10, SIZE = 512, TILE = 1.2, CELL = .15;
const DEPTH = {[SOLAR]:.002,[FOIL]:.05};
const dot = (a,b) => a[0]*b[0]+a[1]*b[1]+a[2]*b[2];
const unit = v => v.map(x => x/Math.hypot(...v));
const sum = (...terms) => [0,1,2].map(k => terms.reduce((total,[v,s]) => total+v[k]*s,0));

export function generate(wasm) {
  const library = openLibrary(wasm,{surface_generate:['u32','u32','u32','usize','u32']},'wasm32',{surface_generate:'i32'});
  const bytes = SIZE*SIZE*8, at = library.reserve(bytes);
  return Object.fromEntries([[SOLAR,0],[FOIL,1]].map(([id,material]) => {
    if (library.call('surface_generate',material,SIZE,7,at,bytes) !== bytes) throw Error('No tile');
    const both = library.view(at,bytes).slice();
    return [id,{albedo:both.subarray(0,bytes/2),relief:both.subarray(bytes/2)}];
  }));
}

// Where a part's surface lies on its tile, or nothing if it stays plain. 'u'
// and 'v' count tiles. 'U' and 'V' are their gradients along the part's axes.
export function place({material, geometry, size}, point, normal) {
  const [w,h,d] = size, box = geometry === BOX, n = normal.map(Math.abs);
  const meters = point.map((x,k) => (x+.5)*size[k]);
  const flat = (a,b) => {
    const axis = k => [0,1,2].map(i => i === k ? 1/TILE : 0);
    return {side:3-a-b,u:meters[a]/TILE,v:meters[b]/TILE,U:axis(a),V:axis(b)};
  };
  if (material === SOLAR) {
    if (n[2] < Math.max(n[0],n[1])) return;
    const columns = Math.max(1,Math.round(w/CELL)), rows = Math.max(1,Math.round(h/CELL));
    return {side:2,u:(point[0]+.5)*columns/4,v:(point[1]+.5)*rows/4,U:[columns/4/w,0,0],V:[0,rows/4/h,0]};
  }
  const extents = box ? size : [2*w,2*h,d];
  if (material !== FOIL || [...extents].sort((a,b) => a-b)[1] < .2) return;
  if (box) return n[2] >= Math.max(n[0],n[1]) ? flat(0,1) : n[0] > n[1] ? flat(1,2) : flat(0,2);
  if (n[2] > Math.hypot(n[0],n[1])) return flat(0,1);
  const around = 2*Math.PI*w, tiles = Math.max(1,Math.round(around/TILE)), radius = Math.hypot(point[0],point[1]);
  // U is linear along each of the 48 flat sides, not in the angle.
  const sides = (Math.atan2(point[1],point[0])/(2*Math.PI)+1)%1*48, side = Math.floor(sides), half = Math.PI/48;
  const turn = (side+.5+Math.tan((sides-side-.5)*2*half)/(2*Math.tan(half)))/48;
  return {side:3,u:turn*tiles,v:meters[2]*tiles/around,
    U:[-point[1],point[0],0].map(x => x/radius*tiles/around/radius),V:[0,0,tiles/around]};
}

// The part under a pixel, in its own axes.
function locate(surface, world, normal) {
  const columns = [0,4,8].map(c => surface.matrix.slice(c,c+3)), size = columns.map(c => Math.hypot(...c));
  const axes = columns.map(unit), offset = world.map((x,k) => x-surface.matrix[12+k]);
  const part = {material:surface.material,geometry:surface.geometry,size};
  const at = place(part,axes.map((axis,k) => dot(axis,offset)/size[k]),axes.map(axis => dot(axis,normal)));
  return at && {...vary(at,part.material,surface.part),axes};
}

// How a tile lies on the instance 'part' of a batch: moved by 'pockets', which
// are a quarter by half a tile, and mirrored where 'flip' is true.
export function variant(part) {
  const bits = part*13%32;
  return {pockets:[bits&3,bits>>2&1],flip:[!!(bits&8),!!(bits&16)]};
}
// Keeps 'turn', the unvaried place around a lathe, to find the seam.
export function vary(at, material, part) {
  const {u,v,U,V} = at;
  if (material !== FOIL) return {...at,turn:u};
  const {pockets:[across,down],flip:[left,up]} = variant(part);
  return {...at,turn:u,u:across/4+(left ? -u : u),v:down/2+(up ? -v : v),
    U:left ? U.map(x => -x) : U,V:up ? V.map(x => -x) : V};
}

const linear = x => x <= .04045 ? x/12.92 : ((x+.055)/1.055)**2.4;
function sample(data, u, v, read) {
  const x = u*SIZE-.5, y = v*SIZE-.5, x0 = Math.floor(x), y0 = Math.floor(y), fx = x-x0, fy = y-y0;
  const at = (i,j) => read(data,4*(((j%SIZE+SIZE)%SIZE)*SIZE+(i%SIZE+SIZE)%SIZE));
  return at(x0,y0)*(1-fx)*(1-fy)+at(x0+1,y0)*fx*(1-fy)+at(x0,y0+1)*(1-fx)*fy+at(x0+1,y0+1)*fx*fy;
}
const height = (data,i) => (data[i]*256+data[i+2])/65535;
const channel = k => (data,i) => data[i+k]/255;

// Replaces a pixel's shading inputs by what the maps give there. Adds 'flat',
// the plain normal. 'texels' is the pixel's size on the map. It is undefined
// at the edge of a face. Above 1 the GPU reads smaller mip levels instead.
export function createSurfaceReader(tiles, {width, inputs, owner, surfaces}) {
  const find = i => inputs[i] && locate(surfaces[owner[i]],inputs[i].world,inputs[i].normal);
  return i => {
    const input = inputs[i], at = find(i), surface = surfaces[owner[i]];
    if (!at) return {...input,flat:input.normal,mapped:false};
    const steps = [i+1,i+width].map(j => {
      const next = owner[j] === owner[i] && find(j);
      return next?.side === at.side ? next : undefined;
    });
    const wrap = x => x-Math.round(x); // A lathe's U starts over at the seam.
    const around = at.side === 3 ? surface.turns ??= Math.max(1,Math.round(2*Math.PI*Math.hypot(...surface.matrix.slice(0,3))/TILE)) : 0;
    const texels = steps.every(Boolean) ? SIZE*Math.hypot(...steps.flatMap(s =>
      [around ? around*wrap((s.u-at.u)/around) : s.u-at.u,s.v-at.v])) : undefined;
    const {albedo,relief} = tiles[surface.material], {u,v} = at, e = .5/SIZE;
    const rise = (du,dv) => (sample(relief,u+du,v+dv,height)-sample(relief,u-du,v-dv,height))*SIZE*DEPTH[surface.material];
    const world = gradient => sum(...gradient.map((x,k) => [at.axes[k],x]));
    const slope = sum([world(at.U),rise(e,0)],[world(at.V),rise(0,e)]), n = input.normal;
    let normal = unit(sum([n,1+dot(slope,n)],[slope,-1]));
    const facing = dot(normal,input.view);
    if (facing < .01) normal = unit(sum([normal,1],[input.view,.01-facing]));
    const roughness = [[e,0],[-e,0],[0,e],[0,-e]].reduce((total,[a,b]) => total+sample(relief,u+a,v+b,channel(1)),0)/4;
    const color = [0,1,2].map(k => sample(albedo,u,v,(data,i) => linear(data[i+k]/255)));
    return {...input,normal,flat:n,roughness,mapped:true,texels,turn:around && at.turn/around,
      albedo:surface.material === SOLAR ? color : color.map((x,k) => x*input.albedo[k])};
  };
}
