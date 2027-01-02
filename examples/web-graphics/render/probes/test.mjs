// node --test examples/web-graphics/render/probes/test.mjs (set KERN to override compiler).
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {performance} from 'node:perf_hooks';
import test from 'node:test';
import {renderLibrary} from '../runtime.mjs';
import {signatures, traceProbes} from './index.mjs';

const dir = mkdtempSync(join(tmpdir(), 'kern-probes-'));
const wasmPath = join(dir, 'probes.wasm');
let bytes;
let rawApi;
let typedApi;

try {
  execFileSync(process.env.KERN || 'kern', ['build', '--target=wasm32', '--opt=release', '-o', wasmPath], {
    cwd: import.meta.dirname,
    stdio: ['ignore', 'ignore', 'inherit'],
  });
  bytes = readFileSync(wasmPath);
  const module = new WebAssembly.Module(bytes);
  assert.deepEqual(
    WebAssembly.Module.imports(module).map((i) => i.name),
    ['kern_trap'],
  );
  rawApi = new WebAssembly.Instance(module, {
    env: {
      kern_trap() {
        throw Error('Kern trap');
      },
    },
  }).exports;
  typedApi = renderLibrary(bytes, signatures);
} finally {
  rmSync(dir, {recursive: true});
}

// Straightforward brute-force 2D grid ray marcher used as an oracle.
function referenceTrace(grid, field) {
  const {nx, nz, step} = grid;
  const out = new Float32Array(nx * nz * 8 * 5);
  const dirs = Array.from({length: 8}, (_, k) => {
    const a = (k * Math.PI) / 4;
    return [Math.round(Math.cos(a)), Math.round(Math.sin(a)), k & 1 ? step * Math.SQRT2 : step];
  });
  const isOccupied = (x, z) => {
    const h = field[(z * nx + x) * 4];
    return h > 0 && Number.isFinite(h);
  };

  for (let z = 0; z < nz; z++) {
    for (let x = 0; x < nx; x++) {
      const startOccupied = isOccupied(x, z);
      const cellBase = (z * nx + x) * 40;
      for (let k = 0; k < 8; k++) {
        const [dx, dz, stepLen] = dirs[k];
        let exited = !startOccupied;
        for (let s = 1; ; s++) {
          const dist = s * stepLen;
          if (dist > 240) break;
          const cx = x + s * dx;
          const cz = z + s * dz;
          if (cx < 0 || cx >= nx || cz < 0 || cz >= nz) break;
          const occ = isOccupied(cx, cz);
          if (!exited) {
            if (!occ) exited = true;
            continue;
          }
          if (occ) {
            const fOff = (cz * nx + cx) * 4;
            const oOff = cellBase + k * 5;
            out[oOff] = dist;
            out[oOff + 1] = field[fOff];
            out[oOff + 2] = Number.isFinite(field[fOff + 1]) ? field[fOff + 1] : 0;
            out[oOff + 3] = Number.isFinite(field[fOff + 2]) ? field[fOff + 2] : 0;
            out[oOff + 4] = Number.isFinite(field[fOff + 3]) ? field[fOff + 3] : 0;
            break;
          }
        }
      }
    }
  }
  return out;
}

function setCell(field, nx, x, z, h, r, g, b) {
  const off = (z * nx + x) * 4;
  field[off] = h;
  field[off + 1] = r;
  field[off + 2] = g;
  field[off + 3] = b;
}

function readProbe(out, nx, x, z, k) {
  const off = ((z * nx + x) * 8 + k) * 5;
  return Array.from(out.subarray(off, off + 5));
}

function assertFloatArraysClose(actual, expected, eps = 1e-4) {
  assert.equal(actual.length, expected.length);
  for (let i = 0; i < actual.length; i++) {
    const diff = Math.abs(actual[i] - expected[i]);
    if (diff > eps) {
      const cell = Math.floor(i / 40);
      const dir = Math.floor((i % 40) / 5);
      const lane = i % 5;
      assert.fail(
        `Mismatch at cell ${cell} dir ${dir} lane ${lane}: actual=${actual[i]} expected=${expected[i]}`,
      );
    }
  }
}

