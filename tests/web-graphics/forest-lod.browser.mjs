// Build Des Moines first: npm --prefix examples/web-graphics run des-moines
// Compare paused shots with forest culling on and LOD off vs on.
// Run with node tests/web-graphics/forest-lod.browser.mjs [auto] [webgl2] [webgpu]
import assert from 'node:assert/strict';
import {withBrowser} from '../../examples/web-graphics/test/launch.mjs';

const WIDTH = 640;
const HEIGHT = 360;
const FPS = 48;
const DES_MOINES = new URL('../../dist/des-moines/index.html?capture', import.meta.url);

// Five shots spanning skyline overview, street close-up, river dive, river mirror, Capitol.
const SHOTS = [4, 16.5, 31.5, 43, 56];
// Two out-of-order passes so every shot is reached from three distinct predecessors.
const SEEK_PASSES = [
  [31.5, 4, 43, 16.5, 56],
  [16.5, 4, 56, 43, 31.5],
];
// Hard camera cuts in actionPose (t = 30.0 s and t = 50.625 s) stepped at 48 fps.
const CUTS = [
  {name: 'downtown->river', warmup: [1438 / FPS, 1439 / FPS], after: 1440 / FPS, remote: 16.5},
  {name: 'river->capitol', warmup: [2428 / FPS, 2429 / FPS], after: 2430 / FPS, remote: 4},
];

// Reasonable visual drift bounds for coarser distant tree meshes vs lod=0 baseline.
const VISUAL_LIMITS = {
  mae: 1.5,
  rmse: 6,
  changed16Ratio: 0.03,
  changed32Ratio: 0.01,
};

const sum = (values) => values.reduce((total, n) => total + n, 0);
const meanLevel = (levels) =>
  levels.reduce((total, n, level) => total + level * n, 0) / sum(levels);

function assertStats(stats, {lod, label}) {
  assert.equal(stats.cull, true, `${label}: expected culling enabled (cull=1)`);
  assert.equal(typeof stats.lod, 'boolean', `${label}: expected boolean cityStats().lod`);
  assert.equal(stats.lod, Boolean(lod), `${label}: requested lod=${lod} did not take effect`);
  assert.equal(stats.view.fallbacks, 0, `${label}: unexpected view culling fallback`);
  assert.equal(stats.mirror.fallbacks, 0, `${label}: unexpected mirror culling fallback`);
  assert.ok(
    stats.view.count > 0 && stats.view.count < stats.trees,
    `${label}: expected 0 < view.count (${stats.view.count}) < trees (${stats.trees})`,
  );
  const {levels} = stats.view;
  assert.ok(Array.isArray(levels) && levels.length >= 2, `${label}: expected view.levels array with >= 2 tiers`);
  for (const n of levels) {
    assert.ok(Number.isInteger(n) && n >= 0, `${label}: invalid level count ${n}`);
  }
  assert.equal(
    sum(levels),
    stats.view.count,
    `${label}: view.levels ${JSON.stringify(levels)} must sum to view.count (${stats.view.count})`,
  );
}

async function openCity(browser, mode, lod) {
  const page = await browser.newPage({viewport: {width: WIDTH, height: HEIGHT}, deviceScaleFactor: 1});
  const errors = [];
  page.on('pageerror', (error) => errors.push(error.message));
  try {
    const url = new URL(DES_MOINES);
    url.searchParams.set('renderer', mode);
    url.searchParams.set('cull', '1');
    url.searchParams.set('lod', String(lod));
    await page.goto(url.href);
    await page.waitForFunction(() => typeof window.shoot === 'function', null, {timeout: 90000});
    const backend = await page.evaluate(() => document.getElementById('status').textContent.trim().toLowerCase());
    assert.ok(['webgpu', 'webgl2'].includes(backend), `unexpected backend: ${backend}`);
    if (mode !== 'auto') assert.equal(backend, mode);
    const init = await page.evaluate(() => window.cityStats());
    assert.equal(init.cull, true, 'expected culling enabled (cull=1)');
    assert.equal(typeof init.lod, 'boolean', 'expected boolean cityStats().lod');
    assert.equal(init.lod, Boolean(lod), `requested lod=${lod} did not take effect`);
    return {page, backend, errors};
  } catch (error) {
    await page.close();
    throw error;
  }
}

async function shootAt(page, t) {
  return page.evaluate(async (time) => {
    await new Promise(requestAnimationFrame);
    const image = window.shoot(time, true).toDataURL();
    const stats = window.cityStats();
    return {time, image, stats};
  }, t);
}

