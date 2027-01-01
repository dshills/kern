import test from 'node:test';
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {fileURLToPath} from 'node:url';
import {openScene} from '../../examples/web-graphics/scene-session.mjs';
import {createSceneView} from '../../examples/web-graphics/scene-view.mjs';

const root = fileURLToPath(new URL('../../', import.meta.url));
const projectDir = fileURLToPath(new URL('../../examples/web-graphics/spline-flight/', import.meta.url));

function dist3(a, b) {
  return Math.hypot(a[0] - b[0], a[1] - b[1], a[2] - b[2]);
}

function norm3(v) {
  const l = Math.hypot(v[0], v[1], v[2]);
  return [v[0] / l, v[1] / l, v[2] / l];
}

function dot3(a, b) {
  return a[0] * b[0] + a[1] * b[1] + a[2] * b[2];
}

function cross3(a, b) {
  return [
    a[1] * b[2] - a[2] * b[1],
    a[2] * b[0] - a[0] * b[2],
    a[0] * b[1] - a[1] * b[0],
  ];
}

function matColumns(matrices, index) {
  const o = index * 16;
  return {
    x: [matrices[o], matrices[o + 1], matrices[o + 2]],
    y: [matrices[o + 4], matrices[o + 5], matrices[o + 6]],
    z: [matrices[o + 8], matrices[o + 9], matrices[o + 10]],
    p: [matrices[o + 12], matrices[o + 13], matrices[o + 14]],
  };
}

// A track is a ring of `corners` swept over `stations`, with the first ring
// written again at the end. Vertices start with six floats: position, then
// normal. The deck's go on with texture coordinates and a tangent.
function checkTrack(mesh, corners, stations, arches, id) {
  assert.ok(mesh, `Expected track geometry ${id}`);
  const row = 2 * corners, stride = mesh.stride;
  assert.equal(mesh.vertices.length / stride, row * (stations + 1), `track ${id} vertices`);
  assert.equal(mesh.indices.length, 6 * corners * stations, `track ${id} indices`);
  const at = i => Array.from(mesh.vertices.slice(stride * i, stride * i + 3));
  const normal = i => Array.from(mesh.vertices.slice(stride * i + 3, stride * i + 6));

  // The seam: the last ring is the first one again, to the bit.
  for (let j = 0; j < row; j++) {
    assert.deepEqual(at(row * stations + j), at(j), `track ${id} seam position ${j}`);
    assert.deepEqual(normal(row * stations + j), normal(j), `track ${id} seam normal ${j}`);
  }

  // No cracks: each edge between positions is used once in each direction.
  // Consecutive spans share their ring, so shading has no facets along the way.
  const edges = new Map();
  let volume = 0;
  for (let t = 0; t < mesh.indices.length; t += 3) {
    const tri = Array.from(mesh.indices.slice(t, t + 3));
    const [a, b, c] = tri.map(at);
    for (const [p, q] of [[a, b], [b, c], [c, a]]) {
      const key = p + '|' + q;
      assert.ok(!edges.has(key), `track ${id} repeated edge`);
      edges.set(key, q + '|' + p);
    }
    const face = norm3(cross3(b.map((x, k) => x - a[k]), c.map((x, k) => x - a[k])));
    const span = Math.floor(t / (6 * corners));
    for (const v of tri) {
      assert.ok(Math.abs(Math.hypot(...normal(v)) - 1) < 1e-5, `track ${id} unit normal`);
      assert.ok(dot3(face, normal(v)) > 0.98, `track ${id} normal leaves its face: ${dot3(face, normal(v))}`);
      const ring = Math.floor(v / row);
      assert.ok(ring === span || ring === span + 1, `track ${id} span ${span} uses ring ${ring}`);
    }
    volume += dot3(a, cross3(b, c)) / 6;
  }
  for (const back of edges.values()) assert.ok(edges.has(back), `track ${id} open edge`);
  assert.ok(volume > 0, `track ${id} faces outward: ${volume}`);

  // Every fourth ring stands in the plane of an arch, at the same place in it.
  const local = arch => {
    const d = at(row * (stations / arches.length) * arch).map((x, k) => x - arches[arch].p[k]);
    return [dot3(d, arches[arch].x), dot3(d, arches[arch].y), dot3(d, arches[arch].z)];
  };
  const first = local(0);
  for (let i = 0; i < arches.length; i++) {
    assert.ok(dist3(local(i), first) < 1e-4, `track ${id} leaves arch ${i}: ${local(i)}`);
  }
  assert.ok(Math.abs(first[2]) < 1e-4, `track ${id} stands across the path`);
}

