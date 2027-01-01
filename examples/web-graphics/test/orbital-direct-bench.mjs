// Repeatable offline Chrome benchmark comparing both direct Orbital diagnostic
// backends (WebGL 2, WebGPU) against ordinary Three.js Orbital (WebGL 2, WebGPU)
// on identical mission data from file:// URLs with no server or network access.
//
// Prerequisites (from repository root):
//   npm --prefix examples/web-graphics run orbital
//   npm --prefix examples/web-graphics run orbital:diagnostic
//
// Run:
//   node examples/web-graphics/test/orbital-direct-bench.mjs
//   node examples/web-graphics/test/orbital-direct-bench.mjs --quick
//
// Caveat: CPU submission time is not GPU execution or presentation time, and
// the direct diagnostic renders flat-albedo Lambert geometry without shadows,
// textures, reflections, sky, additive plumes/glows or the 2D HUD overlay.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import {existsSync, readFileSync, writeFileSync} from 'node:fs';
import {arch, cpus, platform, release} from 'node:os';
import {resolve} from 'node:path';
import {pathToFileURL} from 'node:url';
import {parseArgs} from 'node:util';
import {gzipSync} from 'node:zlib';
import {openScene} from '../scene-session.mjs';
import {openProjector} from '../orbital/projection.mjs';
import {openChrome} from './launch.mjs';

const VIEWPORT = {width: 1440, height: 900};
const FIXED_DELTA = 1 / 60;
const AUDIT_WARMUP = 20;
const AUDIT_FRAMES = 60;

const MISSIONS = {
  autodock: {
    id: 'autodock',
    label: 'Mission 0: Final approach (Auto dock, Chase)',
    missionIndex: 0,
    commands: [3],
  },
  freedrift: {
    id: 'freedrift',
    label: 'Mission 3: Free drift (1x coast, Trajectory)',
    missionIndex: 3,
    commands: [13, 8, 2],
  },
};

const TARGETS = [
  {id: 'direct-webgl2', kind: 'direct', backend: 'webgl2', label: 'Direct WebGL 2', file: 'diagnostic/index.html', query: '?renderer=webgl2', expectedHeader: 'WebGL 2'},
  {id: 'direct-webgpu', kind: 'direct', backend: 'webgpu', label: 'Direct WebGPU', file: 'diagnostic/index.html', query: '?renderer=webgpu', expectedHeader: 'WebGPU'},
  {id: 'three-webgl2', kind: 'three', backend: 'webgl2', label: 'Three.js WebGL 2', file: 'index-test.html', query: '?renderer=webgl2', expectedHeader: 'webgl2 · wasm32'},
  {id: 'three-webgpu', kind: 'three', backend: 'webgpu', label: 'Three.js WebGPU', file: 'index-test.html', query: '?renderer=webgpu', expectedHeader: 'webgpu · wasm32'},
];

const PROD_STARTUP_TARGETS = [
  {id: 'three-webgl2-prod', kind: 'three-prod', backend: 'webgl2', label: 'Three.js WebGL 2 (prod HTML)', file: 'index.html', query: '?renderer=webgl2', expectedHeader: 'webgl2 · wasm32'},
  {id: 'three-webgpu-prod', kind: 'three-prod', backend: 'webgpu', label: 'Three.js WebGPU (prod HTML)', file: 'index.html', query: '?renderer=webgpu', expectedHeader: 'webgpu · wasm32'},
];

const {values: cli} = parseArgs({
  options: {
    quick: {type: 'boolean', default: false},
    'startup-rounds': {type: 'string'},
    warmup: {type: 'string'},
    frames: {type: 'string'},
    missions: {type: 'string', default: 'autodock,freedrift'},
    out: {type: 'string'},
  },
});

const startupRounds = Number(cli['startup-rounds'] ?? (cli.quick ? 2 : 5));
const warmupFrames = Number(cli.warmup ?? (cli.quick ? 20 : 120));
const measuredFrames = Number(cli.frames ?? (cli.quick ? 60 : 600));
const missionKeys = cli.missions.split(',').map(s => s.trim()).filter(Boolean);
assert.ok(Number.isInteger(startupRounds) && startupRounds >= 1, 'Invalid --startup-rounds');
assert.ok(Number.isInteger(warmupFrames) && warmupFrames >= 1, 'Invalid --warmup');
assert.ok(Number.isInteger(measuredFrames) && measuredFrames >= 10, 'Invalid --frames');
assert.ok(missionKeys.length > 0 && missionKeys.every(k => Object.hasOwn(MISSIONS, k)),
  'Unknown mission in --missions (choose autodock,freedrift)');

const root = resolve(import.meta.dirname, '../../..');
const dist = resolve(root, 'dist/web-graphics/orbital');

const requiredFiles = [
  'orbital.wasm',
  'index.html',
  'index-test.html',
  'diagnostic/orbital.wasm',
  'diagnostic/index.html',
];
for (const rel of requiredFiles) {
  const full = resolve(dist, rel);
  if (!existsSync(full)) {
    throw Error(
      `Missing ${full}. Build both pages first:\n` +
      '  npm --prefix examples/web-graphics run orbital\n' +
      '  npm --prefix examples/web-graphics run orbital:diagnostic'
    );
  }
}

const sha256 = buf => createHash('sha256').update(buf).digest('hex');
const round3 = n => Number(n.toFixed(3));

