// Self-tests for the Des Moines and Metropolis Playwright rendering benchmark harness.
// Run with: node --test examples/web-graphics/test/city-bench.test.mjs
import assert from 'node:assert/strict';
import {existsSync} from 'node:fs';
import {resolve} from 'node:path';
import test from 'node:test';
import {
  buildDesMoinesPath,
  buildMetropolisPath,
  DES_MOINES_SEGMENTS,
  METROPOLIS_SEGMENTS,
  validateMetropolisPath,
} from './city-bench-paths.mjs';
import {
  formatMarkdownReport,
  summarizePairedRounds,
  summarizeRun,
  summarizeSeries,
  verifyPairedPoses,
  verifyRunMode,
} from './city-bench-stats.mjs';
import {buildRunUrl, getComparePair, parseCliArgs, runCityBench} from './city-bench.mjs';

test('recorded camera paths are deterministic and cover all authored segments', () => {
  const dmA = buildDesMoinesPath({warmup: 6, frames: 30});
  const dmB = buildDesMoinesPath({warmup: 6, frames: 30});
  assert.equal(dmA.digest, dmB.digest);
  assert.deepEqual(dmA.frames, dmB.frames);
  assert.equal(dmA.warmup.length, 6);
  assert.equal(dmA.frames.length, 30);
  assert.deepEqual(
    [...new Set(dmA.frames.map((f) => f.segment))],
    DES_MOINES_SEGMENTS.map((s) => s.name),
  );
  for (const frame of dmA.frames) {
    assert.ok(frame.t >= 0 && frame.t < 60, `Unexpected Des Moines time ${frame.t}`);
  }

  const dmOther = buildDesMoinesPath({warmup: 6, frames: 40});
  assert.notEqual(dmA.digest, dmOther.digest);

  const metA = buildMetropolisPath({warmup: 6, frames: 32, stepEvery: 2});
  const metB = buildMetropolisPath({warmup: 6, frames: 32, stepEvery: 2});
  assert.equal(metA.digest, metB.digest);
  assert.deepEqual(metA.frames, metB.frames);
  assert.deepEqual(
    [...new Set(metA.frames.map((f) => f.segment))],
    METROPOLIS_SEGMENTS.map((s) => s.name),
  );
  assert.equal(metA.frames.filter((f) => f.stepTick).length, 16);
});

test('Metropolis path validator rejects OrbitControls violations', () => {
  assert.throws(
    () => validateMetropolisPath([{index: 0, eye: [0, 5, 5], target: [0, 5, 0]}]),
    /distance/,
  );
  assert.throws(
    () => validateMetropolisPath([{index: 0, eye: [0, 0, 100], target: [0, 5, 0]}]),
    /polar angle/,
  );
  assert.throws(
    () => validateMetropolisPath([{index: 0, eye: [0, 100, Number.NaN], target: [0, 0, 0]}]),
    /Non-finite/,
  );
});

test('CLI parser validates options and quick defaults', () => {
  const quick = parseCliArgs(['--quick']);
  assert.equal(quick.rounds, 1);
  assert.equal(quick.frames, 30);
  assert.equal(quick.warmup, 6);
  assert.equal(quick.sync, 'gpu');
  assert.equal(quick.requireCull, true);

  const custom = parseCliArgs([
    '--scenes', 'des-moines',
    '--renderers', 'auto,webgpu',
    '--rounds', '2',
    '--frames', '20',
    '--warmup', '4',
    '--viewport', '1440x900',
    '--sync', 'raf',
    '--allow-missing-cull',
  ]);
  assert.deepEqual(custom.scenes, ['des-moines']);
  assert.deepEqual(custom.renderers, ['auto', 'webgpu']);
  assert.deepEqual(custom.viewport, {width: 1440, height: 900});
  assert.equal(custom.sync, 'raf');
  assert.equal(custom.requireCull, false);

  assert.throws(() => parseCliArgs(['--scenes', 'gotham']), /Invalid --scenes/);
  assert.throws(() => parseCliArgs(['--renderers', 'vulkan']), /Invalid --renderers/);
  assert.throws(() => parseCliArgs(['--viewport', 'wide']), /Invalid --viewport/);
  assert.throws(() => parseCliArgs(['--sync', 'none']), /Invalid --sync/);
  assert.throws(() => parseCliArgs(['--compare', 'shadow']), /Invalid --compare/);
});

