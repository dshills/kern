// Measure the viewer's CPU stages separately in Chrome, from file:// pages.
//   KERN=dist/physics-study/kern node examples/physics-lab/check/timing.mjs [webgpu|webgl2 ...]
// Everything built here goes to dist/physics-study/timing. See TIMING.md.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {cpSync, mkdirSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {createRequire} from 'node:module';
import {cpus, loadavg} from 'node:os';
import {basename, resolve} from 'node:path';
import {fileURLToPath, pathToFileURL} from 'node:url';
import {openLibrary} from '../../wasm64/host.mjs';
import {encodeInput, SceneRegistry} from '../../web-graphics/scene-protocol.mjs';
import {openChrome} from '../../web-graphics/test/launch.mjs';

const root = fileURLToPath(new URL('../../../', import.meta.url));
const lab = resolve(root, 'examples/physics-lab'), web = resolve(root, 'examples/web-graphics');
const out = resolve(root, 'dist/physics-study/timing');
const kern = resolve(process.env.KERN || resolve(root, 'dist/physics-study/kern'));
const backends = process.argv.length > 2 ? process.argv.slice(2) : ['webgpu', 'webgl2'];
const modes = {1: {name: 'ring 1x', pieces: 21}, 5: {name: 'panel 8 N·s', pieces: 2}};
const {build} = createRequire(resolve(web, 'package.json'))('esbuild');

function patch(text, from, to) {
  assert.equal(text.split(from).length, 2, 'instrumentation point moved: ' + from);
  return text.replace(from, () => to);
}

// The production module simulates and draws in one call. The scratch module
// adds an entry that only steps, so that scene_step has nothing left to
// simulate. The original module remains the control.
function compile(name, edit = text => text) {
  const dir = resolve(out, name);
  rmSync(dir, {recursive: true, force: true});
  mkdirSync(dir, {recursive: true});
  const config = JSON.parse(readFileSync(resolve(lab, 'src', 'kern.mod'), 'utf8'));
  for (const file of ['kern.mod', ...config.entry]) cpSync(resolve(lab, 'src', file), resolve(dir, file));
  const main = resolve(dir, 'main.kern');
  writeFileSync(main, edit(readFileSync(main, 'utf8')));
  execFileSync(kern, ['build', '--target=wasm32', '--opt=release', '-o', 'scene.wasm'], {cwd: dir, stdio: 'inherit'});
  return readFileSync(resolve(dir, 'scene.wasm'));
}

const advance = `
contract { requires "state points to an initialized, exclusively held LabView" }
func advance_state(state: RawPtr[u8], ticks: u32) -> i32 {
    unsafe {
        with app := ptr_edit(ptr_cast[LabView, u8](state)) {
            match advance_to(app.sim, app.sim.tick + u64(ticks), 32usize) {
                Err(e) => return 1i32
                Ok(debt) => {}
            }
            app.clock = f64(app.sim.tick)
        }
    }
    return 0i32
}

extern "C" func lab_advance(state: RawPtr[u8], ticks: u32) -> i32 {
    return advance_state(state, ticks)
}
`;

// One module without a renderer. It runs in Node for the comparison and is
// serialized into the page for the batched measurement.
function openModule({openLibrary, encodeInput}, wasm, split) {
  const args = {scene_state_bytes: [], scene_output_bytes: [], scene_step: ['usize', 'usize', 'usize', 'u32']};
  const results = {scene_state_bytes: 'u32', scene_output_bytes: 'u32', scene_step: 'i32'};
  if (split) { args.lab_advance = ['usize', 'u32']; results.lab_advance = 'i32'; }
  const lib = openLibrary(wasm, args, 'wasm32', results);
  const capacity = lib.call('scene_output_bytes');
  const aligned = Math.ceil(lib.call('scene_state_bytes') / 16) * 16;
  const state = lib.reserve(aligned + 80 + capacity), input = state + aligned, output = input + 80;
  const shown = lib.view(state, 80, 16), inputs = lib.view(input, 80, 16), bytes = lib.view(output, capacity, 16);
  const display = new Float64Array(shown.buffer, shown.byteOffset, 10);
  let tick = 0;
  return {
    display,
    advance(n) { if (lib.call('lab_advance', state, n) !== 0) throw Error('lab_advance failed'); },
    encode(action = 0) {
      display[0] = action;
      encodeInput(inputs, {setup: tick === 0, tick, width: 860, height: 676, delta: 0});
      tick++;
      const length = lib.call('scene_step', state, input, output, capacity);
      if (length < 16) throw Error('scene_step returned ' + length);
      return bytes.subarray(0, length);
    },
  };
}

