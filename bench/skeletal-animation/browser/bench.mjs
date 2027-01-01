// Run from the repository root after building the wildlife scene (README.md).
import assert from 'node:assert/strict';
import {createHash} from 'node:crypto';
import {readFileSync, writeFileSync} from 'node:fs';
import {arch, cpus, platform, release} from 'node:os';
import {parseArgs} from 'node:util';
import {openChrome} from '../../../examples/web-graphics/test/launch.mjs';

const built = new URL('../../../dist/web-graphics/wildlife/scene-test.html', import.meta.url);
const {values, positionals} = parseArgs({allowPositionals: true, options: {
  smoke: {type: 'boolean'}, out: {type: 'string', short: 'o'},
}});
const modes = ['auto', 'webgpu', 'webgl2'];
const order = positionals.length ? positionals : modes;
for (const mode of order) assert.ok(modes.includes(mode), mode);
const plan = values.smoke ? {idle: 12, warm: 10, count: 20} : {idle: 60, warm: 120, count: 1000};
const viewport = {width: 1280, height: 720};

// This runs on about:blank and again alongside the viewer's own rAF loop.
// Keep both ends of each interval, including the first host frame number.
async function observe({warm, count, idle = false}) {
  const next = () => new Promise(resolve => requestAnimationFrame(resolve));
  for (let i = 0; i < warm; i++) await next();
  const stamps = [], frames = [];
  let updates;
  for (let i = 0; i <= count; i++) {
    stamps.push(await next());
    if (document.hidden) throw Error('hidden page');
    if (!idle) {
      const {frameCount, stopped, lastBytes, geometryUpdates} = host.stats;
      if (stopped || lastBytes <= 16) throw Error('scene stopped or empty update');
      if (i && geometryUpdates - updates < 5) throw Error('missing deer geometry updates');
      updates = geometryUpdates;
      frames.push(frameCount);
    }
  }
  return {stamps, frames};
}

// Read back the picture outside the timed region, just after the host draws.
async function picture() {
  await new Promise(resolve => requestAnimationFrame(resolve));
  const c = Object.assign(document.createElement('canvas'), {width: 160, height: 90}).getContext('2d');
  c.drawImage(host.renderer().domElement, 0, 0, 160, 90);
  return Array.from(new Uint32Array(c.getImageData(0, 0, 160, 90).data.buffer));
}

function state() {
  const renderer = host.renderer(), context = renderer.getContext();
  const {width, height} = renderer.domElement;
  let device, fallback, backend;
  if (context instanceof WebGL2RenderingContext) {
    backend = 'webgl2';
    const ext = context.getExtension('WEBGL_debug_renderer_info');
    device = ext && context.getParameter(ext.UNMASKED_RENDERER_WEBGL);
  } else if (context instanceof GPUCanvasContext) {
    backend = 'webgpu';
    const info = renderer.backend.device.adapterInfo;
    device = [info.vendor, info.architecture, info.description].filter(Boolean).join(' ');
    fallback = info.isFallbackAdapter;
  }
  const status = document.querySelector('#status');
  const parts = [30,31,32,33,34].map(id => host.view.get(id)?.geometry.attributes.position.count);
  return {backend, device, fallback, header: status.textContent.trim(), reason: status.title,
    canvas: {width, height}, parts, terrain: host.view.get(1161)?.count,
    error: document.querySelector('#error').textContent, reported: host.stats.backend};
}

function gaps(times) {
  return times.slice(1).map((end, i) => {
    assert.ok(end > times[i], 'non-increasing rAF timestamps');
    return end - times[i];
  });
}

function summarize({stamps, frames}, idle) {
  const sorted = gaps(stamps).sort((a,b) => a-b);
  const median = a => (a[a.length/2-1] + a[a.length/2])/2; // even sample counts
  const refresh = median(gaps(idle).sort((a,b) => a-b));
  const advanced = frames.at(-1) - frames[0];
  const missed = frames.slice(1).filter((n,i) => n !== frames[i]+1).length;
  assert.equal(missed, 0, 'expected one host render per rAF interval');
  const elapsed = stamps.at(-1) - stamps[0];
  return {idleHz: 1000/refresh, advanced, missed, fps: advanced*1000/elapsed,
    medianMs: median(sorted),
    p95Ms: sorted[Math.ceil(.95*sorted.length)-1], maxMs: sorted.at(-1),
    late: sorted.filter(ms => ms > 1.5*refresh).length,
    estimatedDrops: sorted.reduce((n, ms) => n + Math.max(0, Math.round(ms/refresh)-1), 0)};
}

async function run(mode) {
  const browser = await openChrome();
  try {
    const page = await browser.newPage({viewport, deviceScaleFactor: 1, offline: true, reducedMotion: 'no-preference'});
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));
    page.on('console', m => { if (m.type() === 'error') errors.push(m.text()); });
    const {stamps: idle} = await page.evaluate(observe, {idle: true, warm: 5, count: plan.idle});
    const url = new URL(built);
    url.searchParams.set('renderer', mode);
    await page.goto(url.href);
    await page.addStyleTag({content: '#stage {position:fixed; inset:0}'});
    await page.waitForFunction(() => (window.host?.stats.frameCount && host.renderer().domElement.width === innerWidth) || document.querySelector('#error').textContent);
    assert.equal(await page.locator('#error').textContent(), '');
    const first = await page.evaluate(picture);
    const before = await page.evaluate(state);
    assert.ok(modes.slice(1).includes(before.backend));
    if (mode !== 'auto') assert.equal(before.backend, mode);
    assert.equal(before.reported, before.backend);
    assert.equal(before.header, `● ${before.backend.toUpperCase()}  /  wasm32`);
    assert.deepEqual(before.canvas, viewport);
    assert.ok(before.parts.every(n => n > 0) && before.terrain > 0, 'missing deer parts or clearing');
    const samples = await page.evaluate(observe, {warm: plan.warm, count: plan.count});
    const last = await page.evaluate(picture);
    assert.deepEqual(await page.evaluate(state), before);
    assert.deepEqual(errors, []);
    const changed = last.filter((pixel,i) => pixel !== first[i]).length;
    assert.ok(new Set(first).size > 100 && new Set(last).size > 100 && changed > 10, 'blank or static picture');
    const software = before.fallback || /swiftshader|llvmpipe|software|basic render|lavapipe/i.test(before.device);
    const deviceClass = software ? 'software/fallback' : before.device ? 'no software marker' : 'unknown';
    const summary = summarize(samples, idle);
    console.log(mode, before.backend, before.device, deviceClass, summary);
    return {mode, chrome: browser.version(), ...before, deviceClass, changed, summary, idle, ...samples};
  } finally { await browser.close(); }
}

const hash = url => createHash('sha256').update(readFileSync(url)).digest('hex');
const report = {system: [platform(), release(), arch(), cpus()[0].model], viewport, plan,
  page: hash(built), wasm: hash(new URL('scene.wasm', built)), runs: []};
for (const mode of order) {
  try { report.runs.push(await run(mode)); }
  catch (error) {
    console.error(mode, error);
    report.runs.push({mode, failure: error.message});
    process.exitCode = 1;
  }
}
if (values.out) writeFileSync(values.out, JSON.stringify(report, null, 2)+'\n');
