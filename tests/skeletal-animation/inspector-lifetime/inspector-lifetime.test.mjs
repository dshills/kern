// Deterministic lifetime and resource-reuse stress test for the actual
// skeletal-animation pose inspector wasm32 session
// (examples/web-graphics/wildlife/inspect/main.kern).
//
// Reproducible commands (from repository root):
//
//   node --test tests/skeletal-animation/inspector-lifetime/inspector-lifetime.test.mjs
//
// Optional environment variables:
//   KERN=/abs/path/to/kern          Reuse an existing Kern compiler (Go not needed).
//   INSPECT_WASM=/abs/path/to.wasm  Test a prebuilt inspector wasm32 module directly
//                                   (skips compiling from source and debug parity).
//   STEPS=10000                     Number of post-warmup stress seeks (default 10000).
//
// Needs Node (and Go, clang, wasm-ld unless INSPECT_WASM is provided).
import test from 'node:test';
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import {openScene} from '../../../examples/web-graphics/scene-session.mjs';
import {directFrame} from '../../../examples/web-graphics/direct/frame.mjs';

const here = import.meta.dirname;
const root = resolve(here, '../../..');
const wildlifeDir = join(root, 'examples/web-graphics/wildlife');

const WIDTH = 1200;
const HEIGHT = 780;
const MAX_TICK = 780;
const JOINT_COUNT = 29;
const OUTPUT_CAPACITY = 2097152;
const STRESS_SEEKS = Number(process.env.STEPS ?? 10000);
assert.ok(Number.isSafeInteger(STRESS_SEEKS) && STRESS_SEEKS >= 300,
  `STEPS must be an integer >= 300, got ${process.env.STEPS}`);

// Exact scene ID inventory for examples/web-graphics/wildlife/inspect/main.kern.
const CORE_IDS = [1, 2, 3, 5, 10, 11, 12, 13, 14, 20, 21, 22, 23, 24, 30, 31, 32, 33, 34];
const GRID_IDS = [1900, 1901, 1902];
const SKELETON_IDS = [1910, 1911, 1912];
const CONTACT_IDS = [1913, 1914, 1915, 1916, 1917, 1918, 1919, 1920, 1921];
const WARMED_IDS = [...CORE_IDS, ...GRID_IDS, ...SKELETON_IDS, ...CONTACT_IDS].sort((a, b) => a - b);
const WARMED_ID_SET = new Set(WARMED_IDS);
const OVERLAY_PAYLOAD_IDS = [1900, 1910, 1912, 1913];
const OVERLAY_NODES = [1902, 1912, 1918, 1919, 1920, 1921];
const ALLOWED_POST_WARMUP_OPS = new Set([2, 3, 6, 9, 12]);
const GREEN_RING = [0.04, 0.75, 0.2];
const AMBER_RING = [0.95, 0.42, 0.03];

const WEIGHT_BAND_COLORS = [
  [0.045, 0.055, 0.085],
  [0.04, 0.22, 0.95],
  [0.02, 0.80, 0.70],
  [1.0, 0.76, 0.035],
  [1.0, 0.075, 0.015],
];

const encodeControl = ({tick = 0, selection = 0, skeleton = false, contacts = false, grid = false}) =>
  tick * 256 + (grid ? 128 : 0) + (contacts ? 64 : 0) + (skeleton ? 32 : 0) + selection;

const maskOf = ({skeleton, contacts, grid}) =>
  (skeleton ? 1 : 0) | (contacts ? 2 : 0) | (grid ? 4 : 0);

const sortedIds = registry => [...registry.objects.keys()].sort((a, b) => a - b);

function recordPayload(record) {
  if (record?.op === 2) return record.vertices.byteLength + record.indices.byteLength;
  if (record?.op === 15) return record.byteLength;
  if (record?.op === 17) return record.radiance.byteLength;
  return record?.matrices?.byteLength ?? 0;
}

function nearArray(actual, expected, tolerance, label) {
  assert.equal(actual.length, expected.length, `${label}: length mismatch`);
  for (let i = 0; i < actual.length; i++) {
    assert.ok(Math.abs(actual[i] - expected[i]) <= tolerance,
      `${label}[${i}]: ${actual[i]} differs from ${expected[i]} by ${Math.abs(actual[i] - expected[i])} (> ${tolerance})`);
  }
}

function isParked(transform) {
  if (!transform) return false;
  return transform.translation[0] === 0 &&
    transform.translation[1] === -1 &&
    transform.translation[2] === 0 &&
    transform.rotation[0] === 0 &&
    transform.rotation[1] === 0 &&
    transform.rotation[2] === 0 &&
    transform.rotation[3] === 1 &&
    Math.max(...transform.scale) < 0.001 &&
    Math.min(...transform.scale) > 0;
}

function isResting(transform) {
  if (!transform) return true;
  return transform.translation[0] === 0 &&
    transform.translation[1] === 0 &&
    transform.translation[2] === 0 &&
    transform.rotation[0] === 0 &&
    transform.rotation[1] === 0 &&
    transform.rotation[2] === 0 &&
    transform.rotation[3] === 1 &&
    transform.scale[0] === 1 &&
    transform.scale[1] === 1 &&
    transform.scale[2] === 1;
}

