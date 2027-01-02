// Compares std/fracture.forces_into and std/dynamics.kick/drift with
// handwritten controls, native and wasm32, release. README.md explains it.
//
//     KERN=/path/to/kern node bench/physics/bench.mjs [--check] [--full] [--gate FILE] [--update] [--out FILE]
//
// --check stops after correctness and cost. The default adds a short run
// of the timing that proves it works; --full is the one to quote. Every
// run holds the kernels to a cost baseline, kern.gate.json unless --gate
// names another; --update rewrites it. Paths are relative to this file.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import {existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, statSync, writeFileSync} from 'node:fs';
import {arch, cpus, loadavg, platform, release} from 'node:os';
import {join, resolve} from 'node:path';
import {parseArgs} from 'node:util';
import * as fixture from './fixture.mjs';
import {open} from './wasm.mjs';

const {values: flags} = parseArgs({options: {check: {type: 'boolean'}, full: {type: 'boolean'}, update: {type: 'boolean'}, gate: {type: 'string', default: 'kern.gate.json'}, out: {type: 'string'}}});
const here = import.meta.dirname, root = resolve(here, '../..'), kern = process.env.KERN || 'kern';
const sides = ['hand', 'lib'], kernels = ['forces', 'points'];
const BLOCKS = flags.full ? 5 : 1, PAIRS = flags.full ? 20 : 4, WARMUP = flags.full ? 5 : 2;
mkdirSync(join(here, '.build'), {recursive: true});
const tmp = mkdtempSync(join(here, '.build/run-')), at = name => join(tmp, name);
const run = (command, ...args) => execFileSync(command, args, {cwd: here, encoding: 'utf8', maxBuffer: 1 << 28, stdio: ['ignore', 'pipe', 'inherit']});
const query = (...args) => { const r = JSON.parse(run(kern, ...args)); assert(r.ok, JSON.stringify(r)); return r.result; };
const sha = path => createHash('sha256').update(readFileSync(path)).digest('hex');
const bytes = array => Buffer.from(array.buffer, array.byteOffset, array.byteLength);

// ---- builds ----

const darwin = platform() === 'darwin';
const sources = sides.flatMap(s => kernels.map(k => `${k}_${s}.kern`));
function build() {
  run(kern, 'build', '--opt=release', '-o', at('native'), 'native.kern', darwin ? 'counters_darwin.kern' : 'counters_none.kern', ...sources);
  for (const k of kernels) for (const s of sides) run(kern, 'build', '--target=wasm32', '--opt=release', '-o', at(`${s}-${k}.wasm`), `${k}_${s}.kern`);
}

// ---- correctness ----

function sameForces(name, want, code, got) {
  assert.equal(code, want.code, name + ': wrong result code');
  const guard = bytes(want.out).length - 48;
  assert(want.untouched ? got.every(b => b === fixture.filler) : got.subarray(guard).every(b => b === fixture.filler), name + ': wrote past its output');
  if (want.untouched) return;
  if (want.exact) return assert.equal(Buffer.compare(got, bytes(want.out)), 0, name + ': wrong forces');
  const values = new Float64Array(Uint8Array.from(got).buffer);
  values.subarray(0, -6).forEach((x, i) => assert(Math.abs(x - want.out[i]) <= 1e-12 * Math.abs(want.out[i]), name + ': inexact forces'));
}