// 480 frames of 3, 3 and 4 ticks are the viewer's 200 ticks/s at 60 Hz.
const FRAMES = 480;
const target = frame => Math.floor((frame + 1) * 10 / 3);

function compare(control, split) {
  const a = openModule({openLibrary, encodeInput}, control), b = openModule({openLibrary, encodeInput}, split, true);
  const ra = new SceneRegistry(), rb = new SceneRegistry();
  const check = (x, y, where) => {
    assert(Buffer.from(x).equals(Buffer.from(y)), 'split module drew another scene at ' + where);
    assert.deepEqual([...a.display], [...b.display], where);
    ra.stage(x).commit(); rb.stage(y).commit();
  };
  check(a.encode(), b.encode(), 'setup');
  const bytes = {};
  for (const mode of Object.keys(modes).map(Number)) {
    check(a.encode(mode), b.encode(mode), 'reset');
    bytes[mode] = 0;
    for (let i = 0, at = 0; i < FRAMES; i++) {
      const goal = target(i);
      b.advance(goal - at);
      at = goal;
      const scene = a.encode(1000 + goal);
      check(scene, b.encode(), 'mode ' + mode + ' tick ' + goal);
      bytes[mode] += scene.length;
    }
    assert.equal(a.display[1], 1600);
    assert.equal(a.display[3], modes[mode].pieces);
  }
  console.log('split module matches the control on', 2 * FRAMES, 'frames');
  return bytes;
}

// Runs in the page. Only values passed in through env exist there.
function page(env) {
  const {mountScene, decode, createSceneView, SceneRegistry, openModule, target, FRAMES} = env;
  const split = decode(env.SPLIT), control = decode(env.CONTROL);

  // Time buffer writes made by Three. A 64-instance batch is small enough
  // for Three to put in a 4,096-byte uniform block, not a vertex buffer.
  const writes = {matrix: 0, other: 0, batches: 0, others: 0};
  function wrap(proto, name, size) {
    const original = proto[name];
    proto[name] = function (...args) {
      const begin = performance.now();
      const result = original.apply(this, args);
      const elapsed = performance.now() - begin;
      if (size(args) === 4096) { writes.matrix += elapsed; writes.batches++; } else { writes.other += elapsed; writes.others++; }
      return result;
    };
  }
  if (window.GPUQueue) wrap(GPUQueue.prototype, 'writeBuffer', ([, , data, offset = 0, count]) =>
    count === undefined ? data.byteLength - offset * (data.BYTES_PER_ELEMENT ?? 1) : count * (data.BYTES_PER_ELEMENT ?? 1));
  wrap(WebGL2RenderingContext.prototype, 'bufferData', ([, data]) => data?.byteLength ?? 0);
  wrap(WebGL2RenderingContext.prototype, 'bufferSubData', ([, , data, , count]) =>
    count ? count * data.BYTES_PER_ELEMENT : data.byteLength);

  let state, deliver, failed, backend;
  const measured = () => new Promise((resolve, reject) => { deliver = resolve; failed = reject; });
  const host = mountScene(document.getElementById('stage'), split, {
    paused: true, mode: new URLSearchParams(location.search).get('renderer'), controlExport: 'lab_advance',
    createExtension: () => ({bindState(bytes) { state = new Float64Array(bytes.buffer, bytes.byteOffset, 10); }}),
    onStatus(status) { backend = status.backend; },
    onError(error) { failed(error); },
    measure(sample) {
      deliver({...sample, ...writes});
      writes.matrix = writes.other = writes.batches = writes.others = 0;
    },
  });
  const ready = measured();

  async function paced(mode) {
    const draw = ticks => { const next = measured(); host.setControl(ticks); return next; };
    const reset = () => { state[0] = mode; return draw(0); };
    await reset();
    for (let i = 0; i < 30; i++) await draw(3);
    await reset();
    const updates = host.stats.instanceUpdates, samples = [];
    for (let i = 0, at = 0; i < FRAMES; i++) {
      const goal = target(i);
      samples.push(await draw(goal - at));
      at = goal;
    }
    return {samples, updates: host.stats.instanceUpdates - updates, display: [...state]};
  }

  // Each level adds a stage to the same trajectory. A whole trajectory is one
  // clock span, so the 0.1 ms clock costs at most about 0.2 us per frame.
  function batched(mode, repeats = 16, warm = 4) {
    const levels = ['control', 'sim', 'encode', 'decode', 'staging'].map((name, level) => {
      const module = openModule(env, level ? split : control, level > 0);
      const registry = new SceneRegistry(), view = createSceneView();
      function draw(action) {
        const scene = module.encode(action);
        if (level < 3) return;
        const staged = registry.stage(scene);
        if (level === 4) view.apply(staged.records);
        staged.commit();
      }
      draw();
      return {name, run() {
        draw(mode);
        let at = 0;
        const begin = performance.now();
        for (let i = 0; i < FRAMES; i++) {
          const goal = target(i);
          if (level) module.advance(goal - at);
          at = goal;
          if (!level) draw(1000 + goal);
          else if (level > 1) draw(0);
        }
        const elapsed = performance.now() - begin;
        if (level !== 1 && module.display[1] !== 1600) throw Error(name + ' stopped early');
        return elapsed * 1000 / FRAMES;
      }};
    });
    const rows = [];
    for (let i = 0; i < warm + repeats; i++) {
      const row = {};
      for (let k = 0; k < levels.length; k++) {
        const level = levels[(i + k) % levels.length];
        row[level.name] = level.run();
      }
      if (i >= warm) rows.push(row);
    }
    return rows;
  }

  window.timing = {paced, batched, ready: ready.then(() => ({backend, canvas: [host.renderer().domElement.width, host.renderer().domElement.height]}))};
}

