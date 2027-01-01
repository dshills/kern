// Repeatable Playwright rendering benchmark for the actual Des Moines and Metropolis scenes.
// Drives recorded deterministic camera paths in paired ?cull=0 vs ?cull=1 runs (interleaved
// across rounds), verifies actual renderer backend and camera pose identity, waits for each
// corresponding draw (and GPU completion by default), and reports timings and culling stats.
//
// Prerequisites (from repository root):
//   npm --prefix examples/web-graphics run des-moines
//   npm --prefix examples/web-graphics run metropolis
//
// Usage:
//   node examples/web-graphics/test/city-bench.mjs
//   node examples/web-graphics/test/city-bench.mjs --quick
//   node examples/web-graphics/test/city-bench.mjs --scenes des-moines --renderers webgpu,webgl2 --rounds 3
//   node examples/web-graphics/test/city-bench.mjs --out /tmp/city-bench.json
import assert from 'node:assert/strict';
import {createHash} from 'node:crypto';
import {once} from 'node:events';
import {existsSync, readFileSync, realpathSync, writeFileSync} from 'node:fs';
import {createServer} from 'node:http';
import {arch, cpus, platform, release} from 'node:os';
import {resolve} from 'node:path';
import {parseArgs} from 'node:util';
import {openBrowser} from './launch.mjs';
import {buildDesMoinesPath, buildMetropolisPath} from './city-bench-paths.mjs';
import {
  formatMarkdownReport,
  summarizePairedRounds,
  summarizeRun,
  verifyPairedPoses,
} from './city-bench-stats.mjs';

const ROOT = resolve(import.meta.dirname, '../../..');
const DEFAULT_HTML = {
  'des-moines': resolve(ROOT, 'dist/des-moines/index.html'),
  metropolis: resolve(ROOT, 'dist/web-graphics/metropolis/index-test.html'),
};
const VALID_SCENES = new Set(['des-moines', 'metropolis']);
const VALID_MODES = new Set(['auto', 'webgpu', 'webgl2']);
const VALID_SYNC = new Set(['gpu', 'raf']);

const sha256 = (buf) => createHash('sha256').update(buf).digest('hex');

export function parseViewport(spec) {
  const match = /^(\d+)x(\d+)$/.exec(String(spec || '').trim());
  if (!match) throw Error(`Invalid --viewport "${spec}" (expected WIDTHxHEIGHT, e.g. 1280x720)`);
  const width = Number(match[1]);
  const height = Number(match[2]);
  if (width < 320 || height < 240) throw Error(`Viewport too small: ${width}x${height}`);
  return {width, height};
}

export function parseCliArgs(argv = process.argv.slice(2)) {
  const {values} = parseArgs({
    args: argv,
    options: {
      quick: {type: 'boolean', default: false},
      scenes: {type: 'string', default: 'des-moines,metropolis'},
      renderers: {type: 'string', default: 'webgpu,webgl2'},
      rounds: {type: 'string'},
      frames: {type: 'string'},
      warmup: {type: 'string'},
      viewport: {type: 'string', default: '1280x720'},
      sync: {type: 'string', default: 'gpu'},
      out: {type: 'string'},
      json: {type: 'boolean', default: false},
      'allow-missing-cull': {type: 'boolean', default: false},
      'des-moines-html': {type: 'string'},
      'metropolis-html': {type: 'string'},
    },
  });
  const quick = !!values.quick;
  const scenes = values.scenes.split(',').map((s) => s.trim()).filter(Boolean);
  const renderers = values.renderers.split(',').map((s) => s.trim()).filter(Boolean);
  if (!scenes.length || scenes.some((s) => !VALID_SCENES.has(s))) {
    throw Error(`Invalid --scenes "${values.scenes}" (choose des-moines,metropolis)`);
  }
  if (!renderers.length || renderers.some((m) => !VALID_MODES.has(m))) {
    throw Error(`Invalid --renderers "${values.renderers}" (choose auto,webgpu,webgl2)`);
  }
  if (!VALID_SYNC.has(values.sync)) {
    throw Error(`Invalid --sync "${values.sync}" (choose gpu or raf)`);
  }
  const rounds = Number(values.rounds ?? (quick ? 1 : 3));
  const frames = Number(values.frames ?? (quick ? 30 : 120));
  const warmup = Number(values.warmup ?? (quick ? 6 : 12));
  if (!Number.isInteger(rounds) || rounds < 1) throw Error(`Invalid --rounds: ${rounds}`);
  if (!Number.isInteger(frames) || frames < 5) throw Error(`Invalid --frames: ${frames}`);
  if (!Number.isInteger(warmup) || warmup < 1) throw Error(`Invalid --warmup: ${warmup}`);
  return {
    quick,
    scenes,
    renderers,
    rounds,
    frames,
    warmup,
    viewport: parseViewport(values.viewport),
    dpr: 1,
    sync: values.sync,
    out: values.out || null,
    json: !!values.json,
    requireCull: !values['allow-missing-cull'],
    htmlPaths: {
      'des-moines': values['des-moines-html'] ? resolve(values['des-moines-html']) : DEFAULT_HTML['des-moines'],
      metropolis: values['metropolis-html'] ? resolve(values['metropolis-html']) : DEFAULT_HTML.metropolis,
    },
  };
}

