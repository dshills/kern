// Repeatable Des Moines render-mode visual comparison and GPU-synchronized
// timing verification in real Chrome via Playwright.
//
// Prerequisites (from repository root):
//   npm --prefix examples/web-graphics run des-moines
//
// Examples:
//   node tests/web-graphics/kern-render.browser.mjs
//   node tests/web-graphics/kern-render.browser.mjs --backend webgpu --variant materials
//   node tests/web-graphics/kern-render.browser.mjs --baseline atmosphere --variant volumetric
//   node tests/web-graphics/kern-render.browser.mjs --backends webgpu,webgl2 --variants materials,volumetric,all
//   node tests/web-graphics/kern-render.browser.mjs --out-dir /tmp/kern-render
import assert from 'node:assert/strict';
import {pathToFileURL} from 'node:url';
import {existsSync, mkdirSync, writeFileSync} from 'node:fs';
import {join, resolve} from 'node:path';
import {withBrowser} from '../../examples/web-graphics/test/launch.mjs';
import {
  assertNoRendererErrors,
  assertNonBlank,
  assertPoseMatch,
  assertProbesForMode,
  assertVariantDiffs,
  buildDesMoinesUrl,
  compareImagePixels,
  computeImageStats,
  formatConsoleReport,
  parseCliArgs,
  shouldCompareVolumetricToAtmosphere,
  summarizeTimingDelta,
  summarizeTimings,
  usageText,
} from './kern-render-lib.mjs';

const ROOT = resolve(import.meta.dirname, '../..');
const DEFAULT_HTML = resolve(ROOT, 'dist/des-moines/index.html');

// Capture WebGPU uncaptured validation errors and unexpected device loss.
function installGpuErrorHooks() {
  window.__kernRenderDeviceErrors = [];
  window.__kernRenderClosing = false;
  if (!window.GPUAdapter?.prototype?.requestDevice) return;
  const originalRequestDevice = GPUAdapter.prototype.requestDevice;
  GPUAdapter.prototype.requestDevice = async function (...args) {
    const device = await originalRequestDevice.apply(this, args);
    device.addEventListener('uncapturederror', (event) => {
      const msg = event?.error?.message || String(event?.error || 'unknown GPU error');
      window.__kernRenderDeviceErrors.push(`uncapturederror: ${msg}`);
    });
    device.lost.then((info) => {
      if (window.__kernRenderClosing) return;
      if (info?.reason === 'destroyed') return;
      window.__kernRenderDeviceErrors.push(
        `device.lost (${info?.reason || 'unknown'}): ${info?.message || ''}`.trim(),
      );
    });
    return device;
  };
}

