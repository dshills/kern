// Scene protocol v1 and opt-in PAL1. All offsets, counts and byte products stay exact in
// Number even at the largest u32 counts. Never narrow a range with bit ops.
export const MAX_BYTES = 16 * 1024 * 1024;
const LITTLE_ENDIAN = new Uint8Array(new Uint16Array([1]).buffer)[0] === 1;
const MAX_COUNT = 65535, NONE = 0xffffffff;
const MAX_TEXTURE_SIZE = 8192; // WebGPU's default limit for a 2D texture
const MAX_ENVIRONMENT_HEIGHT = 128;
const MAX_RADIANCE = 65504; // the largest finite half float
const u32 = x => Number.isInteger(x) && x >= 0 && x <= NONE;
const finite = x => Number.isFinite(x) && Number.isFinite(Math.fround(x));
const unit = v => Math.abs(Math.hypot(...v) - 1) <= 0.001;
const STRIDES = {2: 6, 13: 8, 14: 12}; // f32 components per vertex
const fraction = x => x >= 0 && x <= 1;

function fail(reason, offset, id) {
  throw Object.assign(Error(reason + ' at byte ' + offset + (id ? ' (ID ' + id + ')' : '')),
    {code: 'FRAME', offset, id});
}

export function encodeInput(bytes, {
  setup = false, tick = 0, resize = false, width, height, delta = 0,
  pointer, pick, eye = [0, 0, 5], target = [0, 0, 0],
}) {
  if (!(bytes instanceof Uint8Array) || bytes.length !== 80) fail('Expected 80 input bytes', 0);
  if (!u32(tick) || setup && tick !== 0) fail('Invalid tick', 4);
  if (!Number.isFinite(delta)) fail('Invalid delta', 12);
  if (!u32(width) || !width || !u32(height) || !height) fail('Invalid dimensions', 16);
  if (pointer != null && (pointer.length !== 2 || !finite(pointer[0]) || !finite(pointer[1]))) {
    fail('Invalid pointer', 24);
  }
  const id = pick == null ? 0 : pick.id;
  const instance = pick?.instance ?? NONE;
  if (!u32(id) || !u32(instance) || (instance !== NONE && (!id || instance >= MAX_COUNT))
      || (setup && pick != null)) fail('Invalid pick', 32);
  if (setup) {
    eye = [0, 0, 5];
    target = [0, 0, 0];
  }
  const f = new DataView(bytes.buffer, bytes.byteOffset, 80);
  const flags = (setup ? 1 : 0) | (pointer != null ? 2 : 0) | (pick != null ? 4 : 0) | (resize ? 8 : 0);
  f.setUint32(0, 1, true);
  f.setUint32(4, tick, true);
  f.setUint32(8, flags, true);
  f.setFloat32(12, setup ? 0 : Math.min(0.1, Math.max(0, delta)), true);
  f.setUint32(16, width, true);
  f.setUint32(20, height, true);
  f.setFloat32(24, pointer?.[0] ?? 0, true);
  f.setFloat32(28, pointer?.[1] ?? 0, true);
  f.setUint32(32, id, true);
  f.setUint32(36, instance, true);
  for (const [start, v] of [[40, eye], [52, target]]) {
    if (v?.length !== 3) fail('Invalid orbit vector', start);
    for (let i = 0; i < 3; i++) {
      if (!finite(v[i])) fail('Invalid orbit vector', start + i * 4);
      f.setFloat32(start + i * 4, v[i], true);
    }
  }
  bytes.fill(0, 64);
}

const dot = (a, b) => a[0] * b[0] + a[1] * b[1] + a[2] * b[2];
function validMatrix(m, i) {
  if (m[i + 3] || m[i + 7] || m[i + 11] || m[i + 15] !== 1) return false;
  function axis(k) {
    const x = m[k], y = m[k + 1], z = m[k + 2];
    const length = Math.hypot(x, y, z);
    return [x / length, y / length, z / length];
  }
  const a = axis(i), b = axis(i + 4), c = axis(i + 8);
  const cross = [a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]];
  return Math.abs(dot(a,b)) <= 0.001 && Math.abs(dot(a,c)) <= 0.001 &&
    Math.abs(dot(b,c)) <= 0.001 && dot(cross,c) > 0;
}

