// node --test examples/web-graphics/render/quality/test.mjs (set KERN to override compiler).
import assert from 'node:assert/strict';
import {mkdtempSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import test from 'node:test';
import {pathToFileURL} from 'node:url';
import {build} from 'esbuild';
import {kernModules} from '../build.mjs';

// Bundle the adapter the way a scene does, so the real Kern and JS both run.
const kern = process.env.KERN ? resolve(process.env.KERN) : 'kern';
const dir = mkdtempSync(join(tmpdir(), 'kern-quality-'));
let quality;
try {
  const outfile = join(dir, 'quality.mjs');
  await build({
    entryPoints: [join(import.meta.dirname, 'index.mjs')], bundle: true, format: 'esm', target: 'es2022',
    outfile, plugins: [kernModules(kern, dir)], logLevel: 'warning',
  });
  quality = (await import(pathToFileURL(outfile))).createQuality();
} finally {
  rmSync(dir, {recursive: true});
}

const profiles = ['balanced', 'cinematic', 'performance', 'capture'];
const backends = ['webgpu', 'webgl2'];
const size = (w, h, dpr = 1, profile = 'balanced', backend = 'webgpu') =>
  quality.size(w, h, dpr, profile, backend);

test('common screens', () => {
  assert.deepEqual(size(1920, 1080), {width: 1920, height: 1080});
  assert.deepEqual(size(1440, 900, 2), {width: 2160, height: 1350});
  assert.deepEqual(size(390, 844, 3), {width: 585, height: 1266});
  assert.deepEqual(size(390, 844, 3, 'cinematic'), {width: 780, height: 1688});
  assert.deepEqual(size(390, 844, 3, 'performance'), {width: 390, height: 844});
  assert.deepEqual(size(1920, 1080, 2, 'cinematic'), {width: 3840, height: 2160});
  assert.deepEqual(size(1920, 1080, 2, 'performance'), {width: 1920, height: 1080});
  assert.deepEqual(size(1920, 1080, 0.75), {width: 1440, height: 810});
});

test('capture is the rounded CSS size on any dpr and backend', () => {
  for (const backend of backends) {
    for (const dpr of [1, 2, 3]) {
      assert.deepEqual(size(390.4, 843.6, dpr, 'capture', backend), {width: 390, height: 844});
    }
  }
  assert.deepEqual(size(7680, 4320, 2, 'capture'), {width: 7680, height: 4320});
  assert.deepEqual(size(16384, 8192, 1, 'capture'), {width: 8192, height: 4096});
});

test('budgets, limits and aspect hold across a size sweep', () => {
  const budgets = {balanced: [1.2e6, 3686400], cinematic: [2e6, 8294400], performance: [6e5, 2073600]};
  const sides = [1, 97, 320, 390, 600, 601, 844, 1080, 1366, 2560, 3840, 7680, 20000];
  for (const w of sides) for (const h of sides) for (const dpr of [1, 1.25, 2, 3]) {
    for (const [profile, [phone, desktop]] of Object.entries(budgets)) {
      for (const backend of backends) {
        const out = size(w, h, dpr, profile, backend);
        const label = `${w}x${h}@${dpr} ${profile} ${backend}: ${out.width}x${out.height}`;
        const budget = (Math.min(w, h) <= 600 ? phone : desktop) * (backend === 'webgl2' ? 0.75 : 1);
        assert.ok(Number.isInteger(out.width) && Number.isInteger(out.height), label);
        assert.ok(out.width >= 1 && out.height >= 1, label);
        assert.ok(out.width <= 4096 && out.height <= 4096, label);
        assert.ok(out.width * out.height <= budget, label);
        assert.ok(out.width <= w * dpr + 1e-3 && out.height <= h * dpr + 1e-3, label);
        // Each side is within one pixel of a single common scale.
        if (out.width > 1 && out.height > 1) {
          assert.ok((out.width + 1) / w > out.height / h && (out.height + 1) / h > out.width / w, label);
        }
      }
    }
  }
});

test('bad measurements stay renderable', () => {
  for (const bad of [0, -1, NaN, Infinity]) {
    for (const profile of profiles) {
      assert.deepEqual(size(bad, 100, 1, profile), {width: 1, height: 1});
      assert.deepEqual(size(100, bad, 1, profile), {width: 1, height: 1});
    }
    assert.deepEqual(size(800, 700, bad), {width: 800, height: 700});
  }
  const huge = size(1e300, 1e300, 2);
  assert.ok(huge.width >= 1 && huge.width <= 4096 && huge.height === huge.width);
});

test('unknown names and non-numbers throw', () => {
  assert.throws(() => size(1, 1, 1, 'ultra'), TypeError);
  assert.throws(() => size(1, 1, 1, 'toString'), TypeError);
  assert.throws(() => size(1, 1, 1, 'balanced', 'webgl'), TypeError);
  assert.throws(() => size('1', 1, 1), TypeError);
});