test('wasm module exports match signatures and direction geometry', () => {
  const exported = Object.keys(rawApi).filter((name) => name.startsWith('probe_'));
  assert.deepEqual(exported.sort(), Object.keys(signatures).sort());
  assert.equal(typedApi.probe_directions(), 8);
  assert.equal(typedApi.probe_max_distance(), 240);

  for (let k = 0; k < 8; k++) {
    const angle = (k * Math.PI) / 4;
    assert.equal(typedApi.probe_dir_x(k), Math.round(Math.cos(angle)) || 0, `dir_x(${k})`);
    assert.equal(typedApi.probe_dir_z(k), Math.round(Math.sin(angle)) || 0, `dir_z(${k})`);
    const stepLen = typedApi.probe_step_length(k, 10);
    const expectedLen = k & 1 ? 10 * Math.SQRT2 : 10;
    assert.ok(Math.abs(stepLen - expectedLen) < 1e-12, `step_length(${k})`);
  }

  assert.equal(typedApi.probe_max_steps(0, 10), 24);
  assert.equal(typedApi.probe_max_steps(1, 10), 16);
  assert.equal(typedApi.probe_max_steps(0, 12), 20);
  assert.equal(typedApi.probe_max_steps(1, 12), 14);
  assert.equal(typedApi.probe_max_steps(0, 241), 0);
  assert.equal(typedApi.probe_max_steps(0, 0), 0);
  assert.equal(typedApi.probe_max_steps(0, NaN), 0);
  assert.equal(typedApi.probe_distance(0, 10, 0), 0);
  assert.equal(typedApi.probe_distance(0, 10, 24), 240);
  assert.equal(typedApi.probe_distance(0, 10, 25), 0);
});

test('probe_trace_window handles 32-bit, 64-bit, inside/outside, and mask boundaries', () => {
  const f = typedApi.probe_trace_window;

  // Empty / zero count.
  assert.equal(f(0xffffffff, 0xffffffff, 0, 0), 0);
  assert.equal(f(0xffffffff, 0xffffffff, 0, 1), -1);

  // Outside: first set bit within count.
  assert.equal(f(0b00100, 0, 5, 0), 3);
  assert.equal(f(0, 0b10, 34, 0), 34);
  assert.equal(f(0, 0b100, 34, 0), 0); // Bit 34 is outside count=34.
  assert.equal(f(0x80000000, 0, 32, 0), 32);
  assert.equal(f(0, 0x80000000, 64, 0), 64);

  // Inside: skip leading 1s until first 0, then find first 1 after it.
  assert.equal(f(0b10011, 0, 5, 1), 5);
  assert.equal(f(0b00011, 0, 5, 1), 0); // Exited at step 3, no hit.
  assert.equal(f(0b11111, 0, 5, 1), -1); // Still inside.

  // Boundary at bit 31 -> 32.
  assert.equal(f(0x7fffffff, 1, 33, 1), 33); // Steps 1..31 occ, 32 empty, 33 occ.
  assert.equal(f(0x7fffffff, 0, 33, 1), 0); // Steps 1..31 occ, 32..33 empty -> exited.
  assert.equal(f(0xffffffff, 0b10, 34, 1), 34); // 1..32 occ, 33 empty, 34 occ.
  assert.equal(f(0xffffffff, 0b01, 34, 1), 0); // 1..33 occ, 34 empty -> exited.
  assert.equal(f(0xffffffff, 0b11, 34, 1), -1); // All 34 occ -> still inside.
  assert.equal(f(0xffffffff, 0xffffffff, 64, 1), -1);
  assert.equal(f(0xffffffff, 0x7fffffff, 64, 1), 0); // Bit 63 empty -> exited at end.
});

