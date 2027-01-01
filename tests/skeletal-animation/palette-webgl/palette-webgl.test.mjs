// P7 isolated WebGL 2 feasibility probe for PAL1 skeletal palette skinning.
//
// Runs real PAL1 golden fixtures from specs/skeletal-animation/palette/golden/
// through SceneRegistry({profile: 'PAL1'}), deforms them in Chrome WebGL 2 via
// RGBA32F palette texture texelFetch() and transform feedback readback, and
// compares positions, normals, and tangents against an independent f64 CPU
// reference.
//
// Run from the repository root:
//   node --test tests/skeletal-animation/palette-webgl/palette-webgl.test.mjs

import assert from 'node:assert/strict';
import {openChrome} from '../../../examples/web-graphics/test/launch.mjs';
import {readFileSync} from 'node:fs';
import {resolve} from 'node:path';
import {after, before, test} from 'node:test';
import {fileURLToPath} from 'node:url';
import {SceneRegistry} from '../../../examples/web-graphics/scene-protocol.mjs';
import {compareDeformed, deformSceneCPU} from './reference.mjs';

const HERE = fileURLToPath(new URL('.', import.meta.url));
const REPO_ROOT = resolve(HERE, '../../..');
const GOLDEN_DIR = resolve(REPO_ROOT, 'specs/skeletal-animation/palette/golden');
const SCENE_PROTOCOL_PATH = resolve(REPO_ROOT, 'examples/web-graphics/scene-protocol.mjs');
const REFERENCE_PATH = resolve(HERE, 'reference.mjs');
const PROBE_PATH = resolve(HERE, 'webgl2-probe.mjs');

// R7 tolerances from specs/skeletal-animation/SPEC.md.
const GPU_POS_TOL = 1e-4;
const GPU_NORMAL_TOL = 1e-4;
const GPU_TANGENT_TOL = 1e-4;
const GPU_TANGENT_DOT_TOL = 1e-4;

function readGolden(name) {
  return readFileSync(resolve(GOLDEN_DIR, `${name}.bin`));
}

function assertCloseVec(actual, expected, tol, label) {
  assert.equal(actual.length, expected.length, `${label}: length mismatch`);
  for (let i = 0; i < expected.length; i++) {
    assert.ok(
      Math.abs(actual[i] - expected[i]) <= tol,
      `${label}[${i}]: got ${actual[i]}, expected ${expected[i]} (tol ${tol})`,
    );
  }
}

function assertMatchesCPU(gpuDraws, cpuDraws, label) {
  assert.deepEqual(
    gpuDraws.map(d => d.id),
    cpuDraws.map(d => d.id),
    `${label}: skinned leaf IDs diverged`,
  );
  let worstPos = 0;
  let worstNormal = 0;
  let worstNormalLen = 0;
  let worstTangent = 0;
  let worstTangentDot = 0;
  for (let i = 0; i < cpuDraws.length; i++) {
    const m = compareDeformed(gpuDraws[i], cpuDraws[i]);
    assert.ok(m.maxModelPosErr <= GPU_POS_TOL, `${label} leaf ${cpuDraws[i].id} modelPos err ${m.maxModelPosErr}`);
    assert.ok(m.maxWorldPosErr <= GPU_POS_TOL, `${label} leaf ${cpuDraws[i].id} worldPos err ${m.maxWorldPosErr}`);
    assert.ok(m.maxModelNormalErr <= GPU_NORMAL_TOL, `${label} leaf ${cpuDraws[i].id} modelNormal err ${m.maxModelNormalErr}`);
    assert.ok(m.maxWorldNormalErr <= GPU_NORMAL_TOL, `${label} leaf ${cpuDraws[i].id} worldNormal err ${m.maxWorldNormalErr}`);
    assert.ok(m.maxModelNormalLenErr <= GPU_NORMAL_TOL, `${label} leaf ${cpuDraws[i].id} modelNormal len err ${m.maxModelNormalLenErr}`);
    assert.ok(m.maxWorldNormalLenErr <= GPU_NORMAL_TOL, `${label} leaf ${cpuDraws[i].id} worldNormal len err ${m.maxWorldNormalLenErr}`);
    if (cpuDraws[i].hasTangent) {
      assert.ok(m.maxModelTangentErr <= GPU_TANGENT_TOL, `${label} leaf ${cpuDraws[i].id} modelTangent err ${m.maxModelTangentErr}`);
      assert.ok(m.maxWorldTangentErr <= GPU_TANGENT_TOL, `${label} leaf ${cpuDraws[i].id} worldTangent err ${m.maxWorldTangentErr}`);
      assert.ok(m.maxModelTangentDot <= GPU_TANGENT_DOT_TOL, `${label} leaf ${cpuDraws[i].id} model dot(n,t) ${m.maxModelTangentDot}`);
      assert.ok(m.maxWorldTangentDot <= GPU_TANGENT_DOT_TOL, `${label} leaf ${cpuDraws[i].id} world dot(n,t) ${m.maxWorldTangentDot}`);
      assert.equal(m.maxTangentWErr, 0, `${label} leaf ${cpuDraws[i].id} tangent handedness changed`);
    }
    worstPos = Math.max(worstPos, m.maxModelPosErr, m.maxWorldPosErr);
    worstNormal = Math.max(worstNormal, m.maxModelNormalErr, m.maxWorldNormalErr);
    worstNormalLen = Math.max(worstNormalLen, m.maxModelNormalLenErr, m.maxWorldNormalLenErr);
    worstTangent = Math.max(worstTangent, m.maxModelTangentErr, m.maxWorldTangentErr);
    worstTangentDot = Math.max(worstTangentDot, m.maxModelTangentDot, m.maxWorldTangentDot);
  }
  return {worstPos, worstNormal, worstNormalLen, worstTangent, worstTangentDot};
}

