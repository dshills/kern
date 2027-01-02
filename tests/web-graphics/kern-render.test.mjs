import assert from 'node:assert/strict';
import test from 'node:test';
import {
  BASELINE_MODE,
  DEFAULT_SHOTS,
  DIFF_LIMITS,
  ILLUMINATION_DIFF_LIMITS,
  PROBE_RENDER_MODES,
  VALID_RENDER_MODES,
  VALID_VARIANTS,
  VOLUMETRIC_ATMOSPHERE_DIFF_LIMITS,
  assertNoRendererErrors,
  assertNonBlank,
  assertPoseMatch,
  assertProbesForMode,
  assertVariantDiffs,
  buildDesMoinesUrl,
  compareImagePixels,
  computeImageStats,
  diffLimitsForVariant,
  formatConsoleReport,
  parseCliArgs,
  requiresProbes,
  shouldCompareVolumetricToAtmosphere,
  summarizeTimingDelta,
  summarizeTimings,
  usageText,
  validateNonBlank,
  validateProbes,
  validateProbesForMode,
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

test('illumination mode is part of default variants, CLI parsing, URL builder, and usage', () => {
  assert.ok(VALID_VARIANTS.includes('illumination'));
  assert.ok(VALID_RENDER_MODES.includes('illumination'));
  assert.deepEqual(PROBE_RENDER_MODES, ['illumination', 'all']);
  assert.equal(requiresProbes('illumination'), true);
  assert.equal(requiresProbes('all'), true);
  assert.equal(requiresProbes('classic'), false);
  assert.equal(requiresProbes('materials'), false);
  assert.equal(requiresProbes('atmosphere'), false);
  assert.equal(requiresProbes('lighting'), false);

  const def = parseCliArgs([], {});
  assert.ok(def.variants.includes('illumination'));

  const onlyIllum = parseCliArgs(['--variant', 'illumination', '--backend', 'webgpu'], {});
  assert.deepEqual(onlyIllum.variants, ['illumination']);

  const url = buildDesMoinesUrl('http://127.0.0.1:4123', {
    renderMode: 'illumination',
    backend: 'auto',
  });
  assert.equal(url, 'http://127.0.0.1:4123/?capture&clean&render=illumination&renderer=auto');
  assert.match(usageText(), /illumination/);
});

test('illumination diff validation allows subtle survey-building changes with unchanged Capitol', () => {
  const w = 64;
  const h = 36;
  const base = makeSceneRgba(w, h);

  assert.equal(diffLimitsForVariant('illumination'), ILLUMINATION_DIFF_LIMITS);
  assert.equal(diffLimitsForVariant('materials'), DIFF_LIMITS);

  // Subtle illumination shift confined to a small building patch (~2% of frame, +4..5 RGB),
  // leaving the rest of the frame (and the Capitol shot entirely) unchanged.
  const subtleStreet = new Uint8ClampedArray(base);
  for (let y = 20; y < 27; y++) {
    for (let x = 24; x < 31; x++) {
      const idx = (y * w + x) * 4;
      subtleStreet[idx] = Math.min(255, subtleStreet[idx] + 5);
      subtleStreet[idx + 1] = Math.min(255, subtleStreet[idx + 1] + 4);
      subtleStreet[idx + 2] = Math.min(255, subtleStreet[idx + 2] + 3);
    }
  }

  const unchangedDiff = compareImagePixels(base, base, w, h);
  const subtleDiff = compareImagePixels(base, subtleStreet, w, h);
  assert.ok(subtleDiff.mae >= ILLUMINATION_DIFF_LIMITS.minSuiteMaxShotMae);
  assert.ok(subtleDiff.mae < DIFF_LIMITS.minSuiteMaxShotMae);
  assert.equal(subtleDiff.maxDiff, 5);
  assert.ok(subtleDiff.changed2Ratio >= ILLUMINATION_DIFF_LIMITS.minSuiteMaxChanged2Ratio);

  const flightDiffs = [
    {shot: DEFAULT_SHOTS[0], diff: unchangedDiff}, // skyline
    {shot: DEFAULT_SHOTS[1], diff: subtleDiff}, // street (survey buildings)
    {shot: DEFAULT_SHOTS[2], diff: unchangedDiff}, // river-dive
    {shot: DEFAULT_SHOTS[3], diff: unchangedDiff}, // river-mirror
    {shot: DEFAULT_SHOTS[4], diff: unchangedDiff}, // capitol (no effect)
  ];

  // Passes for illumination across the flight even though Capitol and other frames are unchanged.
  assertVariantDiffs(flightDiffs, {
    baseline: 'classic',
    variant: 'illumination',
    backend: 'webgpu',
  });

  // Same tiny diff still fails stricter full-scene variants like materials.
  const strictIssues = validateVariantDiffs(flightDiffs, {
    baseline: 'classic',
    variant: 'materials',
  });
  assert.ok(strictIssues.length > 0);

  // Pure 1-bit rounding noise across the flight still fails for illumination.
  const oneBit = new Uint8ClampedArray(base);
  for (let i = 0; i < oneBit.length; i += 16) {
    oneBit[i] = Math.min(255, oneBit[i] + 1);
  }
  const noiseDiff = compareImagePixels(base, oneBit, w, h);
  const noiseIssues = validateVariantDiffs(
    DEFAULT_SHOTS.map((shot) => ({shot, diff: noiseDiff})),
    {baseline: 'classic', variant: 'illumination'},
  );
  assert.ok(noiseIssues.some((msg) => msg.includes('max channel diff')));
  assert.ok(noiseIssues.some((msg) => msg.includes('max changed(>2)')));

  // Corrupted Capitol shot is still rejected even when street has valid subtle diff.
  const inverted = new Uint8ClampedArray(base.length);
  for (let i = 0; i < base.length; i += 4) {
    inverted[i] = 255 - base[i];
    inverted[i + 1] = 255 - base[i + 1];
    inverted[i + 2] = 255 - base[i + 2];
    inverted[i + 3] = 255;
  }
  const badCapitolIssues = validateVariantDiffs(
    [
      {shot: DEFAULT_SHOTS[1], diff: subtleDiff},
      {shot: DEFAULT_SHOTS[4], diff: compareImagePixels(base, inverted, w, h)},
    ],
    {baseline: 'classic', variant: 'illumination'},
  );
  assert.ok(badCapitolIssues.some((msg) => msg.includes('capitol') && msg.includes('lumaCorr')));
});

test('cityStats().probes validation enforces positive cells/hits, finite nonnegative ms, and constancy', () => {
  assert.deepEqual(validateProbes({cells: 512, hits: 320, ms: 0}), []);
  assert.deepEqual(validateProbes({cells: 512, hits: 320, ms: 4.75}), []);

  assert.ok(validateProbes(null).length > 0);
  assert.ok(validateProbes(undefined).length > 0);
  assert.ok(validateProbes({cells: 0, hits: 10, ms: 1}).some((m) => m.includes('cells')));
  assert.ok(validateProbes({cells: -4, hits: 10, ms: 1}).some((m) => m.includes('cells')));
  assert.ok(validateProbes({cells: 1.5, hits: 10, ms: 1}).some((m) => m.includes('cells')));
  assert.ok(validateProbes({cells: 10, hits: 0, ms: 1}).some((m) => m.includes('hits')));
  assert.ok(validateProbes({cells: 10, hits: -1, ms: 1}).some((m) => m.includes('hits')));
  assert.ok(validateProbes({cells: 10, hits: 5, ms: -0.01}).some((m) => m.includes('ms')));
  assert.ok(validateProbes({cells: 10, hits: 5, ms: Number.NaN}).some((m) => m.includes('ms')));
  assert.ok(validateProbes({cells: 10, hits: 5, ms: Infinity}).some((m) => m.includes('ms')));

  const validSamples = [
    {context: 'startup', probes: {cells: 1024, hits: 700, ms: 3.5}},
    {context: 'timing pass 1 shot skyline', probes: {cells: 1024, hits: 700, ms: 3.5}},
    {context: 'capture shot capitol', probes: {cells: 1024, hits: 700, ms: 3.5}},
  ];

  assertProbesForMode('illumination', validSamples, 'illum');
  assertProbesForMode('all', validSamples, 'all');

  // Modes without probes are not required to expose cityStats().probes.
  for (const mode of ['classic', 'materials', 'atmosphere', 'lighting', 'volumetric']) {
    assertProbesForMode(mode, [{context: 'startup', probes: null}], mode);
  }

  // Missing probes fails for illumination and all.
  assert.throws(
    () => assertProbesForMode('illumination', [{context: 'startup', probes: null}], 'illum-missing'),
    /missing or invalid cityStats\(\)\.probes/,
  );
  assert.throws(
    () => assertProbesForMode('all', [], 'all-empty'),
    /recorded no cityStats\(\)\.probes/,
  );

  // Probes must remain constant across captures (cells, hits, and ms).
  const driftingHits = [
    {context: 'startup', probes: {cells: 1024, hits: 700, ms: 3.5}},
    {context: 'capture shot street', probes: {cells: 1024, hits: 701, ms: 3.5}},
  ];
  assert.ok(
    validateProbesForMode('illumination', driftingHits).some((m) => m.includes('probes changed')),
  );
  assert.throws(
    () => assertProbesForMode('all', driftingHits, 'all-drift'),
    /probes changed/,
  );

  const driftingMs = [
    {context: 'startup', probes: {cells: 1024, hits: 700, ms: 3.5}},
    {context: 'capture shot capitol', probes: {cells: 1024, hits: 700, ms: 3.6}},
  ];
  assert.throws(
    () => assertProbesForMode('illumination', driftingMs, 'illum-ms-drift'),
    /probes changed/,
  );

  const driftingCells = [
    {context: 'startup', probes: {cells: 1024, hits: 700, ms: 3.5}},
    {context: 'capture shot skyline', probes: {cells: 2048, hits: 700, ms: 3.5}},
  ];
  assert.throws(
    () => assertProbesForMode('all', driftingCells, 'all-cells-drift'),
    /probes changed/,
  );
});

test('formatConsoleReport prints probe stats when present', () => {
  const timings = summarizeTimings([
    {cpuMs: 2.0, gpuWaitMs: 8.0, totalMs: 10.0, drawCalls: 120, triangles: 500000},
  ]);
  const stats = computeImageStats(makeSceneRgba(64, 36), 64, 36);
  const diff = compareImagePixels(
    makeSceneRgba(64, 36),
    makeSceneRgba(64, 36, {brightness: 3}),
    64,
    36,
  );
  const text = formatConsoleReport({
    viewport: {width: 640, height: 360},
    samples: 1,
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
          probes: null,
          timings,
          shots: [{name: 'skyline', t: 4, imageStats: stats, timings}],
        },
        variants: [
          {
            renderMode: 'illumination',
            reportedRenderMode: 'illumination',
            probes: {cells: 1024, hits: 768, ms: 2.4},
            timings,
            timingDelta: summarizeTimingDelta(timings, timings),
            shots: [{name: 'skyline', t: 4, imageStats: stats, timings, diff}],
          },
        ],
      },
    ],
  });
  assert.doesNotMatch(text, /Baseline \[classic\].*probes=/);
  assert.match(text, /Variant  \[illumination\].*probes=768\/1024\(2\.40ms\)/);
});

