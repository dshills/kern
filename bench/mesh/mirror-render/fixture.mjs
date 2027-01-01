// Browser half of bench/mesh/mirror-render/run.mjs.
//
// 1. Exercises both direct backends (examples/web-graphics/direct/webgpu.mjs
//    and webgl2.mjs) on the compiled Kern scene:
//    - confirms directFrame rejects Frame 0's normal-mapped material on both
//      backends ("Direct lighting does not support normal maps");
//    - renders Frame 2 (the same Kern std/mesh stride-12 mirrored-UV / w = +-1
//      geometry on a plain material) on every supported direct backend in both
//      diffuse and PBR modes, checking analytic shading and backend parity.
// 2. Exercises normal-mapped mirrored UVs and tangent handedness (w = +-1) on
//    actual GPU pixels through the repo's Three.js host (scene-view.mjs +
//    renderer.mjs) on both WebGPU and WebGL 2:
//    - Frame 0: 2x2 flat quadrants (plain +1, mirror-u -1, mirror-v -1,
//      mirror-uv +1) built with mesh.split_mirrored + mesh.tangents, verified
//      pixel-by-pixel against an independent unmapped reference across 4 lights;
//    - Negative control: forcing w = +1 leaves plain/mirror-uv identical and
//      visibly breaks mirror-u and mirror-v;
//    - Derivative parity: stripping tangents (stride 12 -> 8) matches explicit
//      tangents on the flat mirrored quadrants;
//    - Frame 1: curved cylindrical arc mirrored across its center meridian
//      with mesh.split_mirrored + mesh.weld + mesh.smooth_tangents, verified
//      pixel-by-pixel against an independent ray-cast reference and w = +1
//      fault injection.
import * as T from 'three/webgpu';
import {openScene} from '../../../examples/web-graphics/scene-session.mjs';
import {createSceneView} from '../../../examples/web-graphics/scene-view.mjs';
import {selectRenderer} from '../../../examples/web-graphics/renderer.mjs';
import {directFrame} from '../../../examples/web-graphics/direct/frame.mjs';
import {createRenderer as createDirectRenderer} from '../../../examples/web-graphics/direct/renderer.mjs';
import {picture as directPicture} from '../../../tests/web-graphics/direct-material-reference.mjs';

const SIZE = 128;
const MAP_W = 8, MAP_H = 8;
const TOLERANCE = 4;
const VISIBLE = 2 * TOLERANCE;
const PANEL = 1, FINISH = 2, MESH = 3;
const TINT = [1, .75, .5], ROUGHNESS = .5, METALNESS = .25;
const LIGHTS = {right: [.8, 0, .6], left: [-.8, 0, .6], up: [0, .8, .6], down: [0, -.8, .6]};

const decodeBase64 = b64 => Uint8Array.from(atob(b64), c => c.charCodeAt(0));

// ---- Independent normal-map oracle (no bytes come from Kern) ----

const grid = (width, height, at) => ({
  width, height,
  data: Array.from({length: width * height}, (_, i) => at(i % width, Math.floor(i / width))),
});
const quantize = v => {
  const n = Math.hypot(...v);
  return v.map(c => Math.floor(128 + 127.5 * c / n) * 2 / 255 - 1);
};
function expectedRelief() {
  const h = (x, y) => (x * x * 23 + y * y * 11 + x * 29 + y * 43 + x * y * 17) & 255;
  const slope = (at, i, n) => (at((i + 1) % n) - at((i + n - 1) % n)) / 2;
  return grid(MAP_W, MAP_H, (x, y) => quantize([
    -3 / 255 * slope(i => h(i, y), x, MAP_W),
     3 / 255 * slope(i => h(x, i), y, MAP_H),
    1,
  ]));
}
// Row 0 of the wire image is v = 1 (top), row height - 1 is v = 0 (bottom).
function sampleUV({width, height, data}, u, v) {
  const x = u * width - .5, y = (1 - v) * height - .5;
  const i = Math.floor(x), j = Math.floor(y);
  const wrap = (k, n) => ((k % n) + n) % n;
  const at = (cx, cy) => data[wrap(cy, height) * width + wrap(cx, width)];
  const fx = x - i, fy = y - j;
  return [0, 1, 2].map(c => T.MathUtils.lerp(
    T.MathUtils.lerp(at(i, j)[c], at(i + 1, j)[c], fx),
    T.MathUtils.lerp(at(i, j + 1)[c], at(i + 1, j + 1)[c], fx),
    fy));
}
const RELIEF = expectedRelief();