// Minimal PAL1 wire encoder for synthetic R3/limit edge-case frames staged
// through SceneRegistry({profile: 'PAL1'}).
function packU32(...values) {
  const b = Buffer.alloc(values.length * 4);
  values.forEach((v, i) => b.writeUInt32LE(v, i * 4));
  return b;
}
function packU16(...values) {
  const b = Buffer.alloc(values.length * 2);
  values.forEach((v, i) => b.writeUInt16LE(v, i * 2));
  return b;
}
function packF32(...values) {
  const b = Buffer.alloc(values.length * 4);
  values.forEach((v, i) => b.writeFloatLE(v, i * 4));
  return b;
}
function palRecord(op, id, ...parts) {
  const body = Buffer.concat(parts);
  return Buffer.concat([packU32(op, 16 + body.length, id, 0), body]);
}
function palFrame(...records) {
  const body = Buffer.concat(records);
  return Buffer.concat([packU32(0x4e43534b, 4, 16 + body.length, records.length), body]);
}
function rotYRows(angle, tx = 0, ty = 0, tz = 0) {
  const c = Math.cos(angle);
  const s = Math.sin(angle);
  // Columns: X=(c,0,-s), Y=(0,1,0), Z=(s,0,c), T=(tx,ty,tz) -> stored row-major 3x4
  return packF32(c, 0, s, tx, 0, 1, 0, ty, -s, 0, c, tz);
}
function rotZRows(angle, tx = 0, ty = 0, tz = 0) {
  const c = Math.cos(angle);
  const s = Math.sin(angle);
  return packF32(c, -s, 0, tx, s, c, 0, ty, 0, 0, 1, tz);
}
function rotXRows(angle, tx = 0, ty = 0, tz = 0) {
  const c = Math.cos(angle);
  const s = Math.sin(angle);
  return packF32(1, 0, 0, tx, 0, c, -s, ty, 0, s, c, tz);
}
const ID_ROWS = packF32(1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0);

const baseUrl = 'https://palette.test';
let browser;
let page;
let pageErrors = [];

async function resetBrowserSession() {
  return page.evaluate(() => window.__palProbe.reset());
}

async function stepBoth(nodeRegistry, bytes) {
  nodeRegistry.stage(bytes).commit();
  const cpuDraws = deformSceneCPU(nodeRegistry.objects);
  const gpu = await page.evaluate(
    b64 => window.__palProbe.step(b64),
    Buffer.from(bytes).toString('base64'),
  );
  return {cpuDraws, gpu};
}