function createDriver(wasmBytes) {
  const session = openScene(wasmBytes, {target: 'wasm32', controlExport: 'wildlife_pose'});
  const {registry} = session;
  let eye;
  let target;
  function step(control) {
    const frame = session.step({width: WIDTH, height: HEIGHT, eye, target, control});
    const camera = frame.records.find(r => r.op === 9);
    if (camera) {
      eye = camera.eye;
      target = camera.target;
    }
    frame.commit();
    return {frame, cameraEmitted: Boolean(camera)};
  }
  return {
    session,
    registry,
    step,
    get eye() { return eye; },
    get target() { return target; },
    dispose() { session.dispose(); },
  };
}

function snapshotBaseline(registry) {
  const actorNode = registry.objects.get(1);
  const ambient = registry.objects.get(2);
  const directional = registry.objects.get(3);
  const camera = registry.objects.get(5);
  const geometries = [];
  const materials = [];
  const meshes = [];
  let totalVertices = 0;
  let totalIndices = 0;
  let bodyPayload = 0;
  for (let i = 0; i < 5; i++) {
    const g = registry.objects.get(10 + i);
    const m = registry.objects.get(20 + i);
    const n = registry.objects.get(30 + i);
    const verts = g.vertices.length / g.stride;
    totalVertices += verts;
    totalIndices += g.indices.length;
    bodyPayload += recordPayload(g);
    geometries.push({
      id: 10 + i,
      stride: g.stride,
      vertices: g.vertices.slice(),
      indices: g.indices.slice(),
      vertCount: verts,
      indexCount: g.indices.length,
    });
    materials.push({
      id: 20 + i,
      color: m.color.slice(),
      roughness: m.roughness,
      metalness: m.metalness,
      normalMap: m.normalMap,
    });
    meshes.push({
      id: 30 + i,
      parent: n.parent,
      geometry: n.geometry,
      material: n.material,
    });
  }
  return {
    retainedBytes: registry.retainedBytes,
    bodyPayload,
    totalVertices,
    totalIndices,
    actorTransform: {
      translation: actorNode.transform.translation.slice(),
      rotation: actorNode.transform.rotation.slice(),
      scale: actorNode.transform.scale.slice(),
    },
    ambient: {color: ambient.color.slice(), intensity: ambient.intensity},
    directional: {
      color: directional.color.slice(),
      intensity: directional.intensity,
      direction: directional.direction.slice(),
    },
    camera: {
      eye: camera.eye.slice(),
      target: camera.target.slice(),
      fov: camera.fov,
      near: camera.near,
      far: camera.far,
    },
    geometries,
    materials,
    meshes,
  };
}

// Validate geometry and material records for either natural coat (selection 0)
// or a weight-band selection (1..29), accounting for legitimately variable
// reindexed seam vertices and zero-area filler triangles on empty bands.
function inspectSurfaceSelection(registry, selection, baseline) {
  let bodyPayload = 0;
  let totalVertices = 0;
  let totalIndices = 0;
  let nonFillerVertices = 0;
  let nonFillerIndices = 0;
  let emptyBands = 0;
  const parts = [];

  for (let i = 0; i < 5; i++) {
    const g = registry.objects.get(10 + i);
    const m = registry.objects.get(20 + i);
    assert.equal(g.op, 2, `geometry ${10 + i} op`);
    assert.equal(g.stride, 6, `geometry ${10 + i} stride`);
    assert.equal(m.op, 3, `material ${20 + i} op`);
    const vertCount = g.vertices.length / g.stride;
    const indexCount = g.indices.length;
    assert.ok(Number.isInteger(vertCount) && vertCount >= 3, `geometry ${10 + i} vertCount`);
    assert.ok(indexCount >= 3 && indexCount % 3 === 0, `geometry ${10 + i} indexCount`);
    bodyPayload += recordPayload(g);
    totalVertices += vertCount;
    totalIndices += indexCount;
    parts.push({vertCount, indexCount});

    if (selection === 0) {
      assert.equal(vertCount, baseline.geometries[i].vertCount, `coat part ${i} vertex count`);
      assert.equal(indexCount, baseline.geometries[i].indexCount, `coat part ${i} index count`);
      assert.deepEqual(m.color, baseline.materials[i].color, `coat material ${i} color`);
      assert.equal(m.roughness, baseline.materials[i].roughness, `coat material ${i} roughness`);
      assert.equal(m.metalness, baseline.materials[i].metalness, `coat material ${i} metalness`);
      nonFillerVertices += vertCount;
      nonFillerIndices += indexCount;
    } else {
      nearArray(m.color, WEIGHT_BAND_COLORS[i], 1e-6, `weight band ${i} color`);
      assert.ok(Math.abs(m.roughness - 0.85) <= 1e-6, `weight band ${i} roughness`);
      assert.equal(m.metalness, 0, `weight band ${i} metalness`);
      const isFiller = vertCount === 3 && indexCount === 3 &&
        g.indices[0] === 0 && g.indices[1] === 0 && g.indices[2] === 0;
      if (isFiller) {
        emptyBands++;
      } else {
        nonFillerVertices += vertCount;
        nonFillerIndices += indexCount;
      }
    }
  }

  if (selection === 0) {
    assert.equal(totalVertices, baseline.totalVertices);
    assert.equal(totalIndices, baseline.totalIndices);
    assert.equal(emptyBands, 0);
  } else {
    // At least one band holds triangles; at most four bands can be empty fillers.
    assert.ok(emptyBands >= 0 && emptyBands <= 4,
      `selection ${selection}: unexpected empty band count ${emptyBands}`);
    // Triangle count is strictly conserved across all 5 bands.
    assert.equal(nonFillerIndices, baseline.totalIndices,
      `selection ${selection}: non-filler index count must conserve all triangles`);
    assert.equal(totalIndices, baseline.totalIndices + 3 * emptyBands,
      `selection ${selection}: total indices must equal triangles + 3*emptyBands`);
    // Each source vertex is deduplicated per band via remap, so non-filler
    // vertices stay bounded in [baseline, 5 * baseline].
    assert.ok(nonFillerVertices >= baseline.totalVertices &&
        nonFillerVertices <= 5 * baseline.totalVertices,
      `selection ${selection}: non-filler vertices ${nonFillerVertices} out of bounds [${baseline.totalVertices}, ${5 * baseline.totalVertices}]`);
    assert.equal(totalVertices, nonFillerVertices + 3 * emptyBands);
  }

  return {bodyPayload, totalVertices, totalIndices, emptyBands, parts};
}