function stats(values) {
  assert.ok(values.length > 0, 'Cannot summarize empty sample set');
  const sorted = [...values].sort((a, b) => a - b);
  const at = p => sorted[Math.min(sorted.length - 1, Math.max(0, Math.ceil(sorted.length * p) - 1))];
  const mean = values.reduce((s, v) => s + v, 0) / values.length;
  return {
    n: values.length,
    min: round3(sorted[0]),
    p50: round3(at(0.5)),
    p95: round3(at(0.95)),
    p99: round3(at(0.99)),
    max: round3(sorted[sorted.length - 1]),
    mean: round3(mean),
  };
}

function inspectPayloads() {
  const threeWasm = readFileSync(resolve(dist, 'orbital.wasm'));
  const directWasm = readFileSync(resolve(dist, 'diagnostic/orbital.wasm'));
  assert.equal(Buffer.compare(threeWasm, directWasm), 0,
    'orbital.wasm differs between orbital and diagnostic builds; rebuild both from the same revision');
  const wasmSha = sha256(threeWasm);
  const wasmB64 = threeWasm.toString('base64');
  const wasmB64Bytes = Buffer.byteLength(wasmB64, 'utf8');

  const files = {};
  for (const [key, rel] of [
    ['directHtml', 'diagnostic/index.html'],
    ['threeProdHtml', 'index.html'],
    ['threeTestHtml', 'index-test.html'],
  ]) {
    const raw = readFileSync(resolve(dist, rel));
    const text = raw.toString('utf8');
    const first = text.indexOf(wasmB64);
    assert.ok(first >= 0 && text.indexOf(wasmB64, first + 1) === -1,
      `${rel} must embed the exact shared orbital.wasm base64 payload once`);
    if (key === 'directHtml') {
      assert.doesNotMatch(text, /three|https?:|<link|<script src/i,
        'diagnostic/index.html must not reference Three.js or external resources');
    }
    files[key] = {
      path: `dist/web-graphics/orbital/${rel}`,
      bytes: raw.byteLength,
      gzipBytes: gzipSync(raw, {level: 9}).byteLength,
      nonWasmBytes: raw.byteLength - wasmB64Bytes,
      sha256: sha256(raw),
    };
  }
  return {
    wasm: {
      bytes: threeWasm.byteLength,
      base64Bytes: wasmB64Bytes,
      gzipBytes: gzipSync(threeWasm, {level: 9}).byteLength,
      sha256: wasmSha,
      identicalAcrossBuilds: true,
    },
    files,
    ratios: {
      threeProdOverDirectHtml: round3(files.threeProdHtml.bytes / files.directHtml.bytes),
      threeProdOverDirectNonWasm: round3(files.threeProdHtml.nonWasmBytes / files.directHtml.nonWasmBytes),
      threeProdOverDirectGzip: round3(files.threeProdHtml.gzipBytes / files.directHtml.gzipBytes),
    },
  };
}

// Replay the exact setup + commands + ticks in Node with the shared orbital.wasm
// to obtain the authoritative telemetry snapshots and protocol payload sizes.
function buildReference(wasm, mission, warmup, frames) {
  const session = openScene(wasm, {profile: 'ORB1', createExtension: openProjector});
  try {
    const setup = session.step({width: VIEWPORT.width, height: VIEWPORT.height, delta: 0, resize: true});
    const setupBytes = setup.bytes;
    setup.commit();
    assert.equal(session.summary.ticks, 0);
    assert.equal(session.summary.pause, 1);

    const checkpoints = new Map();
    const targetTicks = warmup + frames;
    const checkpointTicks = new Set([1, warmup + 1, warmup + Math.floor(frames / 2), targetTicks]);
    const steadyBytesSet = new Set();

    const stepCmd = cmd => {
      const staged = session.step({
        width: VIEWPORT.width,
        height: VIEWPORT.height,
        delta: FIXED_DELTA,
        resize: false,
        controls: {cmd, jet: 0},
      });
      const bytes = staged.bytes;
      staged.commit();
      const t = session.summary;
      if (t.ticks > warmup && t.ticks <= targetTicks) steadyBytesSet.add(bytes);
      if (checkpointTicks.has(t.ticks)) checkpoints.set(t.ticks, JSON.parse(JSON.stringify(t)));
    };

    for (const cmd of mission.commands) stepCmd(cmd);
    assert.equal(session.summary.ticks, 1, `${mission.id} must advance to tick 1 after command sequence`);
    assert.equal(session.summary.pause, 0, `${mission.id} must be unpaused`);
    assert.equal(session.summary.status, 0, `${mission.id} must still be flying at tick 1`);

    while (session.summary.ticks < targetTicks) {
      const prev = session.summary.ticks;
      stepCmd(0);
      assert.equal(session.summary.ticks, prev + 1, `${mission.id} must advance 1 tick per frame`);
      assert.equal(session.summary.status, 0, `${mission.id} ended early at tick ${session.summary.ticks}`);
    }

    return {
      mission: mission.id,
      setupBytes,
      steadyBytes: [...steadyBytesSet],
      memoryBytes: session.memoryBytes,
      warmup,
      frames,
      targetTicks,
      checkpoints: Object.fromEntries([...checkpoints.entries()].map(([k, v]) => [String(k), v])),
    };
  } finally {
    session.dispose();
  }
}

