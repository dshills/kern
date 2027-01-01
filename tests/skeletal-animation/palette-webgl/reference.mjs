// Independent f64 CPU reference for PAL1 skeletal deformation.
//
// Evaluates committed SceneRegistry({profile: 'PAL1'}) snapshots directly
// according to specs/skeletal-animation/SPEC.md (R3), std/skin.kern, and
// specs/skeletal-animation/palette/README.md without sharing any GPU code.

const CANCELLED = 1e-6;

export const IDENTITY_MAT4 = Object.freeze([
  1, 0, 0, 0,
  0, 1, 0, 0,
  0, 0, 1, 0,
  0, 0, 0, 1,
]);

function cross(a, b) {
  return [
    a[1] * b[2] - a[2] * b[1],
    a[2] * b[0] - a[0] * b[2],
    a[0] * b[1] - a[1] * b[0],
  ];
}

function dot3(a, b) {
  return a[0] * b[0] + a[1] * b[1] + a[2] * b[2];
}

function length3(v) {
  return Math.hypot(v[0], v[1], v[2]);
}

function normalize3(v) {
  const len = length3(v);
  return [v[0] / len, v[1] / len, v[2] / len];
}

function multiplyMat4(a, b) {
  const out = new Array(16);
  for (let c = 0; c < 16; c += 4) {
    for (let r = 0; r < 4; r++) {
      out[c + r] =
        a[r] * b[c] +
        a[r + 4] * b[c + 1] +
        a[r + 8] * b[c + 2] +
        a[r + 12] * b[c + 3];
    }
  }
  return out;
}

function localMatrix({translation, rotation, scale}) {
  const len = Math.hypot(rotation[0], rotation[1], rotation[2], rotation[3]);
  const x = rotation[0] / len;
  const y = rotation[1] / len;
  const z = rotation[2] / len;
  const w = rotation[3] / len;
  const [sx, sy, sz] = scale;
  return [
    sx * (1 - 2 * (y * y + z * z)), sx * 2 * (x * y + z * w),       sx * 2 * (x * z - y * w),       0,
    sy * 2 * (x * y - z * w),       sy * (1 - 2 * (x * x + z * z)), sy * 2 * (y * z + x * w),       0,
    sz * 2 * (x * z + y * w),       sz * 2 * (y * z - x * w),       sz * (1 - 2 * (x * x + y * y)), 0,
    translation[0],                 translation[1],                 translation[2],                 1,
  ];
}

// Column-major 3x3 cofactor matrix of the upper-left 3x3 of a right-handed
// affine mat4, rescaled by its largest magnitude entry so scales stay in f32
// range. Matches examples/web-graphics/direct/scene.mjs.
export function normalMatrix(m) {
  const a = [m[0], m[1], m[2]];
  const b = [m[4], m[5], m[6]];
  const c = [m[8], m[9], m[10]];
  const cols = [...cross(b, c), ...cross(c, a), ...cross(a, b)];
  const largest = Math.max(...cols.map(Math.abs));
  return cols.map(v => v / largest);
}

function anyPerpendicular(n) {
  const ax = Math.abs(n[0]);
  const ay = Math.abs(n[1]);
  const az = Math.abs(n[2]);
  const axis = (ax <= ay && ax <= az) ? [1, 0, 0]
    : (ay <= az) ? [0, 1, 0]
    : [0, 0, 1];
  const d = dot3(axis, n);
  return normalize3([axis[0] - n[0] * d, axis[1] - n[1] * d, axis[2] - n[2] * d]);
}

function mulMat4Point(m, p) {
  return [
    m[0] * p[0] + m[4] * p[1] + m[8] * p[2] + m[12],
    m[1] * p[0] + m[5] * p[1] + m[9] * p[2] + m[13],
    m[2] * p[0] + m[6] * p[1] + m[10] * p[2] + m[14],
  ];
}

function mulMat4Dir(m, d) {
  return [
    m[0] * d[0] + m[4] * d[1] + m[8] * d[2],
    m[1] * d[0] + m[5] * d[1] + m[9] * d[2],
    m[2] * d[0] + m[6] * d[1] + m[10] * d[2],
  ];
}

function mulMat3Vec(m, v) {
  return [
    m[0] * v[0] + m[3] * v[1] + m[6] * v[2],
    m[1] * v[0] + m[4] * v[1] + m[7] * v[2],
    m[2] * v[0] + m[5] * v[1] + m[8] * v[2],
  ];
}