// ---- Geometry helpers ----

const sub = (a, b) => [a[0] - b[0], a[1] - b[1], a[2] - b[2]];
const dot = (a, b) => a[0] * b[0] + a[1] * b[1] + a[2] * b[2];
const cross = (a, b) => [a[1] * b[2] - a[2] * b[1], a[2] * b[0] - a[0] * b[2], a[0] * b[1] - a[1] * b[0]];
const unit = v => { const l = Math.hypot(...v); return [v[0] / l, v[1] / l, v[2] / l]; };

function countHandedness({vertices, stride}) {
  if (stride !== 12) throw Error('Expected stride-12 tangent geometry, got ' + stride);
  let pos = 0, neg = 0;
  for (let i = 0; i < vertices.length; i += 12) {
    const w = vertices[i + 11];
    if (w === 1) pos++;
    else if (w === -1) neg++;
    else throw Error('Unexpected tangent w: ' + w);
  }
  return {vertices: vertices.length / 12, pos, neg};
}

function forcePositiveW(record) {
  const vertices = new Float32Array(record.vertices);
  for (let i = 11; i < vertices.length; i += 12) vertices[i] = 1;
  return {...record, vertices};
}

function stripTangents(record) {
  const count = record.vertices.length / 12;
  const vertices = new Float32Array(count * 8);
  for (let i = 0; i < count; i++) {
    for (let k = 0; k < 8; k++) vertices[8 * i + k] = record.vertices[12 * i + k];
  }
  return {...record, vertices, stride: 8};
}

// ---- Analytic arc geometry for independent Frame 1 reference ----

function buildAnalyticArc() {
  const cols = 12, rows = 4, vcols = cols + 1, halfSpan = Math.PI / 3;
  const triangles = [];
  for (let j = 0; j < rows; j++) {
    const v0 = j / rows, v1 = (j + 1) / rows;
    const y0 = -.9 + 1.8 * v0, y1 = -.9 + 1.8 * v1;
    for (let i = 0; i < cols; i++) {
      const mirrored = i >= cols / 2;
      const signU = mirrored ? -1 : 1;
      const vert = (ci, y, v) => {
        const theta = -halfSpan + (2 * halfSpan) * ci / cols;
        const s = Math.sin(theta), c = Math.cos(theta);
        const u = ci <= cols / 2 ? ci / (cols / 2) : (cols - ci) / (cols / 2);
        return {
          p: [s, y, c - .5],
          n: [s, 0, c],
          t: [signU * c, 0, -signU * s],
          b: [0, 1, 0], // same bitangent on both halves: w * (N x T) = (0, +1, 0)
          uv: [u, v],
        };
      };
      const a = vert(i, y0, v0), b = vert(i + 1, y0, v0), c = vert(i + 1, y1, v1), d = vert(i, y1, v1);
      triangles.push({verts: [a, b, c], mirrored}, {verts: [a, c, d], mirrored});
    }
  }
  return triangles;
}
const ARC_TRIANGLES = buildAnalyticArc();

function intersectTriangle(origin, dir, a, b, c) {
  const ab = sub(b, a), ac = sub(c, a), pvec = cross(dir, ac);
  const det = dot(ab, pvec);
  if (det <= 1e-8) return null; // front faces only
  const tvec = sub(origin, a), u = dot(tvec, pvec) / det;
  if (u < 0 || u > 1) return null;
  const qvec = cross(tvec, ab), v = dot(dir, qvec) / det;
  if (v < 0 || u + v > 1) return null;
  const t = dot(ac, qvec) / det;
  return t > 0 ? {t, w0: 1 - u - v, w1: u, w2: v} : null;
}

// ---- Direct renderer check (examples/web-graphics/direct) ----

