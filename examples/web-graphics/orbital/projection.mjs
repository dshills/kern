// Thin host bridge to Orbital's compiled Kern perspective projector (ORBP).
// Uses the existing scene_step export so orbital.wasm keeps its exact five
// scene protocol v3 exports and remains compatible with both wasm32 and wasm64.


export const PROJ_MAGIC = 0x5042524f; // ORBP
export const PROJ_VERSION = 1;
export const PROJ_MAX_POINTS = 1024;
export const MATRIX_MAGIC = 0x4d42524f; // ORBM
export const MATRIX_VERSION = 1;
export const NDC_WEBGPU = 0;
export const NDC_WEBGL = 1;

export const CLIP_VISIBLE = 1;
export const CLIP_IN_VIEWPORT = 2;
export const CLIP_BEHIND = 4;
export const CLIP_NEAR = 8;
export const CLIP_FAR = 16;
export const CLIP_INVALID = 32;

const HEADER_BYTES = 96;
const OUT_HEADER_BYTES = 16;
const OUT_STRIDE = 24;
const MATRIX_OUT_BYTES = 80;

export function cameraFromView(view) {
  const {camera, target} = view;
  return {
    eye: [camera.position.x, camera.position.y, camera.position.z],
    target: [target.x, target.y, target.z],
    up: [camera.up.x, camera.up.y, camera.up.z],
    fov: camera.fov * Math.PI / 180,
    near: camera.near,
    far: camera.far,
    aspect: camera.aspect,
    zoom: camera.zoom,
  };
}

