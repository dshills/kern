// Checks examples/web-graphics/technical/cutaway: its rules on small meshes,
// then the flange and gasket against the native reference in
// bench/section/flange/half and on wasm32. Needs Node, clang and wasm-ld.
//
//     node --test tests/web-graphics/technical/cutaway.test.mjs
//
// KERN names a compiler. Without it, one is built from this checkout.
import test from 'node:test';
import assert from 'node:assert/strict';
import {execFile, execFileSync} from 'node:child_process';
import {copyFileSync, cpSync, mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import {promisify} from 'node:util';
import {openLibrary} from '../../../examples/wasm64/host.mjs';

const exec = promisify(execFile);
const root = resolve(import.meta.dirname, '../../..');
const example = join(root, 'examples/web-graphics/technical');
const reference = join(root, 'bench/section/flange');
const PARTS = ['flange', 'gasket'];
// A Half is part of a scene's state. Raise this only on purpose.
const HALF_BYTES = 380416;

const dir = mkdtempSync(join(tmpdir(), 'kern-cutaway-'));
test.after(() => rmSync(dir, {recursive: true, force: true}));
const kern = process.env.KERN || join(dir, 'kern');
if (!process.env.KERN) execFileSync('go', ['build', '-o', kern, './cmd/kern'], {cwd: root, stdio: 'inherit'});
// The module and its reference are imported, so both need the same root.
writeFileSync(join(dir, 'kern.mod'), '{}\n');
cpSync(join(example, 'cutaway'), join(dir, 'cutaway'), {recursive: true});
cpSync(join(reference, 'half'), join(dir, 'half'), {recursive: true});
for (const name of ['cutaway_test', 'sweep', 'native', 'wasm']) copyFileSync(join(import.meta.dirname, 'cutaway', name + '.kern'), join(dir, name + '.kern'));
for (const name of ['solid', 'parts']) copyFileSync(join(example, name + '.kern'), join(dir, name + '.kern'));
copyFileSync(join(reference, 'audit.kern'), join(dir, 'audit.kern'));

const sources = ['sweep.kern', 'solid.kern', 'parts.kern'];
async function run(file, args) {
  try { return (await exec(file, args, {cwd: dir, maxBuffer: 1 << 26})).stdout; }
  catch (error) { throw Error(`${file} ${args.join(' ')}\n${error.stdout ?? ''}${error.stderr ?? ''}`, {cause: error}); }
}

// The native sweep also compares every cut with the reference.
const native = (async () => {
  await run(kern, ['build', '--opt=release', '-o', 'native', 'native.kern', ...sources]);
  return Promise.all(PARTS.map(async (_, part) => JSON.parse(await run(join(dir, 'native'), Array(part).fill('x')))));
})();
const wasm = run(kern, ['build', '--target=wasm32', '--opt=release', '--stack-bytes=65536', '-o', 'cutaway.wasm', 'wasm.kern', ...sources]);
for (const work of [native, wasm]) work.catch(() => {});    // reported by the tests that await it

test('rules on small meshes', async t => {
  t.diagnostic((await run(kern, ['test', '--human', 'cutaway_test.kern', 'audit.kern', 'solid.kern', 'parts.kern'])).trim().split('\n').at(-1));
});

test('native results equal the reference', async t => {
  for (const [part, tally] of (await native).entries()) {
    t.diagnostic(`${PARTS[part]}: ${JSON.stringify(tally)}`);
    assert.ok(tally.empty > 0, 'the sweep has empty cuts');
  }
  const [flange, gasket] = await native;
  assert.ok(flange.merged > 0, 'a flange far too large for the tolerance has refused cuts');
  assert.ok(flange.full > 0 && gasket.vertices < flange.vertices);
});

test('wasm32 results equal the native ones, in a fixed memory', async t => {
  await wasm;
  const library = openLibrary(readFileSync(join(dir, 'cutaway.wasm')), {
    state_bytes: [], half_bytes: [], cuts: [], setup: ['usize'],
    sweep: ['usize', 'usize', 'u32', 'u32', 'u32'], tally: ['usize', 'u32'],
  }, 'wasm32', {state_bytes: 'u32', half_bytes: 'u32', cuts: 'u32', setup: 'i32', sweep: null, tally: 'u64'});
  assert.equal(library.call('half_bytes'), HALF_BYTES);
  const bytes = library.call('state_bytes'), cuts = library.call('cuts');
  for (const [part, {merged, ...want}] of (await native).entries()) {
    const state = library.reserve(bytes + 32), cell = state + Math.ceil(bytes / 16) * 16;
    assert.equal(library.call('setup', state), 0);
    const memory = library.view(state, 1).buffer;
    library.call('sweep', state, cell, part, 0, cuts);
    // Growing the memory would have detached this buffer.
    assert.equal(library.view(state, 1).buffer, memory);
    const [digest, ...counts] = [0, 1, 2, 3, 4, 5].map(i => library.call('tally', state, i));
    const got = {digest: String(digest), cuts, ...Object.fromEntries(['vertices', 'segments', 'empty', 'full', 'refused'].map((name, i) => [name, Number(counts[i])]))};
    assert.deepEqual(got, want, PARTS[part]);
  }
  t.diagnostic(`Half is ${HALF_BYTES} bytes`);
});