// Collect all live op 20 skinned leaves from a committed SceneRegistry.objects
// map. Parents always precede children in SceneRegistry insertion order.
export function collectSkinnedDraws(objects) {
  const worlds = new Map([[0, IDENTITY_MAT4]]);
  const draws = [];
  for (const r of objects.values()) {
    if (r.parent === undefined) continue;
    const parentWorld = worlds.get(r.parent);
    const world = r.transform ? multiplyMat4(parentWorld, localMatrix(r.transform)) : parentWorld;
    if (r.op === 1) {
      worlds.set(r.id, world);
      continue;
    }
    if (r.op !== 20) continue;
    const skin = objects.get(r.skin);
    const palette = objects.get(r.palette);
    const geometry = objects.get(skin.geometry);
    const material = objects.get(r.material);
    draws.push({
      node: r,
      skin,
      palette,
      geometry,
      material,
      world,
      worldNormal: normalMatrix(world),
    });
  }
  return draws;
}

function applyRowsPoint(r0, r1, r2, p) {
  return [
    r0[0] * p[0] + r0[1] * p[1] + r0[2] * p[2] + r0[3],
    r1[0] * p[0] + r1[1] * p[1] + r1[2] * p[2] + r1[3],
    r2[0] * p[0] + r2[1] * p[1] + r2[2] * p[2] + r2[3],
  ];
}

function applyRowsDir(r0, r1, r2, d) {
  return [
    r0[0] * d[0] + r0[1] * d[1] + r0[2] * d[2],
    r1[0] * d[0] + r1[1] * d[1] + r1[2] * d[2],
    r2[0] * d[0] + r2[1] * d[1] + r2[2] * d[2],
  ];
}

function jointRows(rows, joint) {
  const base = joint * 12;
  return [
    [rows[base], rows[base + 1], rows[base + 2], rows[base + 3]],
    [rows[base + 4], rows[base + 5], rows[base + 6], rows[base + 7]],
    [rows[base + 8], rows[base + 9], rows[base + 10], rows[base + 11]],
  ];
}

// Independent f64 scalar deformation for one op 20 skinned draw.
export function deformLeafCPU(draw) {
  const {node, skin, palette, geometry, world, worldNormal} = draw;
  const {vertices: bind, stride} = geometry;
  const {joints, weights, vertexCount} = skin;
  const {rows} = palette;
  const hasTangent = stride === 12;
  const out = new Array(vertexCount);

  for (let i = 0; i < vertexCount; i++) {
    const vOff = i * stride;
    const iOff = i * 4;
    const p = [bind[vOff], bind[vOff + 1], bind[vOff + 2]];
    const n = [bind[vOff + 3], bind[vOff + 4], bind[vOff + 5]];
    const t = hasTangent
      ? [bind[vOff + 8], bind[vOff + 9], bind[vOff + 10], bind[vOff + 11]]
      : null;

    let sum = 0;
    for (let k = 0; k < 4; k++) {
      if (weights[iOff + k] > 0) sum += weights[iOff + k];
    }

    const b0 = [0, 0, 0, 0];
    const b1 = [0, 0, 0, 0];
    const b2 = [0, 0, 0, 0];
    for (let k = 0; k < 4; k++) {
      const rawW = weights[iOff + k];
      if (rawW <= 0) continue;
      const w = rawW / sum;
      const [r0, r1, r2] = jointRows(rows, joints[iOff + k]);
      for (let c = 0; c < 4; c++) {
        b0[c] += w * r0[c];
        b1[c] += w * r1[c];
        b2[c] += w * r2[c];
      }
    }

    // PAL1 guarantees canonical ordering so lane 0 is the first active
    // (highest-weight, lowest-index on tie) fallback joint.
    const [d0, d1, d2] = jointRows(rows, joints[iOff]);

    const modelPos = applyRowsPoint(b0, b1, b2, p);
    const rawN = applyRowsDir(b0, b1, b2, n);
    const modelNormal = length3(rawN) >= CANCELLED
      ? normalize3(rawN)
      : normalize3(applyRowsDir(d0, d1, d2, n));

    const worldPos = mulMat4Point(world, modelPos);
    const worldN = normalize3(mulMat3Vec(worldNormal, modelNormal));

    let modelTangent = null;
    let worldTangent = null;
    if (hasTangent) {
      const bindT = [t[0], t[1], t[2]];
      const rawT = applyRowsDir(b0, b1, b2, bindT);
      const turnedT = length3(rawT) >= CANCELLED
        ? rawT
        : applyRowsDir(d0, d1, d2, bindT);
      const proj = dot3(turnedT, modelNormal);
      const flatT = [
        turnedT[0] - modelNormal[0] * proj,
        turnedT[1] - modelNormal[1] * proj,
        turnedT[2] - modelNormal[2] * proj,
      ];
      const modelTxyz = length3(flatT) >= CANCELLED
        ? normalize3(flatT)
        : anyPerpendicular(modelNormal);
      modelTangent = [...modelTxyz, t[3]];

      const worldTdir = mulMat4Dir(world, modelTxyz);
      const wProj = dot3(worldTdir, worldN);
      const worldTflat = [
        worldTdir[0] - worldN[0] * wProj,
        worldTdir[1] - worldN[1] * wProj,
        worldTdir[2] - worldN[2] * wProj,
      ];
      const worldTxyz = length3(worldTflat) >= CANCELLED
        ? normalize3(worldTflat)
        : anyPerpendicular(worldN);
      worldTangent = [...worldTxyz, t[3]];
    }

    out[i] = {
      modelPos,
      modelNormal,
      worldPos,
      worldNormal: worldN,
      modelTangent,
      worldTangent,
    };
  }

  return {
    id: node.id,
    vertexCount,
    stride,
    hasTangent,
    vertices: out,
  };
}

