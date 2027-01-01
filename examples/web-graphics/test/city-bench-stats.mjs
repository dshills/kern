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

function summarizeBucket(items) {
  if (!items.length) return null;
  const pick = (fn) => summarizeSeries(items.map(fn));
  const out = {};
  const fields = [
    ['instances', (x) => x.instances],
    ['queries', (x) => x.queries],
    ['visible', (x) => x.visible ?? x.count],
    ['submitted', (x) => x.submitted],
    ['draws', (x) => x.draws],
    ['baselineDraws', (x) => x.baselineDraws],
    ['triangles', (x) => x.triangles],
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

  const drawCalls = summarizeSeries(samples.map((row) => row.drawCalls));
  const triangles = summarizeSeries(samples.map((row) => row.triangles));
  const renderCalls = summarizeSeries(samples.map((row) => row.renderCalls));

  const viewStats = samples.map((r) => r.cullStats?.view).filter(Boolean);
  const mirrorStats = samples.map((r) => r.cullStats?.mirror).filter(Boolean);
  const mainStats = samples.map((r) => r.cullStats?.main).filter(Boolean);
  const reflectionStats = samples.map((r) => r.cullStats?.reflection).filter(Boolean);

  const treeCounts = samples.map((r) => r.cullStats?.trees).filter(Number.isFinite);
  const buildMsValues = samples.map((r) => r.cullStats?.buildMs).filter(Number.isFinite);
  const topFallbacks = samples.map((r) => r.cullStats?.fallbacks).filter(Number.isFinite);

  const viewSummary = summarizeBucket(viewStats);
  const mirrorSummary = summarizeBucket(mirrorStats);
  const mainSummary = summarizeBucket(mainStats);
  const reflectionSummary = summarizeBucket(reflectionStats);

  let fallbacksTotal = null;
  if (topFallbacks.length) {
    fallbacksTotal = Math.max(...topFallbacks);
  } else if (viewSummary?.fallbacksTotal != null || mirrorSummary?.fallbacksTotal != null) {
    fallbacksTotal = (viewSummary?.fallbacksTotal ?? 0) + (mirrorSummary?.fallbacksTotal ?? 0);
  }

  const cull = {
    reported: Boolean(viewSummary || mirrorSummary || mainSummary || reflectionSummary),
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
    segments[name] = {
      frames: rows.length,
      frameCpuMs: summarizeSeries(rows.map((r) => r.frameCpuMs ?? r.shootMs)),
      totalMs: summarizeSeries(rows.map((r) => r.totalMs)),
      drawCalls: summarizeSeries(rows.map((r) => r.drawCalls)),
      triangles: summarizeSeries(rows.map((r) => r.triangles)),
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
    render: {calls: renderCalls, drawCalls, triangles},
    cull,
    segments,
  };
}

export function verifyPairedPoses(cull0Samples, cull1Samples, tolerance = 1e-2) {
  if (cull0Samples.length !== cull1Samples.length) {
    throw Error(`Frame count mismatch between cull=0 (${cull0Samples.length}) and cull=1 (${cull1Samples.length})`);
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
  const metricPairs = [
    ['frameCpuP50', (r) => r.summary.timings.frameCpuMs?.p50 ?? r.summary.timings.shootMs?.p50],
    ['totalP50', (r) => r.summary.timings.totalMs?.p50],
    ['totalP95', (r) => r.summary.timings.totalMs?.p95],
    ['intervalP50', (r) => r.summary.timings.intervalMs?.p50],
    ['drawCallsMean', (r) => r.summary.render.drawCalls?.mean],
    ['trianglesMean', (r) => r.summary.render.triangles?.mean],
  ];

  const perRound = rounds.map((round) => {
    const ratios = {};
    for (const [name, get] of metricPairs) {
      const c0 = get(round.cull0);
      const c1 = get(round.cull1);
      const speedup = ratio(c0, c1);
      if (speedup !== null) {
        ratios[name] = {
          cull0: round3(c0),
          cull1: round3(c1),
          speedupX: round3(speedup),
          deltaPct: pctChange(c0, c1),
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
    const c0Values = rounds.map((r) => get(r.cull0)).filter(Number.isFinite);
    const c1Values = rounds.map((r) => get(r.cull1)).filter(Number.isFinite);
    const speedups = rounds.map((r) => ratio(get(r.cull0), get(r.cull1))).filter((v) => v !== null);
    if (!speedups.length) continue;
    const c0Med = summarizeSeries(c0Values).p50;
    const c1Med = summarizeSeries(c1Values).p50;
    aggregate[name] = {
      cull0Median: c0Med,
      cull1Median: c1Med,
      pairedSpeedupGeomeanX: geomean(speedups),
      pairedSpeedupMedianX: summarizeSeries(speedups).p50,
      deltaPct: pctChange(c0Med, c1Med),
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
  }
  if (bucket.submitted) parts.push(`submitted p50 ${fmt(bucket.submitted.p50)}`);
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
  return `- ${label}: ${parts.join(', ')}`;
}

export function formatMarkdownReport(report) {
  const lines = [];
  lines.push(`# City Rendering Benchmark (${report.timestamp})`);
  lines.push('');
  lines.push(`- Host: ${report.env.os} · ${report.env.cpu}`);
  lines.push(`- Browser: ${report.env.browser} ${report.env.browserVersion}`);
  lines.push(`- Viewport: ${report.config.viewport.width}×${report.config.viewport.height} @ DPR ${report.config.dpr}`);
  lines.push(`- Sync mode: ${report.config.sync || 'gpu'}`);
  lines.push(`- Rounds: ${report.config.rounds} paired (interleaved cull=0 / cull=1), warmup ${report.config.warmup}, frames ${report.config.frames}`);
  lines.push('');
  lines.push('| Scene | Requested | Actual renderer | GPU | Frame CPU p50 (0 → 1) | Total p50 (0 → 1) | Draw calls mean (0 → 1) | Triangles mean (0 → 1) | Paired speedup (total p50) |');
  lines.push('| --- | --- | --- | --- | ---: | ---: | ---: | ---: | ---: |');
  for (const entry of report.results) {
    const agg = entry.paired.aggregate;
    const cpu = agg.frameCpuP50 ? `${fmt(agg.frameCpuP50.cull0Median)} → ${fmt(agg.frameCpuP50.cull1Median)} ms` : 'n/a';
    const tot = agg.totalP50 ? `${fmt(agg.totalP50.cull0Median)} → ${fmt(agg.totalP50.cull1Median)} ms` : 'n/a';
    const draws = agg.drawCallsMean ? `${Math.round(agg.drawCallsMean.cull0Median)} → ${Math.round(agg.drawCallsMean.cull1Median)}` : 'n/a';
    const tris = agg.trianglesMean
      ? `${(agg.trianglesMean.cull0Median / 1e6).toFixed(2)}M → ${(agg.trianglesMean.cull1Median / 1e6).toFixed(2)}M`
      : 'n/a';
    const speedup = agg.totalP50 ? `${fmt(agg.totalP50.pairedSpeedupGeomeanX, '×')}` : 'n/a';
    lines.push(`| ${entry.scene} | ${entry.requestedMode} | ${entry.actualBackend} | ${entry.gpu || 'unknown'} | ${cpu} | ${tot} | ${draws} | ${tris} | ${speedup} |`);
  }
  lines.push('');
  for (const entry of report.results) {
    const lastCull1 = entry.rounds.at(-1)?.cull1?.summary?.cull;
    if (!lastCull1?.reported) continue;
    lines.push(`## ${entry.scene} (requested: ${entry.requestedMode}, actual: ${entry.actualBackend}) cull stats (cull=1, last round)`);
    lines.push('');
    if (lastCull1.trees != null) lines.push(`- Total trees indexed: ${lastCull1.trees}`);
    if (lastCull1.buildMs != null) lines.push(`- Hierarchy build: ${fmt(lastCull1.buildMs, ' ms')}`);
    if (lastCull1.fallbacksTotal != null && !lastCull1.view && !lastCull1.mirror) {
      lines.push(`- Fallbacks: ${lastCull1.fallbacksTotal}`);
    }
    for (const [label, bucket] of [
      ['View', lastCull1.view],
      ['Mirror', lastCull1.mirror],
      ['Main', lastCull1.main],
      ['Reflection', lastCull1.reflection],
    ]) {
      if (!bucket) continue;
      lines.push(formatBucketLine(label, bucket));
    }
    lines.push('');
  }
  return lines.join('\n');
}
