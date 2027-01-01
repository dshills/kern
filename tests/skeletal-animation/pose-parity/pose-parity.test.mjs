// Compares fixed inspector seeks (examples/web-graphics/wildlife/inspect)
// against live wildlife playback (examples/web-graphics/wildlife) on wasm32.
//
//     node --test tests/skeletal-animation/pose-parity/pose-parity.test.mjs
//
// Needs Go, Node, clang and wasm-ld. KERN names the compiler to test instead
// of one built from this checkout, and Go is then not needed. WILDLIFE_WASM
// and INSPECT_WASM may point to prebuilt wasm32 modules to skip compiling.
import test from 'node:test';
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import {openScene} from '../../../examples/web-graphics/scene-session.mjs';

const here = import.meta.dirname;
const root = resolve(here, '../../..');
const wildlifeDir = join(root, 'examples/web-graphics/wildlife');

const WIDTH = 1200;
const HEIGHT = 780;
const TOTAL_VERTICES = 6510;
const TOTAL_INDICES = 37920;
const PART_IDS = [10, 11, 12, 13, 14];
const MATERIAL_IDS = [20, 21, 22, 23, 24];
const MESH_IDS = [30, 31, 32, 33, 34];
const ACTOR_NODE = 1;
const BONE_NODE = 1912;
const RING_FINISHES = [1914, 1915, 1916, 1917];
const GREEN = [0.04, 0.75, 0.2];
const AMBER = [0.95, 0.42, 0.03];
const RED = [0.9, 0.02, 0.03];

// Schedule from examples/web-graphics/wildlife/gait/schedule.kern and rig.kern:
//   Grade = 0.08, Period = 1.1 + 0.5*0.08 = 1.14 s, Stride = 0.9*(1 - 0.7*0.08) = 0.8496 m
//   First = 4 strides (length 4.08 strides -> stops at 4.6512 s, distance 2.786688 m)
//   Rest = 3.0 s (resumes at 7.6512 s), Second = 4 strides (ends at 12.3024 s, distance 5.573376 m)
const GRADE = 0.08;
const STOP_DISTANCE = 0.8496 * (4.08 - 0.8); // 2.786688 m
const END_DISTANCE = 2 * STOP_DISTANCE;      // 5.573376 m

// Inspector ticks (t = tick / 60 s, 0..=780). Presets in controls.mjs are
// Walk = 90 (1.5 s), Listen = 340 (5.667 s), Restart = 480 (8.0 s).
const CHECKPOINTS = [
  {name: 'setup',        phase: 'rest',    tick: 0},
  {name: 'walk-preset',  phase: 'walk',    tick: 90},
  {name: 'walk-mid',     phase: 'walk',    tick: 150},
  {name: 'walk-late',    phase: 'walk',    tick: 210},
  {name: 'pre-stop',     phase: 'stop',    tick: 279}, // 4.650 s (1.2 ms before stops)
  {name: 'stop-square',  phase: 'stop',    tick: 280}, // 4.667 s (15.5 ms after stops, before ears start)
  {name: 'listen-turn',  phase: 'listen',  tick: 300}, // 5.000 s (ears & head turning left)
  {name: 'listen-peak',  phase: 'listen',  tick: 340}, // 5.667 s (inspector Listen preset: peak look + tail wag)
  {name: 'listen-ear',   phase: 'listen',  tick: 390}, // 6.500 s (right ear listening behind)
  {name: 'pre-restart',  phase: 'stop',    tick: 459}, // 7.650 s (1.2 ms before resumes)
  {name: 'restart-lift', phase: 'restart', tick: 460}, // 7.667 s (15.5 ms into second bout)
  {name: 'restart-preset', phase: 'restart', tick: 480}, // 8.000 s (inspector Restart preset)
  {name: 'walk2-mid',    phase: 'restart', tick: 600}, // 10.000 s (mid second bout)
  {name: 'settled-end',  phase: 'end',     tick: 750}, // 12.500 s (after ends = 12.3024 s)
];

