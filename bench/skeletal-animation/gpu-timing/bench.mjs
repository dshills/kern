import assert from 'node:assert/strict';
import {writeFileSync} from 'node:fs';
import {join, resolve} from 'node:path';
import {fileURLToPath} from 'node:url';
import {parseArgs} from 'node:util';
import {SCENE, build, launchChrome, routeBenchmark} from '../palette/browser/bench.mjs';

const GPU_METRICS = ['shadowPassMs', 'colorPassMs', 'gpuPassTotalMs'];
const WALL_METRICS = ['stepMs', 'submitMs', 'totalMs'];
const ALL_METRICS = [...GPU_METRICS, ...WALL_METRICS];

function gcd(a, b) {
  a = Math.abs(Math.round(a));
  b = Math.abs(Math.round(b));
  while (b) [a, b] = [b, a % b];
  return a;
}

function round3(value) {
  const rounded = +value.toFixed(3);
  return Object.is(rounded, -0) ? 0 : rounded;
}

function stats(values) {
  const sorted = [...values].sort((a, b) => a - b);
  const percentile = p => round3(sorted[Math.ceil(p * sorted.length) - 1]);
  const mean = round3(values.reduce((sum, x) => sum + x, 0) / values.length);
  return {p50: percentile(0.5), p95: percentile(0.95), mean};
}

function summarize(pairs) {
  const valid = pairs.filter(p => !p.v1.disjoint && !p.pal1.disjoint);
  const disjointPairs = pairs.length - valid.length;
  assert.ok(valid.length > 0, 'All measured pairs were marked GPU disjoint');

  const summary = {};
  for (const key of ALL_METRICS) {
    summary[key] = {
      v1: stats(valid.map(p => p.v1[key])),
      pal1: stats(valid.map(p => p.pal1[key])),
      pal1MinusV1: stats(valid.map(p => p.pal1[key] - p.v1[key])),
    };
  }

  let quantumNs = 0;
  let zeroShadow = {v1: 0, pal1: 0};
  let zeroColor = {v1: 0, pal1: 0};
  let zeroTotal = {v1: 0, pal1: 0};
  for (const p of valid) {
    for (const mode of ['v1', 'pal1']) {
      if (p[mode].shadowNs === 0) zeroShadow[mode]++;
      else quantumNs = gcd(quantumNs, p[mode].shadowNs);
      if (p[mode].colorNs === 0) zeroColor[mode]++;
      else quantumNs = gcd(quantumNs, p[mode].colorNs);
      if (p[mode].totalNs === 0) zeroTotal[mode]++;
    }
  }

  return {
    validPairs: valid.length,
    disjointPairs,
    quantization: {
      observedQuantumNs: quantumNs || null,
      zeroShadow,
      zeroColor,
      zeroTotal,
    },
    summary,
  };
}

function medianSummary(runs) {
  const summary = structuredClone(runs[0].summary);
  for (const [key, modes] of Object.entries(summary)) {
    for (const [mode, statObj] of Object.entries(modes)) {
      for (const stat of Object.keys(statObj)) {
        const samples = runs.map(run => run.summary[key][mode][stat]).sort((a, b) => a - b);
        statObj[stat] = samples[Math.floor(samples.length / 2)];
      }
    }
  }
  return summary;
}

