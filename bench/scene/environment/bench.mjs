// What an HDR map costs Spline Flight when the palette changes, in offline
// desktop Chrome. README.md explains the measurement. From the repository root:
//
//   npm --prefix examples/web-graphics ci
//   npm --prefix examples/web-graphics run spline-flight
//   node bench/scene/environment/bench.mjs [--smoke] [--pages N] [-o FILE.json] [webgpu] [webgl2]
//
// It fails if a frame is missing or wrong, never because one is slow.
// CHROME_BIN or CHROME_CHANNEL chooses a browser.
import assert from 'node:assert/strict';
import {createHash} from 'node:crypto';
import {readFileSync, writeFileSync} from 'node:fs';
import {arch, cpus, loadavg, platform, release} from 'node:os';
import {parseArgs} from 'node:util';
import {openChrome} from '../../../examples/web-graphics/test/launch.mjs';
import {install} from './page.mjs';

const root = new URL('../../../', import.meta.url);
const built = new URL('dist/web-graphics/spline-flight/scene-test.html', root);
const {values: args, positionals} = parseArgs({allowPositionals: true, options: {
  smoke: {type: 'boolean'}, pages: {type: 'string', default: '2'}, out: {type: 'string', short: 'o'}}});
const backends = positionals.length ? positionals : ['webgpu', 'webgl2'];
for (const name of backends) assert.ok(['webgpu', 'webgl2'].includes(name), name);
const pages = args.smoke ? 1 : Number(args.pages);
assert.ok(Number.isInteger(pages) && pages > 0, '--pages');

const KINDS = ['camera', 'finish', 'palette'];
const ORDERS = [[0, 1, 2], [1, 2, 0], [2, 0, 1], [0, 2, 1], [2, 1, 0], [1, 0, 2]];
// Every kind comes equally often in every place. A GPU timer may change what it
// times, so a frame has a timer or a wait for its end, not both. WebGL's timer
// counts this work more than once (see README.md), so it is not used.
function planFor(backend) {
  const plan = [{kind: 'palette', timer: false, group: -1}]; // the page's first change
  const rounds = args.smoke ? 2 : 4;
  for (let round = 0; round < rounds; round++) ORDERS.forEach((order, i) => {
    for (const k of order) plan.push({kind: KINDS[k], timer: backend === 'webgpu' && round % 2 === 1, group: round * ORDERS.length + i});
  });
  return plan;
}

async function run(backend) {
  const browser = await openChrome();
  try {
    const page = await browser.newPage({viewport: {width: 1440, height: 900}, deviceScaleFactor: 1, reducedMotion: 'reduce', offline: true});
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));
    page.on('console', m => { if (m.type() === 'error') errors.push(m.text()); });
    const url = new URL(built);
    url.search = `?benchmark&renderer=${backend}`; // benchmark makes every frame 1/60 s of flight
    await page.goto(url.href);
    await page.waitForFunction(() => window.host?.stats.frameCount || document.querySelector('#error').textContent);
    await page.evaluate(install);
    const before = await page.evaluate(() => bench.state()), plan = planFor(backend);
    const flight = await page.evaluate(plan => bench.fly(plan), plan);
    const pictures = await page.evaluate(() => bench.pictures());
    const pick = await page.evaluate(() => bench.pick());
    const after = await page.evaluate(() => bench.state());
    const result = {...before, chrome: browser.version(), load: loadavg()[0], ...flight, pictures, pick};
    check(result, after, backend, plan, errors);
    return result;
  } finally { await browser.close(); }
}

function check(result, after, backend, plan, errors) {
  assert.deepEqual(errors, []);
  assert.equal(result.error, '');
  assert.equal(result.backend, backend);
  assert.equal(result.header, `● ${backend.toUpperCase()}  /  wasm32`);
  assert.equal(result.visible, 'visible');
  const {backend: _, ...same} = after;
  // No lost renderer, no geometry sent again, nothing left behind on the GPU.
  for (const key in same) assert.deepEqual(after[key], result[key], `${key} changed`);
  assert.equal(result.missed, 0, 'a frame was not drawn');
  assert.equal(result.samples.length, plan.length);
  const plain = result.samples.find(s => s.kind === 'camera').draws;
  for (const s of result.samples) {
    assert.equal(s.maps, s.kind === 'camera' ? 0 : 1, `maps sent in a ${s.kind} frame`);
    if (s.kind === 'palette') assert.ok(s.draws > plain, 'a new map was not filtered in its frame');
    else assert.equal(s.draws, plain, `a ${s.kind} frame filtered a map`);
    for (const key of s.timer ? ['gpu', 'gap'] : ['done', 'next', 'gap']) assert.ok(s[key] > 0, `${key}: ${s[key]}`);
  }
  const {same_frame, cycle, changes, without_map} = result.pictures;
  assert.ok(same_frame < .05, `the changed frame differs from the one after it by ${same_frame}`);
  assert.ok(cycle < .05, `a palette comes back changed by ${cycle}`);
  for (const change of changes) assert.ok(change > 1, `a palette changes the picture by only ${change}`);
  assert.ok(without_map > 1, `the map adds only ${without_map}`);
}

