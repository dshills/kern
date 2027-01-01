// Builds the probe and reads the doe as closed shells, posed by Kern.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {cpSync, mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';

const here = import.meta.dirname, root = resolve(here, '../../..');
const wildlife = join(root, 'examples/web-graphics/wildlife');

// buildProbe compiles the wildlife modules of this checkout to wasm32.
export function buildProbe() {
  const dir = mkdtempSync(join(tmpdir(), 'kern-attachments-'));
  try {
    const kern = process.env.KERN || join(dir, 'kern');
    if (!process.env.KERN) execFileSync('go', ['build', '-o', kern, './cmd/kern'], {cwd: root, stdio: 'inherit'});
    for (const name of ['anatomy', 'binding', 'attention', 'carriage', 'gait']) cpSync(join(wildlife, name), join(dir, name), {recursive: true});
    cpSync(join(here, 'probe.kern'), join(dir, 'probe.kern'));
    writeFileSync(join(dir, 'kern.mod'), JSON.stringify({entry: 'probe.kern', target: 'wasm32', stack_bytes: 2097152,
      caps: {probe: ['unsafe', 'ffi'], scene: ['unsafe']}}));
    execFileSync(kern, ['build', '--opt=release', '-o', 'doe.wasm'],
      {cwd: dir, env: {...process.env, KERN_ROOT: root}, stdio: ['ignore', 'ignore', 'inherit']});
    return readFileSync(join(dir, 'doe.wasm'));
  } finally { rmSync(dir, {recursive: true, force: true}); }
}

export async function openDoe(probe = buildProbe()) {
  const {instance} = await WebAssembly.instantiate(probe, {env: {kern_trap(...args) { throw Error('trap ' + args); }}});
  return read(instance.exports);
}

function read(e) {
  const at = e.memory.grow(Math.ceil(e.state_bytes() / 65536)) * 65536;
  assert.equal(e.deform(at, 0), 0);
  const view = (T, offset, n) => new T(e.memory.buffer, at + offset, n);
  const regions = view(Uint8Array, 384000, 16000), indices = view(Uint32Array, 400000, 96000);
  const [count] = view(Uint32Array, 784000 + 140, 1);
  const parts = Array.from({length: 5}, (_, i) => {
    const [first, n, start, size] = view(Uint32Array, 784000 + 28 * i, 4);
    return {first, n, start, size, color: [...view(Float32Array, 784016 + 28 * i, 3)]};
  });
  // Weld the coincident seam vertices of each region, and then split it
  // into connected shells.
  const bind = Float64Array.from(view(Float32Array, 0, count * 6));
  const welded = new Map(), group = [], parent = [];
  for (let i = 0; i < count; i++) {
    const key = [regions[i], ...bind.subarray(i * 6, i * 6 + 3)].join();
    if (!welded.has(key)) welded.set(key, i);
    group.push(welded.get(key));
    parent.push(i);
  }
  const find = i => { while (parent[i] !== i) i = parent[i]; return i; };
  const triangles = [];
  parts.forEach(({first, start, size}, part) => {
    for (let i = start; i < start + size; i += 3) {
      const v = [0, 1, 2].map(k => indices[i + k] + first);
      triangles.push({v, part});
      for (const k of v) parent[find(group[k])] = find(group[v[0]]);
    }
  });
  const shells = new Map();
  for (const t of triangles) {
    const id = find(group[t.v[0]]);
    if (!shells.has(id)) shells.set(id, {region: regions[id], part: t.part, triangles: [], vertices: new Set()});
    const s = shells.get(id);
    s.triangles.push(t);
    for (const k of t.v) s.vertices.add(k);
  }
  return {
    count, parts, triangles, group, bind, shells: [...shells.values()],
    // The gesture alone, or with clips the gesture over the scene's clips.
    at(seconds, clips = false) {
      assert.equal(e[clips ? 'carried' : 'deform'](at, seconds), 0, `pose at ${seconds} s`);
      return Float64Array.from(view(Float32Array, e.mesh_bytes(), count * 6));
    },
  };
}
