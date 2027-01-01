// Is it worth keeping Three.js's filtered environments for maps that come
// back? README.md explains the measurement and its result. From the repository root:
//
//   npm --prefix examples/web-graphics ci
//   npm --prefix examples/web-graphics run spline-flight
//   node bench/scene/reuse/bench.mjs [--smoke] [--materials] [--pages N] [-o FILE.json] [webgpu] [webgl2]
//   node bench/scene/reuse/bench.mjs --report FILE.json
//
// It fails if a picture, a count or the memory is wrong, never because a frame
// is slow. CHROME_BIN or CHROME_CHANNEL chooses a browser.
import assert from 'node:assert/strict';
import {install} from '../environment/page.mjs';
import {createHash} from 'node:crypto';
import {mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {createRequire} from 'node:module';
import {arch, cpus, loadavg, platform, release, tmpdir} from 'node:os';
import {join} from 'node:path';
import {fileURLToPath, pathToFileURL} from 'node:url';
import {parseArgs} from 'node:util';
import {openChrome} from '../../../examples/web-graphics/test/launch.mjs';
import {installChecks, trackTextures} from './page.mjs';

const root = new URL('../../../', import.meta.url), host = new URL('examples/web-graphics/', root);
const {values: args, positionals} = parseArgs({allowPositionals: true, options: {
  materials: {type: 'boolean'}, smoke: {type: 'boolean'}, pages: {type: 'string', default: '2'}, out: {type: 'string', short: 'o'}, report: {type: 'string'}}});
const backends = positionals.length ? positionals : ['webgpu', 'webgl2'];
for (const name of backends) assert.ok(['webgpu', 'webgl2'].includes(name), name);
const pages = Number(args.pages);
assert.ok(Number.isInteger(pages) && pages > 0, '--pages');

const MODES = ['off', 'object', args.materials ? 'material' : 'node'], CAPACITY = 3;
const KINDS = ['camera', 'finish', 'palette'];
const ORDERS = [[0, 1, 2], [1, 2, 0], [2, 0, 1], [0, 2, 1], [2, 1, 0], [1, 0, 2]];
let scratch;

// The host's test page, with view.mjs in the place of scene-view.mjs.
async function buildPage() {
  const {build} = createRequire(new URL('package.json', host))('esbuild');
  const own = fileURLToPath(new URL('view.mjs', import.meta.url));
  const wasm = readFileSync(new URL('dist/web-graphics/spline-flight/scene.wasm', root));
  const result = await build({
    absWorkingDir: fileURLToPath(host), entryPoints: ['stage.mjs'], bundle: true, write: false, minify: true,
    target: 'es2022', format: 'iife', nodePaths: [fileURLToPath(new URL('node_modules', host))],
    define: {SCENE_TARGET: '"wasm32"', SCENE_BYTES: JSON.stringify(wasm.toString('base64')), SCENE_MODELS: '[]', TESTING: 'true'},
    plugins: [{name: 'reuse', setup(b) {
      b.onResolve({filter: /scene-view\.mjs$/}, r => r.importer === own ? undefined : {path: own});
      // Only the benchmark bundle can select the material constructor.
      if (args.materials) b.onLoad({filter: /scene-view\.mjs$/}, ({path}) => {
        const source = readFileSync(path, 'utf8');
        const signature = 'createSceneView(assets = new Map())';
        const ctor = 'new T.MeshStandardMaterial()';
        assert.ok(source.includes(signature) && source.includes(ctor), 'scene material construction changed');
        return {contents: source.replace(signature, 'createSceneView(assets = new Map(), Standard = T.MeshStandardMaterial)')
          .replace(ctor, 'new Standard()'), loader: 'js'};
      });
    }}],
  });
  const text = {SCENE_TITLE: 'Spline Flight', SCENE_GUIDE: '', '/*BUNDLE*/': result.outputFiles[0].text};
  const page = readFileSync(new URL('stage.html.in', host), 'utf8').replace(/SCENE_TITLE|SCENE_GUIDE|\/\*BUNDLE\*\//g, key => text[key]);
  const path = join(scratch, 'scene.html');
  writeFileSync(path, page);
  return {url: pathToFileURL(path), wasm: createHash('sha256').update(wasm).digest('hex')};
}

async function open(url, backend, mode, work) {
  const browser = await openChrome();
  try {
    const page = await browser.newPage({viewport: {width: 1440, height: 900}, deviceScaleFactor: 1, reducedMotion: 'reduce', offline: true});
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));
    page.on('console', m => { if (m.type() === 'error') errors.push(m.text()); });
    await page.addInitScript(trackTextures);
    const at = new URL(url);
    at.search = `?benchmark&renderer=${backend}&reuse=${mode}`;
    await page.goto(at.href);
    await page.waitForFunction(() => window.host?.stats.frameCount || document.querySelector('#error').textContent);
    const result = await work(page);
    assert.deepEqual(errors, []);
    assert.equal(await page.textContent('#error'), '');
    assert.equal(await page.textContent('#status'), `● ${backend.toUpperCase()}  /  wasm32`);
    assert.equal(await page.evaluate(() => window.unknownTextures), undefined, 'textures were made in an uncounted way');
    return {chrome: browser.version(), ...result};
  } finally { await browser.close(); }
}