// Exact KSCN wire byte count for a post-warmup dirty seek in inspect/main.kern.
function expectedPostWarmupFrameBytes({bodyPayload, prev, next, cameraEmitted}) {
  let bytes = 16; // KSCN header
  if (cameraEmitted) bytes += 52; // op 9 camera
  bytes += 56; // op 6 node(1) transform (Parked or world actor translation)
  bytes += 5 * 24 + bodyPayload; // 5x op 2 indexed geometries (10..14)
  bytes += 5 * 36; // 5x op 3 standard materials (20..24)
  if (next.skeleton) {
    bytes += 20 + 28 * 64; // op 12 instance_transforms (28 bone matrices)
    if (!prev.skeleton) bytes += 56; // op 6 bone_node Resting()
  } else if (prev.skeleton) {
    bytes += 56; // op 6 bone_node Parked()
  }
  if (next.contacts) {
    bytes += 4 * (36 + 56); // 4x (op 3 ring finish + op 6 ring transform)
  } else if (prev.contacts) {
    bytes += 4 * 56; // 4x op 6 ring Parked()
  }
  if (next.grid && !prev.grid) {
    bytes += 56; // op 6 grid_node Resting()
  } else if (!next.grid && prev.grid) {
    bytes += 56; // op 6 grid_node Parked()
  }
  return bytes;
}

function assertLayerTransforms(registry, {skeleton, contacts, grid}, stepLabel) {
  const actorTransform = registry.objects.get(1).transform;
  assert.equal(isParked(actorTransform), skeleton, `${stepLabel}: actor group park state`);
  if (!skeleton) {
    assert.deepEqual(actorTransform.rotation, [0, 0, 0, 1], `${stepLabel}: actor rotation`);
    assert.deepEqual(actorTransform.scale, [1, 1, 1], `${stepLabel}: actor scale`);
  }

  const boneNode = registry.objects.get(1912);
  assert.equal(boneNode.matrices.length, 28 * 16, `${stepLabel}: bone instance count`);
  if (skeleton) {
    assert.ok(isResting(boneNode.transform), `${stepLabel}: bones must be resting when shown`);
  } else {
    assert.ok(isParked(boneNode.transform), `${stepLabel}: bones must be parked when hidden`);
  }

  for (let foot = 0; foot < 4; foot++) {
    const ringTransform = registry.objects.get(1918 + foot).transform;
    if (contacts) {
      assert.ok(!isParked(ringTransform), `${stepLabel}: ring ${foot} unparked when shown`);
      assert.deepEqual(ringTransform.scale, [1, 1, 1], `${stepLabel}: ring ${foot} unit scale`);
    } else {
      assert.ok(isParked(ringTransform), `${stepLabel}: ring ${foot} parked when hidden`);
    }
  }

  const gridTransform = registry.objects.get(1902).transform;
  if (grid) {
    assert.ok(isResting(gridTransform), `${stepLabel}: grid must be resting when shown`);
  } else {
    assert.ok(isParked(gridTransform), `${stepLabel}: grid must be parked when hidden`);
  }
}