async function compare([a, b]) {
  const canvas = document.createElement('canvas');
  canvas.width = 640;
  canvas.height = 360;
  const ctx = canvas.getContext('2d', {willReadFrequently: true});
  async function pixels(src) {
    const image = new Image();
    image.src = src;
    await image.decode();
    ctx.drawImage(image, 0, 0);
    return ctx.getImageData(0, 0, 640, 360).data;
  }
  const left = await pixels(a);
  const right = await pixels(b);
  const count = left.length / 4;
  let absSum = 0;
  let sqSum = 0;
  let maxDiff = 0;
  let changed8 = 0;
  let changed16 = 0;
  let changed32 = 0;
  let min = 255;
  let max = 0;
  for (let i = 0; i < left.length; i += 4) {
    const r = left[i];
    const g = left[i + 1];
    const b0 = left[i + 2];
    min = Math.min(min, r, g, b0);
    max = Math.max(max, r, g, b0);
    const dr = Math.abs(r - right[i]);
    const dg = Math.abs(g - right[i + 1]);
    const db = Math.abs(b0 - right[i + 2]);
    absSum += dr + dg + db;
    sqSum += dr * dr + dg * dg + db * db;
    const peak = Math.max(dr, dg, db);
    if (peak > maxDiff) maxDiff = peak;
    if (peak > 8) changed8++;
    if (peak > 16) changed16++;
    if (peak > 32) changed32++;
  }
  return {
    contrast: max - min,
    mae: absSum / (count * 3),
    rmse: Math.sqrt(sqSum / (count * 3)),
    maxDiff,
    changed8,
    changed16Ratio: changed16 / count,
    changed32Ratio: changed32 / count,
  };
}

async function assertConsistent(decoder, expected, actual, label) {
  assert.equal(actual.stats.view.count, expected.stats.view.count, `${label}: view.count drifted`);
  assert.deepEqual(actual.stats.view.levels, expected.stats.view.levels, `${label}: view.levels drifted`);
  assert.equal(actual.stats.render.triangles, expected.stats.render.triangles, `${label}: triangles drifted`);
  const diff = await decoder.evaluate(compare, [expected.image, actual.image]);
  assert.ok(diff.changed8 <= 23, `${label}: ${diff.changed8} pixels differed by >8 levels (max ${diff.maxDiff})`);
  assert.ok(diff.mae <= 0.1, `${label}: mae ${diff.mae.toFixed(3)} exceeded consistency tolerance`);
}

async function captureBaseline(browser, mode) {
  const {page, backend, errors} = await openCity(browser, mode, 0);
  try {
    const shots = new Map();
    const times = [...SHOTS, ...CUTS.map((cut) => cut.after)];
    for (const t of times) {
      const shot = await shootAt(page, t);
      assertStats(shot.stats, {lod: 0, label: `${mode}/${backend} lod=0 t=${t}`});
      shots.set(t, shot);
    }
    assert.equal(new Set(SHOTS.map((t) => shots.get(t).image)).size, SHOTS.length, 'camera did not advance');
    assert.deepEqual(errors, []);
    return {backend, shots};
  } finally {
    await page.close();
  }
}

async function captureLod(browser, decoder, mode, expectedBackend) {
  const {page, backend, errors} = await openCity(browser, mode, 1);
  try {
    assert.equal(backend, expectedBackend);
    const shots = new Map();
    for (const t of SHOTS) {
      const shot = await shootAt(page, t);
      assertStats(shot.stats, {lod: 1, label: `${mode}/${backend} lod=1 pass=1 t=${t}`});
      shots.set(t, shot);
    }
    assert.equal(new Set(SHOTS.map((t) => shots.get(t).image)).size, SHOTS.length, 'camera did not advance');

    for (const [index, order] of SEEK_PASSES.entries()) {
      for (const t of order) {
        const label = `${mode}/${backend} lod=1 seek-pass=${index + 2} t=${t}`;
        const repeat = await shootAt(page, t);
        assertStats(repeat.stats, {lod: 1, label});
        await assertConsistent(decoder, shots.get(t), repeat, label);
      }
    }

    for (const cut of CUTS) {
      let before;
      for (const t of cut.warmup) {
        before = await shootAt(page, t);
        assertStats(before.stats, {lod: 1, label: `${mode}/${backend} cut=${cut.name} pre t=${t}`});
      }
      const across = await shootAt(page, cut.after);
      assertStats(across.stats, {lod: 1, label: `${mode}/${backend} cut=${cut.name} across t=${cut.after}`});
      const jump = await decoder.evaluate(compare, [before.image, across.image]);
      assert.ok(jump.contrast > 30, `${mode}/${backend} cut=${cut.name}: blank pre-cut frame`);
      assert.ok(jump.mae > 10, `${mode}/${backend} cut=${cut.name}: cut did not jump (mae ${jump.mae.toFixed(2)})`);

      await shootAt(page, cut.remote);
      const fresh = await shootAt(page, cut.after);
      assertStats(fresh.stats, {lod: 1, label: `${mode}/${backend} cut=${cut.name} fresh t=${cut.after}`});
      await assertConsistent(decoder, fresh, across, `${mode}/${backend} cut=${cut.name} stale across cut`);
      shots.set(cut.after, across);
    }

    assert.deepEqual(errors, []);
    return {backend, shots};
  } finally {
    await page.close();
  }
}