test('volumetric mode is part of default variants, CLI parsing, URL builder, usage, and mode predicates', () => {
  assert.ok(VALID_VARIANTS.includes('volumetric'));
  assert.ok(VALID_RENDER_MODES.includes('volumetric'));
  assert.equal(requiresProbes('volumetric'), false);
  assert.equal(requiresProbes('all'), true);

  const def = parseCliArgs([], {});
  assert.ok(def.variants.includes('volumetric'));
  assert.equal(shouldCompareVolumetricToAtmosphere(def.baseline, def.variants), true);

  const onlyVolumetric = parseCliArgs(['--variant', 'volumetric', '--backend', 'webgpu'], {});
  assert.deepEqual(onlyVolumetric.variants, ['volumetric']);
  assert.equal(
    shouldCompareVolumetricToAtmosphere(onlyVolumetric.baseline, onlyVolumetric.variants),
    false,
  );

  const reversePair = parseCliArgs(['--variants', 'volumetric,atmosphere'], {});
  assert.deepEqual(reversePair.variants, ['volumetric', 'atmosphere']);
  assert.equal(
    shouldCompareVolumetricToAtmosphere(reversePair.baseline, reversePair.variants),
    true,
  );

  const directAtmoBase = parseCliArgs(
    ['--baseline', 'atmosphere', '--variant', 'volumetric', '--backend', 'webgl2'],
    {},
  );
  assert.equal(directAtmoBase.baseline, 'atmosphere');
  assert.deepEqual(directAtmoBase.variants, ['volumetric']);
  assert.equal(
    shouldCompareVolumetricToAtmosphere(directAtmoBase.baseline, directAtmoBase.variants),
    false,
  );

  const reverseDirectBase = parseCliArgs(
    ['--baseline', 'volumetric', '--variant', 'atmosphere'],
    {},
  );
  assert.equal(
    shouldCompareVolumetricToAtmosphere(reverseDirectBase.baseline, reverseDirectBase.variants),
    false,
  );

  const url = buildDesMoinesUrl('http://127.0.0.1:4123', {
    renderMode: 'volumetric',
    backend: 'webgpu',
  });
  assert.equal(url, 'http://127.0.0.1:4123/?capture&clean&render=volumetric&renderer=webgpu');
  assert.match(usageText(), /volumetric/);
  assert.match(usageText(), /Default: all six\./);
});

