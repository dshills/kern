// Pure helpers for Des Moines render-mode visual comparison and GPU-synchronized
// timing verification. Kept free of browser/Playwright imports so the stats,
// CLI parsing, and plausibility checks can be unit-tested directly under Node
// and injected cleanly into browser pages.
import assert from 'node:assert/strict';
import {parseArgs} from 'node:util';

export const BASELINE_MODE = 'classic';
export const VALID_VARIANTS = [
  'materials',
  'atmosphere',
  'lighting',
  'illumination',
  'volumetric',
  'all',
];
export const VALID_RENDER_MODES = [BASELINE_MODE, ...VALID_VARIANTS];
export const PROBE_RENDER_MODES = ['illumination', 'all'];
export const VALID_BACKENDS = ['auto', 'webgpu', 'webgl2'];

export const DEFAULT_SHOTS = [
  {name: 'skyline', t: 4},
  {name: 'street', t: 16.5},
  {name: 'river-dive', t: 31.5},
  {name: 'river-mirror', t: 43},
  {name: 'capitol', t: 56},
];

export const NONBLANK_LIMITS = {
  minContrast: 30,
  minStdLuma: 6,
  minMeanLuma: 8,
  maxMeanLuma: 248,
  maxClippedBlackRatio: 0.92,
  maxClippedWhiteRatio: 0.92,
  minUniqueQuantizedColors: 12,
  minEdgeEnergy: 1.0,
};

export const DIFF_LIMITS = {
  // Per-shot sanity bounds: a render variant should stay recognizably the same
  // Des Moines scene without collapsing exposure or corrupting shaders.
  maxShotMae: 90,
  maxShotRmse: 115,
  minShotLumaCorr: 0.45,
  maxAbsLumaDelta: 95,
  // Suite-wide non-noop bounds for variant !== baseline: at least one shot
  // should exhibit a genuine visual difference beyond 1-bit rounding noise.
  minSuiteMaxShotMae: 0.15,
  minSuiteMeanMae: 0.05,
  minSuiteMaxDiff: 4,
  minSuiteMaxChanged2Ratio: 0.005,
};

export const ILLUMINATION_DIFF_LIMITS = {
  ...DIFF_LIMITS,
  // Illumination probes only affect survey buildings (Capitol and river/sky are
  // unchanged), so verify a subtle real change across the flight rather than
  // requiring every frame or the flight mean to clear full-scene thresholds.
  minSuiteMaxShotMae: 0.02,
  minSuiteMeanMae: 0,
  minSuiteMaxDiff: 3,
  minSuiteMaxChanged2Ratio: 0.0005,
};

export const VOLUMETRIC_ATMOSPHERE_DIFF_LIMITS = {
  ...DIFF_LIMITS,
  // Comparing volumetric directly against atmosphere isolates layered clouds
  // and depth-aware volumetric haze/shafts beyond base atmospheric scattering.
  minSuiteMaxShotMae: 0.05,
  minSuiteMeanMae: 0.01,
  minSuiteMaxDiff: 4,
  minSuiteMaxChanged2Ratio: 0.001,
};

export function diffLimitsForVariant(variant, baseline = BASELINE_MODE) {
  if (variant === 'illumination' || (baseline === 'illumination' && variant === BASELINE_MODE)) {
    return ILLUMINATION_DIFF_LIMITS;
  }
  if (
    (variant === 'volumetric' && baseline === 'atmosphere') ||
    (variant === 'atmosphere' && baseline === 'volumetric')
  ) {
    return VOLUMETRIC_ATMOSPHERE_DIFF_LIMITS;
  }
  return DIFF_LIMITS;
}

export function requiresProbes(renderMode) {
  return PROBE_RENDER_MODES.includes(renderMode);
}

export function shouldCompareVolumetricToAtmosphere(baseline, variants) {
  return (
    baseline !== 'atmosphere' &&
    baseline !== 'volumetric' &&
    Array.isArray(variants) &&
    variants.includes('atmosphere') &&
    variants.includes('volumetric')
  );
}

const CANONICAL_NAMES = new Map(DEFAULT_SHOTS.map((shot) => [shot.t, shot.name]));