// Quarter-second ticks (multiples of 15) are exact dyadic rationals in both f32
// and f64, so live playback stepped with delta = 0.0625 s reaches the exact same
// f64 clock as inspector seek tick / 60.
const DYADIC_TICKS = [0, 90, 150, 210, 270, 300, 345, 390, 450, 480, 600, 750, 780];

// Tolerances derived from the scene v1 f32 delta encoding and physical rates:
//
// 1. Exact-clock / same-tick inspector seeks: st.Seconds is bit-identical in f64,
//    so actor translation (up to +0/-0 sign at t=0), rotation, scale, natural coat
//    vertices, normals, indices, and materials must match with 0 numeric error.
const EXACT_TOL = {actor: 0, localPos: 0, worldPos: 0, normal: 0};

// 2. 60 Hz live playback (delta = Math.fround(1/60)):
//    Each f32 delta exceeds exact 1/60 by +8.692344e-10 s.
//    Over 780 ticks (13 s), cumulative clock drift <= 6.78e-7 s.
//    - Actor peak speed = Stride / Period = 0.7453 m/s -> 5.05e-7 m drift
//      + 1 f32 ULP at 5.6 m (4.77e-7 m) => 9.8e-7 m; bound 1e-6 m.
//    - Swinging toe vertex peak speed ~ 2.25 m/s -> 1.53e-6 m drift
//      + 1 f32 ULP at 1 m (1.19e-7 m) => 1.65e-6 m; bound 2e-6 m.
//    - World vertex position (actor + local): 1e-6 + 2e-6 => bound 3e-6 m.
//    - Fastest vertex normal rate ~ 8.12 rad/s -> 5.51e-6 drift
//      + 1 f32 ULP (1.19e-7) => 5.63e-6; bound 8e-6.
const LIVE_60HZ_TOL = {actor: 1e-6, localPos: 2e-6, worldPos: 3e-6, normal: 8e-6};

// 3. Variable-delta live playback converging within 1e-7 s of each target tick:
//    - Actor: 0.7453 * 1e-7 + 4.77e-7 (1 f32 ULP) => 5.5e-7 m; bound 6e-7 m.
//    - Local vertex: 2.25 * 1e-7 + 1.19e-7 => 3.5e-7 m; bound 5e-7 m.
//    - World vertex: bound 1e-6 m.
//    - Normal: 8.12 * 1e-7 + 1.19e-7 => 9.3e-7; bound 2e-6.
const LIVE_VAR_TOL = {actor: 6e-7, localPos: 5e-7, worldPos: 1e-6, normal: 2e-6};

const dir = mkdtempSync(join(tmpdir(), 'kern-pose-parity-'));
test.after(() => rmSync(dir, {recursive: true, force: true}));

function buildVariants() {
  if (process.env.WILDLIFE_WASM || process.env.INSPECT_WASM) {
    assert.ok(process.env.WILDLIFE_WASM && process.env.INSPECT_WASM,
      'Set both WILDLIFE_WASM and INSPECT_WASM, or neither');
    return [{
      label: 'prebuilt',
      live: readFileSync(process.env.WILDLIFE_WASM),
      inspect: readFileSync(process.env.INSPECT_WASM),
    }];
  }
  const env = {...process.env, KERN_ROOT: root};
  const kern = process.env.KERN || join(dir, 'kern');
  if (!process.env.KERN) {
    execFileSync('go', ['build', '-o', kern, './cmd/kern'], {cwd: root, stdio: 'inherit'});
  }
  function compile(out, extra = []) {
    try {
      execFileSync(kern, ['build', '--target=wasm32', ...extra, '-o', out], {
        cwd: wildlifeDir, env, encoding: 'utf8',
      });
    } catch (error) {
      throw Error(`kern build failed\n${error.stdout ?? ''}${error.stderr ?? ''}`, {cause: error.status});
    }
    return readFileSync(out);
  }
  return ['release', 'debug'].map(opt => ({
    label: `wasm32 ${opt}`,
    live: compile(join(dir, `wildlife-${opt}.wasm`), [`--opt=${opt}`]),
    inspect: compile(join(dir, `inspect-${opt}.wasm`), [`--opt=${opt}`, 'inspect/main.kern']),
  }));
}