// The arch as the scene defines it, apart from std/sweep: a pointed curve with
// axes that stand upright, and a rib that narrows more in thickness than in
// depth. Sections are corners of (outward, depth).
const ribSection = [[-0.14, -0.34], [0.14, -0.44], [0.42, -0.38], [0.62, -0.16],
  [0.62, 0.16], [0.42, 0.38], [0.14, 0.44], [-0.14, 0.34]];
const coveSection = [[-0.30, -0.18], [-0.06, -0.26], [-0.06, 0.26], [-0.30, 0.18]];
const sconceSection = [[-0.42, -0.11], [-0.22, -0.15], [-0.22, 0.15], [-0.42, 0.11]];

function archPoint(u) {
  const s = Math.sin((1 - u) * Math.PI);
  return [3.3 * Math.cos((1 - u) * Math.PI), -2.28 + 6 * s + 0.55 * s ** 3, -0.24 * s * s];
}

function archAxes(u) {
  const from = archPoint(Math.max(u - 0.002, 0)), to = archPoint(Math.min(u + 0.002, 1));
  const tangent = norm3(to.map((x, k) => x - from[k]));
  const depth = norm3([0, 0, 1].map((x, k) => x - tangent[2] * tangent[k]));
  return {tangent, depth, outward: cross3(depth, tangent)};
}

function archCorner(u, [outward, depth], tapered) {
  const taper = tapered ? 1 - 0.34 * Math.sin((1 - u) * Math.PI) : 1;
  const axes = archAxes(u);
  return archPoint(u).map((x, k) => x + outward * taper * axes.outward[k] + depth * (0.85 + 0.15 * taper) * axes.depth[k]);
}

// One swept solid of an arch, whose vertices start at `base`: a ring of two
// vertices for each side at each station, then the two caps.
function checkArchSweep(mesh, base, section, u0, u1, spans, tapered, name) {
  const at = i => Array.from(mesh.vertices.slice(6 * (base + i), 6 * (base + i) + 3));
  const normal = i => Array.from(mesh.vertices.slice(6 * (base + i) + 3, 6 * (base + i) + 6));
  const n = section.length, row = 2 * n, caps = row * (spans + 1);
  const where = k => u0 + (u1 - u0) * k / spans;
  for (let k = 0; k <= spans; k++) {
    const u = where(k);
    for (let e = 0; e < n; e++) {
      // Sides run counter-clockwise from corner 0, against the lists above.
      const ends = [section[(n - e) % n], section[n - 1 - e]];
      const corners = ends.map(c => archCorner(u, c, tapered));
      const side = corners[1].map((x, j) => x - corners[0][j]);
      ends.forEach((corner, s) => {
        const i = row * k + 2 * e + s;
        assert.ok(dist3(at(i), corners[s]) < 1e-6, `${name} station ${k} corner moved: ${at(i)}, not ${corners[s]}`);
        // Across the side and along the curve that this corner draws: the
        // same for both spans, so smooth along the arch and crisp around it.
        const before = archCorner(Math.max(u - 1e-5, 0), corner, tapered);
        const after = archCorner(Math.min(u + 1e-5, 1), corner, tapered);
        const want = norm3(cross3(after.map((x, j) => x - before[j]), side));
        assert.ok(dist3(normal(i), want) < 0.005, `${name} station ${k} side ${e} normal ${normal(i)}, not ${want}`);
      });
    }
  }
  for (const [k, first, sign] of [[0, caps, -1], [spans, caps + n, 1]]) {
    const out = archAxes(where(k)).tangent.map(x => sign * x);
    section.forEach((corner, j) => {
      assert.ok(dist3(at(first + j), archCorner(where(k), corner, tapered)) < 1e-6, `${name} cap ${k} corner ${j}`);
      assert.ok(dist3(normal(first + j), out) < 1e-6, `${name} cap ${k} normal ${j}`);
    });
  }
  return caps + 2 * n;
}