export function usageText() {
  return [
    'Usage: node tests/web-graphics/kern-render.browser.mjs [options] [auto|webgpu|webgl2 ...]',
    '',
    'Compare Des Moines ?capture&render=classic against render variants',
    '(materials, atmosphere, lighting, illumination, volumetric, all) with visual stats and GPU-synced timings.',
    '',
    'Options:',
    '  --variant, --variants <list>  Comma-separated variants: materials,atmosphere,lighting,illumination,volumetric,all',
    '                                (or classic for baseline-only smoke check). Default: all six.',
    '  --baseline <mode>             Baseline render mode. Default: classic.',
    '  --backend, --backends <list>  Comma-separated backends: auto,webgpu,webgl2. Default: auto.',
    '  --times <list>                Comma-separated timestamps in seconds. Default: 4,16.5,31.5,43,56.',
    '  --viewport <WxH>              Capture viewport. Default: 640x360.',
    '  --samples <N>                 GPU-synchronized timing passes per shot. Default: 3.',
    '  --warmup <N>                  Warmup passes before timing. Default: 1.',
    '  --out-dir <dir>               Optional directory for PNG captures, diff images, and report.json.',
    '                                Also honors KERN_RENDER_OUT_DIR or CAPTURES.',
    '  --json-out <file>             Optional path to write the JSON report.',
    '  --json                        Print JSON report to stdout.',
    '  --html <path>                 Override path to Des Moines index.html.',
    '  --help                        Show this message.',
  ].join('\n');
}

export function parseViewport(spec) {
  const match = /^(\d+)x(\d+)$/.exec(String(spec || '').trim());
  if (!match) {
    throw Error(`Invalid --viewport "${spec}" (expected WIDTHxHEIGHT, e.g. 640x360)`);
  }
  const width = Number(match[1]);
  const height = Number(match[2]);
  if (width < 160 || height < 120) {
    throw Error(`Viewport too small: ${width}x${height}`);
  }
  return {width, height};
}

export function parseTimes(spec) {
  if (!spec) return DEFAULT_SHOTS.map((shot) => ({...shot}));
  const raw = String(spec)
    .split(',')
    .map((s) => s.trim())
    .filter(Boolean);
  if (!raw.length) throw Error('Expected at least one timestamp in --times');
  const seen = new Set();
  const shots = [];
  for (const token of raw) {
    const t = Number(token);
    if (!Number.isFinite(t) || t < 0) {
      throw Error(`Invalid timestamp "${token}" in --times`);
    }
    if (seen.has(t)) continue;
    seen.add(t);
    const name = CANONICAL_NAMES.get(t) || `t${String(t).replace(/\./g, '_')}`;
    shots.push({name, t});
  }
  return shots;
}

function splitList(raw) {
  return String(raw || '')
    .split(',')
    .map((s) => s.trim().toLowerCase())
    .filter(Boolean);
}

function unique(values) {
  return [...new Set(values)];
}

export function parseCliArgs(argv = process.argv.slice(2), env = process.env) {
  const {values, positionals} = parseArgs({
    args: argv,
    allowPositionals: true,
    options: {
      help: {type: 'boolean', short: 'h', default: false},
      baseline: {type: 'string', default: BASELINE_MODE},
      variant: {type: 'string'},
      variants: {type: 'string'},
      backend: {type: 'string'},
      backends: {type: 'string'},
      times: {type: 'string'},
      viewport: {type: 'string', default: '640x360'},
      samples: {type: 'string', default: '3'},
      warmup: {type: 'string', default: '1'},
      'out-dir': {type: 'string'},
      'json-out': {type: 'string'},
      json: {type: 'boolean', default: false},
      html: {type: 'string'},
    },
  });

  if (values.help) return {help: true};

  const baseline = String(values.baseline || BASELINE_MODE).trim().toLowerCase();
  if (!VALID_RENDER_MODES.includes(baseline)) {
    throw Error(`Invalid --baseline "${values.baseline}" (choose ${VALID_RENDER_MODES.join(', ')})`);
  }

  const rawVariants = [
    ...splitList(values.variant),
    ...splitList(values.variants),
  ];
  let variants;
  if (!rawVariants.length) {
    variants = VALID_VARIANTS.filter((mode) => mode !== baseline);
  } else if (rawVariants.length === 1 && (rawVariants[0] === 'none' || rawVariants[0] === baseline)) {
    variants = [];
  } else {
    variants = unique(rawVariants);
    for (const mode of variants) {
      if (!VALID_RENDER_MODES.includes(mode)) {
        throw Error(`Invalid variant "${mode}" (choose ${VALID_RENDER_MODES.join(', ')})`);
      }
    }
    variants = variants.filter((mode) => mode !== baseline);
  }

  const rawBackends = [
    ...splitList(values.backend),
    ...splitList(values.backends),
    ...positionals.map((p) => String(p).trim().toLowerCase()).filter(Boolean),
  ];
  const backends = rawBackends.length ? unique(rawBackends) : ['auto'];
  for (const backend of backends) {
    if (!VALID_BACKENDS.includes(backend)) {
      throw Error(`Invalid backend "${backend}" (choose ${VALID_BACKENDS.join(', ')})`);
    }
  }

  const shots = parseTimes(values.times);
  const viewport = parseViewport(values.viewport);
  const samples = Number(values.samples);
  const warmup = Number(values.warmup);
  if (!Number.isInteger(samples) || samples < 1 || samples > 30) {
    throw Error(`Invalid --samples "${values.samples}" (expected integer 1..30)`);
  }
  if (!Number.isInteger(warmup) || warmup < 0 || warmup > 10) {
    throw Error(`Invalid --warmup "${values.warmup}" (expected integer 0..10)`);
  }

  const outDir = values['out-dir'] || env.KERN_RENDER_OUT_DIR || env.CAPTURES || null;
  return {
    help: false,
    baseline,
    variants,
    backends,
    shots,
    viewport,
    samples,
    warmup,
    outDir,
    jsonOut: values['json-out'] || null,
    json: !!values.json,
    html: values.html || null,
  };
}

