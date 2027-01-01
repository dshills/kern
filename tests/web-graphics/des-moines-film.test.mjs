// The movie exporter's shutter, without a browser or a built page. The fake
// renderer draws a new picture only once per animation frame, as Three.js does.
import assert from 'node:assert/strict';
import test from 'node:test';
import {expose, fps} from '../../examples/web-graphics/des-moines/render.mjs';

test('each shutter sample draws its own time within its movie frame', async (t) => {
  const {window, requestAnimationFrame} = globalThis;
  t.after(() => Object.assign(globalThis, {window, requestAnimationFrame}));
  let frame = 0, drawn = -1, picture;
  const pending = [], samples = [];
  globalThis.requestAnimationFrame = (callback) => {
    if (!pending.length) setImmediate(() => {
      frame++;
      for (const run of pending.splice(0)) run();
    });
    pending.push(callback);
  };
  globalThis.window = {shoot(time, raw) {
    assert.equal(raw, true);
    if (drawn !== frame) [drawn, picture] = [frame, time];
    return picture;
  }};
  const ctx = {globalAlpha: 1, drawImage(image) { samples.push([image, this.globalAlpha]); }};
  const cuts = [0, 7.5, 13.125, 20.625, 30, 35.625, 46.875, 50.625, 60];
  const shot = (time) => cuts.findLastIndex((cut) => cut <= time);
  let last = -1;
  for (let i = 0; i < 60 * fps; i++) {
    await expose(ctx, i / fps, fps);
    const [[a, first], [b, second]] = samples;
    assert.equal(samples.length, 2);
    assert.deepEqual([first, second, ctx.globalAlpha], [1, 0.5, 1]);
    assert.ok(a > last && b > a, `frame ${i} repeats a sample: ${a}, ${b}`);
    assert.ok(Math.abs(b - a - 0.25 / fps) < 1e-9);
    assert.ok(a >= i / fps && b < (i + 1) / fps);
    assert.equal(shot(a), shot(b));
    last = b;
    samples.length = 0;
  }
});