// Browser-side helper injected inside page.evaluate for Des Moines.
async function runDesMoinesInPage({pathSpec, requestedMode, cullFlag, syncMode, requireCull}) {
  const nextFrame = () => new Promise((resolve) => requestAnimationFrame(resolve));
  const bench = window.desMoinesBench || null;
  const renderer = bench?.renderer || null;
  const view = bench?.view || null;
  const statusText = (document.querySelector('#status')?.textContent || '').trim();
  const initialCityStats = typeof window.cityStats === 'function' ? window.cityStats() : null;

  const backend = (
    bench?.backend ||
    initialCityStats?.backend ||
    statusText.toLowerCase()
  ).toLowerCase();
  if (!['webgpu', 'webgl2'].includes(backend)) {
    throw Error(`Unexpected Des Moines backend "${backend}" (status="${statusText}")`);
  }
  if (requestedMode !== 'auto' && backend !== requestedMode) {
    throw Error(`Des Moines requested ${requestedMode}, got ${backend}`);
  }
  if (statusText.toLowerCase() !== backend) {
    throw Error(`Des Moines header "${statusText}" disagrees with backend "${backend}"`);
  }
  if (initialCityStats?.backend && initialCityStats.backend.toLowerCase() !== backend) {
    throw Error(`Des Moines cityStats.backend "${initialCityStats.backend}" disagrees with "${backend}"`);
  }

  let actualCull = null;
  if (initialCityStats && typeof initialCityStats.cull === 'boolean') {
    actualCull = initialCityStats.cull;
  }
  if (requireCull) {
    if (actualCull === null) {
      throw Error('Des Moines build does not expose window.cityStats().cull; rebuild with culling hooks or pass --allow-missing-cull');
    }
    if (actualCull !== Boolean(cullFlag)) {
      throw Error(`Des Moines ?cull=${cullFlag} reported cityStats().cull=${actualCull}`);
    }
  }

  let gpu = null;
  if (backend === 'webgpu') {
    const dev = renderer?.backend?.device;
    const info = dev?.adapterInfo;
    if (info) gpu = [info.vendor, info.architecture, info.device, info.description].filter(Boolean).join(' ');
  } else {
    const gl = renderer?.getContext?.();
    if (gl) {
      const ext = gl.getExtension('WEBGL_debug_renderer_info');
      gpu = ext ? gl.getParameter(ext.UNMASKED_RENDERER_WEBGL) : gl.getParameter(gl.RENDERER);
    }
  }

  const readPixel = new Uint8Array(4);
  async function waitGpu() {
    if (backend === 'webgpu') {
      const dev = renderer?.backend?.device;
      if (dev?.queue?.onSubmittedWorkDone) await dev.queue.onSubmittedWorkDone();
    } else {
      const gl = renderer?.getContext?.();
      if (gl) {
        // In Chromium ANGLE Metal, gl.finish() can return without draining the GPU.
        // A 1x1 readPixels on the default framebuffer forces real draw completion.
        gl.finish();
        const prevReadFb = gl.getParameter(gl.READ_FRAMEBUFFER_BINDING);
        if (prevReadFb) gl.bindFramebuffer(gl.READ_FRAMEBUFFER, null);
        gl.readPixels(0, 0, 1, 1, gl.RGBA, gl.UNSIGNED_BYTE, readPixel);
        if (prevReadFb) gl.bindFramebuffer(gl.READ_FRAMEBUFFER, prevReadFb);
      }
    }
  }

  function snapshotPose() {
    const cam = view?.camera;
    if (!cam) return null;
    return {
      eye: cam.position.toArray().map((v) => Number(v.toFixed(4))),
      quat: cam.quaternion.toArray().map((v) => Number(v.toFixed(5))),
      fov: Number(cam.fov.toFixed(4)),
    };
  }

  // Warm up every camera segment so all pipelines, shaders, reflectors and shadow maps compile first.
  for (const frame of pathSpec.warmup) {
    await nextFrame();
    window.shoot(frame.t, true);
    await waitGpu();
  }

  const samples = [];
  let prevRafNow = await nextFrame();
  for (const frame of pathSpec.frames) {
    const rafNow = await nextFrame();
    const intervalMs = rafNow - prevRafNow;
    prevRafNow = rafNow;

    const beforeTotalCalls = renderer?.info?.render?.calls ?? null;
    const t0 = performance.now();
    window.shoot(frame.t, true);
    const tSubmit = performance.now();

    if (syncMode === 'gpu') await waitGpu();
    const tDone = performance.now();

    const cs = typeof window.cityStats === 'function' ? window.cityStats() : null;
    const rInfo = renderer?.info?.render || null;
    const drawCalls = cs?.render?.drawCalls ?? rInfo?.drawCalls ?? null;
    const triangles = cs?.render?.triangles ?? rInfo?.triangles ?? null;
    const renderCalls = cs?.render?.calls ?? rInfo?.frameCalls ?? null;

    if (beforeTotalCalls !== null && rInfo && rInfo.calls <= beforeTotalCalls) {
      throw Error(`Des Moines frame ${frame.index} (t=${frame.t}) did not issue a draw`);
    }
    if (drawCalls !== null && drawCalls <= 0) {
      throw Error(`Des Moines frame ${frame.index} (t=${frame.t}) reported ${drawCalls} drawCalls`);
    }

    const shootMs = tSubmit - t0;
    const gpuWaitMs = syncMode === 'gpu' ? tDone - tSubmit : null;
    const totalMs = syncMode === 'gpu' ? tDone - t0 : shootMs;

    samples.push({
      frame: frame.index,
      segment: frame.segment,
      t: frame.t,
      shootMs,
      frameCpuMs: shootMs,
      gpuWaitMs,
      totalMs,
      intervalMs,
      renderCalls,
      drawCalls,
      triangles,
      cullStats: cs,
      pose: snapshotPose(),
    });
  }

  // Drain any queued GPU work at the end of a raf-mode pass.
  if (syncMode !== 'gpu') await waitGpu();

  const canvas = renderer?.domElement || document.querySelector('canvas');
  return {
    scene: 'des-moines',
    requestedMode,
    actualBackend: backend,
    headerText: statusText,
    gpu,
    isolated: crossOriginIsolated,
    canvas: canvas ? {width: canvas.width, height: canvas.height} : null,
    dpr: devicePixelRatio,
    cullRequested: Boolean(cullFlag),
    cullVerified: actualCull === Boolean(cullFlag),
    actualCull,
    syncMode,
    samples,
  };
}