before(async () => {
  const files = new Map([
    ['/', {
      type: 'text/html; charset=utf-8',
      body: Buffer.from(`<!doctype html>
<meta charset="utf-8">
<title>PAL1 WebGL2 Feasibility Probe</title>
<script type="module">
import {SceneRegistry} from '/scene-protocol.mjs';
import {createPaletteProbe} from '/webgl2-probe.mjs';

const canvas = document.createElement('canvas');
canvas.width = 16;
canvas.height = 16;
document.body.appendChild(canvas);

let registry = new SceneRegistry({profile: 'PAL1'});
let probe = createPaletteProbe(canvas);

function decodeBase64(b64) {
  const raw = atob(b64);
  const bytes = new Uint8Array(raw.length);
  for (let i = 0; i < raw.length; i++) bytes[i] = raw.charCodeAt(i);
  return bytes;
}

window.__palProbe = {
  info() {
    return probe.info;
  },
  reset() {
    probe.dispose();
    registry = new SceneRegistry({profile: 'PAL1'});
    probe = createPaletteProbe(canvas);
    return probe.info;
  },
  step(b64) {
    registry.stage(decodeBase64(b64)).commit();
    return probe.deformScene(registry.objects);
  },
  dispose() {
    return probe.dispose();
  },
};
window.__palProbeReady = true;
</script>`),
    }],
    ['/scene-protocol.mjs', {type: 'text/javascript; charset=utf-8', body: readFileSync(SCENE_PROTOCOL_PATH)}],
    ['/reference.mjs', {type: 'text/javascript; charset=utf-8', body: readFileSync(REFERENCE_PATH)}],
    ['/webgl2-probe.mjs', {type: 'text/javascript; charset=utf-8', body: readFileSync(PROBE_PATH)}],
  ]);

  browser = await openChrome();
  page = await browser.newPage();
  pageErrors = [];
  page.on('pageerror', err => pageErrors.push(`pageerror: ${err.message}`));
  page.on('console', msg => {
    if (msg.type() === 'error') pageErrors.push(`console.error: ${msg.text()}`);
  });
  await page.route('**/*', route => {
    const url = new URL(route.request().url());
    const file = url.origin === baseUrl && files.get(url.pathname);
    return file ? route.fulfill({contentType:file.type,body:file.body}) : route.abort();
  });
  await page.goto(`${baseUrl}/`);
  await page.waitForFunction(() => window.__palProbeReady === true, null, {timeout: 10000});
});

after(async () => {
  if (page) {
    try {
      await page.evaluate(() => window.__palProbe?.dispose());
    } catch {
      // Page may already be closed on failure.
    }
    await page.close();
  }
  await browser?.close();
});

test('Chrome WebGL 2 reports actual backend, float texture fetch, and transform feedback limits', async () => {
  const info = await page.evaluate(() => window.__palProbe.info());
  const chromeVersion = browser.version();
  assert.equal(info.backend, 'webgl2');
  assert.match(info.version, /WebGL 2\.0/);
  assert.match(info.shadingLanguageVersion, /WebGL GLSL ES 3\.00/);
  assert.ok(info.vendor.length > 0);
  assert.ok(info.renderer.length > 0);

  const {limits} = info;
  assert.ok(limits.maxVertexTextureImageUnits >= 1, `MAX_VERTEX_TEXTURE_IMAGE_UNITS=${limits.maxVertexTextureImageUnits}`);
  assert.ok(limits.maxTextureSize >= 256, `MAX_TEXTURE_SIZE=${limits.maxTextureSize}`);
  assert.ok(limits.maxVertexAttribs >= 5, `MAX_VERTEX_ATTRIBS=${limits.maxVertexAttribs}`);
  assert.ok(limits.maxVertexUniformVectors >= 16, `MAX_VERTEX_UNIFORM_VECTORS=${limits.maxVertexUniformVectors}`);
  assert.ok(
    limits.maxTransformFeedbackInterleavedComponents >= 20,
    `MAX_TRANSFORM_FEEDBACK_INTERLEAVED_COMPONENTS=${limits.maxTransformFeedbackInterleavedComponents}`,
  );
  assert.ok(limits.maxTransformFeedbackSeparateAttribs >= 4);

  console.log(JSON.stringify({
    chromeVersion,
    ...info,
  }, null, 2));
  assert.deepEqual(pageErrors, []);
});