function assertBaselineRestored(registry, baseline, {warmedRetained, cameraTolerance, label}) {
  assert.deepEqual(sortedIds(registry), WARMED_IDS, `${label}: scene IDs`);
  assert.equal(registry.retainedBytes, warmedRetained, `${label}: retainedBytes`);

  const actor = registry.objects.get(1).transform;
  assert.deepEqual(actor.translation, baseline.actorTransform.translation, `${label}: actor translation`);
  assert.deepEqual(actor.rotation, baseline.actorTransform.rotation, `${label}: actor rotation`);
  assert.deepEqual(actor.scale, baseline.actorTransform.scale, `${label}: actor scale`);

  const ambient = registry.objects.get(2);
  assert.deepEqual(ambient.color, baseline.ambient.color, `${label}: ambient color`);
  assert.equal(ambient.intensity, baseline.ambient.intensity, `${label}: ambient intensity`);

  const directional = registry.objects.get(3);
  assert.deepEqual(directional.color, baseline.directional.color, `${label}: directional color`);
  assert.equal(directional.intensity, baseline.directional.intensity, `${label}: directional intensity`);
  assert.deepEqual(directional.direction, baseline.directional.direction, `${label}: directional direction`);

  const camera = registry.objects.get(5);
  assert.equal(camera.fov, baseline.camera.fov, `${label}: camera fov`);
  assert.equal(camera.near, baseline.camera.near, `${label}: camera near`);
  assert.equal(camera.far, baseline.camera.far, `${label}: camera far`);
  nearArray(camera.eye, baseline.camera.eye, cameraTolerance, `${label}: camera eye`);
  nearArray(camera.target, baseline.camera.target, cameraTolerance, `${label}: camera target`);

  for (let i = 0; i < 5; i++) {
    const g = registry.objects.get(10 + i);
    const m = registry.objects.get(20 + i);
    const n = registry.objects.get(30 + i);
    assert.equal(g.stride, baseline.geometries[i].stride, `${label}: geom ${10 + i} stride`);
    assert.deepEqual(g.vertices, baseline.geometries[i].vertices, `${label}: geom ${10 + i} vertices`);
    assert.deepEqual(g.indices, baseline.geometries[i].indices, `${label}: geom ${10 + i} indices`);
    assert.deepEqual(m.color, baseline.materials[i].color, `${label}: mat ${20 + i} color`);
    assert.equal(m.roughness, baseline.materials[i].roughness, `${label}: mat ${20 + i} roughness`);
    assert.equal(m.metalness, baseline.materials[i].metalness, `${label}: mat ${20 + i} metalness`);
    assert.equal(m.normalMap, baseline.materials[i].normalMap, `${label}: mat ${20 + i} normalMap`);
    assert.deepEqual([n.parent, n.geometry, n.material],
      [baseline.meshes[i].parent, baseline.meshes[i].geometry, baseline.meshes[i].material],
      `${label}: mesh ${30 + i}`);
  }

  for (const id of OVERLAY_NODES) {
    assert.ok(isParked(registry.objects.get(id).transform), `${label}: overlay node ${id} parked`);
  }
}

function checkDirectBackends(registry, label) {
  for (const backend of ['webgpu', 'webgl2']) {
    const rendered = directFrame(registry, WIDTH, HEIGHT, backend);
    assert.ok(rendered.stats.triangles >= 12640, `${label} (${backend}): triangle count`);
    assert.ok(rendered.viewProjection.every(Number.isFinite), `${label} (${backend}): finite viewProjection`);
  }
}

// Deterministic schedule mixing exhaustive overlay transition coverage,
// coat <-> weight-band alternation across all 29 joints (blended, sparse, and
// zero-weight landmarks), full timeline jumps, same-tick seeks, and periodic
// baseline checkpoints.
function buildSeekSchedule(count) {
  let state = 0x5f3759df;
  const next = () => {
    state ^= state << 13;
    state ^= state >>> 17;
    state ^= state << 5;
    return state >>> 0;
  };
  const keyTicks = [0, 1, 90, 180, 290, 340, 410, 480, 620, 779, 780];
  const schedule = [];

  // Phase 1: all 64 directed overlay-mask transitions (from -> to), alternating
  // coat and every joint selection while spanning walk, listen, and restart.
  for (let from = 0; from < 8 && schedule.length < count; from++) {
    for (let to = 0; to < 8 && schedule.length < count; to++) {
      const idx = from * 8 + to;
      const tickA = keyTicks[idx % keyTicks.length];
      // Alternate moving ticks and same-tick transitions (delta === 0).
      const tickB = idx % 3 === 0 ? tickA : keyTicks[(idx + 4) % keyTicks.length];
      const selA = idx % 2 === 0 ? 0 : 1 + (idx % JOINT_COUNT);
      const selB = selA === 0 ? 1 + ((idx * 7) % JOINT_COUNT) : 0;
      schedule.push({
        tick: tickA,
        selection: selA,
        skeleton: Boolean(from & 1),
        contacts: Boolean(from & 2),
        grid: Boolean(from & 4),
        checkpoint: false,
      });
      if (schedule.length < count) {
        schedule.push({
          tick: tickB,
          selection: selB,
          skeleton: Boolean(to & 1),
          contacts: Boolean(to & 2),
          grid: Boolean(to & 4),
          checkpoint: false,
        });
      }
    }
  }

  // Phase 2: deterministic long-horizon stress up to count seeks with periodic
  // baseline restoration checkpoints every 1,000 seeks.
  while (schedule.length < count) {
    const i = schedule.length;
    if (i % 1000 === 999) {
      schedule.push({
        tick: 0,
        selection: 0,
        skeleton: false,
        contacts: false,
        grid: false,
        checkpoint: true,
      });
      continue;
    }
    const prev = schedule[i - 1];
    const r0 = next();
    const r1 = next();
    let tick;
    switch (r0 & 7) {
      case 0: tick = prev.tick; break; // same-tick seek (no actor movement)
      case 1: tick = keyTicks[r1 % keyTicks.length]; break; // walk / listen / restart / endpoints
      case 2: tick = Math.min(MAX_TICK, prev.tick + 1); break; // +1 step
      case 3: tick = Math.max(0, prev.tick - 1); break; // -1 step
      default: tick = r1 % (MAX_TICK + 1); break; // full timeline jump
    }
    // Strongly alternate coat (0) and weight bands (1..29), while also allowing
    // band-to-band jumps across blended, 3-empty-band, and zero-weight joints.
    let selection;
    if (prev.selection === 0) {
      selection = (r0 & 24) === 0 ? 0 : 1 + ((r1 >>> 3) % JOINT_COUNT);
    } else {
      selection = (r0 & 8) ? 0 : 1 + ((r1 >>> 3) % JOINT_COUNT);
    }
    const mask = (r0 >>> 5) & 7;
    schedule.push({
      tick,
      selection,
      skeleton: Boolean(mask & 1),
      contacts: Boolean(mask & 2),
      grid: Boolean(mask & 4),
      checkpoint: false,
    });
  }
  return schedule;
}