// Products of up to three finite f32 components fit in a JS double. Compare
// unnormalized axes with a guard band inside validMatrix's 0.001 tolerance.
// Borderline inputs still go through the original normalized-axis check.
function clearlyValidMatrix(m, i) {
  if (m[i+3] !== 0 || m[i+7] !== 0 || m[i+11] !== 0 || m[i+15] !== 1) return false;
  if (!Number.isFinite(m[i+12]) || !Number.isFinite(m[i+13]) || !Number.isFinite(m[i+14])) return false;
  const ax = m[i], ay = m[i+1], az = m[i+2];
  const bx = m[i+4], by = m[i+5], bz = m[i+6];
  const cx = m[i+8], cy = m[i+9], cz = m[i+10];
  const a = Math.sqrt(ax*ax + ay*ay + az*az);
  const b = Math.sqrt(bx*bx + by*by + bz*bz);
  const c = Math.sqrt(cx*cx + cy*cy + cz*cz);
  const det = (ay*bz - az*by)*cx + (az*bx - ax*bz)*cy + (ax*by - ay*bx)*cz;
  // A right-handed orthogonal basis has determinant a*b*c. Require a
  // positive margin and finite lengths to exclude degenerate axes.
  return Number.isFinite(a*b*c) && det > 0.5*a*b*c &&
    Math.abs(ax*bx + ay*by + az*bz) <= 0.000999*a*b &&
    Math.abs(ax*cx + ay*cy + az*cz) <= 0.000999*a*c &&
    Math.abs(bx*cx + by*cy + bz*cz) <= 0.000999*b*c;
}

const identity = [1,0,0,0, 0,1,0,0, 0,0,1,0, 0,0,0,1];
function localMatrix({translation, rotation, scale}) {
  const length = Math.hypot(...rotation);
  const [x,y,z,w] = rotation.map(value => value / length);
  const [a,b,c] = scale;
  return [
    a*(1-2*(y*y+z*z)), a*2*(x*y+z*w), a*2*(x*z-y*w), 0,
    b*2*(x*y-z*w), b*(1-2*(x*x+z*z)), b*2*(y*z+x*w), 0,
    c*2*(x*z+y*w), c*2*(y*z-x*w), c*(1-2*(x*x+y*y)), 0,
    ...translation, 1,
  ];
}

// Parents must be defined before children. Map insertion order therefore
// gives a topological walk, even when an existing object's TRS is replaced.
function validateWorld(objects, previous, offset) {
  // Records are immutable and parents precede children. Recompute group
  // worlds for changed descendants, but skip an unchanged leaf's entire
  // batch when its ancestor chain was already validated at commit.
  const changed = new Set();
  const worlds = new Map([[0, identity]]);
  function multiply(a, b, start, id, out) {
    for (let k = 0; k < 16; k += 4) {
      const i = start + k;
      for (let j = 0; j < 3; j++) {
        const v = a[j]*b[i] + a[j+4]*b[i+1] + a[j+8]*b[i+2] + a[j+12]*b[i+3];
        if (!finite(v)) fail('World transform overflow', offset, id);
        if (out) out[k+j] = v;
      }
    }
    return out;
  }
  for (const r of objects.values()) {
    if (r.parent === undefined) continue;
    const dirty = previous.get(r.id) !== r || changed.has(r.parent);
    if (r.op === 1) {
      if (dirty) changed.add(r.id);
    } else if (!dirty) continue;
    const parent = worlds.get(r.parent);
    const world = r.transform ? multiply(parent, localMatrix(r.transform), 0, r.id, [...identity]) : parent;
    if (r.op === 1) worlds.set(r.id, world);
    if (r.op === 5 && world !== identity) {
      for (let i = 0; i < r.matrices.length; i += 16) multiply(world, r.matrices, i, r.id);
    }
  }
}

