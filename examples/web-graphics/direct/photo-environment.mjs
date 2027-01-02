// Filters an equirectangular HDR environment for frame.photo, once for each
// environment object. WebGPU and WebGL 2 upload the same half floats, so the
// two backends cannot disagree about the light.
//
// Pixels are linear RGB in wire order (op 17): row 0 is nearest +Y, and the
// horizon runs -X, -Z, +X, +Z from left to right. SceneRegistry stores the
// south row first, so its radiance needs a flip before it comes here.
//
// The base map is the source itself and serves as the mirror. Each filtered
// layer holds the source convolved with a GGX lobe seen head on (N = V = R),
// the usual split sum approximation. The last layer is irradiance over pi.
// All are averages, so a uniform sky of radiance 1 stays 1 in each of them.
// Filtered rows include both poles, which makes the layers continuous there.
//
// The source counts as bilinear between texel centers, as the GPU shows it.
// A lobe reads far parts of the sky as blocks. direct-photo.test.mjs bounds
// the error against a plain sum over a fine grid.
export const FIRST_ROUGHNESS = .2, ROUGHNESS_STEP = .1, SPECULAR_LAYERS = 9;
export const LAYERS = SPECULAR_LAYERS+1;
// The wider lobes are smooth enough to compute at half the resolution.
const ROWS = 65, COLS = 2*(ROWS-1), SHARP_LAYERS = 2;
const MAX_HEIGHT = 128, MAX_RADIANCE = 65504, DETAIL = .2, CUT = .1, BRIGHT = 2;

const word = new Uint32Array(1), float = new Float32Array(word.buffer);
// Nearest half float for a value in [0, 65504].
export function half(x) {
  if (x < 2**-14) return Math.round(x*2**24);
  float[0] = x;
  return (word[0]-(112<<23)+0x1000)>>>13;
}
function pack(rgb) {
  const out = new Uint16Array(rgb.length/3*4).fill(0x3c00);
  for (let i = 0, at = 0; i < rgb.length; i += 3, at += 4) for (let k = 0; k < 3; k++) out[at+k] = half(rgb[i+k]);
  return out;
}

export function checkEnvironment({id, width, height, pixels} = {}) {
  const name = 'Environment '+id;
  if (!Number.isInteger(height) || height < 1 || height > MAX_HEIGHT || width !== 2*height) {
    throw Error(name+' must be twice as wide as high, with a height from 1 to '+MAX_HEIGHT);
  }
  if (!(pixels instanceof Float32Array) || pixels.length !== 3*width*height) {
    throw Error(name+' needs a Float32Array of '+3*width*height+' values');
  }
  for (const x of pixels) if (!(x >= 0 && x <= MAX_RADIANCE)) throw Error(name+' has invalid radiance '+x);
}

