// Build Des Moines first: npm --prefix examples/web-graphics run des-moines
// Check temporal anti-aliasing: cold resets, history accumulation, motion and cuts.
// Run with node tests/web-graphics/temporal.browser.mjs [auto] [webgpu] [webgl2]
import assert from 'node:assert/strict';
import {withBrowser} from '../../examples/web-graphics/test/launch.mjs';

const WIDTH = 640;
const HEIGHT = 360;
const FPS = 48;
const DES_MOINES = new URL('../../dist/des-moines/index.html?capture&clean&taa=1', import.meta.url);
const MODES = ['auto', 'webgpu', 'webgl2'];

const STATIC_TIME = 16.5; // Grand Avenue: thin geometry and foliage alias readily.
const STATIC_FRAMES = 16;
const MOTION_FRAMES = 12;
const CUT_TIME = 43; // A remote view, far from STATIC_TIME.

// Loose bounds. They separate "same image" from "history leaked", not image quality.
const REPEAT_MAE = 0.5; // identical call sequences, in 8-bit levels
const CUT_RATIO = 0.5; // error to the new view, relative to distance from the old one

// Runs in the page. Pixels stay there; only statistics and metrics return to Node.
function installHelpers([width, height]) {
  const canvas = document.createElement('canvas');
  canvas.width = width;
  canvas.height = height;
  const ctx = canvas.getContext('2d', {willReadFrequently: true});
  const frames = new Map();

  window.temporal = {
    async shot(name, time, history) {
      await new Promise(requestAnimationFrame);
      // Copy before yielding: the GPU canvas need not survive presentation.
      const source = history ? window.shoot(time, true, true) : window.shoot(time, true);
      ctx.clearRect(0, 0, width, height);
      ctx.drawImage(source, 0, 0, width, height);
      const data = ctx.getImageData(0, 0, width, height).data;
      frames.set(name, data);

      let sum = 0;
      let squares = 0;
      let gradient = 0;
      let previous = 0;
      for (let i = 0, x = 0; i < data.length; i += 4, x = (x + 1) % width) {
        const luma = 0.2126 * data[i] + 0.7152 * data[i + 1] + 0.0722 * data[i + 2];
        sum += luma;
        squares += luma * luma;
        if (x) gradient += Math.abs(luma - previous);
        previous = luma;
      }
      const count = width * height;
      const mean = sum / count;
      return {
        taa: {...window.cityStats().taa},
        mean,
        deviation: Math.sqrt(Math.max(0, squares / count - mean * mean)),
        // Mean horizontal luma step: a rough measure of edge energy and aliasing.
        gradient: gradient / (height * (width - 1)),
      };
    },

    compare(first, second) {
      const a = frames.get(first);
      const b = frames.get(second);
      let absolute = 0;
      let squares = 0;
      let changed8 = 0;
      let changed32 = 0;
      let max = 0;
      for (let i = 0; i < a.length; i += 4) {
        let peak = 0;
        for (let channel = 0; channel < 3; channel++) {
          const d = Math.abs(a[i + channel] - b[i + channel]);
          absolute += d;
          squares += d * d;
          peak = Math.max(peak, d);
        }
        if (peak > 8) changed8++;
        if (peak > 32) changed32++;
        max = Math.max(max, peak);
      }
      const count = width * height;
      return {
        mae: absolute / (count * 3),
        rmse: Math.sqrt(squares / (count * 3)),
        changed8: changed8 / count,
        changed32: changed32 / count,
        max,
      };
    },
  };
}

const describe = (d) =>
  `mae=${d.mae.toFixed(3)} rmse=${d.rmse.toFixed(3)} >8=${(d.changed8 * 100).toFixed(2)}% >32=${(d.changed32 * 100).toFixed(2)}% max=${d.max}`;

const history = ({taa}) => `age=${taa.age} weight=${taa.weight.toFixed(3)}`;