test('8 directions, nearby roof selection, and skipping starting building work accurately', () => {
  // 11x11 grid, step = 10 m.
  const grid = {nx: 11, nz: 11, step: 10, x0: -50, z0: -50};
  const field = new Float32Array(grid.nx * grid.nz * 4);

  // Place a 2x2 building around (5,5): cells (5,5), (6,5), (5,6), (6,6).
  for (const [x, z] of [[5, 5], [6, 5], [5, 6], [6, 6]]) {
    setCell(field, grid.nx, x, z, 30, 0.2, 0.2, 0.2);
  }
  // Place a closer lower roof to the east at (8,5) and a taller tower behind it at (10,5).
  setCell(field, grid.nx, 8, 5, 18, 0.7, 0.3, 0.1);
  setCell(field, grid.nx, 10, 5, 140, 0.9, 0.9, 0.9);

  // Place targets along other directions from (5,5):
  // k=1 (+x,+z): (5,5)->(6,6) same building, (7,7) empty, (8,8) hit at step 3.
  setCell(field, grid.nx, 8, 8, 42, 0.1, 0.6, 0.4);
  // k=2 (0,+z): (5,5)->(5,6) same building, (5,7) empty, (5,9) hit at step 4.
  setCell(field, grid.nx, 5, 9, 55, 0.4, 0.5, 0.6);
  // k=4 (-x,0): (4,5) empty, (2,5) hit at step 3.
  setCell(field, grid.nx, 2, 5, 27, 0.8, 0.2, 0.5);
  // k=7 (+x,-z): (6,4) empty, (7,3) hit at step 2.
  setCell(field, grid.nx, 7, 3, 63, 0.3, 0.7, 0.8);

  const out = traceProbes(typedApi, grid, field);
  const expected = referenceTrace(grid, field);
  assertFloatArraysClose(out, expected);

  // From inside (5,5) looking east (k=0): skips (6,5), crosses empty (7,5), picks nearby (8,5) not (10,5).
  const east = readProbe(out, grid.nx, 5, 5, 0);
  assert.deepEqual(east.map((v) => Math.round(v * 1000) / 1000), [30, 18, 0.7, 0.3, 0.1]);

  // From inside (5,5) looking south-east (k=1): skips (6,6), crosses (7,7), hits (8,8) at 30*sqrt(2).
  const se = readProbe(out, grid.nx, 5, 5, 1);
  assert.ok(Math.abs(se[0] - 30 * Math.SQRT2) < 1e-4);
  assert.equal(se[1], 42);

  // From inside (5,5) looking south (k=2): skips (5,6), hits (5,9) at 40 m.
  const south = readProbe(out, grid.nx, 5, 5, 2);
  assert.equal(south[0], 40);
  assert.equal(south[1], 55);

  // From inside (5,5) looking west (k=4): exits immediately at (4,5), hits (2,5) at 30 m.
  const west = readProbe(out, grid.nx, 5, 5, 4);
  assert.equal(west[0], 30);
  assert.equal(west[1], 27);

  // From inside (5,5) looking north-east (k=7): hits (7,3) at 20*sqrt(2).
  const ne = readProbe(out, grid.nx, 5, 5, 7);
  assert.ok(Math.abs(ne[0] - 20 * Math.SQRT2) < 1e-4);
  assert.equal(ne[1], 63);

  // From inside (5,5) looking north (k=6): no building -> all 0.
  assert.deepEqual(readProbe(out, grid.nx, 5, 5, 6), [0, 0, 0, 0, 0]);
});

test('240 m distance cutoff holds exactly for cardinal and diagonal rays', () => {
  const grid = {nx: 30, nz: 30, step: 10, x0: 0, z0: 0};
  const field = new Float32Array(grid.nx * grid.nz * 4);

  // Cardinal: from (0,0) along +x: (24,0) is 240 m (hit), from (0,1): (25,1) is 250 m (miss).
  setCell(field, grid.nx, 24, 0, 50, 0.5, 0.4, 0.3);
  setCell(field, grid.nx, 25, 1, 50, 0.5, 0.4, 0.3);

  // Diagonal: from (0,2) along (+1,+1): (16,18) is 160*sqrt(2)=226.27 m (hit).
  // From (0,3) along (+1,+1): (17,20) is 170*sqrt(2)=240.42 m (miss).
  setCell(field, grid.nx, 16, 18, 60, 0.2, 0.8, 0.4);
  setCell(field, grid.nx, 17, 20, 60, 0.2, 0.8, 0.4);

  const out = traceProbes(typedApi, grid, field);
  assertFloatArraysClose(out, referenceTrace(grid, field));

  assert.equal(readProbe(out, grid.nx, 0, 0, 0)[0], 240);
  assert.deepEqual(readProbe(out, grid.nx, 0, 1, 0), [0, 0, 0, 0, 0]);

  const diagHit = readProbe(out, grid.nx, 0, 2, 1);
  assert.ok(Math.abs(diagHit[0] - 160 * Math.SQRT2) < 1e-4);
  assert.equal(diagHit[1], 60);
  assert.deepEqual(readProbe(out, grid.nx, 0, 3, 1), [0, 0, 0, 0, 0]);
});

