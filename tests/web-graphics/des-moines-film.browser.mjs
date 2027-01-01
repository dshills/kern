// The movie exporter's samples in real Chrome. Compare each one with a settled
// render of its own time, so a repeated picture, a late reflection or a shot
// from across a cut fails. Then export a few small frames around a cut.
//
//   npm --prefix examples/web-graphics run des-moines
//   node tests/web-graphics/des-moines-film.browser.mjs [auto] [webgl2]
//
// Names select renderers. The export needs H.264 WebCodecs, FFmpeg and a
// renderer chosen by auto, so it runs with auto. CAPTURES names a directory to
// keep the movie in.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {once} from 'node:events';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {createServer} from 'node:http';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {expose, film, fps} from '../../examples/web-graphics/des-moines/render.mjs';
import {withBrowser} from '../../examples/web-graphics/test/launch.mjs';

const width = 640, height = 360;
// Both sides of every cut, then moving water by the dam and along the river.
const frames = [360, 630, 990, 1440, 1710, 2250, 2430].flatMap((cut) => [cut - 1, cut]).concat(1733, 1872);
const modes = process.argv.slice(2);
if (!modes.length) modes.push('auto', 'webgl2');

const html = readFileSync(new URL('../../dist/des-moines/index.html', import.meta.url));
const server = createServer((req, res) => res.writeHead(200, {'Content-Type': 'text/html'}).end(html));
server.listen(0, '127.0.0.1');
await once(server, 'listening');

async function samples(browser, mode) {
  const page = await browser.newPage({viewport: {width, height}});
  const errors = [];
  page.on('pageerror', (error) => errors.push(error.message));
  await page.goto(`http://127.0.0.1:${server.address().port}/?capture&clean&renderer=${mode}`);
  await page.waitForFunction(() => typeof window.shoot === 'function', null, {timeout: 120000});
  await page.evaluate('window.expose = ' + expose);
  const results = await page.evaluate(async ({frames, width, height, fps}) => {
    const context = () => new OffscreenCanvas(width, height).getContext('2d', {alpha: false, willReadFrequently: true});
    const copy = context(), movie = context(), shoot = window.shoot;
    const pixels = (image) => {
      copy.drawImage(image, 0, 0);
      return copy.getImageData(0, 0, width, height).data;
    };
    const difference = (a, b) => {
      let most = 0, changed = 0;
      for (let i = 0; i < a.length; i++) {
        const d = Math.abs(a[i] - b[i]);
        most = Math.max(most, d);
        changed += d > 0;
      }
      return {most, changed};
    };
    // Visit another shot first. Draw twice, so anything that trails its
    // frame by one has caught up.
    const settled = async (time) => {
      let result;
      for (const at of [(time + 20) % 60, time, time]) {
        await new Promise(requestAnimationFrame);
        result = pixels(shoot(at, true));
      }
      return result;
    };
    let taken = [];
    window.shoot = (time, raw) => {
      const image = shoot(time, raw);
      taken.push({time, data: pixels(image)});
      return image;
    };
    const results = [];
    for (const frame of frames) {
      taken = [];
      await expose(movie, frame / fps, fps);
      const blend = movie.getImageData(0, 0, width, height).data;
      const [a, b] = taken, truth = [await settled(a.time), await settled(b.time)];
      results.push({
        frame,
        times: taken.map(({time}) => time),
        apart: difference(a.data, b.data),
        stale: [difference(a.data, truth[0]), difference(b.data, truth[1])],
        blend: difference(blend, truth[0].map((v, i) => Math.round((v + truth[1][i]) / 2))),
      });
    }
    return results;
  }, {frames, width, height, fps});
  const status = await page.locator('#status').textContent();
  await page.close();
  assert.deepEqual(errors, []);
  if (mode !== 'auto') assert.equal(status.toLowerCase(), mode);
  for (const {frame, times, apart, stale, blend} of results) {
    const where = `${status} frame ${frame}`;
    assert.deepEqual(times, [(frame / fps) + 0.125 / fps, (frame / fps) + 0.375 / fps], where);
    assert.ok(apart.changed > width * height * 0.02, `${where} repeats a sample: ${JSON.stringify(apart)}`);
    for (const {most} of stale) assert.ok(most <= 1, `${where} drew a stale picture, off by ${most}`);
    assert.ok(blend.most <= 2, `${where} is not the average of its samples, off by ${blend.most}`);
  }
  const least = Math.min(...results.map(({apart}) => apart.changed));
  console.log(`${mode} ${status}: ${results.length} frames, both samples fresh, at least ${least} channel values apart`);
}

async function movie() {
  const work = process.env.CAPTURES || mkdtempSync(join(tmpdir(), 'kern-film-'));
  try {
    const output = join(work, 'cut.mp4'), cut = 1440, first = cut - 4, count = 8;
    await film({width, height, first, frames: count, output});
    const raw = execFileSync('ffmpeg', ['-loglevel', 'error', '-i', output, '-map', '0:v', '-fps_mode', 'passthrough', '-f', 'rawvideo', '-pix_fmt', 'gray', '-'], {maxBuffer: 1 << 28});
    const size = width * height;
    assert.equal(raw.length, count * size);
    const steps = Array.from({length: count - 1}, (_, k) => {
      let sum = 0;
      for (let i = 0; i < size; i++) sum += Math.abs(raw[k * size + i] - raw[(k + 1) * size + i]);
      return sum / size;
    });
    const jump = steps.splice(cut - first - 1, 1)[0];
    console.log(`movie: cut ${jump.toFixed(1)}, other steps ${steps.map((s) => s.toFixed(1)).join(' ')}`);
    assert.ok(Math.min(...steps) > 0.3, 'The movie repeats a frame');
    assert.ok(jump > 1.5 * Math.max(...steps), 'The cut is missing or blended');
  } finally {
    if (!process.env.CAPTURES) rmSync(work, {recursive: true});
  }
}

try {
  await withBrowser(async (browser) => { for (const mode of modes) await samples(browser, mode); });
  if (modes.includes('auto')) await movie();
} finally {
  server.close();
}