test('--compare modes configure defaults, URLs, and validation', () => {
  const cullCfg = parseCliArgs([]);
  assert.equal(cullCfg.compare, 'cull');
  assert.deepEqual(cullCfg.scenes, ['des-moines', 'metropolis']);
  assert.deepEqual(cullCfg.renderers, ['webgpu', 'webgl2']);
  const dmCullPair = getComparePair('cull', 'des-moines');
  assert.equal(buildRunUrl('http://127.0.0.1:1', 'webgpu', dmCullPair[0]),
    'http://127.0.0.1:1/des-moines?capture&clean&renderer=webgpu&cull=0&lod=0');
  assert.equal(buildRunUrl('http://127.0.0.1:1', 'webgpu', dmCullPair[1]),
    'http://127.0.0.1:1/des-moines?capture&clean&renderer=webgpu&cull=1&lod=0');
  assert.equal(dmCullPair[0].slot, 'cull0');
  assert.equal(dmCullPair[1].slot, 'cull1');

  const lodCfg = parseCliArgs(['--compare', 'lod']);
  assert.equal(lodCfg.compare, 'lod');
  assert.deepEqual(lodCfg.scenes, ['des-moines']);
  assert.deepEqual(lodCfg.renderers, ['webgpu', 'webgl2']);
  const lodPair = getComparePair('lod', 'des-moines');
  assert.equal(buildRunUrl('http://127.0.0.1:1', 'webgl2', lodPair[0]),
    'http://127.0.0.1:1/des-moines?capture&clean&renderer=webgl2&cull=1&lod=0');
  assert.equal(buildRunUrl('http://127.0.0.1:1', 'webgl2', lodPair[1]),
    'http://127.0.0.1:1/des-moines?capture&clean&renderer=webgl2&cull=1&lod=1');
  assert.throws(() => parseCliArgs(['--compare', 'lod', '--scenes', 'metropolis']), /Invalid --scenes/);

  const gpuCfg = parseCliArgs(['--compare', 'gpu']);
  assert.equal(gpuCfg.compare, 'gpu');
  assert.deepEqual(gpuCfg.scenes, ['metropolis']);
  assert.deepEqual(gpuCfg.renderers, ['webgpu']);
  const gpuPair = getComparePair('gpu', 'metropolis');
  assert.equal(buildRunUrl('http://127.0.0.1:1', 'webgpu', gpuPair[0]),
    'http://127.0.0.1:1/metropolis?paused=1&renderer=webgpu&cull=0');
  assert.equal(buildRunUrl('http://127.0.0.1:1', 'webgpu', gpuPair[1]),
    'http://127.0.0.1:1/metropolis?paused=1&renderer=webgpu&cull=gpu');
  assert.throws(() => parseCliArgs(['--compare', 'gpu', '--scenes', 'des-moines']), /Invalid --scenes/);
  assert.throws(() => parseCliArgs(['--compare', 'gpu', '--renderers', 'webgl2']), /Invalid --renderers/);
});