function check() {
  const list = {...fixture.cases()};
  for (const d of ['intact', 'sparse', 'all']) list['grid4096 ' + d] = fixture.model('grid4096', d);
  for (const [name, m] of Object.entries(list)) {
    const want = fixture.forces(m), moved = fixture.points(m, 1), motion = Buffer.concat([bytes(moved.p), bytes(moved.v)]);
    writeFileSync(at('case'), fixture.encode(m, 8).file);
    run(at('native'), 'once', at('case'), at('result'));
    const all = readFileSync(at('result')), room = 24 * (m.capacity + 2), half = all.length / 2;
    assert.equal(half, 16 + room + motion.length);
    // Hand and lib must agree on every byte, even after a late error.
    assert.equal(Buffer.compare(all.subarray(0, half), all.subarray(half)), 0, name + ': native sides differ');
    sameForces('native ' + name, want, all.readBigUInt64LE(0), all.subarray(8, 8 + room));
    assert.equal(all.readBigUInt64LE(8 + room), 0n);
    const wild = m.p.flat().some(x => !Number.isFinite(x)); // a NaN's bits are not specified
    if (!wild) assert.equal(Buffer.compare(all.subarray(16 + room, half), motion), 0, 'native ' + name + ': wrong motion');
    const file = fixture.encode(m, 4).file, results = [];
    for (const side of sides) for (const kernel of kernels) {
      const w = open(readFileSync(at(`${side}-${kernel}.wasm`)), side, kernel, file);
      w.reset();
      const code = w.run(1), got = Buffer.concat(w.parts);
      assert(w.intact() && !w.grown(), name + ': wrote to an input or grew memory');
      results.push(got);
      if (kernel === 'forces') sameForces(`wasm32 ${side} ${name}`, want, code, got);
      else if (!wild) assert.equal(Buffer.compare(got, motion), 0, `wasm32 ${side} ${name}: wrong motion`);
    }
    assert(results[0].equals(results[2]) && (wild || results[1].equals(results[3])), name + ': wasm32 sides differ');
  }
  // The comparison itself must notice one wrong flag and one wrong bit.
  const m = fixture.model('ring64'), good = fixture.forces(m);
  m.broken[17] = true;
  assert.notEqual(fixture.hash(fixture.forces(m).out), fixture.hash(good.out));
  const bent = Buffer.from(bytes(good.out));
  bent[100] ^= 1;
  assert.throws(() => sameForces('control', good, 0n, bent), /wrong forces/);
  return Object.keys(list).length;
}

// ---- cost ----

function sections(path) {
  const b = readFileSync(path), out = {total: b.length, code: 0, data: 0, functions: 0};
  const leb = i => { let n = 0, s = 0, x; do { x = b[i++]; n += (x & 127) * 2 ** s; s += 7; } while (x & 128); return [n, i]; };
  for (let i = 8; i < b.length;) {
    const id = b[i], [size, from] = leb(i + 1);
    if (id === 10) { out.code = size; out.functions = leb(from)[0]; }
    if (id === 11) out.data = size;
    i = from + size;
  }
  const module = new WebAssembly.Module(b);
  return {...out, imports: WebAssembly.Module.imports(module).map(i => i.module + '.' + i.name)};
}

