// Kern's solar cell and blanket maps for ?shading=pbr&surfaces=1. The maps
// come from ../surfaces once per page. Both APIs upload the same bytes, and a
// restored context or device uploads them again without another Kern call.
import {openLibrary} from '../../../wasm64/host.mjs';

export const MAP_TEXELS = 512, MAP_LAYERS = 2;
// A solar cell is about 15 cm wide. A tile holds four by four of them.
const CELL = .15, CELLS = 4;
// A blanket tile is 1.2 m wide, or as near as fits evenly around a cylinder.
const BLANKET = 1.2;
// Parts thinner than this in two directions keep their plain material.
const SMALLEST = .2;
// What the full range of a height map spans, in meters.
const DEPTH = [.002,.05];

// Layers of both textures. Registry material, generator material and seed.
const LAYERS = [{id:24,material:0,seed:7},{id:23,material:1,seed:7}];
const BLOCK = 10; // The registry's unit box. Every other shape is a lathe.

// The maps layer of a draw, or -1, and whether it wraps around Z.
export function surfaceOf({node, geometry}) {
  if (geometry.stride < 8) throw Error('Surface maps need texture coordinates');
  return {layer:LAYERS.findIndex(each => each.id === node.material),turned:geometry.id === BLOCK ? 0 : 1};
}

const linear = Float64Array.from({length:256},(_,i) => i <= 10 ? i/255/12.92 : ((i/255+.055)/1.055)**2.4);
const encoded = x => Math.round(255*(x <= .0031308 ? 12.92*x : 1.055*x**(1/2.4)-.055));

// Halve a tile. Colors average as light. Heights average as 16-bit numbers,
// which a GPU would not do, as it rounds each byte separately.
export function halve(from, size, relief) {
  const half = size/2, to = new Uint8Array(half*half*4);
  for (let y = 0; y < half; y++) for (let x = 0; x < half; x++) {
    const i = 4*(2*y*size+2*x), at = [i,i+4,i+4*size,i+4*size+4], o = 4*(y*half+x);
    const mean = value => (value(at[0])+value(at[1])+value(at[2])+value(at[3]))/4;
    if (relief) {
      const height = Math.round(mean(j => from[j]*256+from[j+2]));
      to[o] = height>>8;
      to[o+1] = Math.round(mean(j => from[j+1]));
      to[o+2] = height&255;
    } else for (let k = 0; k < 3; k++) to[o+k] = encoded(mean(j => linear[from[j+k]]));
    to[o+3] = 255;
  }
  return to;
}

// Every mip level of both textures. A level holds its layers one after another.
export function createMaps(wasm, size = MAP_TEXELS) {
  const library = openLibrary(wasm,{surface_bytes:['u32'],surface_generate:['u32','u32','u32','usize','u32']},
    'wasm32',{surface_bytes:'u32',surface_generate:'i32'});
  const bytes = library.call('surface_bytes',size), output = library.reserve(bytes);
  const albedo = [], relief = [];
  LAYERS.forEach(({material,seed},layer) => {
    if (library.call('surface_generate',material,size,seed,output,bytes) !== bytes) throw Error('Kern could not generate the surface maps');
    const both = library.view(output,bytes).slice();
    for (const [levels,tile] of [[albedo,both.subarray(0,bytes/2)],[relief,both.subarray(bytes/2)]]) {
      for (let s = size, data = tile, k = 0; s >= 1; s /= 2, k++) {
        levels[k] ??= {size:s,data:new Uint8Array(s*s*4*MAP_LAYERS)};
        levels[k].data.set(data,layer*s*s*4);
        if (s > 1) data = halve(data,s,levels === relief);
      }
    }
  });
  return {size,albedo,relief};
}

