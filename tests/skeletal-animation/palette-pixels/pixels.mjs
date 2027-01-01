// Opt-in pixel parity check for the synthetic 64-joint, 20,000-vertex browser
// benchmark on Chrome hardware WebGL 2 and WebGPU.
//
//   node --test tests/skeletal-animation/palette-pixels/pixels.mjs
//
// Set BACKEND=webgl2 or BACKEND=webgpu to run a single backend. Set KERN or
// CHROME_BIN to override the compiler or Chrome binary.
import assert from 'node:assert/strict';
import {join} from 'node:path';
import test from 'node:test';
import {SCENE, build, launchChrome, routeBenchmark} from '../../../bench/skeletal-animation/palette/browser/bench.mjs';

const BACKGROUND = [33, 43, 59];
const TICKS = [0, 1, 40, 80, 119, 120, 180];
const BACKENDS = process.env.BACKEND ? [process.env.BACKEND] : ['webgl2', 'webgpu'];
for (const backend of BACKENDS) {
  assert.ok(['webgl2', 'webgpu'].includes(backend), 'Expected BACKEND webgl2 or webgpu, got ' + backend);
}

const modules = build();
const extra = new Map([['/pixels.mjs', join(import.meta.dirname, 'page.mjs')]]);

test('synthetic 64-joint 20k-vertex CPU vs PAL1 pixel parity', {timeout: 180000}, async t => {
  const browser = await launchChrome();
  t.after(() => browser.close());
  const chrome = browser.version();
  t.diagnostic('Chrome ' + chrome);

  for (const backend of BACKENDS) {
    for (const actors of [1, 4]) {
      await t.test(`${backend} · ${actors} actor${actors === 1 ? '' : 's'}`, async sub => {
        const page = await browser.newPage();
        const errors = [];
        page.on('pageerror', e => errors.push(e.message));
        page.on('console', m => { if (m.type() === 'error') errors.push(m.text()); });
        try {
          await routeBenchmark(page, modules, extra);
          await page.goto('https://palette.test/');
          const result = await page.evaluate(
            async plan => (await import('/pixels.mjs')).run(plan),
            {backend, ...SCENE, actors, ticks: TICKS},
          );
          assert.deepEqual(errors, []);
          sub.diagnostic(JSON.stringify({chrome, backend, actors, ...result}));
          assert.ok(result.maxPoseError <= 1e-5, 'Submitted pose error exceeded 1e-5: ' + result.maxPoseError);
          assert.equal(result.frames.length, TICKS.length);

          const minActors = actors === 1 ? 30000 : 150000;
          for (const frame of result.frames) {
            assert.deepEqual(frame.v1.corner, BACKGROUND, `tick ${frame.tick}: v1 canvas background mismatch`);
            assert.deepEqual(frame.pal1.corner, BACKGROUND, `tick ${frame.tick}: pal1 canvas background mismatch`);
            assert.ok(frame.v1.actorPixels >= minActors, `tick ${frame.tick}: too few v1 actor pixels (${frame.v1.actorPixels})`);
            assert.ok(frame.pal1.actorPixels >= minActors, `tick ${frame.tick}: too few pal1 actor pixels (${frame.pal1.actorPixels})`);
            const budget = Math.floor(frame.v1.actorPixels / 4000);
            assert.ok(
              Math.abs(frame.v1.actorPixels - frame.pal1.actorPixels) <= budget,
              `tick ${frame.tick}: actor coverage mismatch (v1=${frame.v1.actorPixels}, pal1=${frame.pal1.actorPixels})`,
            );
            assert.ok(
              frame.diff.visible <= budget,
              `tick ${frame.tick}: ${frame.diff.visible} visible pixel diffs exceed budget ${budget} (max=${frame.diff.max})`,
            );
            if (frame.tick >= 40) {
              const minSpan = frame.tick === 120 ? 50 : 5;
              assert.ok(
                frame.v1.lumaSpan >= minSpan && frame.pal1.lumaSpan >= minSpan,
                `tick ${frame.tick}: expected diffuse shading variation >= ${minSpan} (v1=${frame.v1.lumaSpan}, pal1=${frame.pal1.lumaSpan})`,
              );
            }
          }

          const minMotion = actors === 1 ? 10000 : 30000;
          assert.ok(result.motion.v1.visible > minMotion, `v1 motion too small: ${result.motion.v1.visible}`);
          assert.ok(result.motion.pal1.visible > minMotion, `pal1 motion too small: ${result.motion.pal1.visible}`);

          const tick120 = result.frames.find(f => f.tick === 120);
          assert.ok(
            result.staleBind.visible > minMotion,
            `bind-pose stale control too small: ${result.staleBind.visible}`,
          );
          assert.ok(
            result.staleOneTick.visible > 10 * Math.max(1, tick120.diff.visible),
            `one-tick stale control (${result.staleOneTick.visible}) did not clearly exceed tick 120 parity (${tick120.diff.visible})`,
          );

          assert.ok(
            result.shadow.unshadowed.visible <= Math.floor(tick120.v1.actorPixels / 4000),
            `unshadowed parity exceeded budget: ${result.shadow.unshadowed.visible}`,
          );
          if (actors === 4) {
            assert.ok(result.shadow.v1Mask > 500 && result.shadow.pal1Mask > 500,
              `expected inter-actor shadow at tick 120 (v1=${result.shadow.v1Mask}, pal1=${result.shadow.pal1Mask})`);
            assert.ok(
              result.shadow.maskDiff <= Math.max(2, Math.floor(result.shadow.v1Mask / 100)),
              `shadow mask mismatch at tick 120: ${result.shadow.maskDiff} of ${result.shadow.v1Mask}`,
            );
          }
        } finally {
          await page.close();
        }
      });
    }
  }
});