async function check(browser, mode) {
  const page = await browser.newPage({viewport: {width: WIDTH, height: HEIGHT}, deviceScaleFactor: 1});
  const errors = [];
  page.on('pageerror', (error) => errors.push(error.message));
  page.on('console', (message) => {
    if (message.type() === 'error') errors.push(message.text());
  });
  try {
    const url = new URL(DES_MOINES);
    url.searchParams.set('renderer', mode);
    if (process.env.KERN_RENDER_ALL === '1') url.searchParams.set('render', 'all');
    await page.goto(url.href);
    await page.waitForFunction(() => typeof window.shoot === 'function' ||
      !['LOADING', 'WEBGPU', 'WEBGL2'].includes(document.querySelector('#status').textContent.trim()),
      null, {timeout: 120000});
    const backend = await page.evaluate(() => document.getElementById('status').textContent.trim().toLowerCase());
    assert.ok(['webgpu', 'webgl2'].includes(backend), `${mode}: unexpected backend ${backend}`);
    if (mode !== 'auto') assert.equal(backend, mode);
    await page.evaluate(installHelpers, [WIDTH, HEIGHT]);

    const label = `temporal ${mode}/${backend}`;
    const compare = (a, b) => page.evaluate(([x, y]) => window.temporal.compare(x, y), [a, b]);
    const shoot = async (name, time, continued = false) => {
      const shot = await page.evaluate(
        (args) => window.temporal.shot(...args),
        [name, time, continued],
      );
      const where = `${label} ${name} t=${time.toFixed(4)}`;
      assert.ok(Number.isFinite(shot.taa.age), `${where}: missing cityStats().taa.age`);
      assert.ok(
        Number.isFinite(shot.taa.weight) && shot.taa.weight >= 0 && shot.taa.weight <= 1,
        `${where}: invalid cityStats().taa.weight ${shot.taa.weight}`,
      );
      if (continued) {
        // A cut may restart the age. Every other continuation must keep history.
        if (name !== 'cut') assert.ok(shot.taa.age > 0, `${where}: continuation has age ${shot.taa.age}`);
      } else {
        assert.equal(shot.taa.age, 0, `${where}: cold shot did not reset history`);
      }
      assert.ok(shot.deviation > 5, `${where}: blank frame (luma deviation ${shot.deviation.toFixed(2)})`);
      return shot;
    };

    // Static view: one cold frame, then history at an unchanged timestamp.
    const cold = await shoot('cold', STATIC_TIME);
    const steps = [];
    let previous = 'cold';
    let settled;
    for (let i = 1; i <= STATIC_FRAMES; i++) {
      const name = `static${i}`;
      const shot = await shoot(name, STATIC_TIME, true);
      if (settled) assert.ok(shot.taa.age >= settled.taa.age, `${label}: age fell on a static view`);
      settled = shot;
      steps.push((await compare(previous, name)).mae);
      previous = name;
    }
    const accumulated = await compare('cold', previous);
    assert.ok(accumulated.mae > 0, `${label}: continuation never changed the cold image`);
    const late = steps.slice(-4).reduce((a, b) => a + b, 0) / 4;
    // Jitter may leave a little flicker, but accumulation must not diverge.
    assert.ok(late <= steps[0] + 0.1, `${label}: static frame deltas grew (${steps[0]} -> ${late})`);
    console.log(`${label} static cold-vs-accumulated ${describe(accumulated)}`);
    console.log(
      `${label} static ${history(settled)} step-mae=[${steps.map((v) => v.toFixed(3)).join(' ')}] gradient=${cold.gradient.toFixed(3)}->${settled.gradient.toFixed(3)}`,
    );

    // A cold shot after accumulation must forget it, and a replay must match.
    await shoot('reset', STATIC_TIME);
    const reset = await compare('cold', 'reset');
    assert.ok(reset.mae <= REPEAT_MAE, `${label}: cold reset retained history (${describe(reset)})`);
    for (let i = 1; i <= STATIC_FRAMES; i++) await shoot('replay', STATIC_TIME, true);
    const replay = await compare(previous, 'replay');
    assert.ok(replay.mae <= REPEAT_MAE, `${label}: history replay drifted (${describe(replay)})`);
    console.log(`${label} repeat cold ${describe(reset)}`);
    console.log(`${label} repeat history ${describe(replay)}`);

    // Adjacent frames: history follows the camera instead of freezing or smearing.
    await shoot('motion-origin', STATIC_TIME);
    for (let i = 1; i <= STATIC_FRAMES; i++) await shoot('motion-start', STATIC_TIME, true);
    let moving;
    let end = STATIC_TIME;
    for (let i = 1; i <= MOTION_FRAMES; i++) {
      end = STATIC_TIME + i / FPS;
      moving = await shoot('motion-end', end, true);
    }
    await shoot('motion-current', end);
    const current = await compare('motion-end', 'motion-current');
    const stale = await compare('motion-end', 'motion-origin');
    const travel = await compare('motion-origin', 'motion-current');
    console.log(`${label} motion ${history(moving)} travel ${describe(travel)}`);
    console.log(`${label} motion vs-current ${describe(current)}`);
    console.log(`${label} motion vs-origin ${describe(stale)}`);
    assert.ok(travel.mae > 0, `${label}: camera did not move`);
    assert.ok(current.mae < stale.mae, `${label}: moving history is closer to the old view than the current one`);

    // Ask to continue across a large time cut. Old pixels must be rejected.
    await shoot('cut-cold', CUT_TIME);
    await shoot('before-cut', STATIC_TIME);
    for (let i = 1; i <= STATIC_FRAMES; i++) await shoot('before-cut', STATIC_TIME, true);
    const cut = await shoot('cut', CUT_TIME, true);
    assert.equal(cut.taa.age, 0);
    assert.equal(cut.taa.weight, 0);
    const error = await compare('cut', 'cut-cold');
    assert.ok(error.mae <= REPEAT_MAE, label + ' cut diverged from the cold view');
    const jump = await compare('cut', 'before-cut');
    console.log(`${label} cut ${history(cut)} vs-cold ${describe(error)}`);
    console.log(
      `${label} cut vs-previous ${describe(jump)} ghost-ratio=${(error.mae / jump.mae).toFixed(3)}`,
    );
    assert.ok(jump.mae > 5, `${label}: time cut did not change the view (mae ${jump.mae.toFixed(2)})`);
    assert.ok(error.mae < jump.mae * CUT_RATIO, `${label}: history survived the time cut`);

    const restored = await page.evaluate(() => {
      const camera = window.desMoinesBench.view.camera;
      const projection = camera.projectionMatrix.clone();
      camera.updateProjectionMatrix();
      return !camera.view?.enabled && projection.equals(camera.projectionMatrix);
    });
    assert.ok(restored, label + ' left camera jitter on the picking projection');
    assert.deepEqual(errors, [], `${label}: page errors`);
  } finally {
    await page.close();
  }
}

await withBrowser(async (browser, args) => {
  for (const mode of args) assert.ok(MODES.includes(mode), `unknown backend ${mode}; expected ${MODES.join(' or ')}`);
  for (const mode of args.length ? args : ['auto', 'webgl2']) await check(browser, mode);
});
