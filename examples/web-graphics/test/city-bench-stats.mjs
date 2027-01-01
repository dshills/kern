// Pure statistics, paired ratio analysis, pose-consistency verification and Markdown reporting
// for the Des Moines and Metropolis Playwright rendering benchmarks.

const round3 = (n) => (Number.isFinite(n) ? Number(n.toFixed(3)) : null);
const round2 = (n) => (Number.isFinite(n) ? Number(n.toFixed(2)) : null);

export function summarizeSeries(values) {
  const finite = values.filter(Number.isFinite);
  if (!finite.length) return null;
  const sorted = [...finite].sort((a, b) => a - b);
  const at = (p) => sorted[Math.min(sorted.length - 1, Math.max(0, Math.ceil(sorted.length * p) - 1))];
  const mean = sorted.reduce((sum, v) => sum + v, 0) / sorted.length;
  return {
    n: sorted.length,
    min: round3(sorted[0]),
    p50: round3(at(0.5)),
    p95: round3(at(0.95)),
    p99: round3(at(0.99)),
    max: round3(sorted[sorted.length - 1]),
    mean: round3(mean),
  };
}

function summarizeBucket(items, {omitTriangles = false} = {}) {
  if (!items.length) return null;
  const pick = (fn) => summarizeSeries(items.map(fn));
  const out = {};
  const fields = [
    ['instances', (x) => x.instances],
    ['queries', (x) => x.queries],
    ['visible', (x) => x.visible ?? x.count],
    ['submitted', (x) => x.submitted],
    ['dispatches', (x) => x.dispatches],
    ['draws', (x) => x.draws],
    ['baselineDraws', (x) => x.baselineDraws],
    ...(omitTriangles ? [] : [['triangles', (x) => x.triangles]]),
    ['baselineTriangles', (x) => x.baselineTriangles],
    ['groups', (x) => x.groups],
    ['objects', (x) => x.objects],
    ['ms', (x) => x.queryMs ?? x.ms],
  ];
  for (const [name, fn] of fields) {
    const s = pick(fn);
    if (s) out[name] = s;
  }
  const hasFallbacks = items.some((x) => Number.isFinite(x.fallbacks));
  if (hasFallbacks) {
    out.fallbacksTotal = items.reduce((sum, x) => sum + (Number.isFinite(x.fallbacks) ? x.fallbacks : 0), 0);
  }
  return Object.keys(out).length ? out : null;
}

