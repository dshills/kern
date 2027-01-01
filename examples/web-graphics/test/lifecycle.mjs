// Instrument a real, unminified host in a fresh browser realm per backend.
// Serve the test bundle in memory so concurrent release builds stay untouched.
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {fileURLToPath} from 'node:url';
import {build} from 'esbuild';
import {openBrowser} from './launch.mjs';

const bytes = readFileSync(new URL('../../../dist/web-graphics/box.wasm', import.meta.url));
const bundle = await build({
  stdin: {
    resolveDir: fileURLToPath(new URL('../', import.meta.url)),
    contents: `export {mountScene, decode} from './scene-host.mjs';
      export {WebGPURenderer} from 'three/webgpu';`,
  },
  bundle: true, write: false, format: 'iife', globalName: 'fixture', define: {TESTING: 'true'},
});

async function exercise({mode, data}) {
  const {WebGPURenderer, mountScene, decode} = window.fixture;
  const stage = document.querySelector('main');
  const wasm = decode(data);
  const check = (ok, message) => { if (!ok) throw Error(mode + ': ' + message); };
  const schedule = requestAnimationFrame.bind(window);
  const cancel = cancelAnimationFrame.bind(window);
  const tick = () => new Promise(resolve => schedule(resolve));
  async function until(ready, label) {
    const deadline = performance.now() + 10000;
    while (!ready()) {
      check(performance.now() < deadline, 'timeout waiting for ' + label);
      await tick();
    }
  }

  // Three schedules its own frame counter during render(). Track it separately
  // from the application loop and use the native RAF for the test driver.
  const app = new Map(), internal = new Map();
  let queue = app, submissions = 0;
  const prototype = WebGPURenderer.prototype;
  const render = prototype.render;
  prototype.render = function(...args) {
    queue = internal;
    submissions++;
    try { return render.apply(this, args); }
    finally { queue = app; }
  };
  window.requestAnimationFrame = callback => {
    const owner = queue;
    const id = schedule(now => {
      owner.delete(id);
      queue = owner;
      try { callback(now); } finally { queue = app; }
    });
    owner.set(id, callback);
    check(app.size <= 1, 'duplicate application RAF');
    return id;
  };
  window.cancelAnimationFrame = id => {
    app.delete(id);
    internal.delete(id);
    cancel(id);
  };

  const handlers = new Set(), observers = new Set();
  const {addEventListener: add, removeEventListener: remove} = EventTarget.prototype;
  function forget(target, type, callback) {
    for (const h of handlers) {
      if (h.target === target && h.type === type && h.callback === callback) handlers.delete(h);
    }
  }
  EventTarget.prototype.addEventListener = function(type, callback, options) {
    if (this instanceof HTMLCanvasElement || this === window && type === 'resize' ||
        this === document && /^(pointer|key|visibilitychange)/.test(type)) {
      forget(this, type, callback);
      handlers.add({target: this, type, callback});
      if (options?.signal) add.call(options.signal, 'abort', () => forget(this, type, callback), {once:true});
    }
    return add.call(this, type, callback, options);
  };
  EventTarget.prototype.removeEventListener = function(type, callback, options) {
    forget(this, type, callback);
    return remove.call(this, type, callback, options);
  };
  window.ResizeObserver = class extends ResizeObserver {
    observe(el) { observers.add(this); super.observe(el); }
    disconnect() { observers.delete(this); super.disconnect(); }
  };

  const devices = new Set(), resources = new Set();
  const init = prototype.init, dispose = prototype.dispose;
  let inject, attempts = 0;
  prototype.init = async function(...args) {
    // Three also calls init() during disposal.
    if (devices.has(this)) return init.apply(this, args);
    devices.add(this);
    attempts++;
    const hook = inject;
    inject = undefined;
    const result = await init.apply(this, args);
    if (hook) await hook(this);
    return result;
  };
  prototype.dispose = async function() {
    try { await dispose.call(this); } finally { devices.delete(this); }
  };
  let host, statuses, errors, updates;
  function start(selection = mode) {
    statuses = [];
    errors = [];
    updates = 0;
    host = mountScene(stage, wasm, {mode: selection,
      onStatus: value => statuses.push(value.backend),
      onError: e => errors.push(e),
    });
    const apply = host.view.apply;
    host.view.apply = records => { updates++; return apply(records); };
  }
  async function ready(backend = mode) {
    await until(() => host.stats.frameCount || errors.length, 'first frame');
    check(!errors.length && host.stats.backend === backend, 'startup ' + errors);
    check(host.view.pick(0, 0).id === 3 && host.stats.liveObjects === 6, 'starter IDs');
    for (const resource of [host.view.get(1), host.view.get(2)]) {
      resources.add(resource);
      resource.addEventListener('dispose', () => resources.delete(resource));
    }
    check(handlers.size >= 8 && observers.size === 1 && devices.size === 1, 'missing listeners/device');
    check(app.size === 1 && internal.size === 1, 'expected one app and one renderer RAF');
  }
  async function clean() {
    host.dispose();
    host.dispose();
    check(host.stats.stopped && !host.stats.liveObjects && !stage.childElementCount, 'live objects or canvas');
    check(!resources.size, 'undisposed geometry/material');
    const before = [updates, statuses.length, errors.length].join();
    window.dispatchEvent(new Event('resize'));
    document.dispatchEvent(new Event('visibilitychange'));
    await tick();
    check(!devices.size && !observers.size && !handlers.size && !app.size && !internal.size,
      'leak ' + JSON.stringify({devices:devices.size, observers:observers.size,
        handlers:[...handlers].map(h=>h.type), app:app.size, internal:internal.size}));
    check(before === [updates, statuses.length, errors.length].join(), 'callback after disposal');
  }

  for (let i = 0; i < 25; i++) {
    start();
    await ready();
    const before = updates, drawn = submissions;
    for (let i = 0; i < 5; i++) window.dispatchEvent(new Event('resize'));
    await tick();
    check(updates === before+1 && submissions === drawn+1 && statuses.length === 1 && !errors.length,
      'duplicate loop or submission');
    await clean();
  }

  // Delay completion until after unmount. No canvas, callback or RAF may escape.
  let release;
  inject = () => new Promise(resolve => { release = resolve; });
  start();
  await until(() => release, 'delayed device');
  host.dispose();
  release();
  await clean();
  check(!statuses.length && !errors.length && !updates, 'late renderer was published');

  // A replacement can also finish after its owner has gone away.
  start();
  await ready();
  release = undefined;
  inject = () => new Promise(resolve => { release = resolve; });
  const replacement = host.recover();
  await until(() => release, 'delayed replacement');
  host.dispose();
  release();
  await replacement;
  check(statuses.length === 1 && !errors.length && !host.renderer(), 'late replacement was published');
  await clean();

  // Collapse a running stage while pausing. Neither loop should poll for
  // layout. ResizeObserver must wake the paused scene at its original size.
  start();
  await ready();
  const priorUpdates = updates, priorDraws = submissions;
  stage.style.width = '0px';
  host.pause(true);
  await tick();
  await tick();
  await tick();
  check(!app.size && updates === priorUpdates && submissions === priorDraws, 'zero-size app loop');
  check(!internal.size, 'zero-size renderer loop');
  stage.style.width = '192px';
  await until(() => submissions > priorDraws, 'paused resize');
  await tick();
  check(internal.size === 1, 'renderer loop did not restart');
  check(!app.size && updates === priorUpdates+1 && submissions === priorDraws+1 && !errors.length,
    'paused resize did not draw exactly once');
  await clean();

  // Report a first loss before selectRenderer resolves. Only publish the retry.
  const before = attempts;
  inject = r => r.onDeviceLost();
  start();
  await ready();
  check(attempts === before + 2 && statuses.length === 1 && updates === 1, 'lost during startup');
  const original = host.renderer(), mesh = host.view.get(3);
  const stale = [...app.values()][0];
  release = undefined;
  inject = () => new Promise(resolve => { release = resolve; });
  if (mode === 'webgpu') original.backend.device.destroy();
  else original.getContext().getExtension('WEBGL_lose_context').loseContext();
  await until(() => release, 'replacement device');
  const frozen = updates;
  await tick();
  check(!app.size && updates === frozen, 'scene advanced while recovering');
  release();
  await until(() => statuses.length === 2 || errors.length, 'real recovery');
  check(!errors.length && statuses[1] === mode && host.renderer() !== original, 'wrong restored backend');
  check(host.view.get(3) === mesh && host.view.pick(0, 0).id === 3 && host.stats.geometryUpdates === 1,
    'recovery replaced scene IDs or repeated setup');
  const resumed = updates;
  stale(performance.now());
  original.onDeviceLost();
  original.onError(Error('retired device'));
  check(updates === resumed, 'stale frame callback');
  await tick();
  check(updates === resumed+1 && statuses.length === 2 && !errors.length, 'stale loss or duplicate loop');
  await clean();

  // Coalesce duplicate notifications. A forced backend cannot silently switch.
  for (const selection of mode === 'webgpu' ? [mode, 'auto'] : [mode]) {
    start(selection);
    await ready();
    const initial = attempts;
    const device = host.renderer();
    inject = r => r.onDeviceLost();
    device.onDeviceLost();
    device.onDeviceLost();
    await until(() => errors.length || statuses.length === 2, 'injected recovery failure');
    if (selection === 'auto') {
      check(attempts === initial+2 && !errors.length && statuses[1] === 'webgl2' &&
        host.view.pick(0, 0).id === 3, 'bounded WebGL fallback');
    } else {
      check(attempts === initial+1 && errors.length === 1 && errors[0].code === 'DEVICE_LOST' &&
        host.stats.stopped, 'unbounded or missing loss diagnostic');
    }
    await clean();
  }

  start();
  await ready();
  const device = host.renderer(), retained = host.view.get(3);
  host.view.apply = () => { throw Error('injected update failure'); };
  await until(() => errors.length, 'update failure');
  device.onDeviceLost();
  await tick();
  check(host.stats.stopped && errors.length === 1 && errors[0].code === 'FRAME' &&
    host.view.get(3) === retained && app.size === 0 && statuses.length === 1, 'retired scene revived');
  await clean();
  return {mode, cycles:25, attempts, live:host.stats.liveObjects, handlers:handlers.size, frames:app.size};
}

const browser = await openBrowser();
try {
  for (const mode of process.argv.length > 2 ? process.argv.slice(2) : ['webgpu', 'webgl2']) {
    const page = await browser.newPage({viewport:{width:256,height:256}});
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));
    await page.route('http://localhost/**', route => route.fulfill({contentType:'text/html',
      body:'<!doctype html><main style="width:192px;height:192px"></main>'}));
    await page.goto('http://localhost/');
    await page.addScriptTag({content:bundle.outputFiles[0].text});
    const result = await page.evaluate(exercise, {mode, data:bytes.toString('base64')});
    assert.deepEqual(errors, []);
    console.log(browser.version(), result);
    await page.close();
  }
} finally { await browser.close(); }