test('volumetric diff validation covers classic baseline and incremental atmosphere delta', () => {
  const w = 64;
  const h = 36;
  const classic = makeSceneRgba(w, h);
  const atmosphere = makeSceneRgba(w, h, {brightness: 4, warmth: 6, contrast: 1.03});

  assert.equal(diffLimitsForVariant('volumetric'), DIFF_LIMITS);
  assert.equal(diffLimitsForVariant('volumetric', 'classic'), DIFF_LIMITS);
  assert.equal(diffLimitsForVariant('classic', 'volumetric'), DIFF_LIMITS);
  assert.equal(diffLimitsForVariant('volumetric', 'atmosphere'), VOLUMETRIC_ATMOSPHERE_DIFF_LIMITS);
  assert.equal(diffLimitsForVariant('atmosphere', 'volumetric'), VOLUMETRIC_ATMOSPHERE_DIFF_LIMITS);

  // Subtle layered cloud band in the upper sky plus a light volumetric shaft over atmosphere.
  const volumetricSkyline = new Uint8ClampedArray(atmosphere);
  for (let y = 2; y < 8; y++) {
    for (let x = 10; x < 34; x++) {
      const idx = (y * w + x) * 4;
      volumetricSkyline[idx] = Math.min(255, volumetricSkyline[idx] + 8);
      volumetricSkyline[idx + 1] = Math.min(255, volumetricSkyline[idx + 1] + 6);
      volumetricSkyline[idx + 2] = Math.min(255, volumetricSkyline[idx + 2] + 4);
    }
  }
  for (let y = 16; y < 28; y++) {
    for (let x = 28; x < 33; x++) {
      const idx = (y * w + x) * 4;
      volumetricSkyline[idx] = Math.min(255, volumetricSkyline[idx] + 6);
      volumetricSkyline[idx + 1] = Math.min(255, volumetricSkyline[idx + 1] + 5);
      volumetricSkyline[idx + 2] = Math.min(255, volumetricSkyline[idx + 2] + 3);
    }
  }

  // Full classic -> volumetric shift clears standard DIFF_LIMITS.
  const classicToVolDiff = compareImagePixels(classic, volumetricSkyline, w, h);
  assertVariantDiffs([{shot: DEFAULT_SHOTS[0], diff: classicToVolDiff}], {
    baseline: 'classic',
    variant: 'volumetric',
    backend: 'webgpu',
  });

  // Incremental atmosphere -> volumetric delta (with subtle clouds/shafts on skyline & capitol,
  // unchanged on close street) clears VOLUMETRIC_ATMOSPHERE_DIFF_LIMITS.
  const sameAtmoDiff = compareImagePixels(atmosphere, atmosphere, w, h);
  const deltaAtmoDiff = compareImagePixels(atmosphere, volumetricSkyline, w, h);
  assert.ok(deltaAtmoDiff.mae >= VOLUMETRIC_ATMOSPHERE_DIFF_LIMITS.minSuiteMaxShotMae);
  assert.ok(deltaAtmoDiff.maxDiff >= VOLUMETRIC_ATMOSPHERE_DIFF_LIMITS.minSuiteMaxDiff);
  assert.ok(
    deltaAtmoDiff.changed2Ratio >= VOLUMETRIC_ATMOSPHERE_DIFF_LIMITS.minSuiteMaxChanged2Ratio,
  );

  const flightVsAtmo = [
    {shot: DEFAULT_SHOTS[0], diff: deltaAtmoDiff},
    {shot: DEFAULT_SHOTS[1], diff: sameAtmoDiff},
    {shot: DEFAULT_SHOTS[2], diff: sameAtmoDiff},
    {shot: DEFAULT_SHOTS[3], diff: sameAtmoDiff},
    {shot: DEFAULT_SHOTS[4], diff: sameAtmoDiff},
  ];
  assertVariantDiffs(flightVsAtmo, {
    baseline: 'atmosphere',
    variant: 'volumetric',
    backend: 'webgpu',
  });

  // No-op volumetric (identical to atmosphere) fails cleanly.
  const noopVsAtmo = validateVariantDiffs(
    DEFAULT_SHOTS.map((shot) => ({shot, diff: sameAtmoDiff})),
    {baseline: 'atmosphere', variant: 'volumetric'},
  );
  assert.ok(noopVsAtmo.some((msg) => msg.includes('no visible effect')));

  // Pure 1-bit rounding noise over atmosphere also fails.
  const oneBit = new Uint8ClampedArray(atmosphere);
  for (let i = 0; i < oneBit.length; i += 16) {
    oneBit[i] = Math.min(255, oneBit[i] + 1);
  }
  const noiseVsAtmo = validateVariantDiffs(
    DEFAULT_SHOTS.map((shot) => ({shot, diff: compareImagePixels(atmosphere, oneBit, w, h)})),
    {baseline: 'atmosphere', variant: 'volumetric'},
  );
  assert.ok(noiseVsAtmo.some((msg) => msg.includes('max channel diff')));
  assert.ok(noiseVsAtmo.some((msg) => msg.includes('max changed(>2)')));

  // Washed-out white haze/fog blowout still fails per-shot plausibility bounds.
  const washedOut = makeSolidRgba(w, h, [245, 245, 245]);
  const blowoutIssues = validateVariantDiffs(
    [{shot: DEFAULT_SHOTS[0], diff: compareImagePixels(atmosphere, washedOut, w, h)}],
    {baseline: 'atmosphere', variant: 'volumetric'},
  );
  assert.ok(blowoutIssues.some((msg) => msg.includes('mae=') || msg.includes('lumaCorr')));
});