export function summarizeRun(samples) {
  if (!samples.length) throw Error('Cannot summarize empty benchmark run');
  const timingFields = [
    'shootMs',
    'cpuMs',
    'generationMs',
    'validationMs',
    'submitMs',
    'frameCpuMs',
    'gpuWaitMs',
    'totalMs',
    'intervalMs',
    'stepMs',
    'bytes',
  ];
  const timings = {};
  for (const field of timingFields) {
    const s = summarizeSeries(samples.map((row) => row[field]));
    if (s) timings[field] = s;
  }

  const indirectDraws = samples.some((row) => row.indirectDraws || row.cullStats?.mode === 'gpu');
  const drawCalls = indirectDraws ? null : summarizeSeries(samples.map((row) => row.drawCalls));
  const triangles = indirectDraws ? null : summarizeSeries(samples.map((row) => row.triangles));
  const renderCalls = summarizeSeries(samples.map((row) => row.renderCalls));

  const viewStats = samples.map((r) => r.cullStats?.view).filter(Boolean);
  const mirrorStats = samples.map((r) => r.cullStats?.mirror).filter(Boolean);
  const mainStats = samples.map((r) => r.cullStats?.main).filter(Boolean);
  const reflectionStats = samples.map((r) => r.cullStats?.reflection).filter(Boolean);

  const treeCounts = samples.map((r) => r.cullStats?.trees).filter(Number.isFinite);
  const buildMsValues = samples.map((r) => r.cullStats?.buildMs).filter(Number.isFinite);
  const topFallbacks = samples.map((r) => r.cullStats?.fallbacks).filter(Number.isFinite);
  const modes = samples.map((r) => r.cullStats?.mode).filter((m) => typeof m === 'string');
  const lods = samples.map((r) => r.cullStats?.lod).filter((v) => typeof v === 'boolean');

  const viewSummary = summarizeBucket(viewStats);
  const mirrorSummary = summarizeBucket(mirrorStats);
  const mainSummary = summarizeBucket(mainStats, {omitTriangles: indirectDraws});
  const reflectionSummary = summarizeBucket(reflectionStats, {omitTriangles: indirectDraws});

  let fallbacksTotal = null;
  if (topFallbacks.length) {
    fallbacksTotal = Math.max(...topFallbacks);
  } else if (viewSummary?.fallbacksTotal != null || mirrorSummary?.fallbacksTotal != null) {
    fallbacksTotal = (viewSummary?.fallbacksTotal ?? 0) + (mirrorSummary?.fallbacksTotal ?? 0);
  }

  const cull = {
    reported: Boolean(modes.length || lods.length || viewSummary || mirrorSummary || mainSummary || reflectionSummary),
    ...(modes.length ? {mode: modes.at(-1)} : {}),
    ...(lods.length ? {lod: lods.at(-1)} : {}),
    trees: treeCounts.length ? treeCounts[0] : null,
    buildMs: buildMsValues.length ? round3(buildMsValues[0]) : null,
    fallbacksTotal,
    view: viewSummary,
    mirror: mirrorSummary,
    main: mainSummary,
    reflection: reflectionSummary,
  };

  const segments = {};
  const bySegment = new Map();
  for (const row of samples) {
    if (!bySegment.has(row.segment)) bySegment.set(row.segment, []);
    bySegment.get(row.segment).push(row);
  }
  for (const [name, rows] of bySegment) {
    const segIndirect = rows.some((r) => r.indirectDraws || r.cullStats?.mode === 'gpu');
    segments[name] = {
      frames: rows.length,
      frameCpuMs: summarizeSeries(rows.map((r) => r.frameCpuMs ?? r.shootMs)),
      totalMs: summarizeSeries(rows.map((r) => r.totalMs)),
      drawCalls: segIndirect ? null : summarizeSeries(rows.map((r) => r.drawCalls)),
      triangles: segIndirect ? null : summarizeSeries(rows.map((r) => r.triangles)),
      primaryVisible: summarizeSeries(
        rows.map((r) => r.cullStats?.view?.count ?? r.cullStats?.main?.visible),
      ),
      mirrorVisible: summarizeSeries(
        rows.map((r) => r.cullStats?.mirror?.count ?? r.cullStats?.reflection?.visible),
      ),
    };
  }

  return {
    frames: samples.length,
    timings,
    render: {
      calls: renderCalls,
      drawCalls,
      triangles,
      ...(indirectDraws ? {drawCallsUncountable: true, trianglesUncountable: true} : {}),
    },
    cull,
    segments,
  };
}