function runLifetimeStress(wasmBytes, {seekCount, label}) {
  const driver = createDriver(wasmBytes);
  const {session, registry} = driver;
  try {
    // 1. Setup frame (baseline: tick 0, natural coat, all overlays off).
    const initialMemoryBytes = session.memoryBytes;
    assert.equal(initialMemoryBytes % 65536, 0, `${label}: Wasm memory must be page-aligned`);
    assert.ok(initialMemoryBytes > 0 && initialMemoryBytes <= 8 * 1024 * 1024,
      `${label}: unexpected initial Wasm memory ${initialMemoryBytes}`);

    const setupStep = driver.step(undefined);
    assert.ok(setupStep.frame.bytes > 16 && setupStep.frame.bytes <= OUTPUT_CAPACITY);
    assert.deepEqual(sortedIds(registry), CORE_IDS, `${label}: setup IDs`);
    const baseline = snapshotBaseline(registry);

    // Idle frame without a control change must be silent (16-byte KSCN header).
    const idleBeforeWarmup = driver.step(undefined);
    assert.equal(idleBeforeWarmup.frame.bytes, 16, `${label}: idle frame before warmup`);
    assert.equal(idleBeforeWarmup.frame.records.length, 0);

    // 2. Warmup: materialize each lazy overlay layer one at a time and verify
    // exact expected ID additions, then return to baseline.
    driver.step(encodeControl({tick: 0, selection: 0, grid: true}));
    assert.deepEqual(sortedIds(registry), [...CORE_IDS, ...GRID_IDS].sort((a, b) => a - b));

    driver.step(encodeControl({tick: 0, selection: 0, contacts: true, grid: true}));
    assert.deepEqual(sortedIds(registry), [...CORE_IDS, ...GRID_IDS, ...CONTACT_IDS].sort((a, b) => a - b));

    driver.step(encodeControl({tick: 0, selection: 0, skeleton: true, contacts: true, grid: true}));
    assert.deepEqual(sortedIds(registry), WARMED_IDS);

    driver.step(encodeControl({tick: 0, selection: 0, skeleton: false, contacts: false, grid: false}));
    assert.equal(session.memoryBytes, initialMemoryBytes);
    assert.deepEqual(sortedIds(registry), WARMED_IDS);

    const overlayRetained = OVERLAY_PAYLOAD_IDS.reduce((sum, id) => sum + recordPayload(registry.objects.get(id)), 0);
    assert.ok(overlayRetained > 0, `${label}: expected non-zero overlay payload`);
    const warmedBaselineRetained = baseline.retainedBytes + overlayRetained;
    assert.equal(registry.retainedBytes, warmedBaselineRetained, `${label}: warmed baseline retainedBytes`);
    assertBaselineRestored(registry, baseline, {
      warmedRetained: warmedBaselineRetained,
      cameraTolerance: 0,
      label: `${label} post-warmup baseline`,
    });

    // 3. Profile all 30 surface selections (0 = coat, 1..29 = joint weight bands)
    // and verify theoretical bounds on variable indexed data.
    const profileBySelection = [];
    const seenEmptyBandClasses = new Set();
    let minExpectedRetained = Infinity;
    let maxExpectedRetained = 0;
    for (let sel = 0; sel <= JOINT_COUNT; sel++) {
      driver.step(encodeControl({tick: 0, selection: sel, skeleton: false, contacts: false, grid: false}));
      assert.equal(session.memoryBytes, initialMemoryBytes);
      assert.deepEqual(sortedIds(registry), WARMED_IDS);
      const info = inspectSurfaceSelection(registry, sel, baseline);
      const expectedRetained = overlayRetained + info.bodyPayload;
      assert.equal(registry.retainedBytes, expectedRetained,
        `${label}: selection ${sel} retainedBytes`);
      profileBySelection.push({...info, expectedRetained});
      if (sel > 0) seenEmptyBandClasses.add(info.emptyBands);
      minExpectedRetained = Math.min(minExpectedRetained, expectedRetained);
      maxExpectedRetained = Math.max(maxExpectedRetained, expectedRetained);
    }
    // Confirm variable indexed data is genuinely exercised (coat < blended joints,
    // plus full 5-band blends, sparse 2-band joints, and zero-weight landmarks).
    assert.equal(minExpectedRetained, warmedBaselineRetained);
    assert.ok(maxExpectedRetained > warmedBaselineRetained,
      `${label}: expected weight-band seam duplication to exceed coat retainedBytes`);
    assert.ok(seenEmptyBandClasses.has(0) && seenEmptyBandClasses.has(3) && seenEmptyBandClasses.has(4),
      `${label}: expected 0-, 3-, and 4-empty-band joint classes, saw ${[...seenEmptyBandClasses]}`);

    // Return to baseline before starting the timed/counted stress sequence.
    driver.step(encodeControl({tick: 0, selection: 0, skeleton: false, contacts: false, grid: false}));
    assertBaselineRestored(registry, baseline, {
      warmedRetained: warmedBaselineRetained,
      cameraTolerance: 0,
      label: `${label} pre-stress baseline`,
    });

    // 4. Deterministic stress loop: seekCount seeks alternating coat, weight
    // bands, skeleton, contact rings, and grid.
    const schedule = buildSeekSchedule(seekCount);
    assert.equal(schedule.length, seekCount);

    let prev = {tick: 0, selection: 0, skeleton: false, contacts: false, grid: false};
    const seenSelections = new Set();
    const seenMasks = new Set();
    const seenTransitions = new Set();
    let cameraMoves = 0;
    let cameraStill = 0;
    let minRetained = Infinity;
    let maxRetained = 0;
    let minFrameBytes = Infinity;
    let maxFrameBytes = 0;
    let checkpointsVerified = 0;
    let hitStart = false;
    let hitEnd = false;
    let hitPause = false;
    let minActorZ = Infinity;
    let sawDeformedCoat = false;
    let sawPlantedRing = false;
    let sawSwingRing = false;

    for (let i = 0; i < schedule.length; i++) {
      const next = schedule[i];
      const {frame, cameraEmitted} = driver.step(encodeControl(next));

      // Wasm memory must remain fixed at its initial reservation.
      assert.equal(session.memoryBytes, initialMemoryBytes, `${label} seek ${i}: memoryBytes`);

      // Zero IDs leaked after warmup: only in-place update ops on the 34 warmed IDs.
      assert.equal(registry.objects.size, WARMED_IDS.length, `${label} seek ${i}: object count`);
      for (const r of frame.records) {
        assert.ok(ALLOWED_POST_WARMUP_OPS.has(r.op), `${label} seek ${i}: unexpected post-warmup op ${r.op} for ID ${r.id}`);
        assert.ok(WARMED_ID_SET.has(r.id), `${label} seek ${i}: leaked scene ID ${r.id}`);
      }

      if (next.tick === prev.tick) {
        assert.equal(cameraEmitted, false, `${label} seek ${i}: same tick must not shift camera`);
      }
      if (cameraEmitted) cameraMoves++;
      else cameraStill++;

      // Exact & bounded retained payload accounting for selection's variable indexed data.
      const expected = profileBySelection[next.selection];
      assert.equal(registry.retainedBytes, expected.expectedRetained,
        `${label} seek ${i}: retainedBytes for selection ${next.selection}`);
      assert.ok(registry.retainedBytes >= minExpectedRetained && registry.retainedBytes <= maxExpectedRetained,
        `${label} seek ${i}: retainedBytes out of selection bounds`);

      // Exact per-band vertex/index counts and constant overlay payloads.
      for (let part = 0; part < 5; part++) {
        const g = registry.objects.get(10 + part);
        assert.equal(g.vertices.length / g.stride, expected.parts[part].vertCount,
          `${label} seek ${i}: geom ${10 + part} vertex count`);
        assert.equal(g.indices.length, expected.parts[part].indexCount,
          `${label} seek ${i}: geom ${10 + part} index count`);
      }
      const liveOverlayPayload = OVERLAY_PAYLOAD_IDS.reduce((sum, id) => sum + recordPayload(registry.objects.get(id)), 0);
      assert.equal(liveOverlayPayload, overlayRetained, `${label} seek ${i}: overlay payload`);

      // Exact & bounded KSCN frame byte length.
      const expectedBytes = expectedPostWarmupFrameBytes({
        bodyPayload: expected.bodyPayload,
        prev,
        next,
        cameraEmitted,
      });
      assert.equal(frame.bytes, expectedBytes, `${label} seek ${i}: frame bytes`);
      assert.ok(frame.bytes <= OUTPUT_CAPACITY, `${label} seek ${i}: frame exceeds output capacity`);

      assertLayerTransforms(registry, next, `${label} seek ${i}`);

      minRetained = Math.min(minRetained, registry.retainedBytes);
      maxRetained = Math.max(maxRetained, registry.retainedBytes);
      minFrameBytes = Math.min(minFrameBytes, frame.bytes);
      maxFrameBytes = Math.max(maxFrameBytes, frame.bytes);
      seenSelections.add(next.selection);
      const fromMask = maskOf(prev);
      const toMask = maskOf(next);
      seenMasks.add(toMask);
      seenTransitions.add((fromMask << 3) | toMask);
      if (next.tick === 0) hitStart = true;
      if (next.tick === MAX_TICK) hitEnd = true;
      if (next.tick >= 300 && next.tick <= 420) hitPause = true;
      if (!next.skeleton) {
        minActorZ = Math.min(minActorZ, registry.objects.get(1).transform.translation[2]);
      }
      if (!sawDeformedCoat && next.selection === 0 && next.tick > 0) {
        const liveVerts = registry.objects.get(10).vertices;
        const restVerts = baseline.geometries[0].vertices;
        for (let k = 0; k < liveVerts.length; k++) {
          if (liveVerts[k] !== restVerts[k]) { sawDeformedCoat = true; break; }
        }
      }
      if (next.contacts && (!sawPlantedRing || !sawSwingRing)) {
        for (let foot = 0; foot < 4; foot++) {
          const c = registry.objects.get(1914 + foot).color;
          if (Math.abs(c[0] - GREEN_RING[0]) < 1e-5 && Math.abs(c[1] - GREEN_RING[1]) < 1e-5) sawPlantedRing = true;
          if (Math.abs(c[0] - AMBER_RING[0]) < 1e-5 && Math.abs(c[1] - AMBER_RING[1]) < 1e-5) sawSwingRing = true;
        }
      }

      if (next.checkpoint) {
        assertBaselineRestored(registry, baseline, {
          warmedRetained: warmedBaselineRetained,
          cameraTolerance: 1e-4,
          label: `${label} seek ${i} checkpoint`,
        });
        checkDirectBackends(registry, `${label} seek ${i} checkpoint`);
        checkpointsVerified++;
      } else if (i % 500 === 0) {
        inspectSurfaceSelection(registry, next.selection, baseline);
        assert.deepEqual(sortedIds(registry), WARMED_IDS);
        checkDirectBackends(registry, `${label} seek ${i}`);
      }

      prev = next;
    }

    // Verify full coverage across modes, joints, overlay transitions, and timeline.
    assert.equal(seenSelections.size, JOINT_COUNT + 1, `${label}: all 30 selections covered`);
    assert.equal(seenMasks.size, 8, `${label}: all 8 overlay combinations covered`);
    assert.equal(seenTransitions.size, 64, `${label}: all 64 overlay transitions covered`);
    assert.ok(cameraMoves > 0 && cameraStill > 0, `${label}: both moving and stationary seeks covered`);
    assert.ok(hitStart && hitEnd && hitPause, `${label}: start, pause, and end ticks covered`);
    assert.ok(minActorZ < -4.5, `${label}: expected deer to traverse ramp (minActorZ=${minActorZ})`);
    assert.ok(sawDeformedCoat, `${label}: expected coat vertices to deform at non-zero ticks`);
    assert.ok(sawPlantedRing && sawSwingRing, `${label}: expected contact rings to show both planted and swing states`);
    assert.equal(checkpointsVerified, Math.floor(seekCount / 1000), `${label}: checkpoint count`);

    // 5. Final baseline restoration after the full stress run.
    const finalRestore = driver.step(encodeControl({
      tick: 0,
      selection: 0,
      skeleton: false,
      contacts: false,
      grid: false,
    }));
    assert.equal(session.memoryBytes, initialMemoryBytes);
    for (const r of finalRestore.frame.records) {
      assert.ok(ALLOWED_POST_WARMUP_OPS.has(r.op));
      assert.ok(WARMED_ID_SET.has(r.id));
    }
    assertBaselineRestored(registry, baseline, {
      warmedRetained: warmedBaselineRetained,
      cameraTolerance: 1e-4,
      label: `${label} final baseline`,
    });
    checkDirectBackends(registry, `${label} final baseline`);

    // Idle step after restoration must be completely silent (16 bytes, 0 records).
    const idleAfterRestore = driver.step(undefined);
    assert.equal(idleAfterRestore.frame.bytes, 16, `${label}: idle frame after restore`);
    assert.equal(idleAfterRestore.frame.records.length, 0);

    // Re-seeking baseline with overlays parked must emit no camera and no overlay records.
    const repeatBaseline = driver.step(encodeControl({
      tick: 0,
      selection: 0,
      skeleton: false,
      contacts: false,
      grid: false,
    }));
    assert.equal(repeatBaseline.cameraEmitted, false);
    assert.equal(repeatBaseline.frame.records.filter(r => r.id >= 1900).length, 0,
      `${label}: parked overlays must stay silent on repeated baseline seek`);
    assert.equal(repeatBaseline.frame.bytes, expectedPostWarmupFrameBytes({
      bodyPayload: baseline.bodyPayload,
      prev: {skeleton: false, contacts: false, grid: false},
      next: {skeleton: false, contacts: false, grid: false},
      cameraEmitted: false,
    }));
    assertBaselineRestored(registry, baseline, {
      warmedRetained: warmedBaselineRetained,
      cameraTolerance: 1e-4,
      label: `${label} repeated baseline`,
    });

    const eyeDrift = driver.eye.map((v, i) => Math.abs(v - baseline.camera.eye[i]));
    const targetDrift = driver.target.map((v, i) => Math.abs(v - baseline.camera.target[i]));
    return {
      seekCount,
      memoryBytes: initialMemoryBytes,
      objectCount: WARMED_IDS.length,
      initialRetained: baseline.retainedBytes,
      overlayRetained,
      warmedBaselineRetained,
      minRetained,
      maxRetained,
      minFrameBytes,
      maxFrameBytes,
      minActorZ,
      checkpointsVerified,
      maxEyeDrift: Math.max(...eyeDrift),
      maxTargetDrift: Math.max(...targetDrift),
      retainedBySelection: profileBySelection.map(p => p.expectedRetained),
      baselineGeometries: baseline.geometries,
      baselineMaterials: baseline.materials,
    };
  } finally {
    driver.dispose();
  }
}