// ---- pictures, lifetime and disposal ----

const NEW = 10; // maps the scene has never sent
async function look(url, backend, mode) {
  return open(url, backend, mode, async page => {
    await page.evaluate(installChecks);
    const start = await page.evaluate(() => textures());
    const point = await page.evaluate(() => checks.point());
    assert.ok(point, 'nothing to click');
    for (let i = 1; i <= 6; i++) {
      await page.evaluate(name => checks.expect(name), `palette ${i}`);
      await page.mouse.click(...point);
      await page.waitForFunction(name => checks.pictures[name], `palette ${i}`);
    }
    const end = await page.evaluate(async NEW => {
      for (let i = 0; i < 6; i++) await checks.map(`map ${i}`, i);
      for (let i = 0; i < NEW; i++) await checks.map(`new ${i}`, i % 3, 1.5 + i / 10);
      await checks.map('evicted', 0);
      await checks.map('texel', 0, 1, 3000); // one number of 6,144 differs
      await checks.map('whole', 0);
      const counts = host.view.reuse?.();
      await checks.hidden();
      await checks.lose();
      await checks.draw('recovered');
      for (let i = 0; i < 3; i++) await checks.map(`after loss ${i}`, i);
      await checks.remove('removed');
      await checks.map('again', 0);
      await checks.remove('removed again');
      const {pictures} = checks;
      return {pictures, counts, disposed: await checks.dispose()};
    }, NEW);
    return {start, ...end};
  });
}

function difference(a, b) { // of color channels, out of 255
  a = Buffer.from(a, 'base64'); b = Buffer.from(b, 'base64');
  assert.equal(a.length, b.length);
  let sum = 0, most = 0, changed = 0;
  for (let i = 0; i < a.length; i++) if (i % 4 !== 3) {
    const d = Math.abs(a[i] - b[i]);
    if (d) changed++;
    sum += d;
    if (d > most) most = d;
  }
  return {mean: sum / (a.length * 3 / 4), most, changed};
}

// Small WebGPU differences reached 30 RGB values by at most two levels.
// The one-texel control must still exceed this same bound.
const matches = ({most, changed}) => most <= 2 && changed <= 32;