const variants = buildVariants();

function controlWord(tick, {selection = 0, skeleton = false, contacts = false, grid = false} = {}) {
  return tick * 256 + (grid ? 128 : 0) + (contacts ? 64 : 0) + (skeleton ? 32 : 0) + selection;
}

function openLive(bytes) {
  const session = openScene(bytes);
  const {registry} = session;
  let seconds = 0;
  function step(delta, pick) {
    const cam = registry.camera;
    const frame = session.step({
      width: WIDTH, height: HEIGHT, delta, pick,
      eye: cam?.eye, target: cam?.target,
    });
    frame.commit();
    if (pick && pick.id >= 30 && pick.id < 35) seconds = 0;
    else if (delta > 0) seconds += Math.fround(Math.min(0.1, delta));
    return frame;
  }
  step(0);
  return {
    session, registry, step,
    get seconds() { return seconds; },
    dispose() { session.dispose(); },
  };
}

function openInspector(bytes) {
  const session = openScene(bytes, {controlExport: 'wildlife_pose'});
  const {registry} = session;
  function step({delta = 0, control} = {}) {
    const cam = registry.camera;
    const frame = session.step({
      width: WIDTH, height: HEIGHT, delta, control,
      eye: cam?.eye, target: cam?.target,
    });
    frame.commit();
    return frame;
  }
  step();
  return {
    session, registry, step,
    seek(tick, opts = {}) { return step({delta: 0, control: controlWord(tick, opts)}); },
    dispose() { session.dispose(); },
  };
}

function captureCoatPose(registry) {
  const actor = registry.objects.get(ACTOR_NODE);
  assert.ok(actor?.transform, 'missing actor transform on node 1');
  const {translation, rotation, scale} = actor.transform;
  let vertexCount = 0;
  let indexCount = 0;
  const parts = PART_IDS.map((geoId, i) => {
    const geo = registry.objects.get(geoId);
    const mat = registry.objects.get(MATERIAL_IDS[i]);
    const mesh = registry.objects.get(MESH_IDS[i]);
    assert.ok(geo && mat && mesh, `missing coat part ${i}`);
    assert.equal(geo.stride, 6, `unexpected vertex stride on geometry ${geoId}`);
    assert.equal(mesh.parent, ACTOR_NODE, `mesh ${MESH_IDS[i]} must parent to actor node 1`);
    assert.equal(mesh.geometry, geoId);
    assert.equal(mesh.material, MATERIAL_IDS[i]);
    vertexCount += geo.vertices.length / 6;
    indexCount += geo.indices.length;
    return {
      vertices: geo.vertices.slice(),
      indices: geo.indices.slice(),
      color: mat.color.slice(),
      roughness: mat.roughness,
      metalness: mat.metalness,
    };
  });
  assert.equal(vertexCount, TOTAL_VERTICES, 'unexpected total natural coat vertex count');
  assert.equal(indexCount, TOTAL_INDICES, 'unexpected total natural coat index count');
  return {
    translation: translation.slice(),
    rotation: rotation.slice(),
    scale: scale.slice(),
    parts,
  };
}