const prebuiltWasmPath = process.env.INSPECT_WASM ? resolve(process.env.INSPECT_WASM) : null;
const workDir = prebuiltWasmPath ? null : mkdtempSync(join(tmpdir(), 'kern-inspector-lifetime-'));
if (workDir) test.after(() => rmSync(workDir, {recursive: true, force: true}));

let kernBin = process.env.KERN || (workDir ? join(workDir, 'kern') : null);
if (!prebuiltWasmPath && !process.env.KERN) {
  execFileSync('go', ['build', '-o', kernBin, './cmd/kern'], {cwd: root, stdio: 'inherit'});
}

function buildInspector(opt) {
  const outFile = join(workDir, `inspect-${opt}.wasm`);
  try {
    execFileSync(kernBin, ['build', '--target=wasm32', `--opt=${opt}`, '-o', outFile, 'inspect/main.kern'], {
      cwd: wildlifeDir,
      env: {...process.env, KERN_ROOT: root},
      encoding: 'utf8',
    });
  } catch (error) {
    throw Error(`kern build (${opt}) failed\n${error.stdout ?? ''}${error.stderr ?? ''}`, {cause: error});
  }
  return readFileSync(outFile);
}

const releaseWasm = prebuiltWasmPath ? readFileSync(prebuiltWasmPath) : buildInspector('release');
let releaseSummary;