export function verifyRunMode(runSpec, run) {
  if (runSpec.scene === 'des-moines') {
    if (runSpec.requireCull) {
      if (typeof run.actualCull !== 'boolean') {
        throw Error('Des Moines build does not expose window.cityStats().cull; rebuild with culling hooks or pass --allow-missing-cull');
      }
      if (run.actualCull !== runSpec.expectedCull) {
        throw Error(`Des Moines ?cull=${runSpec.cullParam} reported cityStats().cull=${run.actualCull}`);
      }
    }
    const checkLodValue = (value, present, context) => {
      if (runSpec.requireLod) {
        if (!present || typeof value !== 'boolean') {
          throw Error(`Des Moines ${context} did not expose boolean window.cityStats().lod (got ${typeof value})`);
        }
        if (value !== runSpec.expectedLod) {
          throw Error(`Des Moines ?lod=${runSpec.lodParam} ${context} reported cityStats().lod=${value}`);
        }
      } else if (present) {
        if (typeof value !== 'boolean') {
          throw Error(`Des Moines ${context} reported non-boolean window.cityStats().lod (${typeof value})`);
        }
        if (value !== runSpec.expectedLod) {
          throw Error(`Des Moines ?lod=${runSpec.lodParam} ${context} reported cityStats().lod=${value}`);
        }
      }
    };
    const hasInitialLod = run.actualLod !== null && run.actualLod !== undefined;
    checkLodValue(run.actualLod, hasInitialLod, 'startup');
    for (const sample of run.samples || []) {
      const cs = sample.cullStats;
      if (runSpec.requireCull && cs && typeof cs.cull === 'boolean' && cs.cull !== runSpec.expectedCull) {
        throw Error(`Des Moines frame ${sample.frame} reported cityStats().cull=${cs.cull}`);
      }
      const present = cs != null && Object.prototype.hasOwnProperty.call(cs, 'lod') && cs.lod !== undefined;
      checkLodValue(cs?.lod, present, `frame ${sample.frame}`);
    }
    return;
  }

  if (runSpec.requireWebGpu && run.actualBackend !== 'webgpu') {
    throw Error(`Metropolis --compare gpu requires webgpu, got ${run.actualBackend}`);
  }
  if (runSpec.requireCull) {
    if (typeof run.actualCull !== 'boolean') {
      throw Error('Metropolis build does not expose window.metro.cull; rebuild with culling hooks or pass --allow-missing-cull');
    }
    if (run.actualCull !== runSpec.expectedCull) {
      throw Error(`Metropolis ?cull=${runSpec.cullParam} reported metro.cull=${run.actualCull}`);
    }
  }
  if (!runSpec.expectedCull && run.cullMode === 'gpu') {
    throw Error('Metropolis ?cull=0 unexpectedly reported cullStats().mode="gpu"');
  }
  if (runSpec.expectedCullMode === 'gpu') {
    const checkGpuStats = (stats, context) => {
      if (!stats || typeof stats !== 'object') {
        throw Error(`Metropolis ?cull=gpu ${context} did not expose window.metro.cullStats()`);
      }
      if (stats.mode !== 'gpu') {
        const reason = stats.fallbackReason || stats.reason || '';
        const suffix = reason ? ` (${reason})` : '';
        throw Error(`Metropolis ?cull=gpu ${context} fell back or did not activate GPU culling: mode=${JSON.stringify(stats.mode)}${suffix}`);
      }
      if (stats.enabled === false) {
        throw Error(`Metropolis ?cull=gpu ${context} reported cullStats().enabled=false`);
      }
      if (stats.fallback === true || (typeof stats.fallback === 'string' && stats.fallback.length > 0)) {
        throw Error(`Metropolis ?cull=gpu ${context} reported fallback=${JSON.stringify(stats.fallback)}`);
      }
      if (typeof stats.fallbackReason === 'string' && stats.fallbackReason.length > 0) {
        throw Error(`Metropolis ?cull=gpu ${context} reported fallbackReason=${JSON.stringify(stats.fallbackReason)}`);
      }
      const fallbacks = (Number.isFinite(stats.fallbacks) ? stats.fallbacks : 0)
        + (Number.isFinite(stats.main?.fallbacks) ? stats.main.fallbacks : 0)
        + (Number.isFinite(stats.reflection?.fallbacks) ? stats.reflection.fallbacks : 0);
      if (fallbacks > 0) {
        throw Error(`Metropolis ?cull=gpu ${context} recorded ${fallbacks} fallback(s)`);
      }
    };
    if (run.cullMode !== 'gpu') {
      throw Error(`Metropolis ?cull=gpu startup did not activate GPU culling: mode=${JSON.stringify(run.cullMode)}`);
    }
    if (run.initialCullStats) checkGpuStats(run.initialCullStats, 'startup');
    for (const sample of run.samples || []) {
      checkGpuStats(sample.cullStats, `frame ${sample.frame}`);
    }
  }
}