test('real PAL1 golden shared triangle sequence matches independent CPU reference and uploads palettes only', async () => {
  await resetBrowserSession();
  const registry = new SceneRegistry({profile: 'PAL1'});

  const expectations = [
    {
      name: 'setup',
      leafIds: [12, 22],
      uploads: {geometryUploads: 1, skinUploads: 1, paletteUploads: 2, paletteBytesUploaded: 6144},
      check(draws) {
        const l12 = draws.find(d => d.id === 12);
        const l22 = draws.find(d => d.id === 22);
        assertCloseVec(l12.vertices[0].worldPos, [0, 0, 0], GPU_POS_TOL, 'setup l12 v0');
        assertCloseVec(l12.vertices[1].worldPos, [2, 0, 0], GPU_POS_TOL, 'setup l12 v1');
        assertCloseVec(l12.vertices[2].worldPos, [1, 2, 0], GPU_POS_TOL, 'setup l12 v2');
        assertCloseVec(l22.vertices[0].worldPos, [3, 0, 0], GPU_POS_TOL, 'setup l22 v0');
        assertCloseVec(l22.vertices[1].worldPos, [5, 0, 0], GPU_POS_TOL, 'setup l22 v1');
        assertCloseVec(l22.vertices[2].worldPos, [4, 2, 0], GPU_POS_TOL, 'setup l22 v2');
      },
    },
    {
      name: 'share',
      leafIds: [12, 22, 31],
      uploads: {geometryUploads: 0, skinUploads: 1, paletteUploads: 0, paletteBytesUploaded: 0},
      check(draws) {
        const l12 = draws.find(d => d.id === 12);
        const l31 = draws.find(d => d.id === 31);
        assert.deepEqual(l31.vertices, l12.vertices, 'share: leaf 31 must match leaf 12 at rest');
      },
    },
    {
      name: 'single',
      leafIds: [12, 22, 31],
      uploads: {geometryUploads: 0, skinUploads: 0, paletteUploads: 1, paletteBytesUploaded: 3072},
      check(draws) {
        for (const id of [12, 31]) {
          const leaf = draws.find(d => d.id === id);
          assertCloseVec(leaf.vertices[0].worldPos, [0, 0, 0], GPU_POS_TOL, `single l${id} v0`);
          assertCloseVec(leaf.vertices[1].worldPos, [1, 1, 0], GPU_POS_TOL, `single l${id} v1`);
          assertCloseVec(leaf.vertices[2].worldPos, [0, 1, 0], GPU_POS_TOL, `single l${id} v2`);
          for (let v = 0; v < 3; v++) {
            assertCloseVec(leaf.vertices[v].worldNormal, [0, 0, 1], GPU_NORMAL_TOL, `single l${id} n${v}`);
          }
        }
        // Actor 20 must remain untouched at rest (+3 X).
        const l22 = draws.find(d => d.id === 22);
        assertCloseVec(l22.vertices[0].worldPos, [3, 0, 0], GPU_POS_TOL, 'single l22 v0');
        assertCloseVec(l22.vertices[1].worldPos, [5, 0, 0], GPU_POS_TOL, 'single l22 v1');
        assertCloseVec(l22.vertices[2].worldPos, [4, 2, 0], GPU_POS_TOL, 'single l22 v2');
      },
    },
    {
      name: 'unshare',
      leafIds: [12, 22],
      uploads: {geometryUploads: 0, skinUploads: 0, paletteUploads: 0, paletteBytesUploaded: 0},
      check(draws) {
        const l12 = draws.find(d => d.id === 12);
        assertCloseVec(l12.vertices[1].worldPos, [1, 1, 0], GPU_POS_TOL, 'unshare l12 v1');
        assertCloseVec(l12.vertices[2].worldPos, [0, 1, 0], GPU_POS_TOL, 'unshare l12 v2');
      },
    },
    {
      name: 'swap',
      leafIds: [12, 22],
      uploads: {geometryUploads: 0, skinUploads: 0, paletteUploads: 2, paletteBytesUploaded: 6144},
      check(draws) {
        const l12 = draws.find(d => d.id === 12);
        const l22 = draws.find(d => d.id === 22);
        assertCloseVec(l12.vertices[1].worldPos, [2, 0, 0], GPU_POS_TOL, 'swap l12 v1 rest');
        assertCloseVec(l12.vertices[2].worldPos, [1, 2, 0], GPU_POS_TOL, 'swap l12 v2 rest');
        assertCloseVec(l22.vertices[0].worldPos, [3, 0, 0], GPU_POS_TOL, 'swap l22 v0');
        assertCloseVec(l22.vertices[1].worldPos, [4, 1, 0], GPU_POS_TOL, 'swap l22 v1');
        assertCloseVec(l22.vertices[2].worldPos, [3, 1, 0], GPU_POS_TOL, 'swap l22 v2');
      },
    },
    {
      name: 'retire',
      leafIds: [22],
      uploads: {geometryUploads: 0, skinUploads: 0, paletteUploads: 0, paletteBytesUploaded: 0},
      check(draws) {
        const l22 = draws.find(d => d.id === 22);
        assertCloseVec(l22.vertices[1].worldPos, [4, 1, 0], GPU_POS_TOL, 'retire l22 v1');
        assertCloseVec(l22.vertices[2].worldPos, [3, 1, 0], GPU_POS_TOL, 'retire l22 v2');
      },
    },
    {
      name: 'release',
      leafIds: [],
      uploads: {geometryUploads: 0, skinUploads: 0, paletteUploads: 0, paletteBytesUploaded: 0},
      check(draws, liveResources) {
        assert.equal(draws.length, 0);
        // Only the persistent transform-feedback readback buffer remains until dispose().
        assert.deepEqual(liveResources, {
          buffers: 1,
          textures: 0,
          vaos: 0,
          transformFeedbacks: 1,
          programs: 1,
        });
      },
    },
  ];

  const peak = {pos: 0, normal: 0, normalLen: 0};
  for (const step of expectations) {
    const {cpuDraws, gpu} = await stepBoth(registry, readGolden(step.name));
    assert.deepEqual(gpu.draws.map(d => d.id), step.leafIds, `${step.name} leaf IDs`);
    assert.deepEqual(gpu.uploads, step.uploads, `${step.name} GPU upload counters`);
    const errs = assertMatchesCPU(gpu.draws, cpuDraws, `shared/${step.name}`);
    peak.pos = Math.max(peak.pos, errs.worstPos);
    peak.normal = Math.max(peak.normal, errs.worstNormal);
    peak.normalLen = Math.max(peak.normalLen, errs.worstNormalLen);
    step.check(gpu.draws, gpu.liveResources);
  }
  console.log('shared golden peak errors:', peak);
  assert.deepEqual(pageErrors, []);
});