await withBrowser(async (browser, modes) => {
  const decoder = await browser.newPage();
  try {
    for (const mode of modes.length ? modes : ['auto', 'webgl2']) {
      const baseline = await captureBaseline(browser, mode);
      const lod = await captureLod(browser, decoder, mode, baseline.backend);
      const times = [...SHOTS, ...CUTS.map((cut) => cut.after)];
      let totalFine = 0;
      let coarsenedShots = 0;
      let baseTriangles = 0;
      let lodTriangles = 0;

      for (const t of times) {
        const baseShot = baseline.shots.get(t);
        const lodShot = lod.shots.get(t);
        const baseLevels = baseShot.stats.view.levels;
        const lodLevels = lodShot.stats.view.levels;
        const extra = lodShot.stats.view.count - baseShot.stats.view.count;
        const label = `des-moines ${mode} ${lod.backend} t=${t}`;
        // Widened LOD bounds cover coarser crowns, so frustum edges may add a few trees but never drop any.
        assert.ok(extra >= 0, `${label}: lod dropped visible trees (${baseShot.stats.view.count} -> ${lodShot.stats.view.count})`);
        assert.ok(
          extra <= Math.max(20, Math.ceil(baseShot.stats.view.count * 0.02)),
          `${label}: unexpected extra visible trees (${baseShot.stats.view.count} -> ${lodShot.stats.view.count})`,
        );
        assert.equal(lodLevels.length, baseLevels.length, `${label}: view.levels length mismatch`);
        // Finest-first monotone coarsening: every finer prefix sum shrinks or holds up to edge additions.
        let basePrefix = 0;
        let lodPrefix = 0;
        for (let k = 0; k < lodLevels.length; k++) {
          basePrefix += baseLevels[k];
          lodPrefix += lodLevels[k];
          assert.ok(
            lodPrefix <= basePrefix + extra,
            `${label}: level ${k} refined past baseline (${JSON.stringify(baseLevels)} -> ${JSON.stringify(lodLevels)})`,
          );
        }
        const coarsened = meanLevel(lodLevels) > meanLevel(baseLevels);
        if (coarsened) coarsenedShots++;
        totalFine += lodLevels[0];
        baseTriangles += baseShot.stats.render.triangles;
        lodTriangles += lodShot.stats.render.triangles;

        const diff = await decoder.evaluate(compare, [baseShot.image, lodShot.image]);
        const savedPct = ((1 - lodShot.stats.render.triangles / baseShot.stats.render.triangles) * 100).toFixed(1);
        console.log(
          `${label} levels=${JSON.stringify(baseLevels)}->${JSON.stringify(lodLevels)} tri=${baseShot.stats.render.triangles}->${lodShot.stats.render.triangles} (-${savedPct}%) mae=${diff.mae.toFixed(2)} rmse=${diff.rmse.toFixed(2)} >16=${(diff.changed16Ratio * 100).toFixed(2)}% >32=${(diff.changed32Ratio * 100).toFixed(2)}%`,
        );

        assert.ok(diff.contrast > 30, `${label}: blank frame`);
        assert.ok(diff.mae <= VISUAL_LIMITS.mae, `${label}: mae ${diff.mae.toFixed(2)} > ${VISUAL_LIMITS.mae}`);
        assert.ok(diff.rmse <= VISUAL_LIMITS.rmse, `${label}: rmse ${diff.rmse.toFixed(2)} > ${VISUAL_LIMITS.rmse}`);
        assert.ok(
          diff.changed16Ratio <= VISUAL_LIMITS.changed16Ratio,
          `${label}: ${(diff.changed16Ratio * 100).toFixed(2)}% pixels >16 levels`,
        );
        assert.ok(
          diff.changed32Ratio <= VISUAL_LIMITS.changed32Ratio,
          `${label}: ${(diff.changed32Ratio * 100).toFixed(2)}% pixels >32 levels`,
        );
        assert.ok(
          lodShot.stats.render.triangles <= baseShot.stats.render.triangles,
          `${label}: lod increased submitted triangles`,
        );
        if (coarsened) {
          assert.ok(
            lodShot.stats.render.triangles < baseShot.stats.render.triangles,
            `${label}: coarsening ${JSON.stringify(baseLevels)}->${JSON.stringify(lodLevels)} did not reduce submitted triangles`,
          );
        }
      }

      assert.ok(totalFine > 0, `${mode}/${lod.backend}: expected finest level 0 trees across shots`);
      assert.ok(coarsenedShots > 0, `${mode}/${lod.backend}: expected LOD to coarsen trees relative to baseline`);
      assert.ok(
        lod.shots.get(16.5).stats.view.levels[0] > 0,
        `${mode}/${lod.backend}: expected near Grand Avenue trees in finest level 0`,
      );
      assert.ok(
        lodTriangles < baseTriangles * 0.9,
        `${mode}/${lod.backend}: expected >= 10% total triangle reduction (got ${baseTriangles} -> ${lodTriangles})`,
      );
      const totalSaved = ((1 - lodTriangles / baseTriangles) * 100).toFixed(1);
      console.log(
        `des-moines ${mode} ${lod.backend} summary: fine=${totalFine} coarsenedShots=${coarsenedShots}/${times.length} tri=${baseTriangles}->${lodTriangles} (-${totalSaved}%) passes=${SEEK_PASSES.length + 1} cuts=${CUTS.length}`,
      );
    }
  } finally {
    await decoder.close();
  }
});
