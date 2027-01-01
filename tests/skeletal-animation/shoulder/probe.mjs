// Shared wildlife rig.Pose probe builder and mesh checks for 781-frame walks.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {cpSync, mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';

export const frames = 781;
export const normalTolerance = 1e-4;

export function build(prefix = 'kern-shoulder-') {
  const here = import.meta.dirname, root = resolve(here, '../../..');
  const dir = mkdtempSync(join(tmpdir(), prefix));
  try {
    const kern = process.env.KERN ? resolve(process.env.KERN) : join(dir, 'kern');
    if (!process.env.KERN) execFileSync('go', ['build', '-o', kern, './cmd/kern'], {cwd: root, stdio: 'inherit'});
    for (const name of ['anatomy', 'attention', 'binding', 'carriage', 'gait', 'rig']) {
      cpSync(join(root, 'examples/web-graphics/wildlife', name), join(dir, name), {recursive: true});
    }
    cpSync(join(here, 'probe.kern'), join(dir, 'probe.kern'));
    writeFileSync(join(dir, 'kern.mod'), JSON.stringify({entry: 'probe.kern', target: 'wasm32', stack_bytes: 2097152,
      caps: {probe: ['unsafe', 'ffi'], scene: ['unsafe']}}));
    execFileSync(kern, ['build', '--opt=release', '-o', 'doe.wasm'],
      {cwd: dir, env: {...process.env, KERN_ROOT: root}, stdio: ['ignore', 'ignore', 'inherit']});
    return readFileSync(join(dir, 'doe.wasm'));
  } finally { rmSync(dir, {recursive: true, force: true}); }
}

// Checks every vertex across all five parts for finite positions and finite
// unit normals within normalTolerance (1e-4). Returns the largest |length - 1|.
export function checkNormals(doe, v, where) {
  assert.equal(doe.parts.length, 5, `expected 5 wildlife parts, got ${doe.parts.length}`);
  let seen = 0, worst = 0;
  for (let p = 0; p < doe.parts.length; p++) {
    const {first, n} = doe.parts[p];
    assert.equal(first, seen, `part ${p} starts at ${first}, expected ${seen}`);
    assert(n > 0, `part ${p} has no vertices`);
    const end = first + n;
    for (let i = first; i < end; i++) {
      const k = i * 6;
      const px = v[k], py = v[k + 1], pz = v[k + 2];
      assert(Number.isFinite(px) && Number.isFinite(py) && Number.isFinite(pz),
        `part ${p} vertex ${i} non-finite position [${px}, ${py}, ${pz}] ${where}`);
      const nx = v[k + 3], ny = v[k + 4], nz = v[k + 5];
      assert(Number.isFinite(nx) && Number.isFinite(ny) && Number.isFinite(nz),
        `part ${p} vertex ${i} non-finite normal [${nx}, ${ny}, ${nz}] ${where}`);
      const length = Math.hypot(nx, ny, nz);
      const err = Math.abs(length - 1);
      assert(err <= normalTolerance,
        `part ${p} vertex ${i} normal length ${length} (|len - 1| = ${err.toExponential(2)} > ${normalTolerance}) ${where}`);
      if (err > worst) worst = err;
    }
    seen = end;
  }
  assert.equal(seen, doe.count, `parts cover ${seen} vertices, expected ${doe.count}`);
  return worst;
}

// Checks that every triangle is non-degenerate and faces with its vertex normals.
export function checkOrientation(triangles, v, label, where) {
  for (const {v: abc} of triangles) {
    const ia = abc[0] * 6, ib = abc[1] * 6, ic = abc[2] * 6;
    const ex = v[ib] - v[ia], ey = v[ib + 1] - v[ia + 1], ez = v[ib + 2] - v[ia + 2];
    const fx = v[ic] - v[ia], fy = v[ic + 1] - v[ia + 1], fz = v[ic + 2] - v[ia + 2];
    const nx = ey * fz - ez * fy, ny = ez * fx - ex * fz, nz = ex * fy - ey * fx;
    assert(nx * nx + ny * ny + nz * nz > 0, `${label} triangle ${abc} collapsed ${where}`);
    const dot = nx * (v[ia + 3] + v[ib + 3] + v[ic + 3])
      + ny * (v[ia + 4] + v[ib + 4] + v[ic + 4])
      + nz * (v[ia + 5] + v[ib + 5] + v[ic + 5]);
    assert(dot > 0, `${label} triangle ${abc} turned over ${where}`);
  }
}

// Proves that checkNormals rejects non-finite, zero and off-unit normals across parts.
export function checkNormalControls(doe, sample) {
  const corrupt = (part, fn) => {
    const v = sample.slice();
    fn(v, doe.parts[part].first * 6);
    return v;
  };
  const last = doe.parts.length - 1;
  assert.throws(() => checkNormals(doe, corrupt(0, (v, k) => { v[k + 3] = NaN; }), 'control'),
    /part 0 .*non-finite normal/, 'NaN normal went unnoticed');
  assert.throws(() => checkNormals(doe, corrupt(last, (v, k) => { v[k + 4] = Infinity; }), 'control'),
    new RegExp(`part ${last} .*non-finite normal`), 'infinite normal in last part went unnoticed');
  assert.throws(() => checkNormals(doe, corrupt(0, (v, k) => {
    v[k + 3] *= 1 + 2 * normalTolerance; v[k + 4] *= 1 + 2 * normalTolerance; v[k + 5] *= 1 + 2 * normalTolerance;
  }), 'control'), /part 0 .*normal length/, 'oversized normal went unnoticed');
  assert.throws(() => checkNormals(doe, corrupt(last, (v, k) => {
    v[k + 3] *= 1 - 2 * normalTolerance; v[k + 4] *= 1 - 2 * normalTolerance; v[k + 5] *= 1 - 2 * normalTolerance;
  }), 'control'), new RegExp(`part ${last} .*normal length`), 'undersized normal in last part went unnoticed');
  assert.throws(() => checkNormals(doe, corrupt(2, (v, k) => { v[k + 3] = v[k + 4] = v[k + 5] = 0; }), 'control'),
    /part 2 .*normal length/, 'zero normal went unnoticed');
}