function validateVertices(vertices, stride, offset, id) {
  for (let i = 0; i < vertices.length; i += stride) {
    const x = vertices[i+3], y = vertices[i+4], z = vertices[i+5];
    const squared = x*x + y*y + z*z;
    // Strictly inside [0.999², 1.001²]. Keep the original hypot test near
    // either boundary and scan failures in wire order for exact diagnostics.
    if (stride === 6 && Number.isFinite(vertices[i]) && Number.isFinite(vertices[i+1]) &&
        Number.isFinite(vertices[i+2]) && squared > 0.998002 && squared < 1.002) continue;
    for (let j = i; j < i + stride; j++) {
      if (!Number.isFinite(vertices[j])) fail('Nonfinite value', offset + 4*j, id);
    }
    const normal = [x, y, z];
    if (!unit(normal)) fail('Invalid normal', offset + 4*(i+3), id);
    if (stride === 12) {
      const tangent = [vertices[i+8], vertices[i+9], vertices[i+10]], w = vertices[i+11];
      if (!unit(tangent) || Math.abs(dot(normal, tangent)) > 0.001) fail('Invalid tangent', offset + 4*(i+8), id);
      if (w !== 1 && w !== -1) fail('Invalid tangent handedness', offset + 4*(i+11), id);
    }
  }
}

// PAL1 encodes three rows of an affine matrix. Check the rotation columns
// directly in f64, without normalizing away a scale error.
function rigidRows(rows, i) {
  const column = k => [rows[i+k], rows[i+k+4], rows[i+k+8]];
  const x = column(0), y = column(1), z = column(2);
  const cross = [x[1]*y[2] - x[2]*y[1], x[2]*y[0] - x[0]*y[2], x[0]*y[1] - x[1]*y[0]];
  return [x,y,z].every(v => Math.abs(dot(v,v) - 1) <= 1e-5) &&
    Math.abs(dot(x,y)) <= 1e-5 && Math.abs(dot(x,z)) <= 1e-5 &&
    Math.abs(dot(y,z)) <= 1e-5 && dot(cross,z) > 0;
}