export function verifyPairedPoses(cull0Samples, cull1Samples, tolerance = 1e-2, labels = ['cull=0', 'cull=1']) {
  if (cull0Samples.length !== cull1Samples.length) {
    throw Error(`Frame count mismatch between ${labels[0]} (${cull0Samples.length}) and ${labels[1]} (${cull1Samples.length})`);
  }
  let maxEyeDiff = 0;
  let maxFovDiff = 0;
  let compared = 0;
  for (let i = 0; i < cull0Samples.length; i++) {
    const a = cull0Samples[i].pose;
    const b = cull1Samples[i].pose;
    if (!a || !b) continue;
    compared++;
    if (a.eye && b.eye) {
      for (let k = 0; k < 3; k++) {
        maxEyeDiff = Math.max(maxEyeDiff, Math.abs(a.eye[k] - b.eye[k]));
      }
    }
    if (Number.isFinite(a.fov) && Number.isFinite(b.fov)) {
      maxFovDiff = Math.max(maxFovDiff, Math.abs(a.fov - b.fov));
    }
    if (maxEyeDiff > tolerance || maxFovDiff > tolerance) {
      throw Error(
        `Camera pose mismatch at frame ${i} (${cull0Samples[i].segment}): ` +
        `eye diff ${maxEyeDiff.toFixed(4)}, fov diff ${maxFovDiff.toFixed(4)}`
      );
    }
  }
  return {compared, maxEyeDiff: round3(maxEyeDiff), maxFovDiff: round3(maxFovDiff)};
}

function geomean(values) {
  const positive = values.filter((v) => Number.isFinite(v) && v > 0);
  if (!positive.length) return null;
  const meanLog = positive.reduce((s, v) => s + Math.log(v), 0) / positive.length;
  return round3(Math.exp(meanLog));
}

function ratio(a, b) {
  return Number.isFinite(a) && Number.isFinite(b) && b > 0 ? a / b : null;
}

function pctChange(baseline, culled) {
  if (!Number.isFinite(baseline) || !Number.isFinite(culled) || baseline <= 0) return null;
  return round2(((culled - baseline) / baseline) * 100);
}

export function summarizePairedRounds(rounds) {
  if (!rounds.length) throw Error('No paired rounds to summarize');
  const usesLegacyKeys = 'cull0' in rounds[0] && 'cull1' in rounds[0];
  const keyA = usesLegacyKeys ? 'cull0' : 'baseline';
  const keyB = usesLegacyKeys ? 'cull1' : 'variant';
  const getA = (round) => round[keyA];
  const getB = (round) => round[keyB];

  const metricPairs = [
    ['frameCpuP50', (r) => r.summary.timings.frameCpuMs?.p50 ?? r.summary.timings.shootMs?.p50],
    ['totalP50', (r) => r.summary.timings.totalMs?.p50],
    ['totalP95', (r) => r.summary.timings.totalMs?.p95],
    ['intervalP50', (r) => r.summary.timings.intervalMs?.p50],
    ['drawCallsMean', (r) => (r.summary.render.drawCallsUncountable ? null : r.summary.render.drawCalls?.mean)],
    ['trianglesMean', (r) => (r.summary.render.trianglesUncountable ? null : r.summary.render.triangles?.mean)],
  ];

  const perRound = rounds.map((round) => {
    const ratios = {};
    for (const [name, get] of metricPairs) {
      const a = get(getA(round));
      const b = get(getB(round));
      const speedup = ratio(a, b);
      if (speedup !== null) {
        ratios[name] = {
          [keyA]: round3(a),
          [keyB]: round3(b),
          speedupX: round3(speedup),
          deltaPct: pctChange(a, b),
        };
      }
    }
    return {
      round: round.round,
      order: round.order,
      poseCheck: round.poseCheck,
      ratios,
    };
  });

  const aggregate = {};
  for (const [name, get] of metricPairs) {
    const aValues = rounds.map((r) => get(getA(r))).filter(Number.isFinite);
    const bValues = rounds.map((r) => get(getB(r))).filter(Number.isFinite);
    const speedups = rounds.map((r) => ratio(get(getA(r)), get(getB(r)))).filter((v) => v !== null);
    if (!speedups.length) continue;
    const aMed = summarizeSeries(aValues).p50;
    const bMed = summarizeSeries(bValues).p50;
    aggregate[name] = {
      [`${keyA}Median`]: aMed,
      [`${keyB}Median`]: bMed,
      pairedSpeedupGeomeanX: geomean(speedups),
      pairedSpeedupMedianX: summarizeSeries(speedups).p50,
      deltaPct: pctChange(aMed, bMed),
    };
  }

  return {rounds: perRound, aggregate};
}