test('real PAL1 golden lit sequence matches independent CPU reference for positions, normals, and tangents', async () => {
  await resetBrowserSession();
  const registry = new SceneRegistry({profile: 'PAL1'});

  const steps = [
    {
      name: 'lit',
      leafIds: [12],
      uploads: {geometryUploads: 1, skinUploads: 1, paletteUploads: 1, paletteBytesUploaded: 3072},
      expectedModelPos: [[0, 0, 0], [2, 0, 0], [0, 1, 0]],
      expectedWorldPos: [[0, 0, 0], [2, 0, 0], [0, 1, 0]],
      expectedNormal: [0, 0, 1],
      expectedTangent: [1, 0, 0, -1],
      diffuseCosine: 1.0,
    },
    {
      name: 'lit-pose',
      leafIds: [12],
      uploads: {geometryUploads: 0, skinUploads: 0, paletteUploads: 1, paletteBytesUploaded: 3072},
      expectedModelPos: [[3, 0, 0], [4.2, 0, -1.6], [3, 1, 0]],
      expectedWorldPos: [[3, 0, 0], [4.2, 0, -1.6], [3, 1, 0]],
      expectedNormal: [0.8, 0, 0.6],
      expectedTangent: [0.6, 0, -0.8, -1],
      diffuseCosine: 0.6,
    },
    {
      name: 'lit-parent',
      leafIds: [12],
      uploads: {geometryUploads: 0, skinUploads: 0, paletteUploads: 0, paletteBytesUploaded: 0},
      expectedModelPos: [[3, 0, 0], [4.2, 0, -1.6], [3, 1, 0]],
      expectedWorldPos: [[0, 0, 0], [1.2, 0, -1.6], [0, 1, 0]],
      expectedNormal: [0.8, 0, 0.6],
      expectedTangent: [0.6, 0, -0.8, -1],
      diffuseCosine: 0.6,
    },
    {
      name: 'lit-map',
      leafIds: [13],
      uploads: {geometryUploads: 0, skinUploads: 0, paletteUploads: 0, paletteBytesUploaded: 0},
      expectedModelPos: [[3, 0, 0], [4.2, 0, -1.6], [3, 1, 0]],
      expectedWorldPos: [[0, 0, 0], [1.2, 0, -1.6], [0, 1, 0]],
      expectedNormal: [0.8, 0, 0.6],
      expectedTangent: [0.6, 0, -0.8, -1],
      diffuseCosine: 0.6,
    },
  ];

  const peak = {pos: 0, normal: 0, normalLen: 0, tangent: 0, tangentDot: 0};
  const saved = {};
  for (const step of steps) {
    const {cpuDraws, gpu} = await stepBoth(registry, readGolden(step.name));
    saved[step.name] = {cpuDraws, gpuDraws: gpu.draws};
    assert.deepEqual(gpu.draws.map(d => d.id), step.leafIds, `${step.name} leaf IDs`);
    assert.deepEqual(gpu.uploads, step.uploads, `${step.name} GPU upload counters`);
    const errs = assertMatchesCPU(gpu.draws, cpuDraws, `lit/${step.name}`);
    peak.pos = Math.max(peak.pos, errs.worstPos);
    peak.normal = Math.max(peak.normal, errs.worstNormal);
    peak.normalLen = Math.max(peak.normalLen, errs.worstNormalLen);
    peak.tangent = Math.max(peak.tangent, errs.worstTangent);
    peak.tangentDot = Math.max(peak.tangentDot, errs.worstTangentDot);

    const leaf = gpu.draws[0];
    assert.equal(leaf.hasTangent, true);
    for (let i = 0; i < 3; i++) {
      const v = leaf.vertices[i];
      assertCloseVec(v.modelPos, step.expectedModelPos[i], GPU_POS_TOL, `${step.name} v${i} modelPos`);
      assertCloseVec(v.worldPos, step.expectedWorldPos[i], GPU_POS_TOL, `${step.name} v${i} worldPos`);
      assertCloseVec(v.modelNormal, step.expectedNormal, GPU_NORMAL_TOL, `${step.name} v${i} modelNormal`);
      assertCloseVec(v.worldNormal, step.expectedNormal, GPU_NORMAL_TOL, `${step.name} v${i} worldNormal`);
      assertCloseVec(v.modelTangent, step.expectedTangent, GPU_TANGENT_TOL, `${step.name} v${i} modelTangent`);
      assertCloseVec(v.worldTangent, step.expectedTangent, GPU_TANGENT_TOL, `${step.name} v${i} worldTangent`);
      // Hard directional light along -Z has toLight = (0,0,1), so diffuse cosine is worldNormal.z.
      assert.ok(
        Math.abs(v.worldNormal[2] - step.diffuseCosine) <= GPU_NORMAL_TOL,
        `${step.name} v${i} diffuse cosine ${v.worldNormal[2]} vs ${step.diffuseCosine}`,
      );
      // Bitangent B = w * cross(N, T) must stay (0, -1, 0).
      const n = v.worldNormal;
      const t = v.worldTangent;
      const b = [
        t[3] * (n[1] * t[2] - n[2] * t[1]),
        t[3] * (n[2] * t[0] - n[0] * t[2]),
        t[3] * (n[0] * t[1] - n[1] * t[0]),
      ];
      assertCloseVec(b, [0, -1, 0], GPU_TANGENT_TOL, `${step.name} v${i} bitangent`);
    }
  }

  // Negative control: bind pose readback must fail comparison against posed CPU reference.
  const mismatch = compareDeformed(saved.lit.gpuDraws[0], saved['lit-pose'].cpuDraws[0]);
  assert.ok(mismatch.maxWorldPosErr > 2.0, `Expected large pos error on bind vs posed, got ${mismatch.maxWorldPosErr}`);
  assert.ok(mismatch.maxWorldNormalErr > 0.4, `Expected large normal error on bind vs posed, got ${mismatch.maxWorldNormalErr}`);

  console.log('lit golden peak errors:', peak);
  assert.deepEqual(pageErrors, []);
});