function decodeRecord(view, start, end, op, id, pal1) {
  let cursor = start + 16;
  function require(ok, message) {
    if (!ok) fail(message, start, id);
  }
  function size(bytes) {
    require(end - start === bytes, 'Invalid record size');
  }
  function word() {
    const n = view.getUint32(cursor, true);
    cursor += 4;
    return n;
  }
  function number() {
    const n = view.getFloat32(cursor, true);
    if (!Number.isFinite(n)) fail('Nonfinite value', cursor, id);
    cursor += 4;
    return n;
  }
  const vector = () => [number(), number(), number()];
  function color() {
    const rgb = vector();
    require(rgb.every(fraction), 'Invalid color');
    return rgb;
  }
  function instances() {
    const count = word();
    require(count > 0 && count <= MAX_COUNT && end - cursor === count * 64, 'Invalid matrix count');
    const matrices = new Float32Array(count * 16);
    // Frames are four-byte aligned. Own the snapshot before Wasm reuses it.
    if (LITTLE_ENDIAN) {
      matrices.set(new Float32Array(view.buffer, view.byteOffset + cursor, matrices.length));
    } else {
      for (let i = 0; i < matrices.length; i++) matrices[i] = view.getFloat32(cursor + 4*i, true);
    }
    for (let i = 0; i < matrices.length; i += 16) {
      if (clearlyValidMatrix(matrices, i)) continue;
      for (let j = i; j < i + 16; j++) {
        if (!Number.isFinite(matrices[j])) fail('Nonfinite value', cursor + 4*j, id);
      }
      if (!validMatrix(matrices, i)) fail('Invalid instance matrix', cursor + 4*i, id);
    }
    return matrices;
  }

  function jointCount() {
    const count = word();
    require(count >= 1 && count <= 256, 'Invalid joint count');
    return count;
  }
  function rig() {
    const rigLow = word(), rigHigh = word();
    require(rigLow || rigHigh, 'Missing rig key');
    return {rigLow, rigHigh};
  }
  function pose(count) {
    require(end - cursor === 48*count, 'Invalid palette size');
    const rows = new Float32Array(12*count);
    for (let i = 0; i < rows.length; i += 12) {
      for (let j = i; j < i+12; j++) rows[j] = number();
      require(rigidRows(rows, i), 'Invalid joint transform');
    }
    // Identity, not a per-ID counter: competing stages must never alias.
    return {rows, revision: Object.freeze({})};
  }

  if (!pal1 && op > 17) fail('Unknown scene opcode', start, id);
  switch (op) {
    case 1:
      size(20);
      return {op, id, parent: word()};
    case 2:
    case 13:
    case 14: {
      const stride = STRIDES[op];
      require(end - start >= 24, 'Missing geometry header');
      const v = word(), n = word();
      require(v >= 3 && n > 0 && n % 3 === 0, 'Invalid triangle counts');
      size(24 + 4*stride*v + 4*n);
      // Snapshot the aligned payload before Wasm reuses the frame buffer.
      const indexStart = cursor + 4*stride*v;
      const vertices = new Float32Array(stride*v), indices = new Uint32Array(n);
      if (LITTLE_ENDIAN) {
        vertices.set(new Float32Array(view.buffer, view.byteOffset + cursor, vertices.length));
        indices.set(new Uint32Array(view.buffer, view.byteOffset + indexStart, n));
      } else {
        for (let i = 0; i < vertices.length; i++) vertices[i] = view.getFloat32(cursor + 4*i, true);
        for (let i = 0; i < n; i++) indices[i] = view.getUint32(indexStart + 4*i, true);
      }
      validateVertices(vertices, stride, cursor, id);
      for (let i = 0; i < n; i++) {
        if (indices[i] >= v) fail('Invalid index', indexStart + 4*i, id);
      }
      return {op:2, id, vertices, indices, stride};
    }
    case 3:
    case 16: {
      size(op === 3 ? 36 : 40);
      const r = {op:3, id, color: color(), roughness: number(), metalness: number()};
      require(fraction(r.roughness) && fraction(r.metalness), 'Invalid material');
      r.normalMap = op === 16 ? word() : 0;
      require(op === 3 || r.normalMap, 'Missing normal map');
      return r;
    }
    case 15: {
      require(end - start >= 28, 'Missing texture header');
      const width = word(), height = word(), format = word();
      require(width && height && width <= MAX_TEXTURE_SIZE && height <= MAX_TEXTURE_SIZE, 'Invalid texture dimensions');
      require(format === 1, 'Unknown texture format');
      const levels = [];
      let total = 0;
      for (let w = width, h = height;; w = Math.max(1, w >> 1), h = Math.max(1, h >> 1)) {
        levels.push({width: w, height: h});
        total += w * h * 4;
        if (w === 1 && h === 1) break;
      }
      size(28 + total);
      // Row 0 of the wire image is the top, at v = 1. Graphics APIs put the
      // first uploaded row at v = 0, so copy every level bottom row first.
      for (const level of levels) {
        const row = level.width * 4;
        level.data = new Uint8Array(row * level.height);
        for (let y = level.height - 1; y >= 0; y--) {
          level.data.set(new Uint8Array(view.buffer, view.byteOffset + cursor, row), y * row);
          cursor += row;
        }
      }
      return {op, id, width, height, levels, byteLength: total};
    }
    case 4:
    case 5: {
      if (op === 4) size(28);
      else require(end - start >= 32, 'Missing batch header');
      const r = {op, id, parent: word(), geometry: word(), material: word()};
      if (op === 5) r.matrices = instances();
      return r;
    }
    case 6: {
      size(56);
      const translation = vector(), rotation = [...vector(), number()], scale = vector();
      require(unit(rotation) && scale.every(x => x > 0), 'Invalid local transform');
      return {op, id, translation, rotation, scale};
    }
    case 7:
    case 8: {
      size(op === 7 ? 32 : 44);
      const r = {op, id, color: color(), intensity: number()};
      require(r.intensity >= 0, 'Negative intensity');
      if (op === 8) {
        r.direction = vector();
        require(unit(r.direction), 'Invalid direction');
      }
      return r;
    }
    case 9: {
      size(52);
      const eye = vector(), target = vector(), fov = number(), near = number(), far = number();
      require(eye[0] !== target[0] || eye[2] !== target[2], 'Invalid camera direction');
      require(fov > 0 && fov < Math.PI && near > 0 && near < far, 'Invalid camera projection');
      return {op, id, eye, target, fov, near, far};
    }
    case 10:
      size(24);
      return {op, id, parent: word(), asset: word()};
    case 11:
      size(16);
      return {op, id};
    case 12:
      require(end - start >= 20, 'Missing instance count');
      return {op, id, matrices: instances()};
    case 17: {
      require(end - start >= 28, 'Missing environment header');
      const width = word(), height = word(), format = word();
      require(height && height <= MAX_ENVIRONMENT_HEIGHT && width === 2*height, 'Invalid environment dimensions');
      require(format === 1, 'Unknown environment format');
      size(28 + 12*width*height);
      // Row 0 is north. Store the south row first, in upload order as above.
      const radiance = new Float32Array(3*width*height);
      for (let y = height - 1; y >= 0; y--) {
        for (let i = 3*width*y; i < 3*width*(y+1); i++) {
          radiance[i] = number();
          if (!(radiance[i] >= 0 && radiance[i] <= MAX_RADIANCE)) fail('Invalid radiance', cursor-4, id);
        }
      }
      return {op, id, width, height, radiance};
    }
    case 18: {
      require(end - start >= 36, 'Missing skin header');
      const geometry = word(), vertexCount = word(), count = jointCount(), key = rig();
      require(vertexCount >= 3, 'Invalid skin vertex count');
      size(36 + 24*vertexCount);
      const joints = new Uint16Array(4*vertexCount), weights = new Float32Array(4*vertexCount);
      for (let i = 0; i < joints.length; i += 4) {
        for (let j = i; j < i+4; j++) {
          joints[j] = view.getUint16(cursor, true);
          cursor += 2;
          require(joints[j] < count, 'Invalid joint index');
        }
        let sum = 0;
        for (let j = i; j < i+4; j++) {
          const w = weights[j] = number();
          require(w >= 0, 'Negative skin weight');
          if (w === 0) {
            require(joints[j] === 0, 'Invalid skin padding');
            continue;
          }
          if (j > i) require(w < weights[j-1] || (w === weights[j-1] && joints[j] > joints[j-1]),
            'Unordered skin influences');
          for (let k = i; k < j; k++) require(joints[k] !== joints[j], 'Duplicate joint');
          sum += w;
        }
        require(Math.abs(sum - 1) <= 1e-5, 'Invalid skin weight sum');
        for (let j = i; j < i+4; j++) weights[j] /= sum;
      }
      return {op, id, geometry, vertexCount, jointCount: count, ...key, joints, weights};
    }
    case 19: {
      require(end - start >= 32, 'Missing palette header');
      const owner = word(), count = jointCount();
      return Object.freeze({op, id, owner, jointCount: count, ...rig(), ...pose(count)});
    }
    case 20:
      size(32);
      return {op, id, parent: word(), skin: word(), palette: word(), material: word()};
    case 21: {
      require(end - start >= 20, 'Missing palette count');
      const count = jointCount();
      return {op, id, jointCount: count, ...pose(count)};
    }
    default:
      fail('Unknown scene opcode', start, id);
  }
}