function measurePoseDiff(a, b) {
  const actor = Math.max(...a.translation.map((v, i) => Math.abs(v - b.translation[i])));
  const rotation = Math.max(...a.rotation.map((v, i) => Math.abs(v - b.rotation[i])));
  const scale = Math.max(...a.scale.map((v, i) => Math.abs(v - b.scale[i])));
  let localPos = 0, worldPos = 0, normal = 0, indexMismatches = 0, materialDiff = 0;
  for (let p = 0; p < PART_IDS.length; p++) {
    const ap = a.parts[p], bp = b.parts[p];
    if (ap.vertices.length !== bp.vertices.length) {
      throw Error(`part ${p} vertex buffer length mismatch: ${ap.vertices.length} vs ${bp.vertices.length}`);
    }
    if (ap.indices.length !== bp.indices.length) {
      indexMismatches += Math.abs(ap.indices.length - bp.indices.length) + 1;
    } else {
      for (let i = 0; i < ap.indices.length; i++) {
        if (ap.indices[i] !== bp.indices[i]) indexMismatches++;
      }
    }
    for (let k = 0; k < 3; k++) {
      materialDiff = Math.max(materialDiff, Math.abs(ap.color[k] - bp.color[k]));
    }
    materialDiff = Math.max(
      materialDiff,
      Math.abs(ap.roughness - bp.roughness),
      Math.abs(ap.metalness - bp.metalness),
    );
    const va = ap.vertices, vb = bp.vertices;
    for (let i = 0; i < va.length; i += 6) {
      for (let k = 0; k < 3; k++) {
        const dLocal = Math.abs(va[i + k] - vb[i + k]);
        const dWorld = Math.abs((va[i + k] + a.translation[k]) - (vb[i + k] + b.translation[k]));
        if (dLocal > localPos) localPos = dLocal;
        if (dWorld > worldPos) worldPos = dWorld;
      }
      for (let k = 3; k < 6; k++) {
        const dNorm = Math.abs(va[i + k] - vb[i + k]);
        if (dNorm > normal) normal = dNorm;
      }
    }
  }
  return {actor, rotation, scale, localPos, worldPos, normal, indexMismatches, materialDiff};
}

function assertPoseMatch(actual, expected, tol, label) {
  const d = measurePoseDiff(actual, expected);
  assert.equal(d.rotation, 0, `${label}: actor rotation mismatch (${d.rotation})`);
  assert.equal(d.scale, 0, `${label}: actor scale mismatch (${d.scale})`);
  assert.equal(d.indexMismatches, 0, `${label}: index mismatches (${d.indexMismatches})`);
  assert.equal(d.materialDiff, 0, `${label}: material mismatch (${d.materialDiff})`);
  assert.ok(d.actor <= tol.actor,
    `${label}: actor translation diff ${d.actor} > ${tol.actor} (${actual.translation} vs ${expected.translation})`);
  assert.ok(d.localPos <= tol.localPos,
    `${label}: local coat vertex diff ${d.localPos} > ${tol.localPos}`);
  assert.ok(d.worldPos <= tol.worldPos,
    `${label}: world coat vertex diff ${d.worldPos} > ${tol.worldPos}`);
  assert.ok(d.normal <= tol.normal,
    `${label}: coat normal diff ${d.normal} > ${tol.normal}`);
  return d;
}

function nearColor(actual, expected, tol = 1e-6) {
  return actual.every((c, i) => Math.abs(c - expected[i]) <= tol);
}