export function buildDesMoinesUrl(baseUrl, {renderMode, backend}) {
  const url = new URL(baseUrl);
  url.searchParams.set('capture', '');
  url.searchParams.set('clean', '');
  url.searchParams.set('render', renderMode);
  url.searchParams.set('renderer', backend);
  // Keep ?capture&clean clean without trailing '=' to match existing Des Moines tests.
  return url.toString().replace(/=(?=&|$)/g, '');
}

// Self-contained image statistics calculator (safe to run in Node or page.evaluate).
export function computeImageStats(rgba, width, height) {
  const count = width * height;
  if (!count || rgba.length < count * 4) {
    throw Error(`Invalid RGBA buffer: expected ${count * 4} bytes, got ${rgba.length}`);
  }
  const lumaHist = new Uint32Array(256);
  const quantBuckets = new Uint8Array(4096);
  let uniqueQuantizedColors = 0;

  let minChannel = 255;
  let maxChannel = 0;
  let minLuma = 255;
  let maxLuma = 0;
  let sumR = 0;
  let sumG = 0;
  let sumB = 0;
  let sumLuma = 0;
  let sumLumaSq = 0;
  let sumSat = 0;
  let clippedBlack = 0;
  let clippedWhite = 0;
  let alphaMin = 255;

  const lumaBuf = new Float32Array(count);
  for (let p = 0; p < count; p++) {
    const i = p * 4;
    const r = rgba[i];
    const g = rgba[i + 1];
    const b = rgba[i + 2];
    const a = rgba[i + 3];

    if (a < alphaMin) alphaMin = a;
    const lo = r < g ? (r < b ? r : b) : (g < b ? g : b);
    const hi = r > g ? (r > b ? r : b) : (g > b ? g : b);
    if (lo < minChannel) minChannel = lo;
    if (hi > maxChannel) maxChannel = hi;
    if (hi <= 2) clippedBlack++;
    if (lo >= 253) clippedWhite++;

    sumR += r;
    sumG += g;
    sumB += b;
    sumSat += (hi - lo) / 255;

    const luma = 0.2126 * r + 0.7152 * g + 0.0722 * b;
    lumaBuf[p] = luma;
    if (luma < minLuma) minLuma = luma;
    if (luma > maxLuma) maxLuma = luma;
    sumLuma += luma;
    sumLumaSq += luma * luma;

    const bin = Math.min(255, Math.max(0, Math.round(luma)));
    lumaHist[bin]++;

    const q = ((r >> 4) << 8) | ((g >> 4) << 4) | (b >> 4);
    if (!quantBuckets[q]) {
      quantBuckets[q] = 1;
      uniqueQuantizedColors++;
    }
  }

  let edgeSum = 0;
  let edgeCount = 0;
  for (let y = 0; y < height; y++) {
    const row = y * width;
    for (let x = 0; x < width; x++) {
      const idx = row + x;
      const center = lumaBuf[idx];
      if (x + 1 < width) {
        edgeSum += Math.abs(center - lumaBuf[idx + 1]);
        edgeCount++;
      }
      if (y + 1 < height) {
        edgeSum += Math.abs(center - lumaBuf[idx + width]);
        edgeCount++;
      }
    }
  }

  function percentile(q) {
    const target = Math.floor(q * (count - 1));
    let acc = 0;
    for (let v = 0; v < 256; v++) {
      acc += lumaHist[v];
      if (acc > target) return v;
    }
    return 255;
  }

  const meanLuma = sumLuma / count;
  const variance = Math.max(0, sumLumaSq / count - meanLuma * meanLuma);
  const p05Luma = percentile(0.05);
  const p50Luma = percentile(0.5);
  const p95Luma = percentile(0.95);

  return {
    width,
    height,
    pixels: count,
    contrast: maxChannel - minChannel,
    minLuma,
    maxLuma,
    meanLuma,
    stdLuma: Math.sqrt(variance),
    p05Luma,
    p50Luma,
    p95Luma,
    lumaRange: p95Luma - p05Luma,
    meanRGB: [sumR / count, sumG / count, sumB / count],
    meanSaturation: sumSat / count,
    clippedBlackRatio: clippedBlack / count,
    clippedWhiteRatio: clippedWhite / count,
    uniqueQuantizedColors,
    edgeEnergy: edgeCount ? edgeSum / edgeCount : 0,
    alphaMin,
  };
}