// Lightweight timing harness injected before page scripts run. Does NOT wrap
// WebGL/WebGPU prototypes so steady-state timing is unperturbed.
function timingInitScript(config) {
  const state = window.__bench = {
    kind: config.kind,
    fixedDelta: 0,
    targetTicks: 0,
    checkpointTicks: config.checkpointTicks || [],
    bootMs: null,
    firstRenderEndMs: null,
    firstFrameReadyMs: null,
    setup: null,
    frames: [],
    checkpoints: {},
    timerStepMs: null,
  };

  // Estimate observed performance.now() step resolution on file://.
  (() => {
    const start = performance.now();
    let minDiff = Infinity;
    let prev = start;
    while (performance.now() - start < 2) {
      const cur = performance.now();
      const d = cur - prev;
      if (d > 0 && d < minDiff) minDiff = d;
      prev = cur;
    }
    state.timerStepMs = Number.isFinite(minDiff) ? Number(minDiff.toFixed(4)) : null;
  })();

  let activeRaf = null;
  const origRaf = window.requestAnimationFrame.bind(window);
  window.requestAnimationFrame = function(callback) {
    return origRaf(rafNow => {
      const slot = {rafNow, rendered: false, record: null};
      activeRaf = slot;
      const entry = performance.now();
      try {
        callback(rafNow);
      } finally {
        const exit = performance.now();
        activeRaf = null;
        if (config.kind === 'three-prod') {
          if (document.documentElement?.dataset.ready && state.firstFrameReadyMs === null) {
            state.firstFrameReadyMs = exit;
          }
        } else if (slot.rendered && slot.record) {
          const rafCpuMs = exit - entry;
          slot.record.rafNow = rafNow;
          slot.record.rafCpuMs = rafCpuMs;
          slot.record.postSubmitMs = Math.max(0, rafCpuMs - slot.record.prePlusSubmitMs);
          if (slot.record.isSetup) {
            state.firstFrameReadyMs = exit;
            state.setup = slot.record;
            window.__audit?.onSetupComplete?.();
          } else {
            state.frames.push(slot.record);
          }
        }
      }
    });
  };

  const recordCheckpoint = summary => {
    if (!summary) return;
    const key = String(summary.ticks);
    if (state.checkpointTicks.includes(summary.ticks) && !Object.hasOwn(state.checkpoints, key)) {
      state.checkpoints[key] = JSON.parse(JSON.stringify(summary));
    }
  };

  if (config.kind === 'three-prod') return;

  if (config.kind === 'three') {
    let seenSetup = false;
    window.orbitalMeasure = frame => {
      const endMs = performance.now();
      const summary = window.orb?.host?.stats?.summary;
      if (!seenSetup) {
        seenSetup = true;
        state.firstRenderEndMs = endMs;
        if (activeRaf) {
          activeRaf.rendered = true;
          activeRaf.record = {
            isSetup: true,
            ticks: summary?.ticks ?? 0,
            bytes: frame.bytes,
            preSubmitMs: frame.cpu,
            submitMs: frame.submit,
            prePlusSubmitMs: frame.cpu + frame.submit,
          };
        }
        return;
      }
      recordCheckpoint(summary);
      if (activeRaf) {
        activeRaf.rendered = true;
        activeRaf.record = {
          isSetup: false,
          ticks: summary?.ticks ?? -1,
          bytes: frame.bytes,
          preSubmitMs: frame.cpu,
          submitMs: frame.submit,
          prePlusSubmitMs: frame.cpu + frame.submit,
        };
      }
    };
    return;
  }

  if (config.kind === 'direct') {
    let diagnosticValue;
    Object.defineProperty(window, 'diagnostic', {
      configurable: true,
      enumerable: true,
      get() { return diagnosticValue; },
      set(val) {
        diagnosticValue = val;
        state.bootMs = performance.now();
        let lastStep = null;
        let seenSetup = false;

        const origStep = val.session.step.bind(val.session);
        val.session.step = function(frame, timing) {
          const nextFrame = state.fixedDelta && frame.controls !== undefined
            ? {...frame, delta: state.fixedDelta}
            : frame;
          const t0 = performance.now();
          const staged = origStep(nextFrame, timing);
          const origCommit = staged.commit.bind(staged);
          staged.commit = function() {
            origCommit();
            lastStep = {
              preSubmitMs: performance.now() - t0,
              bytes: staged.bytes,
              isSetup: nextFrame.controls === undefined,
            };
          };
          return staged;
        };

        const origRender = val.renderer.render.bind(val.renderer);
        val.renderer.render = function(registry) {
          const t0 = performance.now();
          const renderStats = origRender(registry);
          const endMs = performance.now();
          const submitMs = endMs - t0;
          const summary = val.session.summary;
          const stepInfo = lastStep ?? {preSubmitMs: 0, bytes: 0, isSetup: !seenSetup};
          lastStep = null;
          if (!seenSetup) {
            seenSetup = true;
            state.firstRenderEndMs = endMs;
            if (activeRaf) {
              activeRaf.rendered = true;
              activeRaf.record = {
                isSetup: true,
                ticks: summary?.ticks ?? 0,
                bytes: stepInfo.bytes,
                preSubmitMs: stepInfo.preSubmitMs,
                submitMs,
                prePlusSubmitMs: stepInfo.preSubmitMs + submitMs,
              };
            }
          } else {
            recordCheckpoint(summary);
            if (activeRaf) {
              activeRaf.rendered = true;
              activeRaf.record = {
                isSetup: false,
                ticks: summary?.ticks ?? -1,
                bytes: stepInfo.bytes,
                preSubmitMs: stepInfo.preSubmitMs,
                submitMs,
                prePlusSubmitMs: stepInfo.preSubmitMs + submitMs,
              };
            }
          }
          return renderStats;
        };
      },
    });
  }
}