test('verifyRunMode checks Des Moines lod boolean and rejects Metropolis GPU fallbacks', () => {
  const [lod0Spec, lod1Spec] = getComparePair('lod', 'des-moines');
  verifyRunMode(lod0Spec, {
    actualBackend: 'webgpu', actualCull: true, actualLod: false,
    samples: [{frame: 0, cullStats: {cull: true, lod: false}}],
  });
  verifyRunMode(lod1Spec, {
    actualBackend: 'webgl2', actualCull: true, actualLod: true,
    samples: [{frame: 0, cullStats: {cull: true, lod: true}}],
  });
  assert.throws(() => verifyRunMode(lod1Spec, {
    actualBackend: 'webgpu', actualCull: true, actualLod: null,
    samples: [{frame: 0, cullStats: {cull: true}}],
  }), /boolean window\.cityStats\(\)\.lod/);
  assert.throws(() => verifyRunMode(lod1Spec, {
    actualBackend: 'webgpu', actualCull: true, actualLod: 1,
    samples: [{frame: 0, cullStats: {cull: true, lod: 1}}],
  }), /boolean window\.cityStats\(\)\.lod/);
  assert.throws(() => verifyRunMode(lod1Spec, {
    actualBackend: 'webgpu', actualCull: true, actualLod: true,
    samples: [{frame: 0, cullStats: {cull: true, lod: false}}],
  }), /cityStats\(\)\.lod=false/);

  // Default cull mode stays compatible without lod field, but verifies lod=false when exposed.
  const [, dmCull1Spec] = getComparePair('cull', 'des-moines');
  verifyRunMode(dmCull1Spec, {
    actualBackend: 'webgpu', actualCull: true, actualLod: null,
    samples: [{frame: 0, cullStats: {cull: true}}],
  });
  verifyRunMode(dmCull1Spec, {
    actualBackend: 'webgpu', actualCull: true, actualLod: false,
    samples: [{frame: 0, cullStats: {cull: true, lod: false}}],
  });
  assert.throws(() => verifyRunMode(dmCull1Spec, {
    actualBackend: 'webgpu', actualCull: true, actualLod: true,
    samples: [{frame: 0, cullStats: {cull: true, lod: true}}],
  }), /lod=0/);

  const [gpuBaseSpec, gpuSpec] = getComparePair('gpu', 'metropolis');
  verifyRunMode(gpuBaseSpec, {
    actualBackend: 'webgpu', actualCull: false, cullMode: 'none',
    samples: [{frame: 0, cullStats: {enabled: false}}],
  });
  verifyRunMode(gpuSpec, {
    actualBackend: 'webgpu', actualCull: true, cullMode: 'gpu',
    initialCullStats: {enabled: true, mode: 'gpu', fallbacks: 0},
    samples: [{frame: 0, cullStats: {enabled: true, mode: 'gpu', fallbacks: 0, main: {dispatches: 8}, reflection: {dispatches: 8}}}],
  });
  assert.throws(() => verifyRunMode(gpuBaseSpec, {
    actualBackend: 'webgl2', actualCull: false, cullMode: 'none', samples: [],
  }), /requires webgpu/);
  assert.throws(() => verifyRunMode(gpuSpec, {
    actualBackend: 'webgpu', actualCull: true, cullMode: 'chunks',
    initialCullStats: {enabled: true, mode: 'chunks', fallbacks: 0},
    samples: [{frame: 0, cullStats: {enabled: true, mode: 'chunks', fallbacks: 0}}],
  }), /mode="chunks"/);
  assert.throws(() => verifyRunMode(gpuSpec, {
    actualBackend: 'webgpu', actualCull: true, cullMode: 'gpu',
    initialCullStats: {enabled: true, mode: 'gpu', fallbacks: 0},
    samples: [{frame: 0, cullStats: {enabled: true, mode: 'gpu', fallbacks: 1}}],
  }), /1 fallback/);
  assert.throws(() => verifyRunMode(gpuSpec, {
    actualBackend: 'webgpu', actualCull: true, cullMode: 'gpu',
    initialCullStats: {enabled: true, mode: 'gpu', fallbacks: 0},
    samples: [{frame: 0, cullStats: {enabled: true, mode: 'gpu', fallback: true}}],
  }), /fallback=true/);
});

