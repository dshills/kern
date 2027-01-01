// Numeric admission for registry-validated PAL1 leaves. Fit shadows with the
// returned world boxes before checking the final camera and light uniforms.
// Neither step publishes state or qualifies a shader, material or device.
import {affineBounds, posedBounds} from './palette-bounds.mjs';
import {cross, identity, local, multiply} from './scene.mjs';
import {shadowList} from './shadow.mjs';

const tiny = 2**-126, max = (2-2**-23)*2**127;
const row = (m,i) => [m[i],m[i+4],m[i+8],m[i+12]];
const rows = m => [...row(m,0),...row(m,1),...row(m,2)];

// Composition and cofactors run in f64 in scene.mjs. Even there require
// absolute partial sums to fit f32, with room for four products and adds.
function admit(value, stage) {
  if (!(value*(1+2**-19) <= max)) throw RangeError('Unsafe PAL1 '+stage);
}

function compose(parent, transform) {
  const child = local(transform);
  for (let c = 0; c < 16; c += 4) {
    for (let r = 0; r < 3; r++) {
      let magnitude = 0;
      for (let j = 0; j < 4; j++) magnitude += Math.abs(parent[r+4*j]*child[c+j]);
      admit(magnitude,'ancestor composition');
    }
  }
  return multiply(parent,child);
}

// Match scene.mjs normals(). For a matrix scaled to max entry 1, the
// product of its two largest singular values is <= ||M||_F^2 <= 9.
// det > 1e-4 therefore leaves > 1e-5 minimum stretch, well above row
// rounding (< 2e-6 in norm for unit directions, including FTZ). Reject
// ill-conditioned transforms even if a particular normal might survive.
function checkBasis(m) {
  const [a,b,c,d,e,f,g,h,i] = m;
  const det = a*(e*i-f*h)+b*(f*g-d*i)+c*(d*h-e*g);
  if (!(det > 1e-4)) throw RangeError('Unsafe PAL1 direction basis');
}

function normalMatrix(world) {
  const a = world.slice(0,3), b = world.slice(4,7), c = world.slice(8,11);
  const scale = Math.max(...[...a,...b,...c].map(Math.abs));
  // ||world||_F <= 3*scale. Include squared tangent length as well
  // as every two-product cofactor, allowing for the model's 1.01 bound.
  admit(10*scale*scale,'normal cofactors and tangent length');
  if (!(scale >= tiny)) throw RangeError('Unsafe PAL1 world scale');
  checkBasis([...a,...b,...c].map(x => x/scale));
  const cofactors = [...cross(b,c),...cross(c,a),...cross(a,b)];
  const largest = Math.max(...cofactors.map(Math.abs));
  if (!(largest >= tiny)) throw RangeError('Unsafe PAL1 normal divisor');
  const normal = cofactors.map(x => x/largest);
  checkBasis(normal);
  return Object.freeze(normal);
}

// Rebuild placement from the complete ancestor chain each time. Only the
// model-space helper can reuse a result across candidate snapshots.
export function paletteDraws(objects) {
  const worlds = new Map([[0,identity]]);
  function placement(id) {
    if (worlds.has(id)) return worlds.get(id);
    const group = objects.get(id), parent = placement(group.parent);
    const world = group.transform ? compose(parent,group.transform) : parent;
    worlds.set(id,world);
    return world;
  }
  const draws = [];
  for (const node of objects.values()) {
    if (node.op !== 20) continue;
    const skin = objects.get(node.skin), geometry = objects.get(skin.geometry);
    const palette = objects.get(node.palette), modelBox = posedBounds(skin,geometry,palette);
    const world = Object.freeze([...placement(node.parent)]);
    const worldNormal = normalMatrix(world);
    // Include host placement (picking) and the narrowed shader coefficients.
    const host = affineBounds(modelBox,rows(world));
    const gpu = affineBounds(modelBox,rows(world.map(Math.fround)));
    const worldBox = Object.freeze({
      min:Object.freeze(host.min.map((x,i) => Math.min(x,gpu.min[i]))),
      max:Object.freeze(host.max.map((x,i) => Math.max(x,gpu.max[i]))),
    });
    draws.push(Object.freeze({node,geometry,skin,palette,modelBox,world,worldNormal,worldBox}));
  }
  return Object.freeze(draws);
}

function projection(matrix) {
  if (matrix?.length !== 16) throw Error('Expected PAL1 projection matrix');
  const m = Array.from(matrix,Math.fround);
  if (!m.every(Number.isFinite)) throw RangeError('Unsafe PAL1 projection');
  return m;
}

// Check clip coordinates before fixed-function clipping. No shader divides
// by camera w. A box crossing the eye plane need not be discarded.
export function checkPaletteViews(draws, viewProjection, shadow) {
  const camera = projection(viewProjection);
  const xyz = rows(camera), w = [...row(camera,3),0,0,0,0,0,0,0,0];
  const lights = shadowList(shadow).map(({matrix,depth}) => {
    const [offset,scale] = Array.from(depth,Math.fround);
    if (!(scale >= tiny && Number.isFinite(scale) && Number.isFinite(offset))) {
      throw RangeError('Unsafe PAL1 light depth');
    }
    return {matrix:rows(projection(matrix)),offset,scale};
  });
  for (const {worldBox} of draws) {
    affineBounds(worldBox,xyz);
    affineBounds(worldBox,w);
    for (const {matrix,offset,scale} of lights) {
      const light = affineBounds(worldBox,matrix);
      const z = Math.max(Math.abs(light.min[2]),Math.abs(light.max[2]));
      // Cover offset-scale*z and GL's 2*(offset-scale*z)-1, including
      // doubling either operand first, FTZ on z and cancellation.
      admit(2*Math.max(scale, Math.abs(offset)+scale*(z+tiny))+1,'light depth');
    }
  }
}