// In the GLSL that pbr.mjs can translate, like the lighting.
//
// Maps follow real size, not the 0 to 1 coordinates of each part. 'p' and 'n'
// are in the part's own axes, 'n' after scaling, and 'size' is the length of
// those axes in meters: a box's sides, or a lathe's radius, radius and depth.
export const mappingSource = `
// The axis a face is seen along: 0, 1 or 2, or 3 for around a lathe. It is the
// same over a whole triangle, so coordinates interpolate without a seam.
float facing(vec3 n, float turned) {
  vec3 a = abs(n);
  if (turned > .5) { return 2.+step(a.z,length(n.xy)); }
  if (a.z >= max(a.x,a.y)) { return 2.; }
  return step(a.x,a.y);
}
// Solar cells belong on the two large faces. Small parts stay plain.
float mapped(vec3 size, float side, float layer, float turned) {
  if (layer < .5) { return step(1.5,side); }
  vec3 wide = size*vec3(1.+turned,1.+turned,1.);
  float middle = wide.x+wide.y+wide.z-max(wide.x,max(wide.y,wide.z))-min(wide.x,min(wide.y,wide.z));
  return step(${SMALLEST},middle);
}
// Tiles around a lathe. A whole number closes the seam.
float rounds(float radius) { return max(1.,floor(6.2831853*radius/${BLANKET}+.5)); }
// Gradients of the map coordinates, in tiles per meter along the part's axes.
vec3 alongU(vec3 p, vec3 size, float side, float layer) {
  if (layer < .5) { return vec3(max(1.,floor(size.x/${CELL}+.5))/(${CELLS}.*size.x),0.,0.); }
  if (side > 2.5) { return vec3(-p.y,p.x,0.)*(rounds(size.x)/(6.2831853*size.x*dot(p.xy,p.xy))); }
  if (side < .5) { return vec3(0.,1./${BLANKET},0.); }
  return vec3(1./${BLANKET},0.,0.);
}
vec3 alongV(vec3 size, float side, float layer) {
  if (layer < .5) { return vec3(0.,max(1.,floor(size.y/${CELL}+.5))/(${CELLS}.*size.y),0.); }
  // The same scale as around the lathe, so folds keep their proportions.
  if (side > 2.5) { return vec3(0.,0.,rounds(size.x)/(6.2831853*size.x)); }
  if (side > 1.5) { return vec3(0.,1./${BLANKET},0.); }
  return vec3(0.,0.,1./${BLANKET});
}
// 'turn' is Kern's own U, which runs once around a lathe and is split at the seam.
vec2 mapPoint(vec3 p, vec3 size, float side, float layer, float turn) {
  vec3 q = (p+vec3(.5))*size;
  float u = dot(alongU(p,size,side,layer),q);
  if (side > 2.5) { u = turn*rounds(size.x); }
  return vec2(u,dot(alongV(size,side,layer),q));
}
// Foil of the same shape and size still gets its own folds. 'part' counts the
// instances of a draw. Each moves its tile by whole quilted pockets, which are
// 1/4 by 1/2 tile, and may mirror it. Seams and stitches repeat with the
// pockets and are symmetric, so they stay where they were. The folds do not.
// The 32 variants are exact in binary. An odd factor visits them all and sets
// neighbors apart. Solar cells never vary.
vec2 phase(float part, float layer) {
  float k = 13.*part;
  return layer*vec2(fract(k/4.),.5*floor(2.*fract(k/8.)));
}
vec2 mirror(float part, float layer) {
  float k = 13.*part;
  return vec2(1.)-2.*layer*floor(2.*fract(vec2(k/16.,k/32.)));
}`;
// 'reliefAt' samples the map, which each API declares for itself.
export const reliefSource = `
// Slope of the surface per unit of U and V in meters, then its roughness.
vec3 relief(vec2 p, float layer) {
  float e = .5/${MAP_TEXELS}.;
  vec3 a = reliefAt(p-vec2(e,0.),layer);
  vec3 b = reliefAt(p+vec2(e,0.),layer);
  vec3 c = reliefAt(p-vec2(0.,e),layer);
  vec3 d = reliefAt(p+vec2(0.,e),layer);
  vec2 rise = vec2(b.x-a.x,d.x-c.x)*256.+vec2(b.z-a.z,d.z-c.z);
  return vec3(rise*(${MAP_TEXELS}./257.*mix(${DEPTH[0]},${DEPTH[1]},layer)),(a.y+b.y+c.y+d.y)*.25);
}
vec3 raised(vec3 n, vec3 v, vec2 rise, vec3 gradientU, vec3 gradientV) {
  vec3 g = gradientU*rise.x+gradientV*rise.y;
  vec3 m = normalize(n-g+n*dot(g,n));
  // A fold that faces away from the eye would be hidden by the one before it.
  return normalize(m+v*max(.01-dot(m,v),0.));
}`;