// What each picture must show. The ordinary host is the reference.
function checkLook(shot, off, mode) {
  const names = Object.keys(off.pictures), apart = (a, b) => difference(shot.pictures[a].pixels, shot.pictures[b].pixels);
  const rows = Object.fromEntries(names.map(name => {
    const {pixels, held, ...row} = shot.pictures[name];
    return [name, {...row, held: held?.held, ...difference(off.pictures[name].pixels, pixels)}];
  }));
  const wrong = names.filter(n => !matches(rows[n]));
  if (mode === 'unmarked') return {rows, wrong}; // shown to fail, on purpose
  assert.deepEqual(wrong, [], `${mode}: pictures differ from the ordinary ones`);
  // The pictures themselves must tell one map from another, or the line above proves nothing.
  for (const [a, b] of [['palette 1', 'palette 2'], ['palette 2', 'palette 3'], ['map 0', 'map 1'], ['map 1', 'map 2'], ['new 0', 'map 0'], ['new 0', 'new 3'], ['removed', 'again']]) {
    assert.ok(apart(a, b).mean > 1, `${mode}: ${a} looks like ${b}`);
  }
  for (const [a, b] of [['palette 1', 'palette 4'], ['map 0', 'map 3'], ['map 0', 'evicted'], ['map 0', 'whole'], ['whole', 'recovered'], ['map 2', 'after loss 2'], ['map 0', 'again'], ['shown', 'map 1'], ['shown', 'still 0'], ['shown', 'still 1']]) {
    assert.ok(matches(apart(a, b)), `${mode}: ${a} came back changed as ${b}`);
  }
  assert.ok(!matches(apart('texel', 'whole')), 'one texel makes no difference');
  // Filtering shows as 42 more draws. After a loss the pool has sources but no cubes.
  const plain = rows.removed.draws, reused = names.filter(n => rows[n].draws === plain);
  const back = ['palette 3', 'palette 4', 'palette 5', 'palette 6', ...[0, 1, 2, 3, 4, 5].map(i => `map ${i}`), 'whole', 'after loss 0'];
  assert.deepEqual(reused.toSorted(), ['recovered', 'removed', 'removed again', 'shown', 'still 0', 'still 1', ...mode === 'off' ? [] : back].toSorted());
  for (const n of names) assert.ok(reused.includes(n) || rows[n].draws === plain + 42, `${mode}: ${n} drew ${rows[n].draws} times`);
  // Bounded: each map held beyond the first costs one source and one cube, whatever has been shown.
  const base = off.pictures.removed.textures.bytes, unit = off.start.bytes - base;
  const most = Math.max(...names.map(n => rows[n].textures.bytes));
  assert.equal(most, base + unit * (mode === 'off' ? 1 : CAPACITY));
  assert.equal(rows['new 9'].textures.bytes, most);
  for (const n of ['removed', 'removed again']) assert.equal(rows[n].textures.bytes, base, `${mode}: ${n} left something`);
  assert.deepEqual(shot.disposed, {count: 0, bytes: 0});
  return {rows, wrong, unit, most};
}

// ---- time ----

function planFor(backend) {
  // Each palette comes once before anything is counted.
  const plan = Array.from({length: CAPACITY}, () => ({kind: 'palette', timer: false, group: -1}));
  for (let round = 0; round < 2; round++) ORDERS.forEach((order, i) => {
    for (const k of order) plan.push({kind: KINDS[k], timer: backend === 'webgpu' && round % 2 === 1, group: round * ORDERS.length + i});
  });
  return plan;
}

async function time(url, backend, mode) {
  const plan = planFor(backend);
  const result = await open(url, backend, mode, async page => {
    await page.evaluate(install);
    const flight = await page.evaluate(plan => bench.fly(plan), plan);
    return {...await page.evaluate(() => ({...bench.state(), counts: host.view.reuse?.(), three: host.renderer().info.memory.total})), ...flight};
  });
  const plain = result.samples.find(s => s.kind === 'camera').draws;
  assert.equal(result.missed, 0, 'a frame was not drawn');
  assert.equal(result.samples.length, plan.length);
  result.samples.forEach((s, i) => {
    // The first map of the scene is the first palette, so the third change finds it.
    const filters = s.kind === 'palette' && (mode === 'off' || i < CAPACITY - 1);
    assert.equal(s.draws > plain, filters, `${mode}: frame ${i} (${s.kind}) drew ${s.draws} times`);
  });
  return {backend, mode, load: loadavg()[0], ...result};
}

// ---- the report ----

function median(values) {
  const a = [...values].sort((x, y) => x - y), m = a.length >> 1;
  return a.length % 2 ? a[m] : (a[m - 1] + a[m]) / 2;
}
const cell = v => v.length ? `${median(v).toFixed(1)} (${Math.min(...v).toFixed(1)} to ${Math.max(...v).toFixed(1)})` : '';
const ROWS = {apply: 'Main thread: update the view', render: 'Main thread: `renderer.render`', host: 'Main thread: whole host frame', gpu: 'GPU timer',
  done: 'frame start to GPU done', next: 'the same, next frame'};