test('multi-window rays (> 64 steps) match reference across 32/64-bit boundaries', () => {
  // step = 1.5 m => cardinal maxSteps = 160 (3 windows), diagonal maxSteps = 113 (2 windows).
  const grid = {nx: 170, nz: 12, step: 1.5, x0: 0, z0: 0};
  const field = new Float32Array(grid.nx * grid.nz * 4);

  // Row 0: building from x=0..69 (70 cells, spanning past first 64-bit window), gap 70..74, hit at 75.
  for (let x = 0; x < 70; x++) setCell(field, grid.nx, x, 0, 20, 0.3, 0.3, 0.3);
  setCell(field, grid.nx, 75, 0, 88, 0.9, 0.4, 0.2);

  // Row 1: empty until hit at x=160 (exactly 240 m from x=0) and x=161 (241.5 m -> miss from x=0).
  setCell(field, grid.nx, 160, 1, 45, 0.1, 0.2, 0.9);
  setCell(field, grid.nx, 161, 2, 45, 0.1, 0.2, 0.9);

  // Row 3: building x=0..31 (32 cells), empty at 32, hit at 33 (exact 32-bit boundary).
  for (let x = 0; x <= 31; x++) setCell(field, grid.nx, x, 3, 15, 0.2, 0.2, 0.2);
  setCell(field, grid.nx, 33, 3, 72, 0.6, 0.7, 0.1);

  const out = traceProbes(typedApi, grid, field);
  assertFloatArraysClose(out, referenceTrace(grid, field));

  // Verify specific multi-window hits.
  const row0 = readProbe(out, grid.nx, 0, 0, 0);
  assert.equal(row0[0], 75 * 1.5);
  assert.equal(row0[1], 88);
  assert.equal(readProbe(out, grid.nx, 0, 1, 0)[0], 240);
  assert.equal(readProbe(out, grid.nx, 0, 2, 0)[0], 0);
  assert.equal(readProbe(out, grid.nx, 0, 3, 0)[0], 33 * 1.5);
  assert.equal(readProbe(out, grid.nx, 0, 3, 0)[1], 72);
});

test('edge cases: 1x1, empty, solid, step > 240, non-finite values, and raw vs typed api', () => {
  // 1x1 grid.
  const g1 = {nx: 1, nz: 1, step: 10, x0: 0, z0: 0};
  const f1 = new Float32Array([25, 0.5, 0.5, 0.5]);
  assert.equal(traceProbes(typedApi, g1, f1).length, 40);
  assert.ok(traceProbes(typedApi, g1, f1).every((v) => v === 0));

  // All-empty and all-occupied grids produce all zeros.
  const g = {nx: 12, nz: 8, step: 10, x0: 0, z0: 0};
  const empty = new Float32Array(g.nx * g.nz * 4);
  assert.ok(traceProbes(typedApi, g, empty).every((v) => v === 0));

  const solid = new Float32Array(g.nx * g.nz * 4);
  for (let i = 0; i < g.nx * g.nz; i++) {
    solid[i * 4] = 20;
    solid[i * 4 + 1] = 0.5;
  }
  assert.ok(traceProbes(typedApi, g, solid).every((v) => v === 0));

  // step > 240 m => all zeros.
  const bigStep = {nx: 4, nz: 4, step: 300, x0: 0, z0: 0};
  const fBig = new Float32Array(4 * 4 * 4);
  setCell(fBig, 4, 2, 2, 50, 0.4, 0.5, 0.6);
  assert.ok(traceProbes(typedApi, bigStep, fBig).every((v) => v === 0));

  // Negative/NaN heights treated as empty; NaN albedo sanitized to 0.
  const fDirty = new Float32Array(5 * 1 * 4);
  setCell(fDirty, 5, 1, 0, -5, 1, 1, 1);
  setCell(fDirty, 5, 2, 0, NaN, 1, 1, 1);
  setCell(fDirty, 5, 3, 0, 35, 0.5, NaN, Infinity);
  const gDirty = {nx: 5, nz: 1, step: 10, x0: 0, z0: 0};
  const dirtyOut = traceProbes(typedApi, gDirty, fDirty);
  assert.deepEqual(readProbe(dirtyOut, 5, 0, 0, 0), [30, 35, 0.5, 0, 0]);

  // Raw instance exports and renderLibrary produce identical results.
  const rawOut = traceProbes(rawApi, gDirty, fDirty);
  assert.deepEqual(rawOut, dirtyOut);

  // Input validation.
  assert.throws(() => traceProbes({}, g1, f1), /export missing/);
  assert.throws(() => traceProbes(typedApi, {nx: 0, nz: 1, step: 10}, f1), /grid\.nx/);
  assert.throws(() => traceProbes(typedApi, {nx: 1, nz: 1, step: -2}, f1), /grid\.step/);
  assert.throws(() => traceProbes(typedApi, g, new Float32Array(10)), /field length/);
});