// Separate prototype audit harness (used ONLY on un-timed audit replay pages).
function auditInitScript() {
  const counts = () => ({
    draws: 0,
    instancedDraws: 0,
    nonInstancedDraws: 0,
    instances: 0,
    triangles: 0,
    vertexIndexUploads: 0,
    vertexIndexBytes: 0,
    uniformWrites: 0,
    uniformBytes: 0,
    otherBufferWrites: 0,
    otherBufferBytes: 0,
    buffersCreated: 0,
    uniformBuffersCreated: 0,
    texturesCreated: 0,
    pipelinesOrPrograms: 0,
    queueSubmits: 0,
    wasmGrows: 0,
  });

  const audit = window.__audit = {
    contextCounts: {},
    gpu: null,
    phase: 'setup',
    setup: counts(),
    steady: counts(),
    onSetupComplete() {
      if (audit.phase === 'setup') audit.phase = 'idle';
    },
    resetSteady() {
      audit.phase = 'steady';
      audit.steady = counts();
    },
    pause() {
      audit.phase = 'idle';
    },
  };

  const cur = () => audit.phase === 'setup' ? audit.setup : audit.phase === 'steady' ? audit.steady : null;

  function watch(proto, name, fn) {
    if (!proto || typeof proto[name] !== 'function') return;
    const orig = proto[name];
    proto[name] = function(...args) {
      const result = orig.apply(this, args);
      fn(this, args, result);
      return result;
    };
  }

  watch(WebAssembly.Memory.prototype, 'grow', (_self, [pages]) => {
    const c = cur();
    if (c && Number(pages) > 0) c.wasmGrows++;
  });

  watch(HTMLCanvasElement.prototype, 'getContext', (_self, [type], result) => {
    audit.contextCounts[type] = (audit.contextCounts[type] || 0) + 1;
    if (type === 'webgl2' && result && !audit.gpu) {
      const ext = result.getExtension('WEBGL_debug_renderer_info');
      audit.gpu = result.getParameter(ext ? ext.UNMASKED_RENDERER_WEBGL : result.RENDERER);
    }
  });

  const gl = WebGL2RenderingContext.prototype;
  const triCount = (mode, count) => mode === 4 ? count / 3 : 0; // gl.TRIANGLES === 4
  watch(gl, 'drawElementsInstanced', (_self, [mode, count, _type, _offset, instanceCount]) => {
    const c = cur();
    if (!c) return;
    c.draws++;
    c.instancedDraws++;
    c.instances += instanceCount;
    c.triangles += triCount(mode, count) * instanceCount;
  });
  watch(gl, 'drawElements', (_self, [mode, count]) => {
    const c = cur();
    if (!c) return;
    c.draws++;
    c.nonInstancedDraws++;
    c.instances += 1;
    c.triangles += triCount(mode, count);
  });
  watch(gl, 'drawArraysInstanced', (_self, [mode, _first, count, instanceCount]) => {
    const c = cur();
    if (!c) return;
    c.draws++;
    c.instancedDraws++;
    c.instances += instanceCount;
    c.triangles += triCount(mode, count) * instanceCount;
  });
  watch(gl, 'drawArrays', (_self, [mode, _first, count]) => {
    const c = cur();
    if (!c) return;
    c.draws++;
    c.nonInstancedDraws++;
    c.instances += 1;
    c.triangles += triCount(mode, count);
  });
  watch(gl, 'drawRangeElements', (_self, [mode, _start, _end, count]) => {
    const c = cur();
    if (!c) return;
    c.draws++;
    c.nonInstancedDraws++;
    c.instances += 1;
    c.triangles += triCount(mode, count);
  });

  const glDataBytes = (data, srcOffset = 0, length = 0) => {
    if (typeof data === 'number' || !data) return 0;
    const stride = data.BYTES_PER_ELEMENT ?? 1;
    return length ? length * stride : Math.max(0, data.byteLength - srcOffset * stride);
  };
  watch(gl, 'bufferData', (self, [target, data, _usage, srcOffset = 0, length = 0]) => {
    const c = cur();
    if (!c || typeof data === 'number' || !data) return;
    const bytes = glDataBytes(data, srcOffset, length);
    if (target === self.ARRAY_BUFFER || target === self.ELEMENT_ARRAY_BUFFER) {
      c.vertexIndexUploads++;
      c.vertexIndexBytes += bytes;
    } else if (target === self.UNIFORM_BUFFER) {
      c.uniformWrites++;
      c.uniformBytes += bytes;
    } else {
      c.otherBufferWrites++;
      c.otherBufferBytes += bytes;
    }
  });
  watch(gl, 'bufferSubData', (self, [target, _offset, data, srcOffset = 0, length = 0]) => {
    const c = cur();
    if (!c || !data) return;
    const bytes = glDataBytes(data, srcOffset, length);
    if (target === self.ARRAY_BUFFER || target === self.ELEMENT_ARRAY_BUFFER) {
      c.vertexIndexUploads++;
      c.vertexIndexBytes += bytes;
    } else if (target === self.UNIFORM_BUFFER) {
      c.uniformWrites++;
      c.uniformBytes += bytes;
    } else {
      c.otherBufferWrites++;
      c.otherBufferBytes += bytes;
    }
  });
  watch(gl, 'createBuffer', () => { const c = cur(); if (c) c.buffersCreated++; });
  watch(gl, 'createTexture', () => { const c = cur(); if (c) c.texturesCreated++; });
  watch(gl, 'createProgram', () => { const c = cur(); if (c) c.pipelinesOrPrograms++; });

  if (window.GPU?.prototype?.requestAdapter) {
    const origReq = GPU.prototype.requestAdapter;
    GPU.prototype.requestAdapter = async function(...args) {
      const adapter = await origReq.apply(this, args);
      if (adapter?.info && !audit.gpu) {
        const {vendor, architecture, device, description} = adapter.info;
        audit.gpu = [vendor, architecture, device, description].filter(Boolean).join(' ') || null;
      }
      return adapter;
    };
  }
  if (window.GPUDevice) {
    const pass = GPURenderPassEncoder.prototype;
    watch(pass, 'drawIndexed', (_self, [indexCount, instanceCount = 1]) => {
      const c = cur();
      if (!c) return;
      c.draws++;
      if (instanceCount > 1) c.instancedDraws++;
      else c.nonInstancedDraws++;
      c.instances += instanceCount;
      c.triangles += (indexCount / 3) * instanceCount;
    });
    watch(pass, 'draw', (_self, [vertexCount, instanceCount = 1]) => {
      const c = cur();
      if (!c) return;
      c.draws++;
      if (instanceCount > 1) c.instancedDraws++;
      else c.nonInstancedDraws++;
      c.instances += instanceCount;
      c.triangles += (vertexCount / 3) * instanceCount;
    });
    for (const name of ['drawIndirect', 'drawIndexedIndirect', 'executeBundles']) {
      watch(pass, name, () => { const c = cur(); if (c) c.draws++; });
    }
    watch(GPUQueue.prototype, 'writeBuffer', (_self, [buffer, _offset, data, from = 0, size]) => {
      const c = cur();
      if (!c) return;
      const stride = data.BYTES_PER_ELEMENT ?? 1;
      const bytes = size === undefined ? data.byteLength - from * stride : size * stride;
      if (buffer.usage & (GPUBufferUsage.VERTEX | GPUBufferUsage.INDEX)) {
        c.vertexIndexUploads++;
        c.vertexIndexBytes += bytes;
      } else if (buffer.usage & GPUBufferUsage.UNIFORM) {
        c.uniformWrites++;
        c.uniformBytes += bytes;
      } else {
        c.otherBufferWrites++;
        c.otherBufferBytes += bytes;
      }
    });
    watch(GPUQueue.prototype, 'submit', () => { const c = cur(); if (c) c.queueSubmits++; });
    const device = GPUDevice.prototype;
    watch(device, 'createBuffer', (_self, [d]) => {
      const c = cur();
      if (!c) return;
      if (d.usage & GPUBufferUsage.UNIFORM) c.uniformBuffersCreated++;
      else c.buffersCreated++;
    });
    watch(device, 'createTexture', () => { const c = cur(); if (c) c.texturesCreated++; });
    watch(device, 'createRenderPipeline', () => { const c = cur(); if (c) c.pipelinesOrPrograms++; });
  }
}