for (const variant of variants) {
  test(`exact-clock parity at dyadic walk, listen and restart times (${variant.label})`, () => {
    const live = openLive(variant.live);
    const insp = openInspector(variant.inspect);
    try {
      let current = 0;
      for (const tick of DYADIC_TICKS) {
        const target = tick / 60;
        while (current < target) {
          live.step(0.0625);
          current += 0.0625;
        }
        assert.equal(current, target, `dyadic clock landed on ${target} s`);
        if (tick > 0) insp.seek(tick);
        const livePose = captureCoatPose(live.registry);
        const inspPose = captureCoatPose(insp.registry);
        assertPoseMatch(livePose, inspPose, EXACT_TOL, `dyadic tick ${tick} (${target} s)`);
        // Actor always rides the 8% grade: x = 0, y = -0.08 * z.
        assert.equal(livePose.translation[0], 0);
        assert.ok(Math.abs(livePose.translation[1] + GRADE * livePose.translation[2]) <= 1e-6);
      }
    } finally {
      live.dispose();
      insp.dispose();
    }
  });

  test(`60 Hz live playback matches fixed inspector seeks across walk, stop, listen and restart (${variant.label})`, () => {
    const live = openLive(variant.live);
    const insp = openInspector(variant.inspect);
    const probe = openInspector(variant.inspect);
    try {
      const dt = Math.fround(1 / 60);
      const checkpointSet = new Map(CHECKPOINTS.map(c => [c.tick, c]));
      const capturedLive = new Map();
      const capturedInsp = new Map();

      // Check setup tick 0 first.
      const setupLive = captureCoatPose(live.registry);
      const setupInsp = captureCoatPose(insp.registry);
      assertPoseMatch(setupLive, setupInsp, EXACT_TOL, 'setup tick 0');
      capturedLive.set(0, setupLive);
      capturedInsp.set(0, setupInsp);

      // Walk the entire 0..780 tick timeline (13 s at 60 Hz).
      for (let tick = 1; tick <= 780; tick++) {
        live.step(dt);
        insp.seek(tick);
        const livePose = captureCoatPose(live.registry);
        const inspPose = captureCoatPose(insp.registry);
        const d = assertPoseMatch(livePose, inspPose, LIVE_60HZ_TOL, `60 Hz tick ${tick}`);

        const cp = checkpointSet.get(tick);
        if (cp) {
          capturedLive.set(tick, livePose);
          capturedInsp.set(tick, inspPose);
          // Pose-match discrimination: live at tick T must be far closer to inspector T
          // than to neighboring ticks T-1 and T+1 (at least 100x separation in local pos,
          // and above the breathing floor of 50 um or 200 um during active motion).
          const minNeighbor = ['walk', 'listen', 'restart'].includes(cp.phase) ? 2e-4 : 5e-5;
          for (const neighbor of [tick - 1, tick + 1]) {
            if (neighbor < 0 || neighbor > 780) continue;
            probe.seek(neighbor);
            const nDiff = measurePoseDiff(livePose, captureCoatPose(probe.registry));
            assert.ok(nDiff.localPos > Math.max(minNeighbor, 100 * Math.max(d.localPos, 1e-9)),
              `${cp.name} (tick ${tick}) did not separate cleanly from neighbor ${neighbor}: ` +
              `matched=${d.localPos}, neighbor=${nDiff.localPos}`);
          }
        }
      }

      // Verify phase semantics so matched poses are genuinely walk, stop, listen, and restart.
      const rest = capturedLive.get(0);
      const walk = capturedLive.get(90);
      const stop = capturedLive.get(280);
      const listen = capturedLive.get(340);
      const preRestart = capturedLive.get(459);
      const restartLift = capturedLive.get(460);
      const restart = capturedLive.get(480);
      const settled = capturedLive.get(750);

      // Walk: moving forward along -Z with strong limb deformation.
      assert.ok(walk.translation[2] < -0.5, 'deer walked forward at tick 90');
      assert.ok(measurePoseDiff(rest, walk).localPos > 0.2, 'walk pose differs from rest');

      // Stop -> Listen -> Pre-restart: actor stationary at -STOP_DISTANCE; listen moves head/ears/tail.
      for (const [label, pose] of [['stop', stop], ['listen', listen], ['pre-restart', preRestart]]) {
        assert.ok(Math.abs(pose.translation[2] + STOP_DISTANCE) < 1e-5,
          `${label} actor Z ${pose.translation[2]} != -${STOP_DISTANCE}`);
        assert.ok(Math.abs(pose.translation[1] - GRADE * STOP_DISTANCE) < 1e-5,
          `${label} actor Y not on 8% ramp`);
      }
      const stopToListen = measurePoseDiff(stop, listen);
      assert.equal(stopToListen.actor, 0, 'actor must remain stationary from stop to listen');
      assert.ok(stopToListen.localPos > 0.10, 'listening gesture must deform head/ears/tail');
      assert.ok(stopToListen.normal > 0.40, 'listening gesture must rotate normals');

      // Restart: actor resumes past -STOP_DISTANCE and legs swing distinctly from stop/listen.
      assert.ok(restartLift.translation[2] < stop.translation[2], 'actor moves at restart lift (460)');
      assert.ok(restart.translation[2] < stop.translation[2] - 0.02, 'actor advances at restart preset (480)');
      assert.ok(measurePoseDiff(stop, restart).localPos > 0.15, 'restart stride differs from stop');
      assert.ok(measurePoseDiff(listen, restart).localPos > 0.15, 'restart stride differs from listen');

      // End: settled at -END_DISTANCE.
      assert.ok(Math.abs(settled.translation[2] + END_DISTANCE) < 1e-5, 'settled at end of second bout');

      // Cross-phase nearest-pose check: every checkpoint's live pose matches its own
      // inspector pose strictly better than every other checkpoint's inspector pose.
      for (const a of CHECKPOINTS) {
        const selfDiff = measurePoseDiff(capturedLive.get(a.tick), capturedInsp.get(a.tick));
        for (const b of CHECKPOINTS) {
          if (a.tick === b.tick) continue;
          const otherDiff = measurePoseDiff(capturedLive.get(a.tick), capturedInsp.get(b.tick));
          assert.ok(otherDiff.worldPos > Math.max(1e-4, 50 * Math.max(selfDiff.worldPos, 1e-9)),
            `live ${a.name} matched ${b.name} too closely: self=${selfDiff.worldPos}, other=${otherDiff.worldPos}`);
        }
      }
    } finally {
      live.dispose();
      insp.dispose();
      probe.dispose();
    }
  });

  test(`variable-delta live playback matches fixed inspector seeks (${variant.label})`, () => {
    const live = openLive(variant.live);
    const insp = openInspector(variant.inspect);
    try {
      // Non-uniform frame deltas (120 Hz, 60 Hz, 30 Hz, 20 Hz, 10 Hz) capped at 0.1 s,
      // finishing each interval with greedy f32 steps to land within 1e-7 s of tick/60.
      const cadence = [1 / 120, 1 / 60, 1 / 30, 0.05, 0.1, 1 / 60, 0.025];
      let stepIdx = 0;
      for (const cp of CHECKPOINTS) {
        const target = cp.tick / 60;
        while (target - live.seconds > 1e-7) {
          const remaining = target - live.seconds;
          const wanted = remaining > 0.12 ? cadence[stepIdx++ % cadence.length] : remaining;
          const delta = Math.fround(Math.min(0.1, remaining, wanted));
          if (delta <= 0) break;
          live.step(delta);
        }
        assert.ok(Math.abs(live.seconds - target) <= 1e-7,
          `variable cadence missed ${cp.name} target ${target}: got ${live.seconds}`);
        if (cp.tick > 0) insp.seek(cp.tick);
        assertPoseMatch(
          captureCoatPose(live.registry),
          captureCoatPose(insp.registry),
          LIVE_VAR_TOL,
          `variable-delta ${cp.name} (tick ${cp.tick})`,
        );
      }
    } finally {
      live.dispose();
      insp.dispose();
    }
  });

  test(`live replay restart via pick restores setup and matches inspector again (${variant.label})`, () => {
    const live = openLive(variant.live);
    const insp = openInspector(variant.inspect);
    try {
      const dt = Math.fround(1 / 60);
      // Advance past restart (tick 500 = 8.333 s), then pick deer mesh 30 to replay.
      for (let i = 0; i < 500; i++) live.step(dt);
      assert.ok(live.registry.objects.get(ACTOR_NODE).transform.translation[2] < -STOP_DISTANCE);

      live.step(0, {id: 30});
      insp.seek(0);
      assertPoseMatch(captureCoatPose(live.registry), captureCoatPose(insp.registry), EXACT_TOL, 'after pick 30');

      // Advance again through walk, stop, listen, and restart after pick-replay.
      let tick = 0;
      for (const target of [90, 280, 340, 480]) {
        while (tick < target) { live.step(dt); tick++; }
        insp.seek(target);
        assertPoseMatch(
          captureCoatPose(live.registry),
          captureCoatPose(insp.registry),
          LIVE_60HZ_TOL,
          `post-pick tick ${target}`,
        );
      }

      // Picking another coat part (34 = ear lining) also restarts cleanly to tick 0.
      live.step(0, {id: 34});
      insp.seek(0);
      assertPoseMatch(captureCoatPose(live.registry), captureCoatPose(insp.registry), EXACT_TOL, 'after pick 34');
    } finally {
      live.dispose();
      insp.dispose();
    }
  });

  test(`out-of-order inspector seeks, overlays and weight bands stay stateless (${variant.label})`, () => {
    // Capture reference poses from a monotonic forward inspector AND from live playback.
    const refInsp = openInspector(variant.inspect);
    const refLive = openLive(variant.live);
    const refInspPoses = new Map([[0, captureCoatPose(refInsp.registry)]]);
    const refLivePoses = new Map([[0, captureCoatPose(refLive.registry)]]);
    const dt = Math.fround(1 / 60);
    const needed = new Set([0, 90, 150, 210, 279, 280, 300, 340, 390, 459, 460, 480, 600, 750, 780]);
    try {
      for (let tick = 1; tick <= 780; tick++) {
        refLive.step(dt);
        if (needed.has(tick)) {
          refInsp.seek(tick);
          refInspPoses.set(tick, captureCoatPose(refInsp.registry));
          refLivePoses.set(tick, captureCoatPose(refLive.registry));
        }
      }
    } finally {
      refInsp.dispose();
      refLive.dispose();
    }

    const insp = openInspector(variant.inspect);
    try {
      const memBytes = insp.session.memoryBytes;
      const baseObjects = insp.registry.objects.size;

      // Scrambled non-monotonic sequence jumping forward, backward, and across every phase.
      const order = [480, 90, 750, 280, 340, 0, 780, 460, 279, 459, 300, 210, 390, 600, 150, 90, 340, 480, 280, 0];
      for (const [stepIdx, tick] of order.entries()) {
        insp.seek(tick);
        const pose = captureCoatPose(insp.registry);
        // Bit-exact match against monotonic inspector.
        assertPoseMatch(pose, refInspPoses.get(tick), EXACT_TOL, `out-of-order #${stepIdx} tick ${tick} vs monotonic`);
        // Match against 60 Hz live playback within justified tolerance.
        assertPoseMatch(pose, refLivePoses.get(tick), LIVE_60HZ_TOL, `out-of-order #${stepIdx} tick ${tick} vs live`);

        // Idle frames with nonzero delta and no control must not alter the pose.
        const idle = insp.step({delta: 0.1});
        assert.equal(idle.bytes, 16, `idle frame at tick ${tick} must be empty`);
        assertPoseMatch(captureCoatPose(insp.registry), pose, EXACT_TOL, `idle after tick ${tick}`);

        assert.equal(insp.session.memoryBytes, memBytes);
        assert.equal(insp.registry.objects.size, baseObjects);
      }

      // Direct first-seek check: a brand-new inspector jumping straight to restart/listen/stop/walk
      // must produce the exact same pose as the reused out-of-order inspector.
      for (const tick of [480, 340, 280, 90]) {
        const fresh = openInspector(variant.inspect);
        try {
          fresh.seek(tick);
          assertPoseMatch(
            captureCoatPose(fresh.registry),
            refInspPoses.get(tick),
            EXACT_TOL,
            `fresh single seek to tick ${tick}`,
          );
        } finally {
          fresh.dispose();
        }
      }

      // Interleave Skeleton/Contacts/Grid overlays and joint weight heatmaps across
      // out-of-order phase jumps, then verify Natural coat & actor transform restore exactly.
      const overlayChecks = [
        {tick: 480, allPlanted: false, selection: 4},  // restart + neck weights
        {tick: 280, allPlanted: true,  selection: 1},  // stop + pelvis weights
        {tick: 340, allPlanted: true,  selection: 7},  // listen + left ear weights
        {tick: 90,  allPlanted: false, selection: 29}, // walk + hind right toe weights
      ];
      for (const {tick, allPlanted, selection} of overlayChecks) {
        // Show skeleton + contacts + grid; actor node 1 is parked while bones show world pose.
        insp.seek(tick, {selection, skeleton: true, contacts: true, grid: true});
        const parked = insp.registry.objects.get(ACTOR_NODE).transform;
        assert.equal(parked.translation[1], -1, 'actor node 1 should be parked while skeleton is shown');
        assert.ok(Math.max(...parked.scale) < 0.001);

        // Verify hoof contact ring states match the gait phase (never unreachable/RED).
        const colors = RING_FINISHES.map(id => insp.registry.objects.get(id).color);
        for (const color of colors) assert.ok(!nearColor(color, RED), `unreachable hoof at tick ${tick}`);
        const plantedCount = colors.filter(c => nearColor(c, GREEN)).length;
        const swingCount = colors.filter(c => nearColor(c, AMBER)).length;
        assert.equal(plantedCount + swingCount, 4);
        if (allPlanted) {
          assert.equal(plantedCount, 4, `all 4 hooves must be planted at tick ${tick}`);
        } else {
          assert.ok(plantedCount >= 2 && swingCount >= 1,
            `walking tick ${tick} must have >=2 planted and >=1 swinging hooves`);
        }

        // Verify bone instance 0 starts near the actor's world Z/Y (pelvis sits above actor).
        const bone0 = insp.registry.objects.get(BONE_NODE).matrices.subarray(0, 16);
        const actorPos = refInspPoses.get(tick).translation;
        assert.ok(Math.abs(bone0[14] - actorPos[2]) < 0.6, `pelvis bone tracks actor Z at tick ${tick}`);
        assert.ok(bone0[13] > actorPos[1] + 0.5, `pelvis bone sits above ramp at tick ${tick}`);

        // Turn skeleton off while still on a weight heatmap, then restore Natural coat (selection 0).
        insp.seek(tick, {selection, skeleton: false, contacts: true, grid: true});
        insp.seek(tick, {selection: 0, skeleton: false, contacts: false, grid: false});
        assertPoseMatch(
          captureCoatPose(insp.registry),
          refInspPoses.get(tick),
          EXACT_TOL,
          `restored coat after overlays/weights at tick ${tick}`,
        );
      }

      assert.equal(insp.session.memoryBytes, memBytes);
    } finally {
      insp.dispose();
    }

    // Invalid controls (tick > 780 or selection > 29) must be rejected cleanly.
    for (const bad of [controlWord(781), controlWord(90, {selection: 30})]) {
      const guarded = openInspector(variant.inspect);
      try {
        assert.throws(() => guarded.step({control: bad}), /Rejected scene control/);
      } finally {
        guarded.dispose();
      }
    }
  });
}

if (variants.length === 2) {
  test('wasm32 release and debug inspector builds produce bit-identical poses', () => {
    const rel = openInspector(variants[0].inspect);
    const dbg = openInspector(variants[1].inspect);
    try {
      for (const cp of CHECKPOINTS) {
        if (cp.tick > 0) {
          rel.seek(cp.tick);
          dbg.seek(cp.tick);
        }
        assertPoseMatch(
          captureCoatPose(rel.registry),
          captureCoatPose(dbg.registry),
          EXACT_TOL,
          `release vs debug at ${cp.name} (tick ${cp.tick})`,
        );
      }
    } finally {
      rel.dispose();
      dbg.dispose();
    }
  });
}