// Self-contained pixel diff calculator (safe to run in Node or page.evaluate).
export function compareImagePixels(baseRgba, varRgba, width, height) {
  const count = width * height;
  if (!count || baseRgba.length < count * 4 || varRgba.length < count * 4) {
    throw Error(`Invalid RGBA buffers for ${width}x${height} comparison`);
  }
  let absSum = 0;
  let sqSum = 0;
  let maxDiff = 0;
  let changed2 = 0;
  let changed8 = 0;
  let changed16 = 0;
  let changed32 = 0;

  let baseSumR = 0, baseSumG = 0, baseSumB = 0;
  let varSumR = 0, varSumG = 0, varSumB = 0;
  let sumBaseL = 0, sumVarL = 0;
  let sumBaseL2 = 0, sumVarL2 = 0, sumCrossL = 0;

  for (let p = 0; p < count; p++) {
    const i = p * 4;
    const br = baseRgba[i], bg = baseRgba[i + 1], bb = baseRgba[i + 2];
    const vr = varRgba[i], vg = varRgba[i + 1], vb = varRgba[i + 2];

    baseSumR += br; baseSumG += bg; baseSumB += bb;
    varSumR += vr; varSumG += vg; varSumB += vb;

    const dr = Math.abs(vr - br);
    const dg = Math.abs(vg - bg);
    const db = Math.abs(vb - bb);
    absSum += dr + dg + db;
    sqSum += dr * dr + dg * dg + db * db;

    const peak = dr > dg ? (dr > db ? dr : db) : (dg > db ? dg : db);
    if (peak > maxDiff) maxDiff = peak;
    if (peak > 2) changed2++;
    if (peak > 8) changed8++;
    if (peak > 16) changed16++;
    if (peak > 32) changed32++;

    const bl = 0.2126 * br + 0.7152 * bg + 0.0722 * bb;
    const vl = 0.2126 * vr + 0.7152 * vg + 0.0722 * vb;
    sumBaseL += bl;
    sumVarL += vl;
    sumBaseL2 += bl * bl;
    sumVarL2 += vl * vl;
    sumCrossL += bl * vl;
  }

  const mae = absSum / (count * 3);
  const rmse = Math.sqrt(sqSum / (count * 3));
  const psnr = rmse === 0 ? Infinity : 20 * Math.log10(255 / rmse);

  const meanBaseL = sumBaseL / count;
  const meanVarL = sumVarL / count;
  const varBaseL = Math.max(0, sumBaseL2 / count - meanBaseL * meanBaseL);
  const varVarL = Math.max(0, sumVarL2 / count - meanVarL * meanVarL);
  const covL = sumCrossL / count - meanBaseL * meanVarL;
  const denom = Math.sqrt(varBaseL * varVarL);
  const lumaCorr = denom > 1e-6 ? Math.max(-1, Math.min(1, covL / denom)) : (rmse === 0 ? 1 : 0);

  return {
    mae,
    rmse,
    psnr,
    maxDiff,
    changed2Ratio: changed2 / count,
    changed8Ratio: changed8 / count,
    changed16Ratio: changed16 / count,
    changed32Ratio: changed32 / count,
    meanLumaDelta: meanVarL - meanBaseL,
    meanRGBDelta: [
      (varSumR - baseSumR) / count,
      (varSumG - baseSumG) / count,
      (varSumB - baseSumB) / count,
    ],
    lumaCorr,
  };
}