test('randomized city layouts match brute-force oracle across aspect ratios', () => {
  let seed = 0x12345678;
  const rand = () => {
    seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0;
    return seed / 0x100000000;
  };

  for (const [nx, nz, step] of [
    [1, 15, 10],
    [15, 1, 10],
    [23, 17, 12],
    [35, 28, 7.5],
  ]) {
    const grid = {nx, nz, step, x0: -nx * step * 0.5, z0: -nz * step * 0.5};
    const field = new Float32Array(nx * nz * 4);
    for (let z = 0; z < nz; z++) {
      for (let x = 0; x < nx; x++) {
        if (rand() < 0.35) {
          setCell(field, nx, x, z, 8 + rand() * 180, rand(), rand(), rand());
        }
      }
    }
    const actual = traceProbes(typedApi, grid, field);
    const expected = referenceTrace(grid, field);
    assertFloatArraysClose(actual, expected);
  }
});

test('256x128 city grid traces efficiently and accurately', () => {
  const grid = {nx: 256, nz: 128, step: 12, x0: -1536, z0: -768};
  const field = new Float32Array(grid.nx * grid.nz * 4);

  // Build a realistic downtown grid of city blocks (buildings separated by streets).
  for (let z = 4; z < grid.nz - 4; z++) {
    for (let x = 4; x < grid.nx - 4; x++) {
      const bx = x % 7;
      const bz = z % 6;
      if (bx >= 1 && bx <= 4 && bz >= 1 && bz <= 3) {
        const distCenter = Math.hypot(x - 128, z - 64);
        const h = Math.max(10, 190 - distCenter * 1.4);
        setCell(field, grid.nx, x, z, h, 0.45, 0.42, 0.38);
      }
    }
  }

  // Warm up once, then measure.
  traceProbes(typedApi, grid, field);
  const t0 = performance.now();
  const out = traceProbes(typedApi, grid, field);
  const elapsedMs = performance.now() - t0;

  assert.equal(out.length, 256 * 128 * 8 * 5);
  assert.ok(elapsedMs < 500, `256x128 probe trace took ${elapsedMs.toFixed(1)} ms (expected < 500 ms)`);

  // Verify a representative set of cells (inside buildings, streets, edges) against exact brute-force.
  const dirs = Array.from({length: 8}, (_, k) => [
    Math.round(Math.cos((k * Math.PI) / 4)),
    Math.round(Math.sin((k * Math.PI) / 4)),
    k & 1 ? grid.step * Math.SQRT2 : grid.step,
  ]);
  for (const [x, z] of [[128, 64], [126, 60], [10, 10], [0, 0], [255, 127], [70, 35]]) {
    const startOcc = field[(z * grid.nx + x) * 4] > 0;
    for (let k = 0; k < 8; k++) {
      const [dx, dz, stepLen] = dirs[k];
      let exited = !startOcc;
      let expectedDist = 0;
      let expectedH = 0;
      for (let s = 1; s * stepLen <= 240; s++) {
        const cx = x + s * dx;
        const cz = z + s * dz;
        if (cx < 0 || cx >= grid.nx || cz < 0 || cz >= grid.nz) break;
        const h = field[(cz * grid.nx + cx) * 4];
        if (!exited) {
          if (!(h > 0)) exited = true;
          continue;
        }
        if (h > 0) {
          expectedDist = s * stepLen;
          expectedH = h;
          break;
        }
      }
      const got = readProbe(out, grid.nx, x, z, k);
      assert.ok(Math.abs(got[0] - expectedDist) < 1e-4, `(${x},${z}) k=${k} dist=${got[0]} expected=${expectedDist}`);
      assert.ok(Math.abs(got[1] - expectedH) < 1e-4, `(${x},${z}) k=${k} height=${got[1]} expected=${expectedH}`);
    }
  }
});