// Check the final state of a frame, since either a geometry or a material may
// be replaced on its own. Tangents are optional, the shader can derive them.
function validateMaps(objects, offset) {
  for (const r of objects.values()) {
    if (r.op !== 4 && r.op !== 5 && r.op !== 20) continue;
    const geometry = r.op === 20 ? objects.get(r.skin).geometry : r.geometry;
    if (objects.get(r.material).normalMap && objects.get(geometry).stride < 8) {
      fail('Normal map requires UVs', offset, r.id);
    }
  }
}

function payload(r) {
  if (r?.op === 2) return r.vertices.byteLength + r.indices.byteLength;
  if (r?.op === 15) return r.byteLength;
  if (r?.op === 17) return r.radiance.byteLength;
  if (r?.op === 18) return r.joints.byteLength + r.weights.byteLength;
  if (r?.op === 19) return r.rows.byteLength;
  return r?.matrices?.byteLength ?? 0;
}

// Treat returned records and registry contents as read-only. A staged frame
// owns all its arrays and shares only unchanged objects with the live scene.
export class SceneRegistry {
  #assets = new Set();
  #issued = new Set();
  #references = new Map();
  #pal1;
  #skinUsers = new Map();
  #owners = new Set();
  #revision = 0;
  objects = new Map();
  camera = null;
  environment = null;
  retainedBytes = 0;