async function main() {
  const {values} = parseArgs({
    options: {
      renderer: {type: 'string', default: 'all'},
      full: {type: 'boolean'},
      qualification: {type: 'boolean'},
      'probe-only': {type: 'boolean'},
      out: {type: 'string'},
    },
  });
  if (!['all', 'webgpu', 'webgl2'].includes(values.renderer)) {
    throw Error('Expected --renderer all, webgpu, or webgl2');
  }
  if (values.full && values.qualification) {
    throw Error('Choose either --full or --qualification');
  }
  const backends = values.renderer === 'all' ? ['webgpu', 'webgl2'] : [values.renderer];
  const sampling = values.qualification ? {warm: 120, count: 1000, repetitions: 5}
    : values.full ? {warm: 60, count: 240}
    : {warm: 8, count: 20};
  const modules = values['probe-only'] ? new Map() : build();
  const extra = new Map([['/gpu-timing.mjs', join(import.meta.dirname, 'page.mjs')]]);

  const browser = await launchChrome();
  try {
    const chrome = browser.version();
    const results = [];

    for (const backend of backends) {
      const page = await browser.newPage();
      const errors = [];
      page.on('pageerror', e => errors.push(e.message));
      page.on('console', m => { if (m.type() === 'error') errors.push(m.text()); });
      try {
        await routeBenchmark(page, modules, extra);
        await page.goto('https://palette.test/');
        const capability = await page.evaluate(
          async b => (await import('/gpu-timing.mjs')).probe(b),
          backend,
        );
        assert.deepEqual(errors, []);
        console.error('probe', backend, capability.supported ? 'SUPPORTED' : 'UNSUPPORTED', capability.reason ?? '');

        if (!capability.supported || values['probe-only']) {
          results.push({backend, capability, status: capability.supported ? 'probed' : 'unsupported'});
          continue;
        }

        const plan = {backend, ...SCENE, ...sampling};
        const runs = [], medians = [];
        for (const actors of [1, 4]) {
          const group = [];
          for (let runIndex = 0; runIndex < (plan.repetitions ?? 1); runIndex++) {
            await page.goto('https://palette.test/');
            const timeoutMs = values.qualification ? 600000 : values.full ? 240000 : 60000;
            const timer = setTimeout(() => browser.close(), timeoutMs).unref();
            const raw = await page.evaluate(
              async p => (await import('/gpu-timing.mjs')).run(p),
              {...plan, actors, runIndex},
            );
            clearTimeout(timer);
            assert.deepEqual(errors, []);

            const {pairs, ...metadata} = raw;
            assert.equal(pairs.length, plan.count);
            assert.ok(metadata.maxPoseError <= 1e-5, 'Submitted pose error exceeded 1e-5: ' + metadata.maxPoseError);
            for (const [i, {tick, first, v1, pal1}] of pairs.entries()) {
              assert.equal(tick, plan.warm + 1 + i);
              assert.equal(first, (i + runIndex) % 2 ? 'pal1' : 'v1');
              for (const t of [v1, pal1]) {
                for (const key of ALL_METRICS) {
                  assert.ok(Number.isFinite(t[key]) && t[key] >= 0, `Invalid ${key}: ${t[key]}`);
                }
                assert.equal(t.totalNs, t.shadowNs + t.colorNs);
              }
            }

            const statsBlock = summarize(pairs);
            const run = {actors, runNumber: runIndex + 1, firstMeasured: pairs[0].first, ...metadata, ...statsBlock, pairs};
            if (runs.length) assert.deepEqual(run.adapter, runs[0].adapter);
            if (group.length) assert.deepEqual(run.sizes, group[0].sizes);
            console.error(
              backend, actors, 'actors', 'run', runIndex + 1,
              'gpuPassTotalMs', statsBlock.summary.gpuPassTotalMs,
              'quantumNs', statsBlock.quantization.observedQuantumNs,
              'disjoint', statsBlock.disjointPairs,
            );
            group.push(run);
            runs.push(run);
          }
          if (plan.repetitions > 1) {
            let quantumNs = 0;
            for (const r of group) {
              if (r.quantization.observedQuantumNs) quantumNs = gcd(quantumNs, r.quantization.observedQuantumNs);
            }
            medians.push({
              actors,
              validPairs: group.reduce((s, r) => s + r.validPairs, 0),
              disjointPairs: group.reduce((s, r) => s + r.disjointPairs, 0),
              observedQuantumNs: quantumNs || null,
              summary: medianSummary(group),
            });
          }
        }
        results.push({
          backend,
          capability,
          status: 'measured',
          plan,
          ...(medians.length && {medians}),
          runs,
        });
      } finally {
        await page.close();
      }
    }

    const report = {chrome, results};
    const compact = {
      chrome,
      results: results.map(r => r.runs ? {...r, runs: r.runs.map(({pairs, ...rest}) => rest)} : r),
    };
    console.log(JSON.stringify(compact, null, 2));
    if (values.out) writeFileSync(values.out, JSON.stringify(report, null, 2) + '\n');
  } finally {
    await browser.close();
  }
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) await main();