function targetUrl(target) {
  return pathToFileURL(resolve(dist, target.file)).href + target.query;
}

async function openTargetPage(browser, target, initScripts) {
  const context = await browser.newContext({viewport: VIEWPORT, deviceScaleFactor: 1});
  const page = await context.newPage();
  const problems = [];
  page.on('pageerror', e => problems.push('pageerror: ' + e.message));
  page.on('console', m => {
    if (m.type() === 'error') problems.push('console.error: ' + m.text().slice(0, 400));
  });
  page.on('request', req => {
    if (!/^(file|data|blob):/.test(req.url())) problems.push('network: ' + req.url());
  });
  for (const [fn, arg] of initScripts) await page.addInitScript(fn, arg);
  await page.goto(targetUrl(target), {waitUntil: 'domcontentloaded'});
  if (target.kind === 'direct') {
    await page.waitForFunction(
      () => (window.diagnostic?.asleep && window.__bench?.firstFrameReadyMs !== null) ||
        !document.querySelector('#failure').hidden,
      null,
      {timeout: 30000},
    );
  } else {
    await page.waitForFunction(
      () => (document.documentElement.dataset.ready && window.__bench?.firstFrameReadyMs !== null) ||
        !document.querySelector('#failure').hidden,
      null,
      {timeout: 30000},
    );
  }
  const failure = await page.textContent('#failure');
  assert.equal(failure, '', `${target.id} reported #failure: ${failure}`);
  assert.deepEqual(problems, [], `${target.id} encountered errors/network requests: ${problems.join('; ')}`);
  const header = (await page.textContent('#backend')).trim();
  assert.equal(header, target.expectedHeader, `${target.id} backend header mismatch`);
  const dims = await page.evaluate(kind => {
    const canvas = document.querySelector(kind === 'direct' ? 'canvas' : '#space canvas');
    return {
      width: canvas?.width ?? 0,
      height: canvas?.height ?? 0,
      dpr: devicePixelRatio,
      isolated: crossOriginIsolated,
    };
  }, target.kind);
  assert.deepEqual([dims.width, dims.height, dims.dpr], [VIEWPORT.width, VIEWPORT.height, 1],
    `${target.id} canvas size/DPR mismatch: ${JSON.stringify(dims)}`);
  return {context, page, problems, dims};
}