// Browser-side helper injected inside page.evaluate for Metropolis.
async function runMetropolisInPage({pathSpec, requestedMode, cullFlag, syncMode, requireCull}) {
  const {metro} = window;
  if (!metro?.host) throw Error('Metropolis test page did not expose window.metro.host');
  const {host, timings} = metro;
  const renderer = host.renderer();
  if (!renderer) throw Error('Metropolis host did not expose renderer()');

  const backend = (host.stats.backend || '').toLowerCase();
  const readyAttr = (document.documentElement.dataset.ready || '').toLowerCase();
  const headerText = (document.querySelector('#backend')?.textContent || '').trim();
  if (!['webgpu', 'webgl2'].includes(backend)) {
    throw Error(`Unexpected Metropolis backend "${backend}"`);
  }
  if (requestedMode !== 'auto' && backend !== requestedMode) {
    throw Error(`Metropolis requested ${requestedMode}, got ${backend}`);
  }
  if (readyAttr !== backend) {
    throw Error(`Metropolis data-ready "${readyAttr}" disagrees with backend "${backend}"`);
  }
  const expectedPrefix = backend === 'webgpu' ? 'WebGPU' : 'WebGL 2';
  if (!headerText.startsWith(expectedPrefix)) {
    throw Error(`Metropolis header "${headerText}" disagrees with backend "${backend}"`);
  }

  const readCullStats = () => {
    if (typeof metro.cullStats === 'function') return metro.cullStats();
    if (typeof window.cityStats === 'function') return window.cityStats();
    return host.stats.cull ?? null;
  };

  let actualCull = null;
  if (typeof metro.cull === 'boolean') actualCull = metro.cull;
  else {
    const cs = readCullStats();
    if (cs && typeof cs.cull === 'boolean') actualCull = cs.cull;
    else if (cs && typeof cs.enabled === 'boolean') actualCull = cs.enabled;
  }
  if (requireCull) {
    if (actualCull === null) {
      throw Error('Metropolis build does not expose window.metro.cull; rebuild with culling hooks or pass --allow-missing-cull');
    }
    if (actualCull !== Boolean(cullFlag)) {
      throw Error(`Metropolis ?cull=${cullFlag} reported metro.cull=${actualCull}`);
    }
  }

  let gpu = null;
  if (backend === 'webgpu') {
    const info = renderer.backend?.device?.adapterInfo;
    if (info) gpu = [info.vendor, info.architecture, info.device, info.description].filter(Boolean).join(' ');
  } else {
    const gl = renderer.getContext();
    if (gl) {
      const ext = gl.getExtension('WEBGL_debug_renderer_info');
      gpu = ext ? gl.getParameter(ext.UNMASKED_RENDERER_WEBGL) : gl.getParameter(gl.RENDERER);
    }
  }

  const readPixel = new Uint8Array(4);
  async function waitGpu() {
    if (backend === 'webgpu') {
      const dev = renderer.backend?.device;
      if (dev?.queue?.onSubmittedWorkDone) await dev.queue.onSubmittedWorkDone();
    } else {
      const gl = renderer.getContext();
      if (gl) {
        gl.finish();
        const prevReadFb = gl.getParameter(gl.READ_FRAMEBUFFER_BINDING);
        if (prevReadFb) gl.bindFramebuffer(gl.READ_FRAMEBUFFER, null);
        gl.readPixels(0, 0, 1, 1, gl.RGBA, gl.UNSIGNED_BYTE, readPixel);
        if (prevReadFb) gl.bindFramebuffer(gl.READ_FRAMEBUFFER, prevReadFb);
      }
    }
  }

  // Ensure paused mode and settle any pending initial RAF before hooking timings.push.
  host.pause(true);
  await new Promise((resolve) => requestAnimationFrame(resolve));
  await waitGpu();

  // Hook timings.push once so each driven frame resolves synchronously right after
  // scene-host.mjs finishes renderer.render(scene, camera) for that exact frame.
  let pendingResolve = null;
  const origPush = timings.push.bind(timings);
  timings.push = function (...items) {
    const out = origPush(...items);
    if (pendingResolve && items.length) {
      const resolve = pendingResolve;
      pendingResolve = null;
      resolve({
        timing: items[items.length - 1],
        renderEndMs: performance.now(),
        renderInfo: {...renderer.info.render},
        cullStats: readCullStats(),
      });
    }
    return out;
  };

  function driveFrame(frame) {
    const prevFrameCount = host.stats.frameCount;
    const prevTick = host.stats.summary.tick;
    const prevTimingsLen = timings.length;
    renderer.info.autoReset = false;
    renderer.info.reset();

    const waitDraw = new Promise((resolve, reject) => {
      pendingResolve = resolve;
      const timer = setTimeout(() => {
        if (pendingResolve === resolve) {
          pendingResolve = null;
          reject(Error(`Metropolis frame ${frame.index} (${frame.segment}) timed out waiting for draw`));
        }
      }, 30000);
      const orig = pendingResolve;
      pendingResolve = (val) => {
        clearTimeout(timer);
        orig(val);
      };
    });

    host.focus(frame.eye, frame.target);
    if (frame.stepTick) {
      if (!host.command(7, 0)) {
        throw Error(`Metropolis frame ${frame.index}: step command rejected`);
      }
    }
    return waitDraw.then((committed) => {
      const st = host.stats;
      if (st.stopped) throw Error(`Metropolis stopped during frame ${frame.index}`);
      if (st.frameCount !== prevFrameCount + 1) {
        throw Error(`Metropolis frame ${frame.index}: expected frameCount ${prevFrameCount + 1}, got ${st.frameCount}`);
      }
      if (timings.length !== prevTimingsLen + 1) {
        throw Error(`Metropolis frame ${frame.index}: timings length mismatch`);
      }
      const expectedTick = prevTick + (frame.stepTick ? 1 : 0);
      if (st.summary.tick !== expectedTick) {
        throw Error(`Metropolis frame ${frame.index}: expected tick ${expectedTick}, got ${st.summary.tick}`);
      }
      if (committed.renderInfo.drawCalls <= 0) {
        throw Error(`Metropolis frame ${frame.index} reported ${committed.renderInfo.drawCalls} drawCalls`);
      }
      const actualEye = host.view.camera.position.toArray();
      const clampDiff = Math.max(...actualEye.map((v, k) => Math.abs(v - frame.eye[k])));
      if (clampDiff > 0.05) {
        throw Error(`Metropolis frame ${frame.index} camera was clamped by OrbitControls (diff=${clampDiff.toFixed(3)})`);
      }
      return {committed, stats: st};
    });
  }

  try {
    // Warm up every camera region before timing starts.
    for (const frame of pathSpec.warmup) {
      await driveFrame(frame);
      await waitGpu();
    }

    const beforeStats = host.stats;
    const samples = [];
    let prevNow = timings.at(-1)?.now ?? null;

    for (const frame of pathSpec.frames) {
      const {committed, stats} = await driveFrame(frame);
      if (syncMode === 'gpu') await waitGpu();
      const tDone = performance.now();

      const {timing, renderEndMs, renderInfo, cullStats} = committed;
      const frameCpuMs = timing.cpu + timing.submit;
      const gpuWaitMs = syncMode === 'gpu' ? Math.max(0, tDone - renderEndMs) : null;
      const totalMs = syncMode === 'gpu' ? frameCpuMs + gpuWaitMs : frameCpuMs;
      const intervalMs = prevNow !== null ? timing.now - prevNow : null;
      prevNow = timing.now;

      if (stats.summary.cars !== 2048 || stats.memoryBytes !== beforeStats.memoryBytes) {
        throw Error(`Metropolis invariants drifted at frame ${frame.index}`);
      }

      const cam = host.view.camera;
      samples.push({
        frame: frame.index,
        segment: frame.segment,
        tick: stats.summary.tick,
        cpuMs: timing.cpu,
        generationMs: timing.generation,
        validationMs: timing.validation,
        submitMs: timing.submit,
        frameCpuMs,
        gpuWaitMs,
        totalMs,
        intervalMs,
        stepMs: stats.stepMs,
        bytes: timing.bytes,
        renderCalls: renderInfo.frameCalls ?? renderInfo.calls,
        drawCalls: renderInfo.drawCalls,
        triangles: renderInfo.triangles,
        cullStats,
        pose: {
          eye: cam.position.toArray().map((v) => Number(v.toFixed(4))),
          quat: cam.quaternion.toArray().map((v) => Number(v.toFixed(5))),
          fov: Number(cam.fov.toFixed(4)),
        },
      });
    }

    if (syncMode !== 'gpu') await waitGpu();

    const endSummary = host.stats.summary;
    const canvas = renderer.domElement;
    return {
      scene: 'metropolis',
      requestedMode,
      actualBackend: backend,
      headerText,
      gpu,
      isolated: crossOriginIsolated,
      canvas: {width: canvas.width, height: canvas.height},
      dpr: devicePixelRatio,
      cullRequested: Boolean(cullFlag),
      cullVerified: actualCull === Boolean(cullFlag),
      actualCull,
      syncMode,
      simEnd: {
        tick: endSummary.tick,
        cars: endSummary.cars,
        digestLo: endSummary.digest_lo,
        digestHi: endSummary.digest_hi,
      },
      samples,
    };
  } finally {
    timings.push = origPush;
  }
}