export function summarizeNumbers(values) {
  if (!values.length) return null;
  const sorted = [...values].sort((a, b) => a - b);
  const n = sorted.length;
  const sum = sorted.reduce((acc, v) => acc + v, 0);
  const mid = Math.floor(n / 2);
  const median = n % 2 ? sorted[mid] : (sorted[mid - 1] + sorted[mid]) / 2;
  const p95Index = Math.min(n - 1, Math.ceil(n * 0.95) - 1);
  return {
    count: n,
    min: sorted[0],
    mean: sum / n,
    median,
    p95: sorted[p95Index],
    max: sorted[n - 1],
  };
}

export function summarizeTimings(samples) {
  const cpu = summarizeNumbers(samples.map((s) => s.cpuMs));
  const gpuWait = summarizeNumbers(samples.map((s) => s.gpuWaitMs));
  const total = summarizeNumbers(samples.map((s) => s.totalMs));
  const drawCalls = summarizeNumbers(samples.map((s) => s.drawCalls).filter(Number.isFinite));
  const triangles = summarizeNumbers(samples.map((s) => s.triangles).filter(Number.isFinite));
  return {cpu, gpuWait, total, drawCalls, triangles};
}

export function summarizeTimingDelta(baseSummary, varSummary) {
  if (!baseSummary?.total || !varSummary?.total) return null;
  const baseMed = baseSummary.total.median;
  const varMed = varSummary.total.median;
  const deltaMs = varMed - baseMed;
  const deltaPct = baseMed > 0 ? (deltaMs / baseMed) * 100 : 0;
  return {
    baseMedianMs: baseMed,
    varMedianMs: varMed,
    deltaMs,
    deltaPct,
    baseMeanMs: baseSummary.total.mean,
    varMeanMs: varSummary.total.mean,
    cpuDeltaMs: varSummary.cpu.median - baseSummary.cpu.median,
    gpuWaitDeltaMs: varSummary.gpuWait.median - baseSummary.gpuWait.median,
  };
}

export function validateNonBlank(stats, limits = NONBLANK_LIMITS) {
  const reasons = [];
  if (stats.alphaMin <= 0) reasons.push(`alphaMin=${stats.alphaMin} (transparent pixels)`);
  if (stats.contrast < limits.minContrast) {
    reasons.push(`contrast=${stats.contrast.toFixed(1)} < ${limits.minContrast}`);
  }
  if (stats.stdLuma < limits.minStdLuma) {
    reasons.push(`stdLuma=${stats.stdLuma.toFixed(2)} < ${limits.minStdLuma}`);
  }
  if (stats.meanLuma < limits.minMeanLuma || stats.meanLuma > limits.maxMeanLuma) {
    reasons.push(
      `meanLuma=${stats.meanLuma.toFixed(2)} outside [${limits.minMeanLuma}, ${limits.maxMeanLuma}]`,
    );
  }
  if (stats.clippedBlackRatio > limits.maxClippedBlackRatio) {
    reasons.push(
      `clippedBlack=${(stats.clippedBlackRatio * 100).toFixed(1)}% > ${(limits.maxClippedBlackRatio * 100).toFixed(0)}%`,
    );
  }
  if (stats.clippedWhiteRatio > limits.maxClippedWhiteRatio) {
    reasons.push(
      `clippedWhite=${(stats.clippedWhiteRatio * 100).toFixed(1)}% > ${(limits.maxClippedWhiteRatio * 100).toFixed(0)}%`,
    );
  }
  if (stats.uniqueQuantizedColors < limits.minUniqueQuantizedColors) {
    reasons.push(
      `uniqueColors=${stats.uniqueQuantizedColors} < ${limits.minUniqueQuantizedColors}`,
    );
  }
  if (stats.edgeEnergy < limits.minEdgeEnergy) {
    reasons.push(`edgeEnergy=${stats.edgeEnergy.toFixed(2)} < ${limits.minEdgeEnergy}`);
  }
  return reasons;
}