function fmt(value, suffix = '') {
  if (value === null || value === undefined || !Number.isFinite(value)) return 'n/a';
  return `${value}${suffix}`;
}

function formatBucketLine(label, bucket) {
  const parts = [];
  if (bucket.visible) {
    const total = bucket.instances ? `/${bucket.instances.p50}` : '';
    parts.push(`visible p50 ${fmt(bucket.visible.p50)}${total}`);
  } else if (bucket.instances) {
    parts.push(`instances p50 ${fmt(bucket.instances.p50)}`);
  }
  if (bucket.submitted) parts.push(`submitted p50 ${fmt(bucket.submitted.p50)}`);
  if (bucket.dispatches) parts.push(`dispatches p50 ${fmt(bucket.dispatches.p50)}`);
  if (bucket.draws) {
    const base = bucket.baselineDraws ? ` (baseline ${fmt(bucket.baselineDraws.p50)})` : '';
    parts.push(`culled-batch draws p50 ${fmt(bucket.draws.p50)}${base}`);
  }
  if (bucket.triangles) {
    const base = bucket.baselineTriangles ? ` (baseline ${Math.round(bucket.baselineTriangles.p50)})` : '';
    parts.push(`culled-batch tris p50 ${Math.round(bucket.triangles.p50)}${base}`);
  }
  if (bucket.queries) parts.push(`queries p50 ${fmt(bucket.queries.p50)}`);
  if (bucket.groups) parts.push(`groups p50 ${fmt(bucket.groups.p50)}`);
  if (bucket.objects) parts.push(`objects p50 ${fmt(bucket.objects.p50)}`);
  if (bucket.ms) parts.push(`cull CPU p50 ${fmt(bucket.ms.p50, ' ms')}`);
  if (bucket.fallbacksTotal != null) parts.push(`fallbacks ${bucket.fallbacksTotal}`);
  return parts.length ? `- ${label}: ${parts.join(', ')}` : null;
}

const COMPARE_REPORT_LABELS = {
  cull: {pair: 'cull=0 / cull=1', arrow: '0 → 1', section: 'cull stats (cull=1, last round)'},
  lod: {pair: 'lod=0 / lod=1', arrow: 'lod=0 → lod=1', section: 'cull/LOD stats (lod=1, last round)'},
  gpu: {pair: 'cull=0 / cull=gpu', arrow: '0 → gpu', section: 'cull stats (cull=gpu, last round)'},
};