test('GPU indirect runs omit drawCalls and triangles counts/ratios and report dispatches', () => {
  const baseSamples = [
    {
      frame: 0,
      segment: 'central-bridge-low',
      frameCpuMs: 2.5,
      totalMs: 12.0,
      intervalMs: 16.6,
      renderCalls: 4,
      drawCalls: 322,
      triangles: 4510000,
      cullStats: {enabled: false, main: null, reflection: null},
      pose: {eye: [76, 52, 85], quat: [0, 0, 0, 1], fov: 48},
    },
  ];
  // Even if raw samples carried non-null Three.js render counts, mode==='gpu' must omit them.
  const gpuSamples = [
    {
      frame: 0,
      segment: 'central-bridge-low',
      frameCpuMs: 1.8,
      totalMs: 9.6,
      intervalMs: 16.6,
      renderCalls: 4,
      drawCalls: 300,
      triangles: 3900000,
      indirectDraws: true,
      cullStats: {
        enabled: true,
        mode: 'gpu',
        buildMs: 1.9,
        fallbacks: 0,
        main: {instances: 2156, visible: null, submitted: null, triangles: null, dispatches: 8},
        reflection: {instances: 2156, visible: null, submitted: null, triangles: null, dispatches: 8},
      },
      pose: {eye: [76, 52, 85], quat: [0, 0, 0, 1], fov: 48},
    },
  ];
  const baseSummary = summarizeRun(baseSamples);
  const gpuSummary = summarizeRun(gpuSamples);
  assert.equal(gpuSummary.render.drawCalls, null);
  assert.equal(gpuSummary.render.triangles, null);
  assert.equal(gpuSummary.render.drawCallsUncountable, true);
  assert.equal(gpuSummary.render.trianglesUncountable, true);
  assert.equal(gpuSummary.segments['central-bridge-low'].drawCalls, null);
  assert.equal(gpuSummary.segments['central-bridge-low'].triangles, null);
  assert.equal(gpuSummary.cull.mode, 'gpu');
  assert.equal(gpuSummary.cull.main.dispatches.p50, 8);
  assert.equal(gpuSummary.cull.main.visible, undefined);
  assert.equal(gpuSummary.cull.main.submitted, undefined);
  assert.equal(gpuSummary.cull.main.triangles, undefined);

  const round = {
    round: 1,
    order: ['cull=0', 'cull=gpu'],
    baseline: {summary: baseSummary},
    variant: {summary: gpuSummary},
  };
  const paired = summarizePairedRounds([round]);
  assert.equal(paired.aggregate.totalP50.pairedSpeedupGeomeanX, 1.25);
  assert.equal(paired.aggregate.drawCallsMean, undefined);
  assert.equal(paired.aggregate.trianglesMean, undefined);
  assert.equal(paired.rounds[0].ratios.drawCallsMean, undefined);
  assert.equal(paired.rounds[0].ratios.trianglesMean, undefined);

  const md = formatMarkdownReport({
    timestamp: '2027-01-01T00:00:00.000Z',
    env: {os: 'darwin', cpu: 'Apple M4 Pro', browser: 'chromium', browserVersion: '136'},
    config: {compare: 'gpu', viewport: {width: 1280, height: 720}, dpr: 1, sync: 'gpu', rounds: 1, warmup: 6, frames: 1},
    results: [
      {
        scene: 'metropolis',
        compare: 'gpu',
        requestedMode: 'webgpu',
        actualBackend: 'webgpu',
        gpu: 'apple metal-3',
        rounds: [round],
        paired,
      },
    ],
  });
  assert.match(md, /Compare: gpu \(cull=0 \/ cull=gpu\)/);
  assert.match(md, /Draw calls mean \(0 → gpu\)/);
  assert.match(md, /322 → n\/a \(indirect\)/);
  assert.match(md, /4\.51M → n\/a \(indirect\)/);
  assert.match(md, /Mode: gpu/);
  assert.match(md, /Main: instances p50 2156, dispatches p50 8/);
});

test('LOD comparison reports baseline/variant paired ratios and Markdown headers', () => {
  const mkLod = (totalMs, drawCalls, triangles, lod) => ({
    summary: summarizeRun([
      {
        frame: 0,
        segment: 'grand-avenue',
        shootMs: 3,
        frameCpuMs: 3,
        totalMs,
        intervalMs: 16.6,
        renderCalls: 16,
        drawCalls,
        triangles,
        cullStats: {cull: true, lod, trees: 21754, view: {queries: 5, count: 4500, groups: 500, objects: 650, ms: 0.1, fallbacks: 0}},
        pose: {eye: [-436.8, 13.8, -38.6], quat: [0, 0, 0, 1], fov: 56},
      },
    ]),
  });
  const round = {
    round: 1,
    order: ['lod=0', 'lod=1'],
    baseline: mkLod(16, 360, 6200000, false),
    variant: mkLod(10, 340, 3100000, true),
  };
  const paired = summarizePairedRounds([round]);
  assert.equal(paired.aggregate.totalP50.baselineMedian, 16);
  assert.equal(paired.aggregate.totalP50.variantMedian, 10);
  assert.equal(paired.aggregate.totalP50.pairedSpeedupGeomeanX, 1.6);
  assert.equal(paired.aggregate.trianglesMean.deltaPct, -50);

  const md = formatMarkdownReport({
    timestamp: '2027-01-01T00:00:00.000Z',
    env: {os: 'darwin', cpu: 'Apple M4 Pro', browser: 'chromium', browserVersion: '136'},
    config: {compare: 'lod', viewport: {width: 1280, height: 720}, dpr: 1, sync: 'gpu', rounds: 1, warmup: 6, frames: 1},
    results: [
      {
        scene: 'des-moines',
        compare: 'lod',
        requestedMode: 'webgpu',
        actualBackend: 'webgpu',
        gpu: 'apple metal-3',
        rounds: [round],
        paired,
      },
    ],
  });
  assert.match(md, /Compare: lod \(lod=0 \/ lod=1\)/);
  assert.match(md, /Triangles mean \(lod=0 → lod=1\)/);
  assert.match(md, /6\.20M → 3\.10M/);
  assert.match(md, /LOD: true/);
});