  constructor({assets = [], profile} = {}) {
    if (profile !== undefined && profile !== 'PAL1') throw Error('Unknown scene profile');
    this.#pal1 = profile === 'PAL1';
    for (const id of assets) {
      if (!u32(id) || !id || this.#assets.has(id)) throw Error('Invalid asset ID ' + id);
      this.#assets.add(id);
    }
  }

  stage(bytes) {
    if (!(bytes instanceof Uint8Array) || bytes.length < 16 || bytes.length > MAX_BYTES ||
        bytes.length % 4 || bytes.byteOffset % 4) fail('Invalid frame range', 0);
    const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.length);
    if (view.getUint32(0, true) !== 0x4e43534b) fail('Expected KSCN frame', 0);
    if (view.getUint32(4, true) !== (this.#pal1 ? 4 : 1)) fail('Unsupported scene version', 4);
    if (view.getUint32(8, true) !== bytes.length) fail('Incorrect frame length', 8);
    const count = view.getUint32(12, true);
    if (count > MAX_COUNT || 16 + count*16 > bytes.length) fail('Invalid record count', 12);

    const revision = this.#revision, records = [];
    let {objects, camera, environment, retainedBytes} = this;
    let issued = this.#issued, references = this.#references;
    let skinUsers = this.#skinUsers, owners = this.#owners;
    const writes = this.#pal1 ? new Set() : null;
    if (count) {
      if (this.#pal1) {
        skinUsers = new Map(skinUsers);
        owners = new Set(owners);
      }
      objects = new Map(objects);
      issued = new Set(issued);
      references = new Map(references);
    }
    function ref(r, delta) {
      for (const id of [r.parent, r.geometry, r.material, r.normalMap, r.owner, r.skin, r.palette]) {
        if (id) references.set(id, (references.get(id) ?? 0) + delta);
      }
      if (r.op === 18) {
        const users = (skinUsers.get(r.geometry) ?? 0) + delta;
        if (users) skinUsers.set(r.geometry, users);
        else skinUsers.delete(r.geometry);
      }
      if (r.op === 19) {
        if (delta > 0) owners.add(r.owner);
        else owners.delete(r.owner);
      }
    }

    let offset = 16, worldChanged = false, resourcesChanged = false;
    for (let i = 0; i < count; i++) {
      if (offset + 16 > bytes.length) fail('Truncated record', offset);
      const wireOp = view.getUint32(offset, true), length = view.getUint32(offset + 4, true);
      const id = view.getUint32(offset + 8, true), end = offset + length;
      if (!id || view.getUint32(offset + 12, true) || length < 16 || length % 4 || end > bytes.length) {
        fail('Invalid record header', offset, id);
      }
      const r = decodeRecord(view, offset, end, wireOp, id, this.#pal1);
      const op = r.op;
      const prior = objects.get(id);
      if (op === 19 || op === 21) {
        if (writes.has(id)) fail('Duplicate palette write', offset, id);
        writes.add(id);
      }
      if (op === 21) {
        if (prior?.op !== 19 || prior.jointCount !== r.jointCount) fail('Palette mismatch', offset, id);
        objects.set(id, Object.freeze({...prior, rows: r.rows, revision: r.revision}));
      } else if (op === 6) {
        if (prior?.parent === undefined || prior.op === 20) fail('Transform requires a node', offset, id);
        objects.set(id, {...prior, transform: r});
        worldChanged = true;
      } else if (op === 12) {
        if (prior?.op !== 5 || prior.matrices.length !== r.matrices.length) {
          fail('Batch or instance count mismatch', offset, id);
        }
        objects.set(id, {...prior, matrices: r.matrices});
        worldChanged = true;
      } else if (op === 11) {
        if (!prior || references.get(id) || prior.op === 9) fail('Invalid removal', offset, id);
        ref(prior, -1);
        retainedBytes -= payload(prior);
        if (prior === environment) environment = null;
        objects.delete(id);
        references.delete(id);
      } else {
        if (issued.has(id)) {
          if (prior?.op !== op || ![2, 3, 7, 8, 9, 17].includes(op)) fail('Duplicate ID', offset, id);
        } else {
          if (issued.size >= MAX_COUNT) fail('Too many scene IDs', offset, id);
          issued.add(id);
        }
        let depth = 1;
        for (let parent = r.parent; parent; parent = objects.get(parent).parent) {
          if (objects.get(parent)?.op !== 1) fail('Invalid parent', offset, id);
          if (++depth > 64) fail('Scene too deep', offset, id);
        }
        if ((op === 4 || op === 5) &&
            (objects.get(r.geometry)?.op !== 2 || objects.get(r.material)?.op !== 3)) {
          fail('Invalid mesh resources', offset, id);
        }
        if (op === 2 && skinUsers.has(id)) fail('Geometry held by skin', offset, id);
        if (op === 18) {
          const geometry = objects.get(r.geometry);
          if (geometry?.op !== 2 || geometry.vertices.length !== geometry.stride*r.vertexCount) {
            fail('Invalid skin geometry', offset, id);
          }
        }
        if (op === 19 && (objects.get(r.owner)?.op !== 1 || owners.has(r.owner))) {
          fail('Invalid palette owner', offset, id);
        }
        if (op === 20) {
          const skin = objects.get(r.skin), palette = objects.get(r.palette);
          if (skin?.op !== 18 || palette?.op !== 19 || objects.get(r.material)?.op !== 3 ||
              palette.owner !== r.parent || skin.jointCount !== palette.jointCount ||
              skin.rigLow !== palette.rigLow || skin.rigHigh !== palette.rigHigh) {
            fail('Invalid skinned mesh resources', offset, id);
          }
          resourcesChanged = true;
        }
        if (r.normalMap && objects.get(r.normalMap)?.op !== 15) fail('Invalid normal map', offset, id);
        if (op >= 2 && op <= 5) resourcesChanged = true;
        if (op === 9) {
          if (camera && camera.id !== id) fail('Camera ID changed', offset, id);
          camera = r;
        }
        if (op === 17) {
          if (environment && environment.id !== id) fail('Another environment is live', offset, id);
          if (environment && environment.height !== r.height) fail('Environment size changed', offset, id);
          environment = r;
        }
        if (op === 10 && !this.#assets.has(r.asset)) fail('Unknown model asset', offset, id);
        if (op === 5) worldChanged = true;
        retainedBytes += payload(r) - payload(prior);
        if (retainedBytes > 64 * 1024 * 1024) fail('Retained payload limit exceeded', offset, id);
        if (prior) ref(prior, -1);
        ref(r, 1);
        objects.set(id, r);
      }
      records.push(r);
      offset = end;
    }
    if (offset !== bytes.length) fail('Trailing scene bytes', offset);
    if (!camera) fail('Missing active camera', offset);
    if (resourcesChanged) validateMaps(objects, offset);
    if (worldChanged) validateWorld(objects, this.objects, offset);

    const candidate = Object.freeze({objects, camera, environment, retainedBytes});
    return {records, bytes: bytes.length, candidate, commit: () => {
      if (revision !== this.#revision) fail('Stale scene transaction', 0);
      this.#revision++;
      this.#issued = issued;
      this.#references = references;
      this.#skinUsers = skinUsers;
      this.#owners = owners;
      this.objects = objects;
      this.camera = camera;
      this.environment = environment;
      this.retainedBytes = retainedBytes;
    }};
  }
}