test(`actual inspector wasm32 release handles ${STRESS_SEEKS} seeks with bounded resources, memory, and baseline restoration`, () => {
  releaseSummary = runLifetimeStress(releaseWasm, {
    seekCount: STRESS_SEEKS,
    label: prebuiltWasmPath ? 'prebuilt wasm32' : 'wasm32 release',
  });
  console.log('inspector-lifetime release summary:', {
    seekCount: releaseSummary.seekCount,
    memoryBytes: releaseSummary.memoryBytes,
    objectCount: releaseSummary.objectCount,
    initialRetained: releaseSummary.initialRetained,
    overlayRetained: releaseSummary.overlayRetained,
    minRetained: releaseSummary.minRetained,
    maxRetained: releaseSummary.maxRetained,
    minFrameBytes: releaseSummary.minFrameBytes,
    maxFrameBytes: releaseSummary.maxFrameBytes,
    minActorZ: Number(releaseSummary.minActorZ.toFixed(4)),
    checkpointsVerified: releaseSummary.checkpointsVerified,
    maxEyeDrift: Number(releaseSummary.maxEyeDrift.toExponential(3)),
    maxTargetDrift: Number(releaseSummary.maxTargetDrift.toExponential(3)),
  });
});

test('actual inspector wasm32 debug matches release variable indexed bounds and baseline restoration', {
  skip: prebuiltWasmPath ? 'INSPECT_WASM set; skipping debug source rebuild' : false,
}, () => {
  const reference = releaseSummary ?? runLifetimeStress(releaseWasm, {
    seekCount: 300,
    label: 'wasm32 release parity',
  });
  const debugWasm = buildInspector('debug');
  const debugSummary = runLifetimeStress(debugWasm, {
    seekCount: 300,
    label: 'wasm32 debug',
  });
  assert.deepEqual(debugSummary.retainedBySelection, reference.retainedBySelection,
    'debug and release must produce identical retained payload for every selection');
  assert.equal(debugSummary.overlayRetained, reference.overlayRetained);
  for (let i = 0; i < 5; i++) {
    assert.deepEqual(debugSummary.baselineGeometries[i], reference.baselineGeometries[i],
      `debug vs release baseline geometry ${10 + i}`);
    assert.deepEqual(debugSummary.baselineMaterials[i], reference.baselineMaterials[i],
      `debug vs release baseline material ${20 + i}`);
  }
});

test('actual inspector wasm32 rejects out-of-range wildlife_pose controls cleanly', () => {
  for (const badControl of [
    (MAX_TICK + 1) * 256, // tick 781 (> 780)
    30, // selection 30 (> 29)
    31, // selection 31 (> 29)
    (MAX_TICK + 1) * 256 + 31, // both out of range
  ]) {
    const driver = createDriver(releaseWasm);
    try {
      driver.step(undefined);
      assert.throws(() => driver.step(badControl), /Rejected scene control/);
    } finally {
      driver.dispose();
    }
  }
});