test('statistics, pose verification, paired ratios and Markdown report', () => {
  const series = summarizeSeries([10, 20, 30, 40, 50]);
  assert.equal(series.min, 10);
  assert.equal(series.p50, 30);
  assert.equal(series.max, 50);
  assert.equal(series.mean, 30);
  assert.equal(summarizeSeries([Number.NaN]), null);

  const mkSamples = (totalMs, drawCalls, triangles, withCull) => [
    {
      frame: 0,
      segment: 'grand-avenue',
      shootMs: 3,
      frameCpuMs: 3,
      gpuWaitMs: totalMs - 3,
      totalMs,
      intervalMs: 16.6,
      renderCalls: 16,
      drawCalls,
      triangles,
      cullStats: withCull
        ? {
            cull: true,
            trees: 21754,
            view: {queries: 5, count: 4500, groups: 500, objects: 650, ms: 0.1, fallbacks: 0},
            mirror: {queries: 5, count: 4400, groups: 520, objects: 680, ms: 0.09, fallbacks: 0},
          }
        : {cull: false},
      pose: {eye: [-436.8, 13.8, -38.6], quat: [0, 0, 0, 1], fov: 56},
    },
    {
      frame: 1,
      segment: 'river-corridor',
      shootMs: 3.5,
      frameCpuMs: 3.5,
      gpuWaitMs: totalMs - 3.5,
      totalMs,
      intervalMs: 16.7,
      renderCalls: 16,
      drawCalls,
      triangles,
      cullStats: withCull
        ? {
            cull: true,
            trees: 21754,
            view: {queries: 5, count: 5000, groups: 540, objects: 700, ms: 0.12, fallbacks: 0},
            mirror: {queries: 5, count: 4900, groups: 560, objects: 720, ms: 0.11, fallbacks: 0},
          }
        : {cull: false},
      pose: {eye: [118.9, 3.2, -478.1], quat: [0, 0, 0, 1], fov: 62},
    },
  ];

  const s0 = mkSamples(20, 400, 8000000, false);
  const s1 = mkSamples(10, 250, 4000000, true);
  const poseCheck = verifyPairedPoses(s0, s1);
  assert.equal(poseCheck.compared, 2);
  assert.equal(poseCheck.maxEyeDiff, 0);

  const drifted = structuredClone(s1);
  drifted[1].pose.eye[0] += 0.5;
  assert.throws(() => verifyPairedPoses(s0, drifted), /Camera pose mismatch/);

  const round1 = {
    round: 1,
    order: ['cull=0', 'cull=1'],
    poseCheck,
    cull0: {summary: summarizeRun(s0)},
    cull1: {summary: summarizeRun(s1)},
  };
  const round2 = {
    round: 2,
    order: ['cull=1', 'cull=0'],
    poseCheck,
    cull0: {summary: summarizeRun(mkSamples(22, 400, 8000000, false))},
    cull1: {summary: summarizeRun(mkSamples(11, 250, 4000000, true))},
  };
  const paired = summarizePairedRounds([round1, round2]);
  assert.equal(paired.aggregate.totalP50.pairedSpeedupGeomeanX, 2);
  assert.equal(paired.aggregate.trianglesMean.deltaPct, -50);

  const md = formatMarkdownReport({
    timestamp: '2027-01-01T00:00:00.000Z',
    env: {os: 'darwin', cpu: 'Apple M4 Pro', browser: 'chromium', browserVersion: '136'},
    config: {viewport: {width: 1280, height: 720}, dpr: 1, sync: 'gpu', rounds: 2, warmup: 6, frames: 2},
    results: [
      {
        scene: 'des-moines',
        requestedMode: 'webgpu',
        actualBackend: 'webgpu',
        gpu: 'apple metal-3',
        rounds: [round1, round2],
        paired,
      },
    ],
  });
  assert.match(md, /\| des-moines \| webgpu \| webgpu \| apple metal-3 \|/);
  assert.match(md, /2×/);
  assert.match(md, /Total trees indexed: 21754/);
  assert.match(md, /requested: webgpu, actual: webgpu/);
});