test('formatConsoleReport prints volumetric vs atmosphere delta when present', () => {
  const baseTimings = summarizeTimings([
    {cpuMs: 2.0, gpuWaitMs: 8.0, totalMs: 10.0, drawCalls: 120, triangles: 500000},
  ]);
  const atmoTimings = summarizeTimings([
    {cpuMs: 2.1, gpuWaitMs: 8.4, totalMs: 10.5, drawCalls: 122, triangles: 500000},
  ]);
  const volTimings = summarizeTimings([
    {cpuMs: 2.4, gpuWaitMs: 9.6, totalMs: 12.0, drawCalls: 126, triangles: 502000},
  ]);
  const stats = computeImageStats(makeSceneRgba(64, 36), 64, 36);
  const classicDiff = compareImagePixels(
    makeSceneRgba(64, 36),
    makeSceneRgba(64, 36, {brightness: 8, warmth: 6}),
    64,
    36,
  );
  const atmoDiff = compareImagePixels(
    makeSceneRgba(64, 36, {brightness: 4, warmth: 4}),
    makeSceneRgba(64, 36, {brightness: 8, warmth: 6}),
    64,
    36,
  );

  const withVsAtmo = formatConsoleReport({
    viewport: {width: 640, height: 360},
    samples: 1,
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
          probes: null,
          timings: baseTimings,
          shots: [{name: 'skyline', t: 4, imageStats: stats, timings: baseTimings}],
        },
        variants: [
          {
            renderMode: 'volumetric',
            reportedRenderMode: 'volumetric',
            probes: null,
            timings: volTimings,
            timingDelta: summarizeTimingDelta(baseTimings, volTimings),
            shots: [{name: 'skyline', t: 4, imageStats: stats, timings: volTimings, diff: classicDiff}],
            vsAtmosphere: {
              baselineMode: 'atmosphere',
              timingDelta: summarizeTimingDelta(atmoTimings, volTimings),
              shots: [{name: 'skyline', t: 4, diff: atmoDiff}],
            },
          },
        ],
      },
    ],
  });
  assert.match(withVsAtmo, /Variant  \[volumetric\]/);
  assert.match(withVsAtmo, /vs \[atmosphere\] gpu-sync delta=\+1\.50ms/);
  assert.match(withVsAtmo, /    skyline      t=   4  mae=/);
});
