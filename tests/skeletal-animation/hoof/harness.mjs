// Two ways to run bridge.kern: a native program and a wasm32 library.
//
// The wildlife modules are imported from examples/web-graphics/wildlife, so
// the project is assembled in a temporary directory. KERN names the compiler
// to test instead of one built from this checkout.
import assert from 'node:assert/strict';
import {execFileSync, spawnSync} from 'node:child_process';
import {cpSync, existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import {openLibrary} from '../../../examples/wasm64/host.mjs';

const here = import.meta.dirname, root = resolve(here, '../../..');
const wildlife = join(root, 'examples/web-graphics/wildlife');
for (const name of ['anatomy', 'binding', 'gait']) {
  if (!existsSync(join(wildlife, name))) throw Error(`${join(wildlife, name)} is missing. The gait is in e37c8c9c:
  git restore --source=e37c8c9c -- examples/web-graphics/wildlife/gait`);
}

const dir = mkdtempSync(join(tmpdir(), 'kern-hoof-'));
process.on('exit', () => rmSync(dir, {recursive: true, force: true}));
for (const name of ['anatomy', 'binding', 'gait']) cpSync(join(wildlife, name), join(dir, name), {recursive: true});
for (const file of ['bridge.kern', 'native.kern', 'wasm.kern']) cpSync(join(here, file), join(dir, file));
writeFileSync(join(dir, 'kern.mod'), '{"entry":["native.kern","bridge.kern"],"caps":{"hoofcheck":["ffi","unsafe"]}}\n');

const env = {...process.env, KERN_ROOT: root};
const kern = process.env.KERN || join(dir, 'kern');
if (!process.env.KERN) execFileSync('go', ['build', '-o', kern, './cmd/kern'], {cwd: root, stdio: 'inherit'});

function compile(...args) {
  try { return execFileSync(kern, args, {cwd: dir, env, encoding: 'utf8'}); }
  catch (error) { throw Error(`kern ${args.join(' ')}\n${error.stdout}${error.stderr}`, {cause: error}); }
}

const REQUEST = 4, FIRST = 64, VERTICES = 976, REPLY = FIRST + 4 * VERTICES;

// Each runner takes requests of [grade, time, binding] and returns replies.
export function native() {
  const exe = join(dir, 'native');
  compile('build', '--opt=release', '-o', exe, 'native.kern', 'bridge.kern');
  return requests => {
    const input = Buffer.from(Float64Array.from(requests.flatMap(r => [...r, 0])).buffer);
    const {status, signal, stdout, stderr} = spawnSync(exe, {input, maxBuffer: 1 << 30, env});
    assert.equal(status, 0, `${signal} ${stderr}`);
    assert.equal(stdout.length, requests.length * REPLY * 8);
    const all = new Float64Array(new Uint8Array(stdout).buffer);
    return requests.map((_, i) => all.subarray(i * REPLY, (i + 1) * REPLY));
  };
}

export function wasm() {
  const file = join(dir, 'hoof.wasm');
  compile('build', '--target=wasm32', '--opt=release', '--stack-bytes=2097152', '-o', file, 'wasm.kern', 'bridge.kern');
  const lib = openLibrary(readFileSync(file), {request_numbers: [], reply_numbers: [], mesh_bytes: [],
    build: ['usize'], run: ['usize', 'usize', 'usize']}, 'wasm32');
  assert.equal(lib.call('request_numbers'), REQUEST);
  assert.equal(lib.call('reply_numbers'), REPLY);
  const numbers = (REQUEST + REPLY) * 8, bytes = lib.call('mesh_bytes');
  const request = lib.reserve(numbers + bytes), reply = request + REQUEST * 8, mesh = request + numbers;
  lib.view(mesh, bytes, 8).fill(0);
  lib.call('build', mesh);
  const floats = (at, n) => { const b = lib.view(at, n * 8, 8); return new Float64Array(b.buffer, b.byteOffset, n); };
  return requests => requests.map(r => {
    floats(request, REQUEST).set([...r, 0]);
    lib.call('run', mesh, request, reply);
    return floats(reply, REPLY).slice();
  });
}

const triple = (r, at) => [r[at], r[at + 1], r[at + 2]];
const REGION = [9, 14, 19, 24]; // fore left, fore right, hind left, hind right

// decode gives each hoof its vertices, in the order of the mesh.
export function decode(r) {
  assert.equal(r[0], 0, `bridge.kern failed at step ${r[0]}`);
  const points = [[], [], [], []];
  for (let i = FIRST; i < REPLY; i += 4) points[REGION.indexOf(r[i])].push(triple(r, i + 1));
  return {
    actor: triple(r, 1), raw: r,
    hooves: points.map((points, i) => {
      const at = 4 + 15 * i;
      return {planted: r[at] === 1, reached: r[at + 1] === 1, residual: r[at + 2], target: triple(r, at + 3),
        normal: triple(r, at + 6), tip: triple(r, at + 9), up: triple(r, at + 12), points};
    }),
  };
}
