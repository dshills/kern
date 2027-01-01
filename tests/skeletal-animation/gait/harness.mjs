// The deer's joints, and the two ways to run bridge.kern on them.
//
// The gait is imported from examples/web-graphics/wildlife, so the project
// is assembled in a temporary directory. KERN names the compiler to test
// instead of one built from this checkout, and Go is then not needed.
import assert from 'node:assert/strict';
import {execFileSync, spawnSync} from 'node:child_process';
import {cpSync, mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import {openLibrary} from '../../../examples/wasm64/host.mjs';

const here = import.meta.dirname;
export const root = resolve(here, '../../..');
export const dir = mkdtempSync(join(tmpdir(), 'kern-gait-'));
process.on('exit', () => rmSync(dir, {recursive: true, force: true}));
cpSync(join(root, 'examples/web-graphics/wildlife/gait'), join(dir, 'gait'), {recursive: true});
for (const file of ['bridge.kern', 'native.kern', 'wasm.kern']) cpSync(join(here, file), join(dir, file));
writeFileSync(join(dir, 'kern.mod'), '{"entry":["native.kern","bridge.kern"],"caps":{"gaitcheck":["ffi","unsafe"]}}\n');

const env = {...process.env, KERN_ROOT: root};
export const kern = process.env.KERN || join(dir, 'kern');
if (!process.env.KERN) execFileSync('go', ['build', '-o', kern, './cmd/kern'], {cwd: root, stdio: 'inherit'});

export function compile(...args) {
  try { return execFileSync(kern, args, {cwd: dir, env, encoding: 'utf8'}); }
  catch (error) { throw Error(`kern ${args.join(' ')}\n${error.stdout}${error.stderr}`, {cause: error}); }
}

// ---- The rig, in millimetres of model space. Forward is -z. ----

const fore = x => [[x,730,-380], [x,531,-278], [x,304,-354], [x,92,-340], [x,0,-406]];
const hind = x => [[x,810,340], [x,572,211], [x,349,430], [x,94,380], [x,0,314]];
export const landmarks = [[0,810,340], [0,807,35], [0,812,-285], [0,936,-425], [0,1180,-594], [0,1080,-826],
  [-47,1220,-590], [47,1220,-590], [0,878,495], ...fore(-104), ...fore(104), ...hind(-108), ...hind(108)]
  .map(p => p.map(x => x / 1000));
const leg = (top, first) => [top, first, first + 1, first + 2, first + 3];
export const parents = [-1, 0, 1, 2, 3, 4, 4, 4, 0, ...leg(2, 9), ...leg(2, 14), ...leg(0, 19), ...leg(0, 24)];
export const joints = landmarks.map((p, j) => ({
  parent: parents[j], move: j ? p.map((x, i) => x - landmarks[parents[j]][i]) : p, turn: [0, 0, 0, 1],
}));

// ---- Requests and replies, as bridge.kern describes them. ----

export const SENTINEL = -12345.5;
const REQUEST = 254, REPLY = 258, KINDS = ['flat', 'ramp', 'hill'];

export function request(course, time, {rig = joints, room = 29} = {}) {
  const {kind = 'flat', grade = 0, from = 0, run = 0, seed = 1, first = 4, rest = 2, second = 4,
    start = 0, period = 0, stride = 0} = course;
  const out = new Float64Array(REQUEST);
  out.set([KINDS.indexOf(kind), grade, from, run, seed, first, rest, second, start, period, stride, time, rig.length, room,
    ...rig.flatMap(j => [j.parent, ...j.move, ...j.turn])]);
  return out;
}

const triple = (r, at) => [r[at], r[at + 1], r[at + 2]];
export const decode = r => ({
  code: r[0], fault: r[1], actor: triple(r, 2), distance: r[5], phase: r[6], activity: r[7],
  hooves: [0, 1, 2, 3].map(i => 8 + 10 * i).map(at => ({joint: r[at], planted: r[at + 1] === 1,
    target: triple(r, at + 2), normal: triple(r, at + 5), reached: r[at + 8] === 1, residual: r[at + 9]})),
  locals: joints.map((_, j) => 48 + 7 * j).map(at => ({move: triple(r, at), turn: [...r.slice(at + 3, at + 7)]})),
  raw: r,
});

export function native(opt) {
  const exe = join(dir, `native-${opt}`);
  compile('build', `--opt=${opt}`, '-o', exe, 'native.kern', 'bridge.kern');
  return requests => {
    const input = Buffer.concat(requests.map(r => Buffer.from(r.buffer)));
    const {status, stdout: bytes, stderr} = spawnSync(exe, {input, maxBuffer: 1 << 30, env: {...env, KERN_ALLOC_REPORT: '1'}});
    assert.equal(status, 0, String(stderr));
    if (opt === 'debug') assert.match(String(stderr), /"alloc":\{"total":0,/, 'the gait allocated');
    assert.equal(bytes.length, requests.length * REPLY * 8);
    const all = new Float64Array(new Uint8Array(bytes).buffer);
    return requests.map((_, i) => all.slice(i * REPLY, (i + 1) * REPLY));
  };
}

export function wasm(opt) {
  const file = join(dir, `${opt}.wasm`);
  compile('build', '--target=wasm32', `--opt=${opt}`, '--stack-bytes=65536', '-o', file, 'wasm.kern', 'bridge.kern');
  const lib = openLibrary(readFileSync(file), {request_numbers: [], reply_numbers: [], run: ['usize', 'usize']}, 'wasm32');
  assert.equal(lib.call('request_numbers'), REQUEST);
  assert.equal(lib.call('reply_numbers'), REPLY);
  const base = lib.reserve((REQUEST + REPLY) * 8), reply = base + REQUEST * 8;
  const view = (at, n) => { const b = lib.view(at, n * 8, 8); return new Float64Array(b.buffer, b.byteOffset, n); };
  const size = view(base, 1).buffer.byteLength;
  return requests => requests.map(r => {
    view(base, REQUEST).set(r);
    lib.call('run', base, reply);
    assert.equal(view(base, 1).buffer.byteLength, size, 'memory grew');
    return view(reply, REPLY).slice();
  });
}

// ---- Reference. Rotations are turned into rows here, not by std/linalg. ----

const rows = ([x, y, z, w]) => [
  [w*w + x*x - y*y - z*z, 2 * (x*y - w*z), 2 * (x*z + w*y)],
  [2 * (x*y + w*z), w*w - x*x + y*y - z*z, 2 * (y*z - w*x)],
  [2 * (x*z - w*y), 2 * (y*z + w*x), w*w - x*x - y*y + z*z]];
const mul = (a, b) => a.map(r => [0, 1, 2].map(c => r[0]*b[0][c] + r[1]*b[1][c] + r[2]*b[2][c]));
export const turn = (m, v) => m.map(r => r[0]*v[0] + r[1]*v[1] + r[2]*v[2]);
export const add = (a, b) => a.map((x, i) => x + b[i]);
export const sub = (a, b) => a.map((x, i) => x - b[i]);
export const size = v => Math.hypot(...v);

// world places every joint of a decoded pose by forward kinematics.
export function world({actor, locals}) {
  const out = [];
  locals.forEach(({move, turn: q}, j) => {
    const up = j ? out[parents[j]] : {at: actor, axes: [[1,0,0],[0,1,0],[0,0,1]]};
    out.push({at: add(up.at, turn(up.axes, move)), axes: mul(up.axes, rows(q))});
  });
  return out;
}
