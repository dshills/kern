import assert from 'node:assert/strict';
import test from 'node:test';
import {
  BASELINE_MODE,
  DEFAULT_SHOTS,
  VALID_VARIANTS,
  assertNoRendererErrors,
  assertNonBlank,
  assertPoseMatch,
  assertVariantDiffs,
  buildDesMoinesUrl,
  compareImagePixels,
  computeImageStats,
  formatConsoleReport,
  parseCliArgs,
  summarizeTimingDelta,
  summarizeTimings,
  validateNonBlank,
  validateVariantDiffs,
} from './kern-render-lib.mjs';

function makeSolidRgba(width, height, [r, g, b, a = 255]) {
  const data = new Uint8ClampedArray(width * height * 4);
  for (let i = 0; i < data.length; i += 4) {
    data[i] = r;
    data[i + 1] = g;
    data[i + 2] = b;
    data[i + 3] = a;
  }
  return data;
}

function makeSceneRgba(width, height, {brightness = 0, warmth = 0, contrast = 1} = {}) {
  const data = new Uint8ClampedArray(width * height * 4);
  const clamp = (v) => Math.max(0, Math.min(255, Math.round(v)));
  for (let y = 0; y < height; y++) {
    for (let x = 0; x < width; x++) {
      const idx = (y * width + x) * 4;
      // Sky gradient in top half, textured buildings + river reflection in bottom half.
      let r, g, b;
      if (y < height * 0.45) {
        const u = y / (height * 0.45);
        r = 120 + u * 70;
        g = 155 + u * 55;
        b = 210 + u * 25;
      } else {
        const tower = ((x >> 3) + ((y >> 2) & 1)) % 3;
        const win = (x & 3) === 1 && (y & 3) === 1 ? 45 : 0;
        const base = tower === 0 ? 75 : tower === 1 ? 115 : 55;
        r = base + win + ((x * 5) % 24);
        g = base * 0.92 + win + ((y * 3) % 20);
        b = base * 0.85 + win + ((x + y) % 28);
      }
      r = (r - 128) * contrast + 128 + brightness + warmth;
      g = (g - 128) * contrast + 128 + brightness;
      b = (b - 128) * contrast + 128 + brightness - warmth * 0.7;
      data[idx] = clamp(r);
      data[idx + 1] = clamp(g);
      data[idx + 2] = clamp(b);
      data[idx + 3] = 255;
    }
  }
  return data;
}

test('parseCliArgs defaults and individual variant/backend selection', () => {
  const def = parseCliArgs([], {});
  assert.equal(def.baseline, BASELINE_MODE);
  assert.deepEqual(def.variants, VALID_VARIANTS);
  assert.deepEqual(def.backends, ['auto']);
  assert.deepEqual(def.shots, DEFAULT_SHOTS);
  assert.deepEqual(def.viewport, {width: 640, height: 360});
  assert.equal(def.samples, 3);
  assert.equal(def.warmup, 1);
  assert.equal(def.outDir, null);

  const single = parseCliArgs(
    ['--variant', 'materials', '--backend', 'webgpu', '--times', '4,56', '--samples', '2'],
    {},
  );
  assert.deepEqual(single.variants, ['materials']);
  assert.deepEqual(single.backends, ['webgpu']);
  assert.deepEqual(single.shots, [
    {name: 'skyline', t: 4},
    {name: 'capitol', t: 56},
  ]);
  assert.equal(single.samples, 2);

  const positional = parseCliArgs(['webgpu', 'webgl2', '--variants', 'atmosphere,all'], {
    KERN_RENDER_OUT_DIR: '/tmp/out-images',
  });
  assert.deepEqual(positional.backends, ['webgpu', 'webgl2']);
  assert.deepEqual(positional.variants, ['atmosphere', 'all']);
  assert.equal(positional.outDir, '/tmp/out-images');

  const classicOnly = parseCliArgs(['--variant', 'classic', '--backend', 'webgl2'], {});
  assert.deepEqual(classicOnly.variants, []);
  assert.deepEqual(classicOnly.backends, ['webgl2']);

  assert.throws(() => parseCliArgs(['--variant', 'bogus'], {}), /Invalid variant/);
  assert.throws(() => parseCliArgs(['--backend', 'vulkan'], {}), /Invalid backend/);
  assert.throws(() => parseCliArgs(['--viewport', '10x10'], {}), /Viewport too small/);
});

test('buildDesMoinesUrl builds clean capture query parameters', () => {
  const url = buildDesMoinesUrl('http://127.0.0.1:4123', {
    renderMode: 'atmosphere',
    backend: 'webgpu',
  });
  assert.equal(url, 'http://127.0.0.1:4123/?capture&clean&render=atmosphere&renderer=webgpu');
});

test('computeImageStats and nonblank checks catch blank/degenerate frames', () => {
  const w = 64;
  const h = 36;
  const blackStats = computeImageStats(makeSolidRgba(w, h, [0, 0, 0]), w, h);
  assert.ok(validateNonBlank(blackStats).length >= 3);
  assert.throws(() => assertNonBlank(blackStats, 'black'), /blank or degenerate/);

  const flatGrayStats = computeImageStats(makeSolidRgba(w, h, [120, 120, 120]), w, h);
  assert.ok(validateNonBlank(flatGrayStats).length >= 3);

  const transparentScene = makeSceneRgba(w, h);
  transparentScene[3] = 0;
  const transparentStats = computeImageStats(transparentScene, w, h);
  assert.ok(validateNonBlank(transparentStats).some((r) => r.includes('alphaMin')));

  const goodStats = computeImageStats(makeSceneRgba(w, h), w, h);
  assertNonBlank(goodStats, 'good');
  assert.ok(goodStats.contrast > 100);
  assert.ok(goodStats.uniqueQuantizedColors >= 20);
  assert.ok(goodStats.edgeEnergy > 2);
});