export function formatMarkdownReport(report) {
  const compare = report.config.compare || 'cull';
  const labels = COMPARE_REPORT_LABELS[compare] || COMPARE_REPORT_LABELS.cull;
  const pickPair = (m) => [m.cull0Median ?? m.baselineMedian, m.cull1Median ?? m.variantMedian];
  const lines = [];
  lines.push(`# City Rendering Benchmark (${report.timestamp})`);
  lines.push('');
  lines.push(`- Host: ${report.env.os} · ${report.env.cpu}`);
  lines.push(`- Browser: ${report.env.browser} ${report.env.browserVersion}`);
  lines.push(`- Viewport: ${report.config.viewport.width}×${report.config.viewport.height} @ DPR ${report.config.dpr}`);
  lines.push(`- Sync mode: ${report.config.sync || 'gpu'}`);
  if (compare !== 'cull') lines.push(`- Compare: ${compare} (${labels.pair})`);
  lines.push(`- Rounds: ${report.config.rounds} paired (interleaved ${labels.pair}), warmup ${report.config.warmup}, frames ${report.config.frames}`);
  lines.push('');
  lines.push(`| Scene | Requested | Actual renderer | GPU | Frame CPU p50 (${labels.arrow}) | Total p50 (${labels.arrow}) | Draw calls mean (${labels.arrow}) | Triangles mean (${labels.arrow}) | Paired speedup (total p50) |`);
  lines.push('| --- | --- | --- | --- | ---: | ---: | ---: | ---: | ---: |');
  for (const entry of report.results) {
    const agg = entry.paired.aggregate;
    const cpu = agg.frameCpuP50 ? `${fmt(pickPair(agg.frameCpuP50)[0])} → ${fmt(pickPair(agg.frameCpuP50)[1])} ms` : 'n/a';
    const tot = agg.totalP50 ? `${fmt(pickPair(agg.totalP50)[0])} → ${fmt(pickPair(agg.totalP50)[1])} ms` : 'n/a';
    const lastRound = entry.rounds.at(-1);
    const lastVariant = lastRound?.variant ?? lastRound?.cull1;
    let draws = 'n/a';
    if (lastVariant?.summary?.render?.drawCallsUncountable) {
      const baseVals = entry.rounds
        .map((r) => (r.baseline ?? r.cull0)?.summary?.render?.drawCalls?.mean)
        .filter(Number.isFinite);
      const baseMed = baseVals.length ? summarizeSeries(baseVals).p50 : null;
      draws = baseMed != null ? `${Math.round(baseMed)} → n/a (indirect)` : 'n/a (indirect)';
    } else if (agg.drawCallsMean) {
      const [a, b] = pickPair(agg.drawCallsMean);
      draws = `${Math.round(a)} → ${Math.round(b)}`;
    }
    let tris = 'n/a';
    if (lastVariant?.summary?.render?.trianglesUncountable) {
      const baseVals = entry.rounds
        .map((r) => (r.baseline ?? r.cull0)?.summary?.render?.triangles?.mean)
        .filter(Number.isFinite);
      const baseMed = baseVals.length ? summarizeSeries(baseVals).p50 : null;
      tris = baseMed != null ? `${(baseMed / 1e6).toFixed(2)}M → n/a (indirect)` : 'n/a (indirect)';
    } else if (agg.trianglesMean) {
      const [a, b] = pickPair(agg.trianglesMean);
      tris = `${(a / 1e6).toFixed(2)}M → ${(b / 1e6).toFixed(2)}M`;
    }
    const speedup = agg.totalP50 ? `${fmt(agg.totalP50.pairedSpeedupGeomeanX, '×')}` : 'n/a';
    lines.push(`| ${entry.scene} | ${entry.requestedMode} | ${entry.actualBackend} | ${entry.gpu || 'unknown'} | ${cpu} | ${tot} | ${draws} | ${tris} | ${speedup} |`);
  }
  lines.push('');
  for (const entry of report.results) {
    const lastVariant = entry.rounds.at(-1)?.variant ?? entry.rounds.at(-1)?.cull1;
    const lastCull = lastVariant?.summary?.cull;
    if (!lastCull?.reported) continue;
    lines.push(`## ${entry.scene} (requested: ${entry.requestedMode}, actual: ${entry.actualBackend}) ${labels.section}`);
    lines.push('');
    if (lastCull.mode != null) lines.push(`- Mode: ${lastCull.mode}`);
    if (typeof lastCull.lod === 'boolean') lines.push(`- LOD: ${lastCull.lod}`);
    if (lastVariant?.summary?.render?.drawCallsUncountable || lastVariant?.summary?.render?.trianglesUncountable) {
      lines.push('- Render counts: drawCalls and triangles omitted for indirect draws (Three.js omits indirect draws from renderer.info)');
    }
    if (lastCull.trees != null) lines.push(`- Total trees indexed: ${lastCull.trees}`);
    if (lastCull.buildMs != null) lines.push(`- Hierarchy build: ${fmt(lastCull.buildMs, ' ms')}`);
    if (lastCull.fallbacksTotal != null && !lastCull.view && !lastCull.mirror) {
      lines.push(`- Fallbacks: ${lastCull.fallbacksTotal}`);
    }
    for (const [label, bucket] of [
      ['View', lastCull.view],
      ['Mirror', lastCull.mirror],
      ['Main', lastCull.main],
      ['Reflection', lastCull.reflection],
    ]) {
      if (!bucket) continue;
      const line = formatBucketLine(label, bucket);
      if (line) lines.push(line);
    }
    lines.push('');
  }
  return lines.join('\n');
}