export async function directSupported() {
  return !!await navigator.gpu?.requestAdapter();
}

export async function checkDirect(base64, requestedModes) {
  const module = await WebAssembly.compile(decodeBase64(base64));
  const session = openScene(module);
  try {
    // Frame 0 carries a normal-mapped material: directFrame must reject it.
    session.step({width: SIZE, height: SIZE}).commit();
    const rejections = {};
    for (const backend of ['webgl2', 'webgpu']) {
      let message = '';
      try { directFrame(session.registry, SIZE, SIZE, backend); }
      catch (err) { message = err.message; }
      if (!/Direct lighting does not support normal maps/.test(message)) {
        throw Error(`directFrame(${backend}) did not reject normal map: ${message || 'no error'}`);
      }
      rejections[backend] = message;
    }

    // Advance through Frame 1 to Frame 2 (same stride-12 mirrored geometry, plain material + lights).
    session.step({width: SIZE, height: SIZE}).commit();
    session.step({width: SIZE, height: SIZE}).commit();
    const geometry = session.registry.objects.get(PANEL);
    const hands = countHandedness(geometry);
    if (hands.vertices !== 16 || hands.pos !== 8 || hands.neg !== 8) {
      throw Error('Unexpected Frame 2 handedness: ' + JSON.stringify(hands));
    }

    const gpuAvailable = await directSupported();
    const modes = requestedModes?.length
      ? requestedModes
      : gpuAvailable ? ['webgl2', 'webgpu'] : ['webgl2'];

    const rendered = {};
    const report = {
      gpuAvailable,
      normalMapRejected: rejections,
      geometry: hands,
      backends: {},
    };

    for (const mode of modes) {
      const {canvas, renderer} = await createDirectRenderer(
        mode, () => Object.assign(document.createElement('canvas'), {width: SIZE, height: SIZE}));
      const gl = renderer.backend === 'webgl2' ? canvas.getContext('webgl2') : null;
      rendered[renderer.backend] = {};
      report.backends[renderer.backend] = {};
      try {
        for (const shading of ['diffuse', 'pbr']) {
          const frame = directFrame(session.registry, SIZE, SIZE, renderer.backend, {shading});
          renderer.draw(frame);
          if (gl) {
            const err = gl.getError();
            if (err) throw Error(`Direct WebGL 2 error 0x${err.toString(16)} (${shading})`);
          }
          const copy = new OffscreenCanvas(SIZE, SIZE).getContext('2d', {willReadFrequently: true});
          copy.drawImage(canvas, 0, 0);
          const pixels = copy.getImageData(0, 0, SIZE, SIZE).data;
          rendered[renderer.backend][shading] = pixels;

          // Compare every interior surface pixel with the repo's CPU reference
          // (direct-material-reference.mjs). All four stride-12 quadrants
          // (plain, mirror-u, mirror-v, mirror-uv) must match flat N=(0,0,1).
          const cam = session.registry.camera;
          const refFrame = {
            ...frame,
            draws: frame.draws.map(d => ({
              world: [...d.world], albedo: d.albedo, metalness: d.metalness, roughness: d.roughness,
              stride: d.geometry.stride, vertices: [...d.geometry.vertices], indices: [...d.geometry.indices],
            })),
          };
          const expected = directPicture(refFrame, cam, SIZE, SIZE);
          let worst = 0, surface = 0;
          for (let y = 1; y < SIZE - 1; y++) for (let x = 1; x < SIZE - 1; x++) {
            const at = y * SIZE + x;
            if (expected.ids[at] < 0) continue;
            // Skip 1px around the outer silhouette where MSAA blends background.
            let inside = true;
            for (let dy = -1; dy <= 1 && inside; dy++) for (let dx = -1; dx <= 1; dx++) {
              if (expected.ids[(y + dy) * SIZE + (x + dx)] < 0) { inside = false; break; }
            }
            if (!inside) continue;
            surface++;
            for (let c = 0; c < 3; c++) {
              const d = Math.abs(pixels[4 * at + c] - expected.colors[3 * at + c]);
              if (d > worst) worst = d;
            }
          }
          if (surface < 1000 || worst > 2) {
            throw Error(`Direct ${renderer.backend} (${shading}) mismatch: surface=${surface}, worst=${worst.toFixed(2)}/255`);
          }
          report.backends[renderer.backend][shading] = {surface, worst: +worst.toFixed(2), draws: frame.stats.draws};
        }
      } finally {
        renderer.dispose();
      }
    }

    // Cross-backend pixel parity between direct WebGPU and direct WebGL 2.
    if (rendered.webgl2 && rendered.webgpu) {
      report.backendParity = {};
      for (const shading of ['diffuse', 'pbr']) {
        const a = rendered.webgl2[shading], b = rendered.webgpu[shading];
        let worst = 0;
        // Skip silhouette edge pixels where MSAA sample positions may differ slightly.
        for (let y = 44; y < 84; y++) for (let x = 44; x < 84; x++) {
          const at = 4 * (y * SIZE + x);
          for (let c = 0; c < 3; c++) worst = Math.max(worst, Math.abs(a[at + c] - b[at + c]));
        }
        if (worst > 2) throw Error(`Direct WebGPU vs WebGL 2 (${shading}) differed by ${worst}/255`);
        report.backendParity[shading] = worst;
      }
    }

    return report;
  } finally {
    session.dispose();
  }
}