export function assertNonBlank(stats, label, limits = NONBLANK_LIMITS) {
  const reasons = validateNonBlank(stats, limits);
  assert.equal(reasons.length, 0, `${label}: blank or degenerate frame (${reasons.join('; ')})`);
}

export function assertNoRendererErrors(errors, label) {
  const all = [
    ...(errors.pageErrors || []).map((e) => `pageerror: ${e}`),
    ...(errors.consoleErrors || []).map((e) => `console.error: ${e}`),
    ...(errors.deviceErrors || []).map((e) => `gpu: ${e}`),
    ...(errors.glErrors || []).map((e) => `webgl: ${e}`),
  ];
  assert.equal(all.length, 0, `${label}: renderer/page errors detected:\n  ${all.join('\n  ')}`);
}

export function assertPoseMatch(basePose, varPose, label, eps = 1e-3) {
  if (!basePose || !varPose) return;
  for (let i = 0; i < 3; i++) {
    assert.ok(
      Math.abs(basePose.eye[i] - varPose.eye[i]) <= eps,
      `${label}: camera eye[${i}] drifted (${basePose.eye[i]} vs ${varPose.eye[i]})`,
    );
  }
  const dot = Math.abs(
    basePose.quat[0] * varPose.quat[0] +
      basePose.quat[1] * varPose.quat[1] +
      basePose.quat[2] * varPose.quat[2] +
      basePose.quat[3] * varPose.quat[3],
  );
  assert.ok(dot >= 1 - eps, `${label}: camera orientation drifted (|dot|=${dot.toFixed(5)})`);
  assert.ok(
    Math.abs(basePose.fov - varPose.fov) <= eps,
    `${label}: camera fov drifted (${basePose.fov} vs ${varPose.fov})`,
  );
}

export function validateProbes(probes) {
  if (!probes || typeof probes !== 'object' || Array.isArray(probes)) {
    return [`missing or invalid cityStats().probes (${JSON.stringify(probes)})`];
  }
  const reasons = [];
  const {cells, hits, ms} = probes;
  if (typeof cells !== 'number' || !Number.isInteger(cells) || cells <= 0) {
    reasons.push(`probes.cells must be a positive integer (got ${JSON.stringify(cells)})`);
  }
  if (typeof hits !== 'number' || !Number.isInteger(hits) || hits <= 0) {
    reasons.push(`probes.hits must be a positive integer (got ${JSON.stringify(hits)})`);
  }
  if (typeof ms !== 'number' || !Number.isFinite(ms) || ms < 0) {
    reasons.push(`probes.ms must be finite and >= 0 (got ${JSON.stringify(ms)})`);
  }
  return reasons;
}

export function probesEqual(a, b) {
  return !!a && !!b && a.cells === b.cells && a.hits === b.hits && a.ms === b.ms;
}

export function validateProbesForMode(renderMode, probeSamples) {
  if (!requiresProbes(renderMode)) return [];
  if (!Array.isArray(probeSamples) || !probeSamples.length) {
    return [`renderMode="${renderMode}" recorded no cityStats().probes samples`];
  }
  const issues = [];
  let baseline = null;
  let baselineContext = null;
  for (let i = 0; i < probeSamples.length; i++) {
    const entry = probeSamples[i];
    const hasWrapper = entry !== null && typeof entry === 'object' && 'probes' in entry;
    const context = hasWrapper && entry.context ? entry.context : `capture #${i + 1}`;
    const probes = hasWrapper ? entry.probes : entry;
    const reasons = validateProbes(probes);
    if (reasons.length) {
      issues.push(`${context}: ${reasons.join('; ')}`);
      continue;
    }
    if (!baseline) {
      baseline = {cells: probes.cells, hits: probes.hits, ms: probes.ms};
      baselineContext = context;
    } else if (!probesEqual(baseline, probes)) {
      issues.push(
        `${context}: probes changed from ${baselineContext} ` +
          `({cells:${baseline.cells}, hits:${baseline.hits}, ms:${baseline.ms}} -> ` +
          `{cells:${probes.cells}, hits:${probes.hits}, ms:${probes.ms}})`,
      );
    }
  }
  return issues;
}