// A withheld map still moves Kern to its next palette, so some changes bring
// back the very map that is shown. Those exchange nothing and do not count.
function exchanges(samples) {
  let palette = 0, shown = 0;
  return samples.filter(({kind}) => {
    if (kind === 'camera') return true;
    palette = (palette + 1) % CAPACITY;
    if (kind === 'finish') return true;
    const changed = shown !== palette;
    shown = palette;
    return changed;
  });
}
function table(backend, runs) {
  const material = runs.some(r => r.mode === 'material');
  const modes = ['off', 'object', material ? 'material' : 'node'];
  const of = (mode, kind, key) => runs.filter(r => r.backend === backend && r.mode === mode)
    .flatMap(r => exchanges(r.samples)).filter(s => s.group >= 0).filter(s => s.kind === kind && s[key] !== undefined).map(s => s[key]);
  const lines = [`\n${backend}, ms: median (least to most)`,
    `| | Ordinary | Another object | ${material ? 'Material envNode' : 'Behind one node'} | Map withheld |`, '| --- | ---: | ---: | ---: | ---: |'];
  for (const [key, name] of Object.entries(ROWS)) {
    if (!of('off', 'palette', key).length) continue;
    lines.push(`| ${name} | ${[...modes.map(m => of(m, 'palette', key)), of('off', 'finish', key)].map(cell).join(' | ')} |`);
  }
  lines.push(`Changes: ${modes.map(m => `${m} ${of(m, 'palette', 'host').length}`).join(', ')}`);
  for (const m of modes) {
    const firsts = runs.filter(r => r.backend === backend && r.mode === m).flatMap(r => r.samples.slice(0, CAPACITY - 1));
    lines.push(`First time of the other palettes, ${m}: main thread ${cell(firsts.map(s => s.host))}, GPU done ${cell(firsts.map(s => s.done))}`);
  }
  return lines.join('\n');
}

if (args.report) { // print the tables of saved samples again
  const {times} = JSON.parse(readFileSync(args.report));
  for (const backend of new Set(times.map(r => r.backend))) console.log(table(backend, times));
  process.exit();
}

const results = {looks: [], times: []};
scratch = mkdtempSync(join(tmpdir(), 'kern-reuse-'));
try {
  const {url, wasm} = await buildPage();
  // Pictures do not depend on time, so these pages run at once.
  for (const backend of backends) {
    const modes = [...MODES, 'unmarked'], shots = await Promise.all(modes.map(mode => look(url, backend, mode)));
    shots.forEach((shot, i) => {
      const mode = modes[i], {rows, wrong, unit, most} = checkLook(shot, shots[0], mode);
      results.looks.push({backend, mode, start: shot.start, disposed: shot.disposed, counts: shot.counts, pictures: rows});
      const mib = x => (x / 2**20).toFixed(2) + ' MiB';
      console.log(mode === 'unmarked' ? `${backend} unmarked: ${wrong.length} of ${Object.keys(rows).length} pictures are wrong: ${wrong.join(', ')}`
        : `${backend} ${mode}: all pictures within tolerance; textures ${mib(shot.start.bytes)} at the start, ${mib(most)} at most (${mib(unit)} for each map), none after disposal`);
    });
  }
  if (!args.smoke) {
    for (let i = 0; i < pages; i++) for (const backend of backends) {
      for (const mode of i % 2 ? MODES.toReversed() : MODES) results.times.push(await time(url, backend, mode));
    }
    for (const backend of backends) console.log(table(backend, results.times));
  }
  if (args.out) {
    const three = JSON.parse(readFileSync(new URL('node_modules/three/package.json', host))).version;
    const round = (_, value) => typeof value === 'number' ? Math.round(value * 1000) / 1000 : value;
    const text = JSON.stringify({machine: {cpu: cpus()[0].model, cores: cpus().length, system: `${platform()} ${arch()} ${release()}`}, three, wasm, ...results}, round);
    writeFileSync(args.out, text.replaceAll('{"kind"', '\n{"kind"').replaceAll('{"backend"', '\n{"backend"') + '\n');
  }
} finally { rmSync(scratch, {recursive: true}); }