// A binary tree of blocks in preorder, so a left child follows its parent.
// Each block is NODE numbers: its mean direction, solid angle, angular radius
// and sine of that, total radiance, then for each channel the sum of direction
// times radiance, which tells where in the block a hot spot lies. The last is
// the length of the same sum for radiance 1.
const NODE = 19, OMEGA = 3, RADIUS = 4, SINE = 5, LIGHT = 6, MOMENT = 9, LENGTH = 18;
function blocks({width, height, pixels}) {
  const fine = Math.ceil(64/height), rows = fine*height, cols = 2*rows, step = Math.PI/rows;
  const nodes = new Float64Array(NODE*(2*rows*cols-1)), right = new Uint32Array(2*rows*cols-1);
  const columns = Array.from({length:cols+1},(_,i) => 2*Math.PI*(i/cols-.5));
  function radiance(row, col, channel) {
    const v = (row+.5)/fine-.5, u = (col+.5)/fine-.5, j = Math.floor(v), i = Math.floor(u), s = v-j, t = u-i;
    const read = (j, i) => pixels[3*(Math.min(height-1,Math.max(0,j))*width+(i+width)%width)+channel];
    return (1-s)*((1-t)*read(j,i)+t*read(j,i+1))+s*((1-t)*read(j+1,i)+t*read(j+1,i+1));
  }
  let used = 0;
  function build(r0, r1, c0, c1) {
    const index = used++, at = NODE*index;
    const top = Math.PI/2-step*r0, bottom = Math.PI/2-step*r1, mid = (top+bottom)/2;
    let x, y, z;
    if (r1-r0 === 1 && c1-c0 === 1) {
      // The integral of the direction over the texel.
      const ring = (top-bottom)/2+(Math.sin(2*top)-Math.sin(2*bottom))/4, a0 = columns[c0], a1 = columns[c1];
      nodes[at+OMEGA] = (Math.sin(top)-Math.sin(bottom))*(a1-a0);
      x = ring*(Math.sin(a1)-Math.sin(a0));
      y = (Math.sin(top)**2-Math.sin(bottom)**2)/2*(a1-a0);
      z = ring*(Math.cos(a0)-Math.cos(a1));
      const size = Math.hypot(x,y,z);
      for (let k = 0; k < 3; k++) {
        const light = nodes[at+LIGHT+k] = radiance(r0,c0,k)*nodes[at+OMEGA], m = at+MOMENT+3*k;
        nodes[m] = light*x/size; nodes[m+1] = light*y/size; nodes[m+2] = light*z/size;
      }
    } else {
      const tall = c1-c0 === 1 || r1-r0 > 1 && r1-r0 >= (c1-c0)*Math.cos(mid);
      const rm = (r0+r1)>>1, cm = (c0+c1)>>1;
      const i = NODE*(tall ? build(r0,rm,c0,c1) : build(r0,r1,c0,cm));
      const j = NODE*(right[index] = tall ? build(rm,r1,c0,c1) : build(r0,r1,cm,c1));
      for (let k = OMEGA; k < LENGTH; k++) nodes[at+k] = nodes[i+k]+nodes[j+k];
      const p = nodes[i+LENGTH], q = nodes[j+LENGTH];
      [x,y,z] = [0,1,2].map(k => nodes[i+k]*p+nodes[j+k]*q);
    }
    const size = Math.hypot(x,y,z) || 1;
    nodes[at+LENGTH] = right[index] ? size : nodes[at+OMEGA];
    nodes[at] = x /= size; nodes[at+1] = y /= size; nodes[at+2] = z /= size;
    nodes[at+RADIUS] = Math.PI;
    nodes[at+SINE] = 2; // Too large for a simple test against the horizon.
    if (r1-r0 <= rows/4 && c1-c0 <= cols/8) {
      let low = 1;
      for (const lat of [top,mid,bottom]) for (const a of [columns[c0],(columns[c0]+columns[c1])/2,columns[c1]]) {
        low = Math.min(low,x*Math.cos(lat)*Math.cos(a)+y*Math.sin(lat)+z*Math.cos(lat)*Math.sin(a));
      }
      const radius = nodes[at+RADIUS] = Math.acos(Math.max(-1,low));
      if (radius < 1.5) nodes[at+SINE] = Math.sin(radius);
    }
    return index;
  }
  build(0,rows,0,cols);
  // Errors grow with radiance, so split a bright block further than a dim one.
  const mean = k => (nodes[k+LIGHT]+nodes[k+LIGHT+1]+nodes[k+LIGHT+2])/nodes[k+OMEGA], all = mean(0) || 1;
  for (let at = 0; at < nodes.length; at += NODE) nodes[at+RADIUS] *= Math.min(BRIGHT,Math.max(1,Math.sqrt(mean(at)/all)));
  return {nodes,right};
}