export function assertProbesForMode(renderMode, probeSamples, label) {
  const issues = validateProbesForMode(renderMode, probeSamples);
  assert.equal(
    issues.length,
    0,
    `${label}: invalid cityStats().probes:\n  ${issues.join('\n  ')}`,
  );
}

export function validateVariantDiffs(shotDiffs, {baseline, variant, limits}) {
  const activeLimits = limits ?? diffLimitsForVariant(variant, baseline);
  const issues = [];
  if (!shotDiffs.length) {
    issues.push('no shots compared');
    return issues;
  }
  let sumMae = 0;
  let maxShotMae = 0;
  let maxDiff = 0;
  let maxChanged2Ratio = 0;

  for (const entry of shotDiffs) {
    const {shot, diff} = entry;
    const tag = `${shot.name}(t=${shot.t})`;
    sumMae += diff.mae;
    if (diff.mae > maxShotMae) maxShotMae = diff.mae;
    if (diff.maxDiff > maxDiff) maxDiff = diff.maxDiff;
    if (diff.changed2Ratio > maxChanged2Ratio) maxChanged2Ratio = diff.changed2Ratio;

    if (diff.mae > activeLimits.maxShotMae) {
      issues.push(`${tag}: mae=${diff.mae.toFixed(2)} > ${activeLimits.maxShotMae} (excessive divergence)`);
    }
    if (diff.rmse > activeLimits.maxShotRmse) {
      issues.push(`${tag}: rmse=${diff.rmse.toFixed(2)} > ${activeLimits.maxShotRmse} (excessive divergence)`);
    }
    if (diff.lumaCorr < activeLimits.minShotLumaCorr) {
      issues.push(
        `${tag}: lumaCorr=${diff.lumaCorr.toFixed(3)} < ${activeLimits.minShotLumaCorr} (scene structure lost)`,
      );
    }
    if (Math.abs(diff.meanLumaDelta) > activeLimits.maxAbsLumaDelta) {
      issues.push(
        `${tag}: meanLumaDelta=${diff.meanLumaDelta.toFixed(2)} exceeds +/-${activeLimits.maxAbsLumaDelta}`,
      );
    }
  }

  if (variant !== baseline) {
    const meanMae = sumMae / shotDiffs.length;
    if (maxShotMae < activeLimits.minSuiteMaxShotMae) {
      issues.push(
        `variant "${variant}" had no visible effect vs "${baseline}" (max shot mae=${maxShotMae.toFixed(3)} < ${activeLimits.minSuiteMaxShotMae})`,
      );
    }
    if (activeLimits.minSuiteMeanMae > 0 && meanMae < activeLimits.minSuiteMeanMae) {
      issues.push(
        `variant "${variant}" mean mae=${meanMae.toFixed(3)} < ${activeLimits.minSuiteMeanMae} vs "${baseline}"`,
      );
    }
    if (maxDiff < activeLimits.minSuiteMaxDiff) {
      issues.push(
        `variant "${variant}" max channel diff=${maxDiff} < ${activeLimits.minSuiteMaxDiff} vs "${baseline}"`,
      );
    }
    if (maxChanged2Ratio < activeLimits.minSuiteMaxChanged2Ratio) {
      issues.push(
        `variant "${variant}" max changed(>2)=${(maxChanged2Ratio * 100).toFixed(2)}% < ${(activeLimits.minSuiteMaxChanged2Ratio * 100).toFixed(2)}% vs "${baseline}"`,
      );
    }
  }

  return issues;
}

export function assertVariantDiffs(shotDiffs, options) {
  const issues = validateVariantDiffs(shotDiffs, options);
  const label = `${options.backend || ''} ${options.baseline}->${options.variant}`.trim();
  assert.equal(
    issues.length,
    0,
    `${label}: implausible visual diff:\n  ${issues.join('\n  ')}`,
  );
}

const fmt = (n, digits = 2) => (Number.isFinite(n) ? n.toFixed(digits) : 'n/a');
const fmtSigned = (n, digits = 2) =>
  Number.isFinite(n) ? `${n >= 0 ? '+' : ''}${n.toFixed(digits)}` : 'n/a';
const fmtPct = (ratio) => (Number.isFinite(ratio) ? `${(ratio * 100).toFixed(1)}%` : 'n/a');
const fmtProbes = (probes) =>
  probes ? ` probes=${probes.hits}/${probes.cells}(${fmt(probes.ms)}ms)` : '';