// Executed inside the Des Moines page once window.shoot & window.desMoinesBench are ready.
async function runRenderPassInPage({
  renderMode,
  requestedBackend,
  shots,
  viewport,
  samples,
  warmup,
}) {
  const nextFrame = () => new Promise((resolveFrame) => requestAnimationFrame(resolveFrame));
  const bench = window.desMoinesBench || null;
  const renderer = bench?.renderer || null;
  const view = bench?.view || null;
  if (!renderer) {
    throw Error('Des Moines capture page did not expose window.desMoinesBench.renderer');
  }
  if (typeof window.shoot !== 'function') {
    throw Error('Des Moines capture page did not expose window.shoot(t, true)');
  }
  if (typeof window.cityStats !== 'function') {
    throw Error('Des Moines capture page did not expose window.cityStats()');
  }

  const statusText = (document.querySelector('#status')?.textContent || '').trim();
  const initialStats = window.cityStats();
  const actualBackend = (
    bench?.backend ||
    initialStats?.backend ||
    statusText
  ).toLowerCase();

  if (!['webgpu', 'webgl2'].includes(actualBackend)) {
    throw Error(`Unexpected Des Moines backend "${actualBackend}" (status="${statusText}")`);
  }
  if (requestedBackend !== 'auto' && actualBackend !== requestedBackend) {
    throw Error(`Requested backend "${requestedBackend}", got "${actualBackend}"`);
  }
  if (statusText.toLowerCase() !== actualBackend) {
    throw Error(`Header #status "${statusText}" disagrees with backend "${actualBackend}"`);
  }
  if (initialStats?.backend && initialStats.backend.toLowerCase() !== actualBackend) {
    throw Error(`cityStats().backend "${initialStats.backend}" disagrees with "${actualBackend}"`);
  }

  function verifyRenderMode(stats, context) {
    const reported = stats?.renderMode;
    if (reported === undefined || reported === null) {
      throw Error(
        `Des Moines ${context} did not expose window.cityStats().renderMode (expected "${renderMode}")`,
      );
    }
    if (typeof reported !== 'string' || !reported.trim()) {
      throw Error(
        `Des Moines ${context} reported invalid window.cityStats().renderMode (${JSON.stringify(reported)})`,
      );
    }
    if (reported !== renderMode) {
      throw Error(
        `Des Moines ${context} reported renderMode="${reported}", expected "${renderMode}"`,
      );
    }
    return reported;
  }

  const reportedRenderMode = verifyRenderMode(initialStats, 'startup');

  function snapshotProbes(probes) {
    if (!probes || typeof probes !== 'object' || Array.isArray(probes)) {
      return probes === undefined ? null : probes;
    }
    return {cells: probes.cells, hits: probes.hits, ms: probes.ms};
  }

  const initialProbes = snapshotProbes(initialStats?.probes);
  const probeSamples = [{context: 'startup', probes: initialProbes}];

  let gpu = null;
  if (actualBackend === 'webgpu') {
    const info = renderer.backend?.device?.adapterInfo;
    if (info) {
      gpu = [info.vendor, info.architecture, info.device, info.description]
        .filter(Boolean)
        .join(' ');
    }
  } else {
    const gl = renderer.getContext?.();
    if (gl) {
      const ext = gl.getExtension('WEBGL_debug_renderer_info');
      gpu = ext ? gl.getParameter(ext.UNMASKED_RENDERER_WEBGL) : gl.getParameter(gl.RENDERER);
    }
  }

  const glErrors = [];
  function checkGlErrors(stage) {
    if (actualBackend !== 'webgl2') return;
    const gl = renderer.getContext?.();
    if (!gl) return;
    if (gl.isContextLost?.()) {
      glErrors.push(`${stage}: WebGL2 context lost`);
      return;
    }
    let guard = 0;
    while (guard++ < 16) {
      const err = gl.getError();
      if (err === gl.NO_ERROR) break;
      glErrors.push(`${stage}: gl.getError()=0x${err.toString(16)}`);
    }
  }

  const readPixel = new Uint8Array(4);
  async function waitGpu() {
    if (actualBackend === 'webgpu') {
      const dev = renderer.backend?.device;
      await dev.queue.onSubmittedWorkDone();
    } else {
      const gl = renderer.getContext();
      // In Chromium ANGLE Metal, gl.finish() alone can return without draining.
      // A 1x1 readPixels on the default framebuffer enforces full draw completion.
      gl.finish();
      const prevReadFb = gl.getParameter(gl.READ_FRAMEBUFFER_BINDING);
      if (prevReadFb) gl.bindFramebuffer(gl.READ_FRAMEBUFFER, null);
      gl.readPixels(0, 0, 1, 1, gl.RGBA, gl.UNSIGNED_BYTE, readPixel);
      if (prevReadFb) gl.bindFramebuffer(gl.READ_FRAMEBUFFER, prevReadFb);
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

  // Drain initial startup work and clear any pre-existing GL error state after inspecting it.
  await waitGpu();
  checkGlErrors('startup');

  // Warmup: compile all shaders, pipelines, shadow maps, and river reflectors first.
  for (let pass = 0; pass < warmup; pass++) {
    for (const shot of shots) {
      await nextFrame();
      window.shoot(shot.t, true);
      await waitGpu();
    }
  }
  checkGlErrors('warmup');

  // WebGL reads one pixel to drain the GPU. Full captures follow the timed loop.
  const samplesByShot = shots.map(() => []);
  for (let pass = 0; pass < samples; pass++) {
    for (let s = 0; s < shots.length; s++) {
      const shot = shots[s];
      await nextFrame();
      const beforeTotalCalls = renderer.info?.render?.calls ?? null;
      const t0 = performance.now();
      window.shoot(shot.t, true);
      const tSubmit = performance.now();
      await waitGpu();
      const tDone = performance.now();

      const stats = window.cityStats();
      verifyRenderMode(stats, `timing pass ${pass + 1} shot ${shot.name}`);
      probeSamples.push({
        context: `timing pass ${pass + 1} shot ${shot.name}`,
        probes: snapshotProbes(stats?.probes),
      });
      const rInfo = renderer.info?.render || null;
      const drawCalls = stats?.render?.drawCalls ?? rInfo?.drawCalls ?? null;
      const triangles = stats?.render?.triangles ?? rInfo?.triangles ?? null;
      const renderCalls = stats?.render?.calls ?? rInfo?.frameCalls ?? null;

      if (beforeTotalCalls !== null && rInfo && rInfo.calls <= beforeTotalCalls) {
        throw Error(`Shot ${shot.name} (t=${shot.t}) did not submit a render call`);
      }
      if (drawCalls !== null && drawCalls <= 0) {
        throw Error(`Shot ${shot.name} (t=${shot.t}) reported ${drawCalls} drawCalls`);
      }

      samplesByShot[s].push({
        pass: pass + 1,
        cpuMs: tSubmit - t0,
        gpuWaitMs: tDone - tSubmit,
        totalMs: tDone - t0,
        renderCalls,
        drawCalls,
        triangles,
      });
    }
  }
  checkGlErrors('timing');

  // Separate visual capture pass: copy synchronously right after shoot(t, true) so
  // WebGL2 drawing buffers and WebGPU swap-chain images are always valid.
  const copyCanvas = document.createElement('canvas');
  copyCanvas.width = viewport.width;
  copyCanvas.height = viewport.height;
  const copyCtx = copyCanvas.getContext('2d', {alpha: false, willReadFrequently: true});

  const capturedShots = [];
  for (let s = 0; s < shots.length; s++) {
    const shot = shots[s];
    await nextFrame();
    const canvas = window.shoot(shot.t, true);
    copyCtx.drawImage(canvas, 0, 0, viewport.width, viewport.height);
    const pose = snapshotPose();
    const stats = window.cityStats();
    verifyRenderMode(stats, `capture shot ${shot.name}`);
    probeSamples.push({
      context: `capture shot ${shot.name}`,
      probes: snapshotProbes(stats?.probes),
    });
    await waitGpu();
    checkGlErrors(`capture ${shot.name}`);

    const rgba = copyCtx.getImageData(0, 0, viewport.width, viewport.height).data;
    const imageStats = window.__kernComputeImageStats(rgba, viewport.width, viewport.height);
    const pngDataUrl = copyCanvas.toDataURL('image/png');

    capturedShots.push({
      name: shot.name,
      t: shot.t,
      pose,
      render: stats?.render || null,
      imageStats,
      timingSamples: samplesByShot[s],
      pngDataUrl,
    });
  }

  // Compare adjacent frames and hard cuts against the original caster
  // batches. Keep camera and mirror culling identical on both paths.
  // Run after timing so the extra uploads cannot affect measurements.
  if (renderMode === 'all' || renderMode === 'lighting') {
    const scene = view.scene;
    const update = scene.onBeforeRender;
    const count = actualBackend === 'webgpu' ? 3 : 2;
    const pixels = (t) => {
      copyCtx.drawImage(window.shoot(t, true), 0, 0, viewport.width, viewport.height);
      return copyCtx.getImageData(0, 0, viewport.width, viewport.height).data;
    };
    const times = [16.5, 16.5 + 1 / 60, 43, 43 + 1 / 60, 56];
    let culledTriangles = 0;
    let originalTriangles = 0;
    // Three advances frame IDs with the browser clock. Synchronous draws
    // could otherwise reuse the same shadow maps for the entire sequence.
    const frames = [];
    for (const t of times) {
      await nextFrame();
      frames.push(pixels(t));
      const stats = window.cityStats();
      probeSamples.push({
        context: `shadow comparison culled t=${t}`,
        probes: snapshotProbes(stats?.probes),
      });
      await waitGpu();
      culledTriangles += stats.render.triangles;
      for (let i = 0; i < count; i++) {
        const pass = stats['shadow' + i];
        if (!pass?.queries || pass.fallbacks) throw Error('Inactive shadow hierarchy ' + i);
      }
    }
    try {
      scene.onBeforeRender = function (driver, world, camera, ...rest) {
        if (!camera.isOrthographicCamera) update.call(this, driver, world, camera, ...rest);
      };
      for (const [i, t] of times.entries()) {
        await nextFrame();
        const reference = pixels(t);
        const refStats = window.cityStats();
        probeSamples.push({
          context: `shadow comparison reference t=${t}`,
          probes: snapshotProbes(refStats?.probes),
        });
        originalTriangles += refStats.render.triangles;
        await waitGpu();
        // Match the film test's one-code-value allowance for GPU rounding.
        let peak = 0;
        for (let j = 0; j < reference.length; j++) {
          peak = Math.max(peak, Math.abs(reference[j] - frames[i][j]));
        }
        if (peak > 1) throw Error('Shadow mismatch at ' + t + ', peak channel difference ' + peak);
      }
    } finally {
      scene.onBeforeRender = update;
    }
    if (!(culledTriangles < originalTriangles)) throw Error('Shadow triangles ' + culledTriangles + ' vs ' + originalTriangles);
    await waitGpu();
    checkGlErrors('shadow comparison');
  }

  return {
    renderMode,
    reportedRenderMode,
    requestedBackend,
    actualBackend,
    gpu,
    probes: initialProbes,
    probeSamples,
    deviceErrors: [...(window.__kernRenderDeviceErrors || [])],
    glErrors,
    shots: capturedShots,
  };
}

// Executed inside a reusable blank decoder page to compare lossless PNGs and
// optionally emit a 4x-amplified visual diff PNG.
async function comparePngPairInPage({baseUrl, varUrl, width, height, emitDiffPng}) {
  const canvas = document.createElement('canvas');
  canvas.width = width;
  canvas.height = height;
  const ctx = canvas.getContext('2d', {willReadFrequently: true});

  async function decodeRgba(src) {
    const img = new Image();
    img.src = src;
    await img.decode();
    ctx.clearRect(0, 0, width, height);
    ctx.drawImage(img, 0, 0, width, height);
    return new Uint8ClampedArray(ctx.getImageData(0, 0, width, height).data);
  }

  const baseRgba = await decodeRgba(baseUrl);
  const varRgba = await decodeRgba(varUrl);
  const diff = window.__kernCompareImagePixels(baseRgba, varRgba, width, height);

  let diffPngDataUrl = null;
  if (emitDiffPng) {
    const out = ctx.createImageData(width, height);
    const dst = out.data;
    for (let i = 0; i < baseRgba.length; i += 4) {
      dst[i] = Math.min(255, Math.abs(varRgba[i] - baseRgba[i]) * 4);
      dst[i + 1] = Math.min(255, Math.abs(varRgba[i + 1] - baseRgba[i + 1]) * 4);
      dst[i + 2] = Math.min(255, Math.abs(varRgba[i + 2] - baseRgba[i + 2]) * 4);
      dst[i + 3] = 255;
    }
    ctx.putImageData(out, 0, 0);
    diffPngDataUrl = canvas.toDataURL('image/png');
  }

  return {diff, diffPngDataUrl};
}

function pngBufferFromDataUrl(dataUrl) {
  const prefix = 'data:image/png;base64,';
  assert.ok(dataUrl.startsWith(prefix), 'Expected PNG data URL');
  return Buffer.from(dataUrl.slice(prefix.length), 'base64');
}

function sanitizeFileToken(value) {
  return String(value).replace(/[^a-zA-Z0-9._-]+/g, '_');
}

async function captureRenderMode(browser, baseUrl, {renderMode, backend, config}) {
  const context = await browser.newContext({
    viewport: config.viewport,
    deviceScaleFactor: 1,
  });
  const page = await context.newPage();
  const pageErrors = [];
  const consoleErrors = [];
  page.on('pageerror', (err) => pageErrors.push(err.message));
  page.on('console', (msg) => {
    if (msg.type() === 'error') consoleErrors.push(msg.text());
  });

  try {
    await page.addInitScript(installGpuErrorHooks);
    const url = buildDesMoinesUrl(baseUrl, {renderMode, backend});
    await page.goto(url, {waitUntil: 'domcontentloaded'});
    await page.waitForFunction(
      () => typeof window.shoot === 'function' || !['LOADING', 'WEBGPU', 'WEBGL2'].includes(
        document.querySelector('#status')?.textContent.trim(),
      ),
      null,
      {timeout: 120000},
    );
    const status = await page.locator('#status').textContent();
    assert.ok(['WEBGPU', 'WEBGL2'].includes(status), renderMode + ' startup failed: ' + status);
    await page.evaluate(`window.__kernComputeImageStats = ${computeImageStats.toString()};`);

    const raw = await page.evaluate(runRenderPassInPage, {
      renderMode,
      requestedBackend: backend,
      shots: config.shots,
      viewport: config.viewport,
      samples: config.samples,
      warmup: config.warmup,
    });

    await page.evaluate(() => {
      window.__kernRenderClosing = true;
    });

    const label = `des-moines ${backend}/${raw.actualBackend} render=${renderMode}`;
    assertNoRendererErrors(
      {
        pageErrors,
        consoleErrors,
        deviceErrors: raw.deviceErrors,
        glErrors: raw.glErrors,
      },
      label,
    );
    assertProbesForMode(renderMode, raw.probeSamples, label);

    const pngs = new Map();
    const allTimingSamples = [];
    const shots = raw.shots.map((shot) => {
      assertNonBlank(shot.imageStats, `${label} ${shot.name}(t=${shot.t})`);
      pngs.set(shot.t, shot.pngDataUrl);
      allTimingSamples.push(...shot.timingSamples);
      return {
        name: shot.name,
        t: shot.t,
        pose: shot.pose,
        render: shot.render,
        imageStats: shot.imageStats,
        timings: summarizeTimings(shot.timingSamples),
        samples: shot.timingSamples,
      };
    });

    if (shots.length > 1) {
      assert.equal(
        new Set(pngs.values()).size,
        shots.length,
        `${label}: camera did not advance across fixed timestamps`,
      );
    }

    if (config.outDir) {
      for (const shot of shots) {
        const filename = [
          sanitizeFileToken(raw.actualBackend),
          sanitizeFileToken(renderMode),
          sanitizeFileToken(shot.name),
          `t${sanitizeFileToken(shot.t)}`,
        ].join('-') + '.png';
        writeFileSync(join(config.outDir, filename), pngBufferFromDataUrl(pngs.get(shot.t)));
      }
    }

    return {
      renderMode,
      reportedRenderMode: raw.reportedRenderMode,
      requestedBackend: backend,
      actualBackend: raw.actualBackend,
      gpu: raw.gpu,
      probes: raw.probes,
      timings: summarizeTimings(allTimingSamples),
      shots,
      pngs,
    };
  } finally {
    await context.close();
  }
}

async function compareCapturedModes(decoder, baseCapture, varCapture, config) {
  const shotDiffs = [];
  const comparedShots = [];
  for (let i = 0; i < config.shots.length; i++) {
    const baseShot = baseCapture.shots[i];
    const varShot = varCapture.shots[i];
    const pairLabel = `${varCapture.actualBackend} ${baseCapture.renderMode}->${varCapture.renderMode} ${baseShot.name}(t=${baseShot.t})`;
    assertPoseMatch(baseShot.pose, varShot.pose, pairLabel);

    const {diff, diffPngDataUrl} = await decoder.evaluate(comparePngPairInPage, {
      baseUrl: baseCapture.pngs.get(baseShot.t),
      varUrl: varCapture.pngs.get(varShot.t),
      width: config.viewport.width,
      height: config.viewport.height,
      emitDiffPng: !!config.outDir,
    });

    if (config.outDir && diffPngDataUrl) {
      const diffFile = [
        sanitizeFileToken(varCapture.actualBackend),
        'diff',
        sanitizeFileToken(baseCapture.renderMode),
        'vs',
        sanitizeFileToken(varCapture.renderMode),
        sanitizeFileToken(baseShot.name),
        `t${sanitizeFileToken(baseShot.t)}`,
      ].join('-') + '.png';
      writeFileSync(join(config.outDir, diffFile), pngBufferFromDataUrl(diffPngDataUrl));
    }

    shotDiffs.push({shot: baseShot, diff});
    comparedShots.push({
      ...varShot,
      diff,
    });
  }

  assertVariantDiffs(shotDiffs, {
    baseline: baseCapture.renderMode,
    variant: varCapture.renderMode,
    backend: varCapture.actualBackend,
  });

  return {shotDiffs, comparedShots};
}

export async function runKernRenderSuite(config) {
  const htmlPath = config.html ? resolve(config.html) : DEFAULT_HTML;
  if (!existsSync(htmlPath)) {
    throw Error(
      `Missing Des Moines build at ${htmlPath}. Build it first with: npm --prefix examples/web-graphics run des-moines`,
    );
  }
  if (config.outDir) {
    mkdirSync(config.outDir, {recursive: true});
  }

  const baseUrl = pathToFileURL(htmlPath).href;
  const report = {
    scene: 'des-moines',
    htmlPath,
    viewport: config.viewport,
    samples: config.samples,
    warmup: config.warmup,
    baselineMode: config.baseline,
    variantModes: config.variants,
    outDir: config.outDir ? resolve(config.outDir) : null,
    backends: [],
  };

  await withBrowser(async (browser) => {
    const decoder = await browser.newPage();
    try {
      await decoder.evaluate(
        `window.__kernCompareImagePixels = ${compareImagePixels.toString()};`,
      );

      for (const requestedBackend of config.backends) {
        const baseline = await captureRenderMode(browser, baseUrl, {
          renderMode: config.baseline,
          backend: requestedBackend,
          config,
        });

        const capturedByMode = new Map();
        const variantReports = [];
        for (const variantMode of config.variants) {
          const variant = await captureRenderMode(browser, baseUrl, {
            renderMode: variantMode,
            backend: requestedBackend,
            config,
          });
          assert.equal(
            variant.actualBackend,
            baseline.actualBackend,
            `Backend switched between ${config.baseline} (${baseline.actualBackend}) and ${variantMode} (${variant.actualBackend})`,
          );
          if (variantMode === 'atmosphere' || variantMode === 'volumetric') {
            capturedByMode.set(variantMode, variant);
          }

          const {comparedShots} = await compareCapturedModes(decoder, baseline, variant, config);

          const variantReport = {
            renderMode: variant.renderMode,
            reportedRenderMode: variant.reportedRenderMode,
            probes: variant.probes,
            timings: variant.timings,
            timingDelta: summarizeTimingDelta(baseline.timings, variant.timings),
            shots: comparedShots,
          };
          variantReports.push(variantReport);
        }

        // When both atmosphere and volumetric are captured under another baseline,
        // verify volumetric adds a visible, plausible layer over atmosphere itself.
        if (shouldCompareVolumetricToAtmosphere(config.baseline, config.variants)) {
          const atmosphere = capturedByMode.get('atmosphere');
          const volumetric = capturedByMode.get('volumetric');
          const {comparedShots} = await compareCapturedModes(decoder, atmosphere, volumetric, config);
          const volumetricReport = variantReports.find(r => r.renderMode === 'volumetric');
          if (volumetricReport) {
            volumetricReport.vsAtmosphere = {
              baselineMode: 'atmosphere',
              timingDelta: summarizeTimingDelta(atmosphere.timings, volumetric.timings),
              shots: comparedShots.map(({name, t, diff}) => ({name, t, diff})),
            };
          }
        }

        report.backends.push({
          requestedBackend,
          actualBackend: baseline.actualBackend,
          gpu: baseline.gpu,
          baseline: {
            renderMode: baseline.renderMode,
            reportedRenderMode: baseline.reportedRenderMode,
            probes: baseline.probes,
            timings: baseline.timings,
            shots: baseline.shots,
          },
          variants: variantReports,
        });
      }
    } finally {
      await decoder.close();
    }
  });

  if (config.outDir) {
    writeFileSync(join(config.outDir, 'report.json'), JSON.stringify(report, null, 2));
  }
  if (config.jsonOut) {
    writeFileSync(resolve(config.jsonOut), JSON.stringify(report, null, 2));
  }
  return report;
}

if (import.meta.main) {
  const config = parseCliArgs(process.argv.slice(2));
  if (config.help) {
    console.log(usageText());
    process.exit(0);
  }
  const report = await runKernRenderSuite(config);
  if (config.json) {
    console.log(JSON.stringify(report, null, 2));
  } else {
    console.log(formatConsoleReport(report));
  }
}