// ---- the tables ----

const sorted = values => [...values].sort((a, b) => a - b);
function median(values) {
  const a = sorted(values), m = a.length >> 1;
  return a.length % 2 ? a[m] : (a[m - 1] + a[m]) / 2;
}
const ms = x => x.toFixed(1);
const cell = values => `${ms(median(values))} (${ms(Math.min(...values))} to ${ms(Math.max(...values))})`;
const ROWS = {generation: 'Main thread: Kern', validation: 'Main thread: validate the records', apply: 'Main thread: update the view', render: 'Main thread: `renderer.render`',
  host: 'Main thread: whole host frame', gpu: 'GPU timer', done: 'frame start to GPU done', next: 'the same, next frame', gap: 'frame start to next frame start'};

function table(backend, results) {
  const runs = results.filter(r => r.backend === backend);
  // The first change of each page stands apart.
  const samples = runs.flatMap((r, page) => r.samples.slice(1).map(s => ({...s, page})));
  const of = (kind, key) => samples.filter(s => s.kind === kind && s[key] !== undefined).map(s => s[key]);
  // The map alone: each change with its map less the one without it nearby.
  const pairs = key => samples.filter(s => s.kind === 'palette' && s[key] !== undefined).map(s =>
    s[key] - samples.find(o => o.kind === 'finish' && o.page === s.page && o.group === s.group)[key]);
  const lines = [`\n${backend}, ms: median (least to most)`, '| | Camera only | Palette, map withheld | Palette | Map alone |', '| --- | ---: | ---: | ---: | ---: |'];
  for (const [key, name] of Object.entries(ROWS)) {
    if (of('palette', key).length) lines.push(`| ${name} | ${KINDS.map(k => cell(of(k, key))).join(' | ')} | ${cell(pairs(key))} |`);
  }
  const changes = samples.filter(s => s.kind === 'palette' && !s.timer), camera = samples.filter(s => s.kind === 'camera' && !s.timer);
  const late = list => `${list.filter(s => s.done > s.gap).length} of ${list.length}`;
  lines.push(`GPU completion reported after the next frame starts: camera ${late(camera)}, palette ${late(changes)}`);
  const firsts = runs.map(r => r.samples[0]);
  lines.push(`first change of each page: main thread ${firsts.map(s => ms(s.host)).join(', ')}; GPU done ${firsts.map(s => ms(s.done)).join(', ')}`);
  lines.push(`host's own pick, in the click: first ${runs.map(r => ms(r.pick[0])).join(', ')}; later ${cell(runs.flatMap(r => r.pick.slice(1)))}`);
  return lines.join('\n');
}

const results = [];
for (let i = 0; i < pages; i++) { // one at a time, and no backend always first
  for (const backend of i % 2 ? backends.toReversed() : backends) {
    const result = await run(backend);
    results.push(result);
    console.log(`${backend}: ${result.frames} frames, all drawn; pictures ${JSON.stringify(result.pictures)}; load ${ms(result.load)}`);
  }
}
if (!args.smoke) for (const backend of new Set(backends)) console.log(table(backend, results));
if (args.out) {
  const sha256 = url => createHash('sha256').update(readFileSync(url)).digest('hex');
  const three = JSON.parse(readFileSync(new URL('examples/web-graphics/node_modules/three/package.json', root))).version;
  // The page's clock has steps of 0.1 ms, and the GPU timer's numbers are long.
  const round = (_, value) => typeof value === 'number' ? Math.round(value * 1000) / 1000 : value;
  const text = JSON.stringify({machine: {cpu: cpus()[0].model, cores: cpus().length, system: `${platform()} ${arch()} ${release()}`}, three,
    wasm: sha256(new URL('scene.wasm', built)), page: sha256(built), results}, round);
  writeFileSync(args.out, text.replaceAll('{"kind"', '\n{"kind"') + '\n');
}
