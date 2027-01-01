// PAL1 model-space preflight for immutable, registry-validated records.
// Evaluate four row dots, then blend their results with the decoded weights.
// A shader that blends matrices first needs a separate intermediate proof.
// These boxes say nothing about ancestor composition, normal matrices,
// camera/light projection, depth conversion or shadow fitting. Recheck those
// against the current placement and views even when the pose is cached.
const MAX = (2-2**-23)*2**127, TINY = 2**-126, U = 2**-23;
const binds = new WeakMap(), poses = new WeakMap();
const empty = () => ({min:[Infinity,Infinity,Infinity], max:[-Infinity,-Infinity,-Infinity]});
function freeze({min,max}) {
  return Object.freeze({min:Object.freeze(min), max:Object.freeze(max)});
}
function include(box, vertices, i) {
  for (let k = 0; k < 3; k++) {
    box.min[k] = Math.min(box.min[k],vertices[i+k]);
    box.max[k] = Math.max(box.max[k],vertices[i+k]);
  }
}

export function bindBoxes(skin, geometry) {
  const cached = binds.get(skin);
  if (cached?.geometry === geometry) return cached.value;
  const {jointCount,vertexCount,joints,weights} = skin, {vertices,stride} = geometry;
  if (skin.geometry !== geometry.id || vertices.length !== vertexCount*stride ||
      joints.length !== 4*vertexCount || weights.length !== joints.length) {
    throw Error('Mismatched PAL1 bind geometry');
  }
  const boxes = Array(jointCount).fill(null);
  let padding = null;
  for (let v = 0; v < vertexCount; v++) {
    let sum = 0;
    for (let i = 4*v; i < 4*v+4; i++) {
      const w = weights[i];
      if (!(w >= 0)) throw Error('Invalid PAL1 weight');
      sum += w;
      if (w > 0) include(boxes[joints[i]] ??= empty(), vertices, v*stride);
      else {
        // Branchless shaders may evaluate joint zero before multiplying by zero.
        include(padding ??= empty(), vertices, v*stride);
        break; // Canonical zero tail.
      }
    }
    // The decoder has already divided by the f64 sum and narrowed once.
    if (!(Math.abs(sum-1) <= U)) throw Error('Expected normalized PAL1 weights');
  }
  const value = Object.freeze({
    boxes:Object.freeze(boxes.map(b => b && freeze(b))),
    padding:padding && freeze(padding),
  });
  binds.set(skin,{geometry,value});
  return value;
}

function admit(magnitude) {
  if (!(magnitude <= MAX)) throw RangeError('Cannot prove finite PAL1 f32 arithmetic');
}

// Extremize each affine row over all eight corners by choosing endpoints
// independently. The absolute sum also bounds every subset before cancellation.
// Along a path there is one product and at most three adds. Each rounding
// costs <= U relative plus TINY absolute for flush-to-zero. Flushing inputs
// can additionally lose TINY times the other operand, even for a tiny
// coefficient times a huge position. Factor 8 covers (1+U)^4-1, propagation
// of absolute errors, contraction and the much smaller f64 bookkeeping error.
export function affineBounds(box, rows, offset = 0) {
  const out = empty();
  for (let k = 0; k < 3; k++) {
    const i = offset+4*k;
    let lo = rows[i+3], hi = lo, magnitude = Math.abs(lo), flush = 1;
    for (let j = 0; j < 3; j++) {
      const a = rows[i+j], x = box.min[j], y = box.max[j];
      const extent = Math.max(Math.abs(x),Math.abs(y));
      lo += a*(a < 0 ? y : x);
      hi += a*(a < 0 ? x : y);
      magnitude += Math.abs(a)*extent;
      flush += Math.abs(a);
      if (a !== 0 && Math.abs(a) < TINY) flush += extent;
    }
    const error = 8*(U*magnitude + TINY*flush);
    admit(magnitude+error);
    out.min[k] = lo-error;
    out.max[k] = hi+error;
  }
  return freeze(out);
}

// Direction proof for the matching R3 shader contract. Validated unit bind
// normals/tangents and near-orthogonal columns imply each rotated length is
// in [.99,1.01] (Gram row error <= 3e-5, row dot error < 1e-5).
// Thus blends have length < 2. Guard squared length >= 1e-12 BEFORE
// inverse sqrt, otherwise use the first active rotation. Both paths have
// inverse length < 2e6 and normalized length < 1.01. Tangent projection
// then has length < 5. Apply the same guard there, falling back to crossing
// the unit normal with its least-aligned axis (length > .8). Even when
// rounding changes either branch, all dots, squares and crosses are safe.
// This does not cover speculative unguarded normalization on either backend.
export function posedBounds(skin, geometry, palette) {
  const {rows,revision,jointCount} = palette;
  if (jointCount !== skin.jointCount || rows.length !== 12*jointCount ||
      skin.rigLow !== palette.rigLow || skin.rigHigh !== palette.rigHigh) {
    throw Error('Mismatched PAL1 palette');
  }
  const bind = bindBoxes(skin,geometry);
  let cache = poses.get(bind);
  if (!cache) poses.set(bind,cache = new WeakMap());
  const cached = cache.get(revision);
  if (cached) return cached;
  if (bind.padding) affineBounds(bind.padding,rows);
  const out = empty();
  bind.boxes.forEach((box,j) => {
    if (!box) return;
    const {min,max} = affineBounds(box,rows,12*j);
    include(out,min,0);
    include(out,max,0);
  });
  for (let k = 0; k < 3; k++) {
    // Nonnegative weights make the exact normalized blend convex. Their
    // stored mass differs from one by <= U. Even re-summing (3 adds) and
    // dividing in f32 leaves mass within 8U of one, divisor > .99.
    // One weighted product and three adds cost < 5U more. Include FTZ
    // for all four weights, operands and partials. Any partial sum obeys
    // the same absolute bound, independently of order or signs.
    const magnitude = Math.max(Math.abs(out.min[k]),Math.abs(out.max[k]));
    const error = 16*(U*magnitude + TINY*(1+magnitude));
    admit(magnitude+error);
    out.min[k] -= error;
    out.max[k] += error;
  }
  const result = freeze(out);
  cache.set(revision,result);
  return result;
}