// The mean radiance around one direction, weighted by a GGX lobe, or by the
// cosine alone without a roughness.
const stack = new Uint32Array(128);
function gather({nodes, right}, dx, dy, dz, roughness, out, to) {
  const a = roughness*roughness, a2 = a*a, width = roughness ? 1.3*a : 1;
  let total = 0, red = 0, green = 0, blue = 0, n = 1;
  stack[0] = 0;
  while (n) {
    const index = stack[--n], at = NODE*index, nl = nodes[at]*dx+nodes[at+1]*dy+nodes[at+2]*dz, sine = nodes[at+SINE];
    if (nl < -sine) continue; // Below the horizon.
    // The horizon bends the cosine, so follow it more closely.
    const limit = nl < sine ? CUT : DETAIL*Math.max(width,Math.sqrt(Math.max(0,2-2*nl)));
    if (right[index] && nodes[at+RADIUS] > limit) {
      stack[n++] = right[index];
      stack[n++] = index+1;
      continue;
    }
    if (nl <= 0) continue;
    // The kernel and its slope at the center of the block.
    let kernel = nl, slope = 1;
    if (roughness) {
      const d = a2*(1+nl)/2+(1-nl)/2, lobe = a2/(d*d);
      kernel *= lobe;
      slope = lobe*(1+nl*(1-a2)/d);
    }
    const base = kernel-slope*nl, sx = slope*dx, sy = slope*dy, sz = slope*dz;
    total += base*nodes[at+OMEGA]+slope*nl*nodes[at+LENGTH];
    red += base*nodes[at+6]+sx*nodes[at+9]+sy*nodes[at+10]+sz*nodes[at+11];
    green += base*nodes[at+7]+sx*nodes[at+12]+sy*nodes[at+13]+sz*nodes[at+14];
    blue += base*nodes[at+8]+sx*nodes[at+15]+sy*nodes[at+16]+sz*nodes[at+17];
  }
  out[to] = red/total; out[to+1] = green/total; out[to+2] = blue/total;
}

function convolve(tree, roughness, rows, out) {
  const cols = 2*(rows-1);
  for (let row = 0, to = 0; row < rows; row++) {
    const pole = row === 0 || row === rows-1, lat = Math.PI*(.5-row/(rows-1));
    const y = pole ? Math.sign(lat) : Math.sin(lat), ring = pole ? 0 : Math.cos(lat);
    for (let col = 0; col < cols; col++, to += 3) {
      const a = 2*Math.PI*((col+.5)/cols-.5);
      if (pole && col) out.copyWithin(to,to-3,to);
      else gather(tree,ring*Math.cos(a),y,ring*Math.sin(a),roughness,out,to);
    }
  }
  return out;
}
// Twice the columns, and a row between each two.
function double(from, out) {
  const cols = COLS/2;
  for (let row = 0, to = 0; row < ROWS; row++) for (let col = 0; col < COLS; col++) {
    const near = col>>1, far = (near+(col&1 ? 1 : cols-1))%cols, a = 3*cols*(row>>1), b = 3*cols*((row+1)>>1);
    for (let k = 0; k < 3; k++, to++) {
      out[to] = .375*(from[a+3*near+k]+from[b+3*near+k])+.125*(from[a+3*far+k]+from[b+3*far+k]);
    }
  }
}

const filtered = new WeakMap();
// Callers must not change the pixels of an environment they have drawn. Pass
// a new object instead. Half floats are RGBA.
export function filterEnvironment(environment) {
  let item = filtered.get(environment);
  if (item) return item;
  checkEnvironment(environment);
  const {width,height,pixels} = environment, tree = blocks(environment);
  const size = 3*ROWS*COLS, layers = new Float64Array(size*LAYERS);
  for (let layer = 0; layer < LAYERS; layer++) {
    const roughness = layer < SPECULAR_LAYERS ? FIRST_ROUGHNESS+ROUGHNESS_STEP*layer : 0, out = layers.subarray(size*layer,size*(layer+1));
    if (layer < SHARP_LAYERS) convolve(tree,roughness,ROWS,out);
    else double(convolve(tree,roughness,(ROWS+1)/2,new Float64Array(size)),out);
  }
  item = {width,height,base:pack(pixels),cols:COLS,rows:ROWS,layers:pack(layers)};
  filtered.set(environment,item);
  return item;
}