async function startMission(page, target, mission) {
  await page.evaluate(({kind, commands, fixedDelta}) => {
    if (kind === 'direct') {
      window.__bench.fixedDelta = fixedDelta;
      for (const cmd of commands) {
        if (cmd >= 10) {
          const sel = document.querySelector('select');
          sel.selectedIndex = cmd - 10;
          sel.dispatchEvent(new Event('change'));
        } else {
          document.querySelector(`[data-cmd="${cmd}"]`).click();
        }
      }
    } else {
      window.orbitalMeasure.fixedDelta = fixedDelta;
      for (const cmd of commands) window.orb.command(cmd);
    }
  }, {kind: target.kind, commands: mission.commands, fixedDelta: FIXED_DELTA});
}

async function runStartupBench(browser, rounds) {
  const allTargets = [...TARGETS, ...PROD_STARTUP_TARGETS];
  const byTarget = Object.fromEntries(allTargets.map(t => [t.id, []]));
  for (let r = 0; r < rounds; r++) {
    const order = allTargets.slice(r % allTargets.length).concat(allTargets.slice(0, r % allTargets.length));
    for (const target of order) {
      console.error(`Startup round ${r + 1}/${rounds}: ${target.id}`);
      const {context, page} = await openTargetPage(browser, target, [[timingInitScript, {kind: target.kind}]]);
      try {
        const data = await page.evaluate(() => {
          const nav = performance.getEntriesByType('navigation')[0];
          const b = window.__bench;
          return {
            domContentLoadedMs: nav ? nav.domContentLoadedEventEnd : null,
            bootMs: b.bootMs,
            firstRenderEndMs: b.firstRenderEndMs,
            firstFrameReadyMs: b.firstFrameReadyMs,
            setupPreSubmitMs: b.setup?.preSubmitMs ?? null,
            setupSubmitMs: b.setup?.submitMs ?? null,
            setupRafCpuMs: b.setup?.rafCpuMs ?? null,
            setupBytes: b.setup?.bytes ?? null,
            timerStepMs: b.timerStepMs,
            crossOriginIsolated,
          };
        });
        assert.ok(data.firstFrameReadyMs !== null && data.firstFrameReadyMs > 0, `${target.id} missing startup timing`);
        byTarget[target.id].push(data);
      } finally {
        await context.close();
      }
    }
  }
  const summary = {};
  for (const target of allTargets) {
    const trials = byTarget[target.id];
    const col = key => {
      const vals = trials.map(t => t[key]).filter(v => typeof v === 'number');
      return vals.length ? stats(vals) : null;
    };
    summary[target.id] = {
      label: target.label,
      backend: target.backend,
      file: target.file,
      rounds: trials.length,
      crossOriginIsolated: trials[0].crossOriginIsolated,
      timerStepMs: stats(trials.map(t => t.timerStepMs).filter(v => typeof v === 'number')),
      domContentLoadedMs: col('domContentLoadedMs'),
      bootMs: col('bootMs'),
      firstRenderEndMs: col('firstRenderEndMs'),
      firstFrameReadyMs: col('firstFrameReadyMs'),
      setupPreSubmitMs: col('setupPreSubmitMs'),
      setupSubmitMs: col('setupSubmitMs'),
      setupRafCpuMs: col('setupRafCpuMs'),
      setupBytes: trials[0].setupBytes,
      rawFirstFrameReadyMs: trials.map(t => round3(t.firstFrameReadyMs)),
    };
  }
  return summary;
}