// ---- Normal-mapped pixel check (Three.js WebGPU / WebGL 2 host) ----

export async function checkNormalPixels(mode, base64) {
  const bytes = decodeBase64(base64);
  const session = openScene(await WebAssembly.compile(bytes));
  const view = createSceneView();
  const {renderer, backend} = await selectRenderer(
    mode, forceWebGL => new T.WebGPURenderer({forceWebGL, antialias: false}));
  const target = new T.RenderTarget(SIZE, SIZE, {samples: 0});
  const light = new T.DirectionalLight(0xffffff, Math.PI);
  const reference = new T.Mesh(new T.BufferGeometry(), new T.MeshStandardMaterial());
  const stage = new T.Scene();
  stage.add(reference);

  function next() {
    const tx = session.step({width: SIZE, height: SIZE});
    view.apply(tx.records);
    tx.commit();
    return tx;
  }

  function zoomFlat() {
    const {camera} = view;
    camera.zoom = camera.position.z * Math.tan(T.MathUtils.degToRad(camera.fov) / 2);
    camera.aspect = 1;
    camera.updateProjectionMatrix();
  }

  function zoomArc() {
    const {camera} = view;
    // Frame the [-0.866, 0.866] x [-0.9, 0.9] arc comfortably inside the viewport.
    camera.zoom = 0.85 * camera.position.z * Math.tan(T.MathUtils.degToRad(camera.fov) / 2);
    camera.aspect = 1;
    camera.updateProjectionMatrix();
  }

  async function shoot(scene) {
    const shots = [];
    scene.add(light);
    for (const from of Object.values(LIGHTS)) {
      light.position.fromArray(from);
      renderer.render(scene, view.camera);
      const raw = await renderer.readRenderTargetPixelsAsync(target, 0, 0, SIZE, SIZE);
      const rows = Array.from({length: SIZE}, (_, y) => raw.slice(4 * SIZE * y, 4 * SIZE * (y + 1)));
      shots.push(backend === 'webgl2' ? rows.reverse() : rows);
    }
    light.removeFromParent();
    return shots;
  }

  function setReferenceGeometry(position, normal, index, roughness = ROUGHNESS, metalness = METALNESS) {
    reference.geometry.dispose();
    reference.geometry = new T.BufferGeometry();
    reference.geometry.setAttribute('position', new T.Float32BufferAttribute(position, 3));
    reference.geometry.setAttribute('normal', new T.Float32BufferAttribute(normal, 3));
    reference.geometry.setIndex(index);
    reference.material.color.setRGB(...TINT);
    reference.material.roughness = roughness;
    reference.material.metalness = metalness;
  }

  // Independent analytic reference for the 2x2 flat quadrants (z = 0).
  async function shootFlatReference({wrongW = false} = {}) {
    const position = [], normal = [], index = [];
    for (let py = 0; py < SIZE; py++) for (let px = 0; px < SIZE; px++) {
      const wx = 2 * (px + .5) / SIZE - 1;
      const wy = 1 - 2 * (py + .5) / SIZE;
      const mirrorU = wx >= 0, mirrorV = wy >= 0;
      const u = mirrorU ? 1 - wx : wx + 1;
      const v = mirrorV ? 1 - wy : wy + 1;
      const tx = mirrorU ? -1 : 1;
      const w = (mirrorU !== mirrorV) ? -1 : 1;
      // N = (0, 0, 1), T = (tx, 0, 0), N x T = (0, tx, 0), B = w * (N x T) = (0, w * tx, 0).
      const by = (wrongW ? 1 : w) * tx;
      const m = sampleUV(RELIEF, u, v);
      const n = unit([m[0] * tx, m[1] * by, m[2]]);
      const k = position.length / 3;
      for (const [i, j] of [[0, 1], [1, 1], [1, 0], [0, 0]]) {
        position.push(2 * (px + i) / SIZE - 1, 1 - 2 * (py + j) / SIZE, 0);
        normal.push(n[0], n[1], n[2]);
      }
      index.push(k, k + 1, k + 2, k, k + 2, k + 3);
    }
    setReferenceGeometry(position, normal, index);
    return shoot(stage);
  }

  // Independent ray-cast reference for the curved cylindrical arc (Frame 1).
  async function shootArcReference() {
    const {camera} = view;
    const eye = [camera.position.x, camera.position.y, camera.position.z];
    const tanHalf = Math.tan(T.MathUtils.degToRad(camera.fov) / 2) / camera.zoom;
    const hits = new Array(SIZE * SIZE).fill(null);

    for (let py = 0; py < SIZE; py++) for (let px = 0; px < SIZE; px++) {
      const ndcX = 2 * (px + .5) / SIZE - 1;
      const ndcY = 1 - 2 * (py + .5) / SIZE;
      const dir = unit([ndcX * tanHalf, ndcY * tanHalf, -1]);
      let best = null;
      for (const tri of ARC_TRIANGLES) {
        const hit = intersectTriangle(eye, dir, tri.verts[0].p, tri.verts[1].p, tri.verts[2].p);
        if (hit && (!best || hit.t < best.t)) best = {...hit, tri};
      }
      if (best) hits[py * SIZE + px] = best;
    }

    const position = [], normal = [], index = [];
    const interior = new Uint8Array(SIZE * SIZE); // 1 = left (unmirrored), 2 = right (mirrored)
    for (let py = 1; py < SIZE - 1; py++) for (let px = 1; px < SIZE - 1; px++) {
      const hit = hits[py * SIZE + px];
      if (!hit) continue;
      // Exclude 1px boundary around silhouette and around the center mirror seam.
      let clean = true;
      for (let dy = -1; dy <= 1 && clean; dy++) for (let dx = -1; dx <= 1; dx++) {
        const neighbor = hits[(py + dy) * SIZE + (px + dx)];
        if (!neighbor || neighbor.tri.mirrored !== hit.tri.mirrored) { clean = false; break; }
      }
      if (!clean) continue;
      interior[py * SIZE + px] = hit.tri.mirrored ? 2 : 1;

      const {verts: [v0, v1, v2]} = hit.tri;
      const {w0, w1, w2} = hit;
      const lerp3 = key => unit([0, 1, 2].map(c => w0 * v0[key][c] + w1 * v1[key][c] + w2 * v2[key][c]));
      const N = lerp3('n'), Tvec = lerp3('t'), B = lerp3('b');
      const u = w0 * v0.uv[0] + w1 * v1.uv[0] + w2 * v2.uv[0];
      const v = w0 * v0.uv[1] + w1 * v1.uv[1] + w2 * v2.uv[1];
      const m = sampleUV(RELIEF, u, v);
      const wn = unit([0, 1, 2].map(c => m[0] * Tvec[c] + m[1] * B[c] + m[2] * N[c]));

      const hitZ = eye[2] + hit.t * (unit([
        (2 * (px + .5) / SIZE - 1) * tanHalf,
        (1 - 2 * (py + .5) / SIZE) * tanHalf,
        -1,
      ])[2]);
      const depth = eye[2] - hitZ;
      const half = depth * tanHalf;
      const k = position.length / 3;
      for (const [i, j] of [[0, 1], [1, 1], [1, 0], [0, 0]]) {
        position.push((2 * (px + i) / SIZE - 1) * half, (1 - 2 * (py + j) / SIZE) * half, hitZ);
        normal.push(wn[0], wn[1], wn[2]);
      }
      index.push(k, k + 1, k + 2, k, k + 2, k + 3);
    }
    setReferenceGeometry(position, normal, index, 1, 0);
    return {shots: await shoot(stage), interior};
  }

  function compareMasked(a, b, mask) {
    let worst = 0, where = '', covered = 0;
    const visible = new Set();
    const sides = Object.keys(LIGHTS);
    for (let y = 0; y < SIZE; y++) for (let x = 0; x < SIZE; x++) {
      if (!mask(x, y)) continue;
      covered++;
      for (let s = 0; s < sides.length; s++) {
        for (let c = 0; c < 3; c++) {
          const av = a[s][y][4 * x + c], bv = b[s][y][4 * x + c];
          const d = Math.abs(av - bv);
          if (d > worst) {
            worst = d;
            where = `light ${sides[s]}, pixel ${x},${y}, ch ${c}: ${av} vs ${bv}`;
          }
          if (d > VISIBLE) visible.add(y * SIZE + x);
        }
      }
    }
    return {worst, where, covered, visibleShare: covered ? visible.size / covered : 0};
  }

  // Interior masks for each of the 4 quadrants (1px margin from outer edges and center cross-seam).
  const quadrants = {
    plain:    (x, y) => x >= 1 && x < SIZE / 2 - 1 && y >= SIZE / 2 + 1 && y < SIZE - 1,
    mirrorU:  (x, y) => x >= SIZE / 2 + 1 && x < SIZE - 1 && y >= SIZE / 2 + 1 && y < SIZE - 1,
    mirrorV:  (x, y) => x >= 1 && x < SIZE / 2 - 1 && y >= 1 && y < SIZE / 2 - 1,
    mirrorUV: (x, y) => x >= SIZE / 2 + 1 && x < SIZE - 1 && y >= 1 && y < SIZE / 2 - 1,
  };

  function flattenShots(shots) {
    const out = new Uint8Array(shots.length * SIZE * SIZE * 4);
    let at = 0;
    for (const rows of shots) for (const row of rows) { out.set(row, at); at += row.length; }
    return btoa(Array.from(out, x => String.fromCharCode(x)).join(''));
  }

  try {
    renderer.setSize(SIZE, SIZE);
    renderer.setClearColor(0x000000, 1);
    renderer.toneMapping = T.NoToneMapping;
    renderer.setRenderTarget(target);

    // ---- Frame 0: 2x2 mirrored quadrants via mesh.split_mirrored + mesh.tangents ----
    next();
    const quadRecord = session.registry.objects.get(PANEL);
    const quadHands = countHandedness(quadRecord);
    if (quadHands.vertices !== 16 || quadHands.pos !== 8 || quadHands.neg !== 8) {
      throw Error('Unexpected Frame 0 handedness: ' + JSON.stringify(quadHands));
    }
    zoomFlat();
    const actualFlat = await shoot(view.scene);
    const refFlat = await shootFlatReference();
    const flatResults = {};
    for (const [name, mask] of Object.entries(quadrants)) {
      const r = compareMasked(actualFlat, refFlat, mask);
      if (!r.covered || r.worst > TOLERANCE) throw Error(`Frame 0 ${name}: ${r.where}`);
      flatResults[name] = {covered: r.covered, worst: r.worst};
    }

    // Reference sensitivity check: wrong w = +1 on reference breaks mirrorU and mirrorV.
    const refWrongW = await shootFlatReference({wrongW: true});
    for (const name of ['mirrorU', 'mirrorV']) {
      const r = compareMasked(actualFlat, refWrongW, quadrants[name]);
      if (r.visibleShare < .5) throw Error(`Reference wrong-w check too weak on ${name}: ${r.visibleShare}`);
    }

    // GPU fault injection: force w = +1 on all vertex tangents in the scene geometry.
    view.apply([forcePositiveW(quadRecord)]);
    const brokenFlat = await shoot(view.scene);
    const faultFlat = {};
    for (const [name, mask] of Object.entries(quadrants)) {
      const r = compareMasked(actualFlat, brokenFlat, mask);
      const shouldBreak = name === 'mirrorU' || name === 'mirrorV';
      if (shouldBreak) {
        if (r.visibleShare < .5 || r.worst < 40) {
          throw Error(`Forcing w=+1 did not break ${name}: share=${r.visibleShare}, worst=${r.worst}`);
        }
      } else if (r.worst !== 0) {
        throw Error(`Forcing w=+1 unexpectedly changed ${name}: ${r.where}`);
      }
      faultFlat[name] = {worst: r.worst, visibleShare: +r.visibleShare.toFixed(3)};
    }

    // Derivative TBN parity: strip tangents (stride 12 -> 8) on the flat mirrored mesh.
    view.apply([stripTangents(quadRecord)]);
    const derivFlat = await shoot(view.scene);
    const derivParity = {};
    for (const [name, mask] of Object.entries(quadrants)) {
      const r = compareMasked(actualFlat, derivFlat, mask);
      if (r.worst > TOLERANCE) throw Error(`Derivative vs tangent mismatch on ${name}: ${r.where}`);
      derivParity[name] = r.worst;
    }
    view.apply([quadRecord]);

    // ---- Frame 1: Curved mirrored arc via mesh.split_mirrored + mesh.smooth_tangents ----
    next();
    const arcRecord = session.registry.objects.get(PANEL);
    const arcHands = countHandedness(arcRecord);
    if (arcHands.vertices !== 70 || arcHands.pos !== 35 || arcHands.neg !== 35) {
      throw Error('Unexpected Frame 1 handedness: ' + JSON.stringify(arcHands));
    }
    zoomArc();
    const actualArc = await shoot(view.scene);
    const {shots: refArc, interior} = await shootArcReference();
    const arcHalves = {
      leftPlain: (x, y) => interior[y * SIZE + x] === 1,
      rightMirrorU: (x, y) => interior[y * SIZE + x] === 2,
    };
    const arcResults = {};
    for (const [name, mask] of Object.entries(arcHalves)) {
      const r = compareMasked(actualArc, refArc, mask);
      if (r.covered < 500 || r.worst > TOLERANCE) throw Error(`Frame 1 ${name}: covered=${r.covered}, ${r.where}`);
      arcResults[name] = {covered: r.covered, worst: r.worst};
    }

    // GPU fault injection on the curved arc: forcing w = +1 keeps left identical and breaks right.
    view.apply([forcePositiveW(arcRecord)]);
    const brokenArc = await shoot(view.scene);
    const faultArc = {};
    for (const [name, mask] of Object.entries(arcHalves)) {
      const r = compareMasked(actualArc, brokenArc, mask);
      if (name === 'rightMirrorU') {
        if (r.visibleShare < .4 || r.worst < 35) {
          throw Error(`Curved arc w=+1 did not break ${name}: share=${r.visibleShare}, worst=${r.worst}`);
        }
      } else if (r.worst !== 0) {
        throw Error(`Curved arc w=+1 unexpectedly changed ${name}: ${r.where}`);
      }
      faultArc[name] = {worst: r.worst, visibleShare: +r.visibleShare.toFixed(3)};
    }
    view.apply([arcRecord]);

    if (view.get(MESH).material !== view.get(FINISH)) throw Error('The mesh lost its Kern material');

    return {
      backend,
      flat: {geometry: quadHands, quadrants: flatResults, forcePositiveW: faultFlat, derivParity},
      arc: {geometry: arcHands, halves: arcResults, forcePositiveW: faultArc},
      pixels: {flat: flattenShots(actualFlat), arc: flattenShots(actualArc)},
    };
  } finally {
    renderer.setRenderTarget(null);
    reference.geometry.dispose();
    reference.material.dispose();
    target.dispose();
    view.dispose();
    session.dispose();
    await renderer.dispose();
  }
}