export function openProjector(library, {target = 'wasm32', maxPoints = 64} = {}) {
  if (!Number.isInteger(maxPoints) || maxPoints < 1 || maxPoints > PROJ_MAX_POINTS) {
    throw RangeError('Invalid projector capacity: ' + maxPoints);
  }
  const stateBytes = 16;
  const inBytes = Math.ceil((HEADER_BYTES + maxPoints * 12) / 16) * 16;
  const outBytes = Math.max(MATRIX_OUT_BYTES, Math.ceil((OUT_HEADER_BYTES + maxPoints * OUT_STRIDE) / 16) * 16);
  const offset = n => target === 'wasm64' ? BigInt(n) : n;
  const state = library.reserve(stateBytes + inBytes + outBytes);
  const input = state + offset(stateBytes);
  const output = state + offset(stateBytes + inBytes);

  function writeCameraHeader(iv, magic, version, ndcMode, word3, camera, viewport) {
    const up = camera.up ?? [0, 1, 0];
    iv.setUint32(0, magic, true);
    iv.setUint32(4, version, true);
    iv.setUint32(8, ndcMode, true);
    iv.setUint32(12, word3, true);
    iv.setFloat32(16, camera.eye[0], true);
    iv.setFloat32(20, camera.eye[1], true);
    iv.setFloat32(24, camera.eye[2], true);
    iv.setFloat32(28, camera.target[0], true);
    iv.setFloat32(32, camera.target[1], true);
    iv.setFloat32(36, camera.target[2], true);
    iv.setFloat32(40, up[0], true);
    iv.setFloat32(44, up[1], true);
    iv.setFloat32(48, up[2], true);
    iv.setFloat32(52, camera.fov, true);
    iv.setFloat32(56, camera.near, true);
    iv.setFloat32(60, camera.far, true);
    iv.setFloat32(64, camera.aspect ?? 0, true);
    iv.setFloat32(68, camera.zoom ?? 0, true);
    iv.setFloat32(72, viewport?.width ?? 0, true);
    iv.setFloat32(76, viewport?.height ?? 0, true);
    iv.setUint32(80, 0, true);
    iv.setUint32(84, 0, true);
    iv.setUint32(88, 0, true);
    iv.setUint32(92, 0, true);
  }

  function project(camera, viewport, points, {ndcMode = NDC_WEBGPU} = {}) {
    if (!library) throw Error('Disposed Orbital projector');
    const flat = ArrayBuffer.isView(points) || (points.length > 0 && typeof points[0] === 'number');
    const count = flat ? points.length / 3 : points.length;
    if (!Number.isInteger(count) || count < 0 || count > maxPoints) {
      throw RangeError('Invalid point count: ' + count);
    }
    const inBuf = library.view(input, inBytes, 16);
    const iv = new DataView(inBuf.buffer, inBuf.byteOffset, HEADER_BYTES + count * 12);
    writeCameraHeader(iv, PROJ_MAGIC, PROJ_VERSION, ndcMode, count, camera, viewport);

    if (flat) {
      for (let i = 0; i < count; i++) {
        const base = HEADER_BYTES + i * 12;
        iv.setFloat32(base, points[i * 3], true);
        iv.setFloat32(base + 4, points[i * 3 + 1], true);
        iv.setFloat32(base + 8, points[i * 3 + 2], true);
      }
    } else {
      for (let i = 0; i < count; i++) {
        const base = HEADER_BYTES + i * 12;
        const p = points[i];
        iv.setFloat32(base, p[0], true);
        iv.setFloat32(base + 4, p[1], true);
        iv.setFloat32(base + 8, p[2], true);
      }
    }

    const written = library.call('scene_step', state, input, output, outBytes);
    const expected = OUT_HEADER_BYTES + count * OUT_STRIDE;
    if (written !== expected) {
      throw Error('Orbital projection failed with status ' + written);
    }
    const outBuf = library.view(output, expected, 16);
    const ov = new DataView(outBuf.buffer, outBuf.byteOffset, expected);
    if (ov.getUint32(0, true) !== PROJ_MAGIC ||
        ov.getUint32(4, true) !== PROJ_VERSION ||
        ov.getUint32(8, true) !== expected ||
        ov.getUint32(12, true) !== count) {
      throw Error('Malformed ORBP projection response');
    }
    const results = new Array(count);
    for (let i = 0; i < count; i++) {
      const base = OUT_HEADER_BYTES + i * OUT_STRIDE;
      const flags = ov.getUint32(base + 20, true);
      results[i] = {
        x: ov.getFloat32(base, true),
        y: ov.getFloat32(base + 4, true),
        ndcX: ov.getFloat32(base + 8, true),
        ndcY: ov.getFloat32(base + 12, true),
        ndcZ: ov.getFloat32(base + 16, true),
        flags,
        visible: (flags & CLIP_VISIBLE) !== 0,
        inViewport: (flags & CLIP_IN_VIEWPORT) !== 0,
      };
    }
    return results;
  }

  function projectScreen(camera, viewport, points, options) {
    return project(camera, viewport, points, options).map(p => p.visible ? [p.x, p.y] : null);
  }

  function viewProjection(camera, viewport, {ndcMode = NDC_WEBGPU, out} = {}) {
    if (!library) throw Error('Disposed Orbital projector');
    if (out !== undefined && (!(out instanceof Float32Array) || out.length < 16)) {
      throw TypeError('Expected Float32Array of length >= 16');
    }
    const inBuf = library.view(input, inBytes, 16);
    const iv = new DataView(inBuf.buffer, inBuf.byteOffset, HEADER_BYTES);
    writeCameraHeader(iv, MATRIX_MAGIC, MATRIX_VERSION, ndcMode, 0, camera, viewport);
    const written = library.call('scene_step', state, input, output, outBytes);
    if (written !== MATRIX_OUT_BYTES) {
      throw Error('Orbital viewProjection failed with status ' + written);
    }
    const outBuf = library.view(output, MATRIX_OUT_BYTES, 16);
    const ov = new DataView(outBuf.buffer, outBuf.byteOffset, MATRIX_OUT_BYTES);
    if (ov.getUint32(0, true) !== MATRIX_MAGIC ||
        ov.getUint32(4, true) !== MATRIX_VERSION ||
        ov.getUint32(8, true) !== MATRIX_OUT_BYTES ||
        ov.getUint32(12, true) !== ndcMode) {
      throw Error('Malformed ORBM viewProjection response');
    }
    const dst = out ?? new Float32Array(16);
    for (let i = 0; i < 16; i++) {
      dst[i] = ov.getFloat32(OUT_HEADER_BYTES + i * 4, true);
    }
    return dst;
  }

  return {
    project,
    projectScreen,
    viewProjection,
    dispose() { library = null; },
  };
}