async function runFlightBench(browser, target, mission, reference) {
  console.error(`Flight ${mission.id}: ${target.id} (${warmupFrames} warmup + ${measuredFrames} measured)`);
  const checkpointTicks = Object.keys(reference.checkpoints).map(Number);
  const {context, page, problems} = await openTargetPage(browser, target, [
    [timingInitScript, {kind: target.kind, checkpointTicks}],
  ]);
  try {
    await startMission(page, target, mission);
    const targetTicks = reference.targetTicks;
    await page.waitForFunction(
      n => {
        const frames = window.__bench.frames;
        return frames.length > 0 && frames[frames.length - 1].ticks >= n;
      },
      targetTicks,
      {timeout: 180000},
    );
    const raw = await page.evaluate(kind => ({
      setup: window.__bench.setup,
      frames: window.__bench.frames,
      checkpoints: window.__bench.checkpoints,
      timerStepMs: window.__bench.timerStepMs,
      crossOriginIsolated,
      memoryBytes: kind === 'direct' ? window.diagnostic.session.memoryBytes : window.orb.host.stats.memoryBytes,
      finalSummary: kind === 'direct' ? window.diagnostic.session.summary : window.orb.host.stats.summary,
    }), target.kind);

    assert.deepEqual(problems, [], `${target.id} ${mission.id} runtime errors: ${problems.join('; ')}`);
    assert.equal(raw.setup.bytes, reference.setupBytes, `${target.id} ${mission.id} setupBytes mismatch`);
    assert.equal(raw.memoryBytes, reference.memoryBytes, `${target.id} ${mission.id} Wasm memoryBytes mismatch`);

    // Filter to the active flight ticks [1 .. targetTicks], validating every tick advances by +1.
    const active = raw.frames.filter(f => f.ticks >= 1 && f.ticks <= targetTicks);
    assert.equal(active.length, targetTicks,
      `${target.id} ${mission.id} expected ${targetTicks} active frames, got ${active.length}`);
    for (let i = 0; i < active.length; i++) {
      assert.equal(active[i].ticks, i + 1,
        `${target.id} ${mission.id} non-sequential tick at frame ${i}: expected ${i + 1}, got ${active[i].ticks}`);
    }

    // Validate full telemetry snapshots bit-for-bit against the independent Node reference.
    for (const [tickKey, expectedTelemetry] of Object.entries(reference.checkpoints)) {
      assert.deepEqual(raw.checkpoints[tickKey], expectedTelemetry,
        `${target.id} ${mission.id} telemetry mismatch at tick ${tickKey}`);
    }

    const steady = active.slice(warmupFrames, warmupFrames + measuredFrames);
    assert.equal(steady.length, measuredFrames);
    const steadyBytes = [...new Set(steady.map(f => f.bytes))];
    assert.deepEqual(steadyBytes, reference.steadyBytes,
      `${target.id} ${mission.id} steady frame bytes mismatch`);

    const intervals = steady.map((f, i) => f.rafNow - active[warmupFrames + i - 1].rafNow);
    const preSubmit = steady.map(f => f.preSubmitMs);
    const submit = steady.map(f => f.submitMs);
    const prePlusSubmit = steady.map(f => f.prePlusSubmitMs);
    const rafCpu = steady.map(f => f.rafCpuMs);
    const postSubmit = steady.map(f => f.postSubmitMs);

    return {
      target: target.id,
      label: target.label,
      backend: target.backend,
      mission: mission.id,
      warmupFrames,
      measuredFrames,
      setupBytes: raw.setup.bytes,
      steadyBytes: steadyBytes[0],
      wasmMemoryBytes: raw.memoryBytes,
      timerStepMs: raw.timerStepMs,
      crossOriginIsolated: raw.crossOriginIsolated,
      telemetryValidatedTicks: checkpointTicks,
      quantizedZeroShare: {
        preSubmit: round3(preSubmit.filter(v => v === 0).length / preSubmit.length),
        submit: round3(submit.filter(v => v === 0).length / submit.length),
        rafCpu: round3(rafCpu.filter(v => v === 0).length / rafCpu.length),
      },
      rafIntervalMs: stats(intervals),
      rafCallbackMs: stats(rafCpu),
      preSubmitMs: stats(preSubmit),
      submitMs: stats(submit),
      prePlusSubmitMs: stats(prePlusSubmit),
      postSubmitMs: stats(postSubmit),
    };
  } finally {
    await context.close();
  }
}