async function runSinglePage(browser, baseUrl, scene, pathSpec, {requestedMode, cullFlag, config}) {
  const context = await browser.newContext({
    viewport: config.viewport,
    deviceScaleFactor: config.dpr,
    reducedMotion: 'reduce',
  });
  const page = await context.newPage();
  const errors = [];
  page.on('pageerror', (e) => errors.push(e.message));
  page.on('console', (msg) => {
    if (msg.type() === 'error') errors.push(msg.text().slice(0, 300));
  });
  await page.route('**/*', (route) => {
    const reqUrl = route.request().url();
    if (reqUrl.startsWith(baseUrl) || reqUrl.startsWith('data:') || reqUrl.startsWith('blob:')) {
      return route.continue();
    }
    return route.abort();
  });

  try {
    const url = scene === 'des-moines'
      ? `${baseUrl}/des-moines?capture&clean&renderer=${requestedMode}&cull=${cullFlag}`
      : `${baseUrl}/metropolis?paused=1&renderer=${requestedMode}&cull=${cullFlag}`;
    await page.goto(url, {waitUntil: 'domcontentloaded', timeout: 120000});

    let raw;
    if (scene === 'des-moines') {
      await page.waitForFunction(() => typeof window.shoot === 'function' && document.body.classList.contains('ready'), null, {
        timeout: 120000,
      });
      raw = await page.evaluate(runDesMoinesInPage, {
        pathSpec,
        requestedMode,
        cullFlag,
        syncMode: config.sync,
        requireCull: config.requireCull,
      });
    } else {
      await page.waitForFunction(
        () => document.documentElement.dataset.ready || !document.querySelector('#failure')?.hidden,
        null,
        {timeout: 120000},
      );
      const failure = await page.locator('#failure p').textContent();
      assert.equal(failure, '', `Metropolis failed to start: ${failure}`);
      raw = await page.evaluate(runMetropolisInPage, {
        pathSpec,
        requestedMode,
        cullFlag,
        syncMode: config.sync,
        requireCull: config.requireCull,
      });
    }
    assert.deepEqual(errors, [], `${scene} (${requestedMode}, cull=${cullFlag}) console/page errors: ${errors.join('; ')}`);
    const {samples, ...meta} = raw;
    return {...meta, summary: summarizeRun(samples), samples};
  } finally {
    await context.close();
  }
}