test('summarizes Metropolis main and reflection cullStats fields cleanly', () => {
  const metSamples = [
    {
      frame: 0,
      segment: 'central-bridge-low',
      frameCpuMs: 2.4,
      totalMs: 11.2,
      intervalMs: 16.6,
      renderCalls: 4,
      drawCalls: 344,
      triangles: 3917680,
      cullStats: {
        enabled: true,
        buildMs: 1.5,
        fallbacks: 0,
        main: {
          instances: 2156,
          visible: 410,
          submitted: 950,
          draws: 29,
          baselineDraws: 20,
          triangles: 286240,
          baselineTriangles: 641088,
          groups: 244,
          objects: 400,
          queryMs: 0.1,
        },
        reflection: {
          instances: 2156,
          visible: 405,
          submitted: 950,
          draws: 29,
          baselineDraws: 20,
          triangles: 286240,
          baselineTriangles: 641088,
          groups: 244,
          objects: 392,
          queryMs: 0.09,
        },
      },
      pose: {eye: [76, 52, 85], quat: [0, 0, 0, 1], fov: 48},
    },
  ];
  const summary = summarizeRun(metSamples);
  assert.equal(summary.cull.reported, true);
  assert.equal(summary.cull.buildMs, 1.5);
  assert.equal(summary.cull.fallbacksTotal, 0);
  assert.equal(summary.cull.main.visible.p50, 410);
  assert.equal(summary.cull.main.submitted.p50, 950);
  assert.equal(summary.cull.main.draws.p50, 29);
  assert.equal(summary.cull.main.ms.p50, 0.1);
  assert.equal(summary.cull.reflection.visible.p50, 405);

  const md = formatMarkdownReport({
    timestamp: '2027-01-01T00:00:00.000Z',
    env: {os: 'darwin', cpu: 'Apple M4 Pro', browser: 'chromium', browserVersion: '136'},
    config: {viewport: {width: 1280, height: 720}, dpr: 1, sync: 'gpu', rounds: 1, warmup: 6, frames: 1},
    results: [
      {
        scene: 'metropolis',
        requestedMode: 'auto',
        actualBackend: 'webgpu',
        gpu: 'apple metal-3',
        rounds: [{round: 1, order: ['cull=0', 'cull=1'], cull0: {summary}, cull1: {summary}}],
        paired: summarizePairedRounds([{round: 1, order: ['cull=0', 'cull=1'], cull0: {summary}, cull1: {summary}}]),
      },
    ],
  });
  assert.match(md, /Hierarchy build: 1\.5 ms/);
  assert.match(md, /Main: visible p50 410\/2156, submitted p50 950/);
  assert.match(md, /Reflection: visible p50 405\/2156, submitted p50 950/);
});

const root = resolve(import.meta.dirname, '../../..');
const dmHtml = resolve(root, 'dist/des-moines/index.html');
const metHtml = resolve(root, 'dist/web-graphics/metropolis/index-test.html');

test('Playwright smoke benchmark runs paired ?cull=0 vs ?cull=1 on built scenes', async (t) => {
  if (process.env.CITY_BENCH_BROWSER !== '1') {
    t.skip('Set CITY_BENCH_BROWSER=1 to exercise built scenes in Chrome');
    return;
  }
  const scenes = [];
  if (existsSync(dmHtml)) scenes.push('des-moines');
  if (existsSync(metHtml)) scenes.push('metropolis');
  if (!scenes.length) {
    t.skip('Neither dist/des-moines/index.html nor dist/web-graphics/metropolis/index-test.html is built');
    return;
  }
  const config = parseCliArgs([
    '--scenes', scenes.join(','),
    '--renderers', 'auto',
    '--rounds', '1',
    '--warmup', '6',
    '--frames', '10',
    '--viewport', '960x540',
  ]);
  const report = await runCityBench(config, {log: () => {}});
  assert.equal(report.results.length, scenes.length);
  for (const entry of report.results) {
    assert.ok(['webgpu', 'webgl2'].includes(entry.actualBackend));
    assert.equal(entry.rounds.length, 1);
    const r = entry.rounds[0];
    assert.equal(r.cull0.cullVerified, true);
    assert.equal(r.cull1.cullVerified, true);
    assert.equal(r.cull0.actualCull, false);
    assert.equal(r.cull1.actualCull, true);
    assert.ok(r.poseCheck.compared === 10 && r.poseCheck.maxEyeDiff <= 0.01);
    assert.ok(r.cull0.summary.render.drawCalls.mean > 0);
    assert.ok(r.cull1.summary.render.drawCalls.mean > 0);
    assert.ok(r.cull0.summary.timings.totalMs.p50 > 0);
    assert.ok(r.cull1.summary.timings.totalMs.p50 > 0);
  }
});