export function formatConsoleReport(report) {
  const lines = [];
  lines.push(
    `Des Moines render comparison (${report.viewport.width}x${report.viewport.height}, samples=${report.samples}, warmup=${report.warmup})`,
  );
  for (const run of report.backends) {
    lines.push('');
    lines.push(
      `=== Backend: requested=${run.requestedBackend} actual=${run.actualBackend}${run.gpu ? ` (${run.gpu})` : ''} ===`,
    );
    const base = run.baseline;
    lines.push(
      `Baseline [${base.renderMode}] renderMode=${base.reportedRenderMode ?? 'missing'} ` +
        `gpu-sync median=${fmt(base.timings.total.median)}ms (cpu=${fmt(base.timings.cpu.median)}ms wait=${fmt(base.timings.gpuWait.median)}ms p95=${fmt(base.timings.total.p95)}ms) ` +
        `draws=${fmt(base.timings.drawCalls?.median, 0)} tri=${fmt(base.timings.triangles?.median, 0)}${fmtProbes(base.probes)}`,
    );
    for (const shot of base.shots) {
      const s = shot.imageStats;
      const t = shot.timings;
      lines.push(
        `  ${shot.name.padEnd(12)} t=${String(shot.t).padStart(4)}  ` +
          `luma=${fmt(s.meanLuma, 1)} (sd=${fmt(s.stdLuma, 1)} p05..95=${s.p05Luma}..${s.p95Luma}) ` +
          `sat=${fmt(s.meanSaturation, 2)} edge=${fmt(s.edgeEnergy, 1)} colors=${s.uniqueQuantizedColors}  ` +
          `med=${fmt(t.total.median)}ms`,
      );
    }

    for (const variant of run.variants) {
      const td = variant.timingDelta;
      lines.push(
        `Variant  [${variant.renderMode}] renderMode=${variant.reportedRenderMode ?? 'missing'} ` +
          `gpu-sync median=${fmt(variant.timings.total.median)}ms ` +
          `(${fmtSigned(td?.deltaMs)}ms / ${fmtSigned(td?.deltaPct, 1)}%, cpu=${fmt(variant.timings.cpu.median)}ms wait=${fmt(variant.timings.gpuWait.median)}ms p95=${fmt(variant.timings.total.p95)}ms) ` +
          `draws=${fmt(variant.timings.drawCalls?.median, 0)} tri=${fmt(variant.timings.triangles?.median, 0)}${fmtProbes(variant.probes)}`,
      );
      for (const shot of variant.shots) {
        const s = shot.imageStats;
        const d = shot.diff;
        const t = shot.timings;
        lines.push(
          `  ${shot.name.padEnd(12)} t=${String(shot.t).padStart(4)}  ` +
            `mae=${fmt(d.mae)} rmse=${fmt(d.rmse)} corr=${fmt(d.lumaCorr, 3)} ` +
            `dLuma=${fmtSigned(d.meanLumaDelta, 1)} >8=${fmtPct(d.changed8Ratio)} >16=${fmtPct(d.changed16Ratio)} max=${d.maxDiff}  ` +
            `luma=${fmt(s.meanLuma, 1)} med=${fmt(t.total.median)}ms`,
        );
      }
      if (variant.vsAtmosphere) {
        const vs = variant.vsAtmosphere;
        const atd = vs.timingDelta;
        lines.push(
          `  vs [${vs.baselineMode}] gpu-sync delta=${fmtSigned(atd?.deltaMs)}ms / ${fmtSigned(atd?.deltaPct, 1)}% ` +
            `(cpu=${fmtSigned(atd?.cpuDeltaMs)}ms wait=${fmtSigned(atd?.gpuWaitDeltaMs)}ms)`,
        );
        for (const shot of vs.shots) {
          const d = shot.diff;
          lines.push(
            `    ${shot.name.padEnd(12)} t=${String(shot.t).padStart(4)}  ` +
              `mae=${fmt(d.mae)} rmse=${fmt(d.rmse)} corr=${fmt(d.lumaCorr, 3)} ` +
              `dLuma=${fmtSigned(d.meanLumaDelta, 1)} >8=${fmtPct(d.changed8Ratio)} >16=${fmtPct(d.changed16Ratio)} max=${d.maxDiff}`,
          );
        }
      }
    }
  }
  if (report.outDir) {
    lines.push('');
    lines.push(`Artifacts written to ${report.outDir}`);
  }
  return lines.join('\n');
}