// Every edge between positions is used once in each direction, and every
// triangle faces as its normals do. So there are no cracks, no overlaps and
// nothing is inside out.
function checkSolid(mesh, vertices, indices, name) {
  assert.ok(mesh, `Expected arch geometry ${name}`);
  assert.equal(mesh.vertices.length / 6, vertices, `${name} vertices`);
  assert.equal(mesh.indices.length, indices, `${name} indices`);
  const at = i => Array.from(mesh.vertices.slice(6 * i, 6 * i + 3));
  const edges = new Map();
  let volume = 0;
  for (let t = 0; t < indices; t += 3) {
    const tri = Array.from(mesh.indices.slice(t, t + 3));
    const [a, b, c] = tri.map(at);
    for (const [p, q] of [[a, b], [b, c], [c, a]]) {
      const key = p + '|' + q;
      assert.ok(!edges.has(key), `${name} repeated edge`);
      edges.set(key, q + '|' + p);
    }
    const face = norm3(cross3(b.map((x, k) => x - a[k]), c.map((x, k) => x - a[k])));
    for (const v of tri) {
      const normal = Array.from(mesh.vertices.slice(6 * v + 3, 6 * v + 6));
      assert.ok(Math.abs(Math.hypot(...normal) - 1) < 1e-5, `${name} unit normal`);
      assert.ok(dot3(face, normal) > 0.99, `${name} normal leaves its face: ${dot3(face, normal)}`);
    }
    volume += dot3(a, cross3(b, c)) / 6;
  }
  for (const back of edges.values()) assert.ok(edges.has(back), `${name} open edge`);
  assert.ok(volume > 0, `${name} faces outward: ${volume}`);
}