async function bundle(control, split) {
  const patched = {
    'scene-session.mjs': text => patch(text, `throw Error('Rejected scene control');\n      }\n`,
      `throw Error('Rejected scene control');\n      }\n      if (timing) timing.sim = performance.now()-timing.generation;\n`),
    'scene-host.mjs': text => patch(text, 'const cameraChanged = view.apply(staged.records);',
      `const applying = performance.now();
      const cameraChanged = view.apply(staged.records);
      if (timing) timing.staging = performance.now()-applying;`),
  };
  const contents = `import {mountScene, decode} from './scene-host.mjs';
import {createSceneView} from './scene-view.mjs';
import {encodeInput, SceneRegistry} from './scene-protocol.mjs';
import {openLibrary} from '../wasm64/host.mjs';
(${page})({mountScene, decode, createSceneView, encodeInput, SceneRegistry, openLibrary,
  openModule: ${openModule}, target: ${target}, FRAMES: ${FRAMES},
  SPLIT: ${JSON.stringify(split.toString('base64'))}, CONTROL: ${JSON.stringify(control.toString('base64'))}});`;
  const result = await build({
    stdin: {contents, resolveDir: web}, bundle: true, write: false, minify: true, target: 'es2022',
    define: {TESTING: 'true'},
    plugins: [{name: 'instrument', setup(b) {
      b.onLoad({filter: /scene-(session|host)\.mjs$/}, ({path}) => {
        const name = basename(path), contents = patched[name](readFileSync(path, 'utf8'));
        writeFileSync(resolve(out, name), contents);
        return {contents, loader: 'js'};
      });
    }}],
  });
  const html = resolve(out, 'index.html');
  writeFileSync(html, readFileSync(resolve(lab, 'index.html.in'), 'utf8').replace('/*bundle*/', () => result.outputFiles[0].text));
  return pathToFileURL(html).href;
}