export async function runCityBench(config, {log = (msg) => console.error(msg)} = {}) {
  const htmlBuffers = {};
  const artifacts = {};
  for (const scene of config.scenes) {
    const filePath = config.htmlPaths[scene];
    if (!existsSync(filePath)) {
      const cmd = scene === 'des-moines'
        ? 'npm --prefix examples/web-graphics run des-moines'
        : 'npm --prefix examples/web-graphics run metropolis';
      throw Error(`Missing ${filePath}. Build it first:\n  ${cmd}`);
    }
    const buf = readFileSync(filePath);
    htmlBuffers[scene] = buf;
    artifacts[scene] = {path: filePath, bytes: buf.byteLength, sha256: sha256(buf)};
  }

  const paths = {
    'des-moines': buildDesMoinesPath({warmup: config.warmup, frames: config.frames}),
    metropolis: buildMetropolisPath({warmup: config.warmup, frames: config.frames}),
  };

  const server = createServer((req, res) => {
    const route = (req.url || '/').split('?')[0];
    const headers = {
      'Content-Type': 'text/html; charset=utf-8',
      'Cache-Control': 'no-store',
      'Cross-Origin-Opener-Policy': 'same-origin',
      'Cross-Origin-Embedder-Policy': 'require-corp',
    };
    if (route === '/des-moines' && htmlBuffers['des-moines']) {
      return res.writeHead(200, headers).end(htmlBuffers['des-moines']);
    }
    if (route === '/metropolis' && htmlBuffers.metropolis) {
      return res.writeHead(200, headers).end(htmlBuffers.metropolis);
    }
    res.writeHead(404).end();
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  const baseUrl = `http://127.0.0.1:${server.address().port}`;

  let browser;
  try {
    browser = await openBrowser();
    const env = {
      os: [platform(), release(), arch()].join(' '),
      cpu: cpus()[0]?.model || 'unknown',
      browser: browser.browserType().name(),
      browserVersion: browser.version(),
    };
    const results = [];

    for (const scene of config.scenes) {
      const pathSpec = paths[scene];
      for (const requestedMode of config.renderers) {
        const rounds = [];
        let actualBackend = null;
        let gpu = null;
        let headerText = null;
        let isolated = null;

        for (let r = 0; r < config.rounds; r++) {
          const order = r % 2 === 0 ? [0, 1] : [1, 0];
          const pair = {};
          for (const cullFlag of order) {
            log(`[city-bench] ${scene} renderer=${requestedMode} round=${r + 1}/${config.rounds} cull=${cullFlag}`);
            const run = await runSinglePage(browser, baseUrl, scene, pathSpec, {
              requestedMode,
              cullFlag,
              config,
            });
            actualBackend ??= run.actualBackend;
            gpu ??= run.gpu;
            headerText ??= run.headerText;
            isolated ??= run.isolated;
            assert.equal(run.actualBackend, actualBackend, `${scene} backend changed mid-benchmark`);
            pair[cullFlag === 0 ? 'cull0' : 'cull1'] = run;
          }

          const poseCheck = verifyPairedPoses(pair.cull0.samples, pair.cull1.samples);
          if (scene === 'metropolis') {
            assert.deepEqual(
              pair.cull0.simEnd,
              pair.cull1.simEnd,
              `Metropolis simulation state diverged between cull=0 and cull=1 in round ${r + 1}`,
            );
          }

          // Drop raw per-frame arrays from persisted round payloads after verification & summarization.
          const strip = ({samples, ...rest}) => rest;
          rounds.push({
            round: r + 1,
            order: order.map((c) => `cull=${c}`),
            poseCheck,
            cull0: strip(pair.cull0),
            cull1: strip(pair.cull1),
          });
        }

        const paired = summarizePairedRounds(rounds);
        results.push({
          scene,
          requestedMode,
          actualBackend,
          headerText,
          gpu,
          isolated,
          pathDigest: pathSpec.digest,
          warmupFrames: pathSpec.warmup.length,
          measuredFrames: pathSpec.frames.length,
          rounds,
          paired,
        });
      }
    }

    const report = {
      schemaVersion: 1,
      timestamp: new Date().toISOString(),
      env,
      config: {
        scenes: config.scenes,
        renderers: config.renderers,
        rounds: config.rounds,
        warmup: config.warmup,
        frames: config.frames,
        viewport: config.viewport,
        dpr: config.dpr,
        sync: config.sync,
        requireCull: config.requireCull,
      },
      artifacts,
      results,
    };

    if (config.out) {
      writeFileSync(config.out, JSON.stringify(report, null, 2) + '\n');
    }
    return report;
  } finally {
    server.close();
    await browser?.close();
  }
}

if (process.argv[1] && realpathSync(process.argv[1]) === import.meta.filename) {
  const config = parseCliArgs();
  const report = await runCityBench(config);
  if (config.json) {
    console.log(JSON.stringify(report, null, 2));
  } else {
    console.log(formatMarkdownReport(report));
  }
}