async function runAuditReplay(browser, target, mission) {
  console.error(`API/transfer audit: ${target.id} (${AUDIT_WARMUP} warmup + ${AUDIT_FRAMES} steady frames)`);
  const {context, page, problems} = await openTargetPage(browser, target, [
    [auditInitScript],
    [timingInitScript, {kind: target.kind}],
  ]);
  try {
    await page.evaluate(() => { window.__audit.pause(); });
    await startMission(page, target, mission);
    await page.waitForFunction(
      n => window.__bench.frames.some(f => f.ticks >= n),
      AUDIT_WARMUP,
      {timeout: 60000},
    );
    const startTick = await page.evaluate(kind => {
      window.__audit.resetSteady();
      return kind === 'direct' ? window.diagnostic.session.summary.ticks : window.orb.host.stats.summary.ticks;
    }, target.kind);
    const endTick = startTick + AUDIT_FRAMES;
    await page.waitForFunction(
      ({kind, targetTick}) => {
        const ticks = kind === 'direct' ? window.diagnostic.session.summary.ticks : window.orb.host.stats.summary.ticks;
        if (ticks >= targetTick) {
          window.__audit.pause();
          return true;
        }
        return false;
      },
      {kind: target.kind, targetTick: endTick},
      {timeout: 60000},
    );
    const data = await page.evaluate(({kind, startTick}) => {
      const endTicks = kind === 'direct' ? window.diagnostic.session.summary.ticks : window.orb.host.stats.summary.ticks;
      const renderedFrames = endTicks - startTick;
      const threeRenderer = kind === 'three' ? window.orb.host.renderer() : null;
      return {
        contextCounts: window.__audit.contextCounts,
        gpu: window.__audit.gpu,
        setup: window.__audit.setup,
        steady: window.__audit.steady,
        renderedFrames,
        wasmMemoryBytes: kind === 'direct' ? window.diagnostic.session.memoryBytes : window.orb.host.stats.memoryBytes,
        directStats: kind === 'direct' ? window.diagnostic.stats : null,
        threeMemory: threeRenderer ? {...threeRenderer.info.memory} : null,
      };
    }, {kind: target.kind, startTick});

    assert.deepEqual(problems, [], `${target.id} audit errors: ${problems.join('; ')}`);
    const gfxContexts = Object.keys(data.contextCounts).filter(c => c === 'webgl2' || c === 'webgpu');
    assert.deepEqual(gfxContexts, [target.backend],
      `${target.id} expected single ${target.backend} context type, got ${JSON.stringify(data.contextCounts)}`);
    assert.equal(data.contextCounts[target.backend], 1,
      `${target.id} expected 1 ${target.backend} context, got ${data.contextCounts[target.backend]}`);
    assert.equal(data.steady.vertexIndexUploads, 0,
      `${target.id} had steady-state vertex/index uploads: ${data.steady.vertexIndexUploads}`);
    assert.equal(data.steady.wasmGrows, 0,
      `${target.id} grew Wasm memory during steady flight: ${data.steady.wasmGrows}`);

    const f = data.renderedFrames;
    assert.ok(f >= AUDIT_FRAMES, `${target.id} audit rendered too few frames: ${f}`);
    const perFrame = {
      draws: round3(data.steady.draws / f),
      instancedDraws: round3(data.steady.instancedDraws / f),
      nonInstancedDraws: round3(data.steady.nonInstancedDraws / f),
      instances: round3(data.steady.instances / f),
      triangles: round3(data.steady.triangles / f),
      vertexIndexUploads: round3(data.steady.vertexIndexUploads / f),
      vertexIndexBytes: round3(data.steady.vertexIndexBytes / f),
      uniformWrites: round3(data.steady.uniformWrites / f),
      uniformBytes: round3(data.steady.uniformBytes / f),
      otherBufferWrites: round3(data.steady.otherBufferWrites / f),
      otherBufferBytes: round3(data.steady.otherBufferBytes / f),
      queueSubmits: round3(data.steady.queueSubmits / f),
      wasmGrows: data.steady.wasmGrows,
    };
    return {
      target: target.id,
      label: target.label,
      backend: target.backend,
      gpu: data.gpu,
      contextCounts: data.contextCounts,
      wasmMemoryBytes: data.wasmMemoryBytes,
      setup: data.setup,
      steadyFramesSampled: f,
      steadyPerFrame: perFrame,
      directStats: data.directStats,
      threeMemory: data.threeMemory,
    };
  } finally {
    await context.close();
  }
}

let gitRevision = 'unknown';
try {
  gitRevision = execFileSync('git', ['rev-parse', '--short', 'HEAD'], {cwd: root, stdio: 'pipe'}).toString().trim();
} catch { /* non-git archive */ }

const payloads = inspectPayloads();
const sharedWasm = readFileSync(resolve(dist, 'orbital.wasm'));
const references = {};
for (const key of missionKeys) {
  references[key] = buildReference(sharedWasm, MISSIONS[key], warmupFrames, measuredFrames);
}

const browser = await openChrome();
try {
  const environment = {
    browser: 'Chrome ' + browser.version(),
    node: process.version,
    os: `${platform()} ${release()} ${arch()}`,
    cpu: cpus()[0]?.model ?? 'unknown',
    viewport: VIEWPORT,
    deviceScaleFactor: 1,
    fixedDeltaSeconds: FIXED_DELTA,
    gitRevision,
    offlineOnly: true,
    startupRounds,
    warmupFrames,
    measuredFrames,
    missions: missionKeys,
  };

  const startup = await runStartupBench(browser, startupRounds);

  const flights = {};
  for (let mIndex = 0; mIndex < missionKeys.length; mIndex++) {
    const key = missionKeys[mIndex];
    const mission = MISSIONS[key];
    const order = mIndex % 2 === 0 ? TARGETS : [...TARGETS].reverse();
    flights[key] = {};
    for (const target of order) {
      flights[key][target.id] = await runFlightBench(browser, target, mission, references[key]);
    }
  }

  const audit = {};
  for (const target of TARGETS) {
    audit[target.id] = await runAuditReplay(browser, target, MISSIONS[missionKeys[0]]);
  }

  const report = {
    environment,
    payloads,
    telemetryValidation: Object.fromEntries(missionKeys.map(k => [k, {
      mission: MISSIONS[k].label,
      setupBytes: references[k].setupBytes,
      steadyBytes: references[k].steadyBytes[0],
      wasmMemoryBytes: references[k].memoryBytes,
      validatedTicks: Object.keys(references[k].checkpoints).map(Number),
      allRenderersMatchedReference: true,
      finalTick: references[k].targetTicks,
      finalTelemetry: {
        ticks: references[k].checkpoints[String(references[k].targetTicks)].ticks,
        mission: references[k].checkpoints[String(references[k].targetTicks)].mission,
        status: references[k].checkpoints[String(references[k].targetTicks)].status,
        pilot: references[k].checkpoints[String(references[k].targetTicks)].pilot,
        speed: references[k].checkpoints[String(references[k].targetTicks)].speed,
        camera: references[k].checkpoints[String(references[k].targetTicks)].camera,
        z: round3(references[k].checkpoints[String(references[k].targetTicks)].z),
        reserve: round3(references[k].checkpoints[String(references[k].targetTicks)].reserve),
      },
    }])),
    startup,
    flights,
    audit,
  };

  const output = JSON.stringify(report, null, 2) + '\n';
  if (cli.out) writeFileSync(cli.out, output);
  process.stdout.write(output);
} finally {
  await browser.close();
}