export function deformSceneCPU(objects) {
  return collectSkinnedDraws(objects).map(deformLeafCPU);
}

// Compare GPU transform-feedback readback against the independent CPU reference.
// Returns peak component errors and unit/orthogonality residuals.
export function compareDeformed(gpuLeaf, cpuLeaf) {
  if (gpuLeaf.id !== cpuLeaf.id) {
    throw Error(`Leaf ID mismatch: GPU ${gpuLeaf.id} vs CPU ${cpuLeaf.id}`);
  }
  if (gpuLeaf.vertexCount !== cpuLeaf.vertexCount) {
    throw Error(`Vertex count mismatch on leaf ${gpuLeaf.id}: GPU ${gpuLeaf.vertexCount} vs CPU ${cpuLeaf.vertexCount}`);
  }
  const metrics = {
    maxModelPosErr: 0,
    maxWorldPosErr: 0,
    maxModelNormalErr: 0,
    maxWorldNormalErr: 0,
    maxModelNormalLenErr: 0,
    maxWorldNormalLenErr: 0,
    maxModelTangentErr: 0,
    maxWorldTangentErr: 0,
    maxModelTangentDot: 0,
    maxWorldTangentDot: 0,
    maxTangentWErr: 0,
  };

  function finiteVec(v, label, index) {
    for (let k = 0; k < v.length; k++) {
      if (!Number.isFinite(v[k])) {
        throw Error(`Nonfinite ${label}[${k}] at leaf ${gpuLeaf.id} vertex ${index}: ${v[k]}`);
      }
    }
  }

  function maxDiff(a, b) {
    let err = 0;
    for (let k = 0; k < a.length; k++) {
      err = Math.max(err, Math.abs(a[k] - b[k]));
    }
    return err;
  }

  for (let i = 0; i < cpuLeaf.vertexCount; i++) {
    const g = gpuLeaf.vertices[i];
    const c = cpuLeaf.vertices[i];
    finiteVec(g.modelPos, 'modelPos', i);
    finiteVec(g.modelNormal, 'modelNormal', i);
    finiteVec(g.worldPos, 'worldPos', i);
    finiteVec(g.worldNormal, 'worldNormal', i);

    metrics.maxModelPosErr = Math.max(metrics.maxModelPosErr, maxDiff(g.modelPos, c.modelPos));
    metrics.maxWorldPosErr = Math.max(metrics.maxWorldPosErr, maxDiff(g.worldPos, c.worldPos));
    metrics.maxModelNormalErr = Math.max(metrics.maxModelNormalErr, maxDiff(g.modelNormal, c.modelNormal));
    metrics.maxWorldNormalErr = Math.max(metrics.maxWorldNormalErr, maxDiff(g.worldNormal, c.worldNormal));
    metrics.maxModelNormalLenErr = Math.max(metrics.maxModelNormalLenErr, Math.abs(length3(g.modelNormal) - 1));
    metrics.maxWorldNormalLenErr = Math.max(metrics.maxWorldNormalLenErr, Math.abs(length3(g.worldNormal) - 1));

    if (cpuLeaf.hasTangent) {
      finiteVec(g.modelTangent, 'modelTangent', i);
      finiteVec(g.worldTangent, 'worldTangent', i);
      metrics.maxModelTangentErr = Math.max(metrics.maxModelTangentErr, maxDiff(g.modelTangent.slice(0, 3), c.modelTangent.slice(0, 3)));
      metrics.maxWorldTangentErr = Math.max(metrics.maxWorldTangentErr, maxDiff(g.worldTangent.slice(0, 3), c.worldTangent.slice(0, 3)));
      metrics.maxModelTangentDot = Math.max(metrics.maxModelTangentDot, Math.abs(dot3(g.modelNormal, g.modelTangent)));
      metrics.maxWorldTangentDot = Math.max(metrics.maxWorldTangentDot, Math.abs(dot3(g.worldNormal, g.worldTangent)));
      metrics.maxTangentWErr = Math.max(
        metrics.maxTangentWErr,
        Math.abs(g.modelTangent[3] - c.modelTangent[3]),
        Math.abs(g.worldTangent[3] - c.worldTangent[3]),
      );
    }
  }

  return metrics;
}