const sorted = xs => [...xs].sort((a, b) => a - b);
const at = (xs, q) => sorted(xs)[Math.round(q * (xs.length - 1))];
const mean = xs => xs.reduce((a, b) => a + b, 0) / xs.length;
const us = n => n.toFixed(1).padStart(7);

function report(title, rows) {
  console.log('\n' + title);
  for (const [name, xs] of Object.entries(rows)) {
    console.log(' ', name.padEnd(26), 'mean', us(mean(xs)), ' median', us(at(xs, .5)), ' p10', us(at(xs, .1)), ' p95', us(at(xs, .95)));
  }
}

async function measure(browser, url, backend, mode, batched) {
  const context = await browser.newContext({viewport: {width: 1200, height: 800}, deviceScaleFactor: 1});
  try {
    const tab = await context.newPage(), problems = [];
    tab.on('pageerror', e => problems.push(e.message));
    await tab.goto(url + '?renderer=' + backend);
    const ready = await tab.evaluate(() => timing.ready);
    assert.equal(ready.backend, backend);
    const load = [loadavg()[0]];
    const {samples, updates, display} = await tab.evaluate(mode => timing.paced(mode), mode);
    const rows = batched && await tab.evaluate(mode => timing.batched(mode), mode);
    load.push(loadavg()[0]);
    assert.deepEqual([display[1], display[3]], [1600, modes[mode].pieces]);
    assert.equal(samples.reduce((n, s) => n + s.batches, 0), updates, 'a matrix upload was missed or repeated');
    assert.deepEqual(problems, []);
    const title = `${backend}, ${modes[mode].name}, load ${load.map(n => n.toFixed(1)).join(' to ')}`;
    if (rows) report(title + ': batched, us per frame', {
      'simulation': rows.map(r => r.sim),
      'encoding': rows.map(r => r.encode - r.sim),
      'JS validation': rows.map(r => r.decode - r.encode),
      'upload staging (CPU proxy)': rows.map(r => r.staging - r.decode),
      'split sim + encoding': rows.map(r => r.encode),
      'production sim + encoding': rows.map(r => r.control),
    });
    const field = f => samples.map(s => 1000 * f(s));
    report(title + ': paced, us per frame', {
      'simulation': field(s => s.sim),
      'encoding': field(s => s.input + s.generation - s.sim),
      'JS validation': field(s => s.validation),
      'upload staging (CPU proxy)': field(s => s.staging),
      'matrix upload calls': field(s => s.matrix),
      'render submit less uploads': field(s => s.submit - s.matrix - s.other),
      'whole frame CPU': field(s => s.cpu + s.submit),
      'frame interval': samples.slice(1).map((s, i) => 1000 * (s.now - samples[i].now)),
    });
    console.log('  matrix writes per frame', (updates / FRAMES).toFixed(2), ' other', mean(samples.map(s => s.others)).toFixed(2));
    return {...ready, chrome: browser.version(), mode, load, samples, rows};
  } finally { await context.close(); }
}

mkdirSync(out, {recursive: true});
const control = compile('control'), split = compile('split', text => text + advance);
const bytes = compare(control, split);
const url = await bundle(control, split);
const browser = await openChrome(), runs = [];
try {
  for (const backend of backends) {
    // The batched stages never touch a renderer, so one backend measures them.
    for (const mode of Object.keys(modes).map(Number)) runs.push(await measure(browser, url, backend, mode, backend === backends[0]));
  }
  const file = resolve(out, `run-${Date.now()}.json`);
  writeFileSync(file, JSON.stringify({cpu: cpus()[0].model, bytes, runs}));
  console.log('\nChrome', runs[0].chrome, 'on', cpus()[0].model, 'canvas', runs[0].canvas.join('x'));
  for (const [mode, n] of Object.entries(bytes)) console.log('scene bytes per frame,', modes[mode].name, Math.round(n / FRAMES));
  console.log(file);
} catch (error) {
  console.error(error);
  process.exitCode = 1;
} finally {
  // Chrome's crash handler holds its output pipes after Chrome has gone, and
  // close() waits 30 seconds for them. Wait for Chrome itself, then exit.
  const gone = new Promise(resolve => browser.once('disconnected', resolve));
  browser.close();
  await gone;
  process.exit();
}