// Each native kernel's instructions, its frame, and what it calls.
function disassembly() {
  const tool = ['/opt/homebrew/opt/llvm/bin/llvm-objdump', '/usr/bin/objdump'].find(existsSync);
  if (!tool || arch() !== 'arm64') return null;
  const out = {};
  let name;
  for (const line of run(tool, '-d', '--no-show-raw-insn', at('native')).split('\n')) {
    const label = line.match(/<(.+)>:$/);
    if (label) { name = label[1].replace(/^_/, ''); continue; }
    if (!/^(physbench\.(hand|lib)_(forces|points)_into|(hand|lib)_(forces|points)|fracture\..*|dynamics\..*)$/.test(name) || !line.trim()) continue;
    const f = out[name] ??= {instructions: 0, frame_bytes: 0, calls: [], indirect: 0};
    const text = line.replace(/^\s*[0-9a-f]+:\s*/, '');
    f.instructions++;
    const frame = text.match(/^sub\s+sp, sp, #(0x[0-9a-f]+|\d+)/) || text.match(/\[sp, #-(0x[0-9a-f]+|\d+)\]!/);
    if (frame) f.frame_bytes += Number(frame[1]);
    const call = text.match(/^bl\s.*<(.+?)>/);
    if (call) f.calls.push(call[1]);
    if (/^blr\s/.test(text)) f.indirect++;
  }
  // The self-hosted compiler numbers its internal functions, which leaves
  // only a one-branch wrapper under a name known here.
  for (const k of Object.keys(out)) if (out[k].instructions === 1) delete out[k];
  return out;
}

// The cost queries count places in a program's own source and say nothing
// of library bodies, so a root that only calls std would always show 0
// bounds checks and copies. Here the library's source joins the program's
// module. Only module lines, import lines and qualifiers change. So the gate
// judges that merged copy, not the packages as shipped; the builds above
// and the disassembly below use the real ones.
const library = ['geometry', 'fracture', 'dynamics'], merged = library.map(n => n + '.kern');
const inline = text => text.replace(/^module \w+$/m, 'module physbench').replace(/^import "std\/(geometry|fracture|dynamics)"\n/gm, '').replace(/\b(geometry|fracture|dynamics)\.(?=\w)/g, '');
const roots = kernels.flatMap(k => sides.map(s => `physbench.${s}_${k}_into`));
function cost() {
  const own = join(tmp, 'own');
  mkdirSync(own);
  for (const [dir, names] of [[join(root, 'std'), merged], [here, sources]]) for (const name of names) {
    const text = inline(readFileSync(join(dir, name), 'utf8'));
    assert(!/^import /m.test(text), name + ' imports a module the gate would not see into');
    writeFileSync(join(own, name), text);
  }
  writeFileSync(join(own, 'kern.mod'), JSON.stringify({entry: [...merged, ...sources], caps: {physbench: ['ffi', 'unsafe']}}));
  const named = roots.map(r => '--root=' + r), cwd = {cwd: own, encoding: 'utf8', stdio: ['ignore', 'pipe', 'inherit']};
  const reach = JSON.parse(execFileSync(kern, ['show-reach', '--opt=release', ...named, ...merged, ...sources], cwd)).result.roots;
  for (const r of reach) for (const c of ['allocations', 'unsafe_ops', 'foreign_calls', 'indirect_calls']) assert.equal(r.counts[c], 0, r.name + ' has ' + c);
  // Geometry must be counted, not skipped as a library body again.
  const inside = reach.find(r => r.name === 'physbench.lib_forces_into').functions;
  for (const f of ['finite', 'vec3', 'Vec3.length', 'Vec3.subtract']) assert(inside.some(x => x.endsWith(f)), 'the gate does not reach geometry ' + f);
  const baseline = resolve(here, flags.gate);
  if (flags.update) execFileSync(kern, ['gate', '--update', '--baseline=' + baseline, '--opt=release', ...named], cwd);
  execFileSync(kern, ['gate', '--human', '--baseline=' + baseline], {...cwd, stdio: ['ignore', 2, 2]});
  const wasm = Object.fromEntries(kernels.flatMap(k => sides.map(s => [`${s}-${k}`, sections(at(`${s}-${k}.wasm`))])));
  for (const w of Object.values(wasm)) assert(w.imports.every(i => i === 'env.kern_trap'), 'unexpected import ' + w.imports);
  return {reach: reach.map(({name, label, functions, counts}) => ({name, label, functions, counts})), wasm, native: disassembly()};
}

// ---- time ----

const median = a => { const s = [...a].sort((x, y) => x - y), n = s.length; return (s[(n - 1) >> 1] + s[n >> 1]) / 2; };
const quantile = (a, q) => { const s = [...a].sort((x, y) => x - y), i = q * (s.length - 1), f = Math.floor(i); return s[f] + (i - f) * ((s[f + 1] ?? s[f]) - s[f]); };
const metrics = ['wall', 'cpu', 'instructions', 'cycles'];

function summarize(blocks, work) {
  const out = {};
  for (const [i, metric] of metrics.entries()) {
    const ratios = blocks.map(rows => {
      const pairs = [];
      for (const r of rows) (pairs[r[0]] ??= [])[r[1]] = r[3 + i];
      return pairs.map(([hand, lib]) => lib / hand);
    });
    const flat = ratios.flat();
    if (!flat.length || !flat.every(x => Number.isFinite(x) && x > 0)) continue; // the target lacks this reading
    const each = side => median(blocks.flat().filter(r => r[1] === side).map(r => r[3 + i])) / work;
    out[metric] = {ratio: median(flat), q1: quantile(flat, 0.25), q3: quantile(flat, 0.75), blocks: ratios.map(median), hand: each(0), lib: each(1)};
  }
  return out;
}

function time() {
  const runs = [], shapes = {ring64: 4096, grid4096: 24, grid65536: 2};
  for (const [shape, calls] of Object.entries(shapes)) {
    const whole = fixture.model(shape);
    const plans = ['intact', 'sparse', 'all'].map(damage => ({kernel: 'forces', damage, calls, m: fixture.damaged(whole, damage)}));
    plans.push({kernel: 'points', damage: '-', calls: 2 ** 20 / whole.p.length, m: whole});
    for (const {kernel, damage, calls, m} of plans) {
      let want, hash;
      if (kernel === 'forces') { want = bytes(fixture.forces(m).out); hash = fixture.hash(want); }
      else { const {p, v} = fixture.points(m, calls); want = Buffer.concat([bytes(p), bytes(v)]); hash = fixture.hash(p) ^ fixture.hash(v); }
      writeFileSync(at('in8'), fixture.encode(m, 8).file);
      writeFileSync(at('in4'), fixture.encode(m, 4).file);
      writeFileSync(at('want'), want);
      const blocks = {native: [], wasm32: []}, load = [loadavg()[0]];
      for (let b = 0; b < BLOCKS; b++) for (const target of b % 2 ? ['wasm32', 'native'] : ['native', 'wasm32']) {
        if (target === 'native') {
          const rows = run(at('native'), 'time', at('in8'), kernel, calls, WARMUP, PAIRS).trim().split('\n').map(l => l.split(' '));
          for (const r of rows) assert.equal(BigInt(r.pop()), hash, 'native output changed while timed');
          blocks.native.push(rows.map(r => r.map(Number)));
        } else blocks.wasm32.push(JSON.parse(run(process.execPath, 'wasm.mjs', at('hand-' + kernel + '.wasm'), at('lib-' + kernel + '.wasm'), at('in4'), at('want'), kernel, calls, WARMUP, PAIRS)));
      }
      load.push(loadavg()[0]);
      const unit = kernel === 'forces' ? m.links.length : m.p.length;
      for (const target of ['native', 'wasm32']) {
        assert(blocks[target].every(rows => rows.length === 2 * PAIRS));
        const r = {target, kernel, shape, damage, nodes: m.p.length, links: m.links.length, live: m.broken.filter(b => !b).length, calls, load,
          per: kernel === 'forces' ? 'link' : 'point', summary: summarize(blocks[target], unit * calls), samples: blocks[target]};
        runs.push(r);
        console.error(target.padEnd(6), kernel, shape.padEnd(9), damage.padEnd(6), ...Object.entries(r.summary).map(([k, s]) => `${k} ${s.ratio.toFixed(4)} [${s.q1.toFixed(3)} ${s.q3.toFixed(3)}]`));
      }
    }
  }
  return runs;
}

try {
  const hashes = paths => paths.map(p => [p, sha(join(root, p))]);
  const inputs = hashes(merged.map(n => 'std/' + n));
  const bench = hashes(['bench.mjs', 'fixture.mjs', 'wasm.mjs', 'native.kern', 'counters_darwin.kern', 'counters_none.kern', 'kern.mod', ...sources].map(n => 'bench/physics/' + n));
  // A compiler without KERN_ROOT carries the std it was built with.
  if (!process.env.KERN_ROOT && existsSync(kern)) for (const [p] of inputs)
    assert(statSync(kern).mtimeMs >= statSync(join(root, p)).mtimeMs, p + ' is newer than ' + kern + ': rebuild the compiler');
  const compiler = existsSync(kern) ? sha(kern) : null;
  build();
  const revision = run('git', 'rev-parse', 'HEAD').trim(), version = query('version');
  const report = {
    date: new Date().toISOString(), revision,
    dirty: run('git', 'status', '--porcelain', '-uall', '--', ...['std', 'compiler', 'runtime', 'cmd', 'selfhost', 'go.mod', 'go.sum', 'bench/physics'].map(p => ':/' + p), ':(exclude,top)bench/physics/.build').split('\n').filter(Boolean),
    library: Object.fromEntries(inputs), bench: Object.fromEntries(bench), compiler: version, compiler_sha256: compiler,
    // What the binary says of itself: null if it names no commit.
    compiler_is_revision: version.commit ? !version.commit.endsWith('-dirty') && revision.startsWith(version.commit) : null,
    clang: run('clang', '--version').split('\n')[0], host: `${cpus()[0].model}, ${platform()} ${release()} ${arch()}`, node: process.version,
    protocol: {blocks: BLOCKS, pairs: PAIRS, warmup: WARMUP, columns: ['pair', 'side', 'place', 'wall_ns', 'cpu_ns', 'instructions', 'cycles']},
    cases: check(), cost: cost(),
  };
  console.error(report.cases + ' cases agree with the oracle on native and wasm32');
  if (!flags.check) report.runs = time();
  // Other work shares this checkout, so refuse a run that it moved under.
  if (report.compiler_sha256) assert.equal(sha(kern), report.compiler_sha256, 'the compiler changed during the run');
  for (const [p, before] of [...inputs, ...bench]) assert.equal(sha(join(root, p)), before, p + ' changed during the run');
  if (flags.out) writeFileSync(resolve(here, flags.out), JSON.stringify(report) + '\n');
  else console.log(JSON.stringify({...report, runs: undefined}, null, 1));
} finally { rmSync(tmp, {recursive: true, force: true}); }