test('compareImagePixels and validateVariantDiffs distinguish plausible vs broken diffs', () => {
  const w = 64;
  const h = 36;
  const base = makeSceneRgba(w, h);

  // Identical image => no-op failure for non-baseline variant.
  const sameDiff = compareImagePixels(base, base, w, h);
  assert.equal(sameDiff.mae, 0);
  assert.equal(sameDiff.lumaCorr, 1);
  assert.equal(sameDiff.psnr, Infinity);
  const noopIssues = validateVariantDiffs([{shot: DEFAULT_SHOTS[0], diff: sameDiff}], {
    baseline: 'classic',
    variant: 'materials',
  });
  assert.ok(noopIssues.some((msg) => msg.includes('no visible effect')));

  // Realistic warmer lighting & slightly higher contrast => plausible pass.
  const lit = makeSceneRgba(w, h, {brightness: 8, warmth: 10, contrast: 1.08});
  const litDiff = compareImagePixels(base, lit, w, h);
  assert.ok(litDiff.mae > 3 && litDiff.mae < 30);
  assert.ok(litDiff.lumaCorr > 0.95);
  assertVariantDiffs([{shot: DEFAULT_SHOTS[0], diff: litDiff}], {
    baseline: 'classic',
    variant: 'lighting',
    backend: 'webgpu',
  });

  // Inverted image => loses scene structure (negative correlation) and fails.
  const inverted = new Uint8ClampedArray(base.length);
  for (let i = 0; i < base.length; i += 4) {
    inverted[i] = 255 - base[i];
    inverted[i + 1] = 255 - base[i + 1];
    inverted[i + 2] = 255 - base[i + 2];
    inverted[i + 3] = 255;
  }
  const invDiff = compareImagePixels(base, inverted, w, h);
  assert.ok(invDiff.lumaCorr < -0.9);
  const invIssues = validateVariantDiffs([{shot: DEFAULT_SHOTS[0], diff: invDiff}], {
    baseline: 'classic',
    variant: 'all',
  });
  assert.ok(invIssues.some((msg) => msg.includes('lumaCorr')));
});

test('error, pose, timing summary, and console formatting helpers work cleanly', () => {
  assertNoRendererErrors(
    {pageErrors: [], consoleErrors: [], deviceErrors: [], glErrors: []},
    'clean',
  );
  assert.throws(
    () =>
      assertNoRendererErrors(
        {pageErrors: [], consoleErrors: ['WebGPU error'], deviceErrors: [], glErrors: []},
        'dirty',
      ),
    /console\.error/,
  );

  const pose = {eye: [1, 2, 3], quat: [0, 0, 0, 1], fov: 45};
  assertPoseMatch(pose, {eye: [1.0001, 2, 3], quat: [0, 0, 0, 1], fov: 45}, 'same');
  assert.throws(
    () => assertPoseMatch(pose, {eye: [1.5, 2, 3], quat: [0, 0, 0, 1], fov: 45}, 'moved'),
    /camera eye/,
  );

  const baseTimings = summarizeTimings([
    {cpuMs: 2.0, gpuWaitMs: 8.0, totalMs: 10.0, drawCalls: 120, triangles: 500000},
    {cpuMs: 2.2, gpuWaitMs: 8.8, totalMs: 11.0, drawCalls: 120, triangles: 500000},
    {cpuMs: 2.5, gpuWaitMs: 9.5, totalMs: 12.0, drawCalls: 120, triangles: 500000},
  ]);
  const varTimings = summarizeTimings([
    {cpuMs: 2.4, gpuWaitMs: 9.6, totalMs: 12.0, drawCalls: 125, triangles: 510000},
    {cpuMs: 2.5, gpuWaitMs: 10.5, totalMs: 13.0, drawCalls: 125, triangles: 510000},
    {cpuMs: 2.8, gpuWaitMs: 11.2, totalMs: 14.0, drawCalls: 125, triangles: 510000},
  ]);
  const delta = summarizeTimingDelta(baseTimings, varTimings);
  assert.equal(delta.baseMedianMs, 11.0);
  assert.equal(delta.varMedianMs, 13.0);
  assert.equal(delta.deltaMs, 2.0);

  const stats = computeImageStats(makeSceneRgba(64, 36), 64, 36);
  const diff = compareImagePixels(
    makeSceneRgba(64, 36),
    makeSceneRgba(64, 36, {brightness: 6}),
    64,
    36,
  );
  const text = formatConsoleReport({
    viewport: {width: 640, height: 360},
    samples: 3,
    warmup: 1,
    outDir: null,
    backends: [
      {
        requestedBackend: 'webgpu',
        actualBackend: 'webgpu',
        gpu: 'Test GPU',
        baseline: {
          renderMode: 'classic',
          reportedRenderMode: 'classic',
          timings: baseTimings,
          shots: [{name: 'skyline', t: 4, imageStats: stats, timings: baseTimings}],
        },
        variants: [
          {
            renderMode: 'materials',
            reportedRenderMode: 'materials',
            timings: varTimings,
            timingDelta: delta,
            shots: [{name: 'skyline', t: 4, imageStats: stats, timings: varTimings, diff}],
          },
        ],
      },
    ],
  });
  assert.match(text, /Backend: requested=webgpu actual=webgpu/);
  assert.match(text, /Baseline \[classic\]/);
  assert.match(text, /Variant  \[materials\]/);
  assert.match(text, /\+2\.00ms/);
});