test('spline-flight loop continuity, arc-length speed, parallel transport framing, and palette picks', t => {
  const dir = mkdtempSync(join(tmpdir(), 'kern-spline-flight-'));
  t.after(() => rmSync(dir, {recursive: true, force: true}));

  const kern = process.env.KERN || join(dir, 'kern');
  if (!process.env.KERN) {
    execFileSync('go', ['build', '-o', kern, './cmd/kern'], {cwd: root, stdio: 'inherit'});
  }
  const wasmPath = join(dir, 'spline-flight.wasm');
  execFileSync(kern, ['build', '--target=wasm32', '--opt=release', '-o', wasmPath], {
    cwd: projectDir,
    stdio: 'inherit',
  });

  const wasm = readFileSync(wasmPath);
  const session = openScene(wasm, {target: 'wasm32'});
  const view = createSceneView();
  t.after(() => {
    view.dispose();
    session.dispose();
  });

  // 1. Setup frame: check procedural geometries, 36 instanced arches, and parallel-transport framing.
  const setup = session.step({width: 1280, height: 720});
  view.apply(setup.records);
  setup.commit();

  const archBatch = setup.records.find(r => r.op === 5 && r.id === 30);
  assert.ok(archBatch, 'Expected instanced outer arch batch (node 30)');
  const archCount = archBatch.matrices.length / 16;
  assert.equal(archCount, 36, 'Expected 36 sculptural arches');

  // Verify every arch transform is orthonormal right-handed and uniformly spaced by arc length,
  // with smooth parallel-transport frame continuity across all 36 arches including seam 35 -> 0.
  const chordSpacings = [];
  let maxUpStepDeg = 0;
  let maxTanStepDeg = 0;
  for (let i = 0; i < archCount; i++) {
    const a = matColumns(archBatch.matrices, i);
    const b = matColumns(archBatch.matrices, (i + 1) % archCount);
    assert.ok(Math.abs(Math.hypot(...a.x) - 1) < 1e-4, `arch ${i} x unit`);
    assert.ok(Math.abs(Math.hypot(...a.y) - 1) < 1e-4, `arch ${i} y unit`);
    assert.ok(Math.abs(Math.hypot(...a.z) - 1) < 1e-4, `arch ${i} z unit`);
    assert.ok(Math.abs(dot3(a.x, a.y)) < 1e-4, `arch ${i} x ortho y`);
    assert.ok(Math.abs(dot3(a.x, a.z)) < 1e-4, `arch ${i} x ortho z`);
    assert.ok(Math.abs(dot3(a.y, a.z)) < 1e-4, `arch ${i} y ortho z`);
    assert.ok(Math.abs(dot3(cross3(a.x, a.y), a.z) - 1) < 1e-4, `arch ${i} right-handed`);

    chordSpacings.push(dist3(a.p, b.p));
    const upCos = Math.min(1, Math.max(-1, dot3(a.y, b.y)));
    const tanCos = Math.min(1, Math.max(-1, dot3(a.z, b.z)));
    maxUpStepDeg = Math.max(maxUpStepDeg, Math.acos(upCos) * 180 / Math.PI);
    maxTanStepDeg = Math.max(maxTanStepDeg, Math.acos(tanCos) * 180 / Math.PI);
  }
  const minSpacing = Math.min(...chordSpacings);
  const maxSpacing = Math.max(...chordSpacings);
  assert.ok(minSpacing > 3.5 && maxSpacing < 5.5, `arch spacing in expected range: ${minSpacing}..${maxSpacing}`);
  assert.ok((maxSpacing - minSpacing) / maxSpacing < 0.03,
    `arch chord spacing should be nearly uniform (arc-length sampled): min=${minSpacing}, max=${maxSpacing}`);
  assert.ok(maxUpStepDeg < 12, `parallel-transport up frame step should be smooth everywhere including seam: ${maxUpStepDeg} deg`);
  assert.ok(maxTanStepDeg < 22, `tangent step between arches should be smooth everywhere including seam: ${maxTanStepDeg} deg`);

  // Check seam arch 35 -> 0 specifically matches interior smoothness.
  const archFirst = matColumns(archBatch.matrices, 0);
  const archLast = matColumns(archBatch.matrices, archCount - 1);
  const seamUpDeg = Math.acos(Math.min(1, Math.max(-1, dot3(archLast.y, archFirst.y)))) * 180 / Math.PI;
  assert.ok(seamUpDeg < 8, `closing seam up-vector twist should be smooth: ${seamUpDeg} deg`);

  // The swept deck and ribbons: closed around the seam, facing outward, and
  // shaded smoothly along the track.
  const centers = Array.from({length: archCount}, (_, i) => matColumns(archBatch.matrices, i));
  for (const id of [13, 14, 15, 16, 17, 18, 19]) {
    checkTrack(setup.records.find(r => r.id === id && r.indices), id === 13 ? 6 : 4, 144, centers, id);
  }

  // The arches: the rib, the cove, and two lantern fins with three boxes.
  const geometry = id => setup.records.find(r => r.id === id && r.indices);
  checkSolid(geometry(10), 608, 1764, 'rib');
  checkArchSweep(geometry(10), 0, ribSection, 0, 1, 36, true, 'rib');
  checkSolid(geometry(11), 304, 876, 'cove');
  checkArchSweep(geometry(11), 0, coveSection, 0.04, 0.96, 36, false, 'cove');
  checkSolid(geometry(12), 152, 348, 'accent');
  const right = checkArchSweep(geometry(12), 0, sconceSection, 0.04, 0.19, 6, false, 'left fin');
  checkArchSweep(geometry(12), right, sconceSection, 0.81, 0.96, 6, false, 'right fin');

  // The setup frame is the largest, and has room to spare in the output.
  const {exports} = new WebAssembly.Instance(new WebAssembly.Module(wasm), {env: {kern_trap() {}}});
  const capacity = exports.scene_output_bytes();
  // Keep room for a second copy of the geometry and materials. The deck
  // texture is uploaded once and does not need a second slot.
  const relief = setup.records.find(r => r.op === 15);
  assert.ok(setup.bytes + (setup.bytes - relief.byteLength) < capacity, `Setup frame of ${setup.bytes} bytes in ${capacity}`);

  // 2. Paused frame (delta = 0, no pick) emits zero records so OrbitControls work uninterrupted.
  const paused = session.step({width: 1280, height: 720, delta: 0});
  assert.equal(paused.records.length, 0, 'Paused step should emit no scene records');
  paused.commit();

  // 3. Full 24-second loop continuity and constant arc-length speed check.
  const initialCam = setup.records.find(r => r.op === 9);
  assert.ok(initialCam, 'Expected setup camera');
  const dt = 0.05; // 20 Hz -> 480 steps = exact 24.0s loop
  const stepsPerLoop = 480;
  const startStats = {...view.stats};

  const eyes = [initialCam.eye];
  const targets = [initialCam.target];
  const gazes = [norm3([
    initialCam.target[0] - initialCam.eye[0],
    initialCam.target[1] - initialCam.eye[1],
    initialCam.target[2] - initialCam.eye[2],
  ])];

  // Run one full loop plus 10 steps past the seam to test smooth wrap-around.
  for (let i = 1; i <= stepsPerLoop + 10; i++) {
    const step = session.step({width: 1280, height: 720, delta: dt});
    assert.equal(step.records.length, 1, `Animated frame ${i} should emit only camera record`);
    assert.equal(step.records[0].op, 9, `Animated frame ${i} record must be camera`);
    assert.equal(step.bytes, 68, `Animated frame ${i} should be 16-byte header + 52-byte camera`);
    view.apply(step.records);
    step.commit();
    const cam = step.records[0];
    eyes.push(cam.eye);
    targets.push(cam.target);
    gazes.push(norm3([
      cam.target[0] - cam.eye[0],
      cam.target[1] - cam.eye[1],
      cam.target[2] - cam.eye[2],
    ]));
  }

  // Zero geometry, material, or instance uploads during flight.
  assert.equal(view.stats.geometryUpdates, startStats.geometryUpdates);
  assert.equal(view.stats.materialUpdates, startStats.materialUpdates);
  assert.equal(view.stats.instanceUpdates, startStats.instanceUpdates);

  // Exact loop return at t = 24.0s (index 480 vs index 0) and t = 24.5s (490 vs 10).
  const loopEyeErr = dist3(eyes[stepsPerLoop], eyes[0]);
  const loopTargetErr = dist3(targets[stepsPerLoop], targets[0]);
  assert.ok(loopEyeErr < 1e-3, `Loop closure eye mismatch: ${loopEyeErr}`);
  assert.ok(loopTargetErr < 1e-3, `Loop closure target mismatch: ${loopTargetErr}`);

  const postSeamEyeErr = dist3(eyes[stepsPerLoop + 10], eyes[10]);
  const postSeamTargetErr = dist3(targets[stepsPerLoop + 10], targets[10]);
  assert.ok(postSeamEyeErr < 1e-3, `Post-seam eye mismatch: ${postSeamEyeErr}`);
  assert.ok(postSeamTargetErr < 1e-3, `Post-seam target mismatch: ${postSeamTargetErr}`);

  // Constant arc-length speed and smooth gaze across every single step including seam.
  const speeds = [];
  let maxGazeStepDeg = 0;
  for (let i = 1; i < eyes.length; i++) {
    speeds.push(dist3(eyes[i], eyes[i - 1]) / dt);
    const gazeCos = Math.min(1, Math.max(-1, dot3(gazes[i], gazes[i - 1])));
    maxGazeStepDeg = Math.max(maxGazeStepDeg, Math.acos(gazeCos) * 180 / Math.PI);
  }
  const meanSpeed = speeds.reduce((a, b) => a + b, 0) / speeds.length;
  const minSpeed = Math.min(...speeds);
  const maxSpeed = Math.max(...speeds);
  // Eye is offset slightly along parallel-transported up (+0.28m), so curvature
  // introduces < 3% radial offset variation around the constant centerline speed.
  assert.ok((maxSpeed - minSpeed) / meanSpeed < 0.04,
    `Expected near-constant arc-length speed: min=${minSpeed.toFixed(4)}, max=${maxSpeed.toFixed(4)}, mean=${meanSpeed.toFixed(4)}`);
  assert.ok(maxGazeStepDeg < 2.5, `Expected smooth camera gaze without jumps: max=${maxGazeStepDeg.toFixed(3)} deg`);

  // Verify the path really is 3D with substantial vertical undulation.
  const ys = eyes.map(e => e[1]);
  const ySpan = Math.max(...ys) - Math.min(...ys);
  assert.ok(ySpan > 6.0, `Expected dramatic 3D vertical undulation, got ySpan=${ySpan.toFixed(2)}`);

  // 4. Interactive palette cycling via pick updates materials/lights with zero geometry uploads.
  const coveMat = view.get(21);
  const originalColor = coveMat.color.toArray();
  for (let p = 1; p <= 3; p++) {
    const pickStep = session.step({width: 1280, height: 720, delta: 0, pick: {id: 30, instance: 0}});
    view.apply(pickStep.records);
    pickStep.commit();
    assert.equal(view.stats.geometryUpdates, startStats.geometryUpdates);
    assert.equal(view.stats.instanceUpdates, startStats.instanceUpdates);
    const cur = coveMat.color.toArray();
    if (p < 3) {
      assert.ok(dist3(cur, originalColor) > 0.1, `Palette ${p} should visibly change cove color`);
    } else {
      assert.ok(dist3(cur, originalColor) < 1e-5, `3rd pick should cycle back to original palette`);
    }
  }

  t.diagnostic(
    `36 arches (spacing ${minSpacing.toFixed(3)}..${maxSpacing.toFixed(3)}m, seam up ${seamUpDeg.toFixed(2)} deg), ` +
    `speed ${minSpeed.toFixed(3)}..${maxSpeed.toFixed(3)} m/s, loop err ${loopEyeErr.toExponential(2)}, ySpan ${ySpan.toFixed(2)}m`
  );
});