test('R3 cancellation fallback, 256-joint RGBA32F addressing, and non-uniform actor scale match CPU reference', async () => {
  await resetBrowserSession();
  const registry = new SceneRegistry({profile: 'PAL1'});

  // Build a 256-joint PAL1 scene covering:
  // - v0: 50/50 normal + tangent cancellation (j0=+90°Y, j1=-90°Y) -> dominant lane 0 (j0) fallback
  // - v1: tangent collapses onto blended normal (j0=+90°Y, j2=180°Z, bind n=(0,0,1), t=(-1,0,0)) -> anyPerpendicular -> (0,1,0)
  // - v2: 4 active influences sampling joints [255, 127, 1, 0] with weights [0.4, 0.3, 0.2, 0.1]
  //   under a rotated + non-uniformly scaled ancestor group.
  const J = 256;
  const rows = Array.from({length: J}, () => ID_ROWS);
  rows[0] = rotYRows(Math.PI / 2, 0.5, 0, 0);
  rows[1] = rotYRows(-Math.PI / 2, -0.5, 0, 0);
  rows[2] = rotZRows(Math.PI, 0, 0.25, 0);
  rows[127] = rotXRows(0.7, 0.2, -0.3, 0.4);
  rows[255] = rotZRows(-1.1, -0.7, 0.9, -0.2);

  const verts = packF32(
    // v0: pos, normal (0,0,1), uv, tangent (1,0,0,-1)
    0, 0, 0,     0, 0, 1,  0, 0,   1, 0, 0, -1,
    // v1: pos, normal (0,0,1), uv, tangent (-1,0,0,1)
    1, 0, 0,     0, 0, 1,  1, 0,  -1, 0, 0,  1,
    // v2: pos, normal (0,1,0), uv, tangent (0,0,1,1)
    0.5, 1, -0.5, 0, 1, 0, 0, 1,   0, 0, 1,  1,
  );
  const inf = Buffer.concat([
    packU16(0, 1, 0, 0), packF32(0.5, 0.5, 0, 0),
    packU16(0, 2, 0, 0), packF32(0.5, 0.5, 0, 0),
    packU16(255, 127, 1, 0), packF32(0.4, 0.3, 0.2, 0.1),
  ]);

  const halfAngle = Math.PI / 8; // +45° about Y
  const setupBytes = palFrame(
    palRecord(9, 1, packF32(0, 0, 10, 0, 0, 0, 1, 0.1, 100)),
    palRecord(14, 2, packU32(3, 3), verts, packU32(0, 1, 2)),
    palRecord(3, 3, packF32(1, 1, 1, 0.5, 0)),
    palRecord(18, 4, packU32(2, 3, J, 99, 7), inf),
    palRecord(1, 8, packU32(0)),
    palRecord(6, 8, packF32(1.5, -2.0, 0.5, 0, Math.sin(halfAngle), 0, Math.cos(halfAngle), 2.0, 0.5, 1.5)),
    palRecord(1, 10, packU32(8)),
    palRecord(19, 11, packU32(10, J, 99, 7), ...rows),
    palRecord(20, 12, packU32(10, 4, 11, 3)),
  );

  const {cpuDraws, gpu} = await stepBoth(registry, setupBytes);
  assert.equal(gpu.uploads.paletteBytesUploaded, 48 * J);
  const errs = assertMatchesCPU(gpu.draws, cpuDraws, 'edge-cases');

  const [v0, v1, v2] = gpu.draws[0].vertices;
  // v0: cancellation fallback to lane 0 (j0 = +90° about Y): normal -> (1,0,0), tangent -> (0,0,-1,-1).
  assertCloseVec(v0.modelNormal, [1, 0, 0], GPU_NORMAL_TOL, 'v0 cancellation normal');
  assertCloseVec(v0.modelTangent, [0, 0, -1, -1], GPU_TANGENT_TOL, 'v0 cancellation tangent');
  // v1: normal = normalize((1,0,1)), blended tangent parallel to normal -> anyPerpendicular picks (0,1,0).
  assertCloseVec(v1.modelNormal, [Math.SQRT1_2, 0, Math.SQRT1_2], GPU_NORMAL_TOL, 'v1 blended normal');
  assertCloseVec(v1.modelTangent, [0, 1, 0, 1], GPU_TANGENT_TOL, 'v1 anyPerpendicular tangent');
  // v2: confirm non-uniform scale rotated worldNormal differs from rigid modelNormal and still matches CPU.
  assert.ok(
    Math.hypot(
      v2.worldNormal[0] - v2.modelNormal[0],
      v2.worldNormal[1] - v2.modelNormal[1],
      v2.worldNormal[2] - v2.modelNormal[2],
    ) > 0.1,
    'v2 expected distinct worldNormal under rotated non-uniform scale',
  );

  const afterDispose = await page.evaluate(() => window.__palProbe.dispose());
  assert.deepEqual(afterDispose, {
    buffers: 0,
    textures: 0,
    vaos: 0,
    transformFeedbacks: 0,
    programs: 0,
  });
  console.log('edge-case peak errors:', errs);
  assert.deepEqual(pageErrors, []);
});
