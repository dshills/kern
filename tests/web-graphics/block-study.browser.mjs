// Opens the built block study from disk, offline and without a server, in
// desktop Chrome: auto, webgpu and webgl2 side by side. Checks the backend in
// the page header, flight, picks by mouse, the visitor's drag and disposal.
// Captures go to dist/web-graphics/block-study/captures.
import assert from 'node:assert/strict';
import {mkdirSync} from 'node:fs';
import {join} from 'node:path';
import {fileURLToPath} from 'node:url';
import {withBrowser} from '../../examples/web-graphics/test/launch.mjs';
import {trackUploads} from '../../examples/web-graphics/test/uploads.mjs';

const site = new URL('../../dist/web-graphics/block-study/', import.meta.url);
const captures = join(fileURLToPath(site), 'captures');
mkdirSync(captures, {recursive: true});

async function open(browser, file, {mode = 'auto', ...options} = {}) {
  const page = await browser.newPage({viewport: {width: 1440, height: 900}, offline: true, ...options});
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  page.on('console', m => { if (m.type() === 'error') errors.push(m.text()); });
  await page.addInitScript(trackUploads, false);
  const url = new URL(file, site);
  if (mode !== 'auto') url.searchParams.set('renderer', mode);
  await page.goto(url.href);
  await page.waitForFunction(() => !document.querySelector('#status').textContent.startsWith('Loading'));
  const healthy = async () => {
    assert.deepEqual(errors, []);
    assert.equal(await page.locator('#error').textContent(), '');
  };
  await healthy();
  const header = (await page.locator('#status').textContent()).trim();
  const backend = /^● (WEBGPU|WEBGL2)  \/  wasm32$/.exec(header)?.[1].toLowerCase();
  assert.ok(backend, `header ${header}`);
  if (mode !== 'auto') assert.equal(backend, mode);
  return {page, healthy, header, backend};
}

// Mean difference of two captures, 0 to 255, and how much of the second is
// neither page nor background.
function compare(page, a, b) {
  return page.evaluate(async images => {
    const [p, q] = await Promise.all(images.map(async data => {
      const image = new Image();
      image.src = 'data:image/png;base64,' + data;
      await image.decode();
      const c = Object.assign(document.createElement('canvas'), {width: image.width, height: image.height}).getContext('2d');
      c.drawImage(image, 0, 0);
      return c.getImageData(0, 0, image.width, image.height).data;
    }));
    let sum = 0, drawn = 0;
    for (let i = 0; i < p.length; i += 4) {
      for (let k = 0; k < 3; k++) sum += Math.abs(p[i+k] - q[i+k]);
      if (Math.max(q[i], q[i+1], q[i+2]) > 90) drawn++;
    }
    return {difference: sum / (p.length * 0.75), drawn: drawn / (p.length / 4)};
  }, [a.toString('base64'), b.toString('base64')]);
}

async function check(browser, mode) {
  const {page, healthy, header, backend} = await open(browser, 'scene-test.html', {mode, reducedMotion: 'reduce'});
  const stats = () => page.evaluate(() => ({...host.stats, uploads: window.uploads}));
  const settled = () => page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(() => requestAnimationFrame(r)))));
  const stage = page.locator('#stage');
  const shot = async name => { await settled(); return stage.screenshot({path: join(captures, `${mode}-${name}.png`)}); };
  await page.waitForFunction(() => host.stats.frameCount > 0);
  assert.equal((await stats()).backend, backend);
  const opening = await shot('opening'), start = await stats();

  // Flight: the picture changes, and nothing but uniforms goes to the GPU.
  await page.locator('#play').click();
  await page.waitForFunction(n => host.stats.frameCount > n + 40, start.frameCount);
  const eye = () => page.evaluate(() => host.view.camera.position.toArray());
  // A drag while flying: the camera turns and then rests where it was left.
  const box = await stage.boundingBox();
  await page.mouse.move(box.x + 500, box.y + 400);
  await page.mouse.down();
  await page.mouse.move(box.x + 380, box.y + 380, {steps: 6});
  await page.mouse.up();
  await settled();
  const left = await eye();
  await page.waitForTimeout(600);
  assert.deepEqual(await eye(), left, 'the flight waits for the visitor');
  await page.waitForFunction(e => Math.hypot(...host.view.camera.position.toArray().map((v, i) => v - e[i])) > 0.5, left, {timeout: 15000});
  await page.locator('#play').click();
  const flying = await shot('flight'), flown = await stats();
  assert.equal(flown.uploads, start.uploads, 'no vertex, index or instance uploads in flight');
  const flight = await compare(page, opening, flying);
  assert.ok(flight.difference > 2 && flight.drawn > 0.15, JSON.stringify(flight));

  // Pick each building where it can be seen from the opening view.
  await page.evaluate(() => host.focus([-30, 25, 41], [0.6, 5.2, 2]));
  const built = await shot('built');
  const places = await page.evaluate(() => {
    const b = host.renderer().domElement.getBoundingClientRect(), seen = {};
    for (let y = 0.1; y < 0.95; y += 0.02) for (let x = 0.05; x < 0.95; x += 0.02) {
      const {id} = host.view.pick(2*x - 1, 1 - 2*y);
      if (id >= 300 && id < 380) (seen[Math.floor((id - 300) / 10)] ??= []).push([b.x + x*b.width, b.y + y*b.height]);
    }
    return Object.entries(seen).map(([building, at]) => [Number(building), at[at.length >> 1]]);
  });
  assert.ok(places.length >= 6, `${places.length} buildings in reach`);
  let least = Infinity;
  for (const [building, [x, y]] of places) {
    const {materialUpdates} = await stats();
    await page.mouse.click(x, y);
    await page.waitForFunction(n => host.stats.materialUpdates > n, materialUpdates);
    assert.match(await page.locator('#selection').textContent(), new RegExp(`^Node 3${building}\\d$`));
    least = Math.min(least, (await compare(page, built, await shot(`building-${building}`))).difference);
  }
  assert.ok(least > 2, `picks show: ${least}`);
  // the last one again lets go
  await page.mouse.click(...places.at(-1)[1]);
  const again = await compare(page, built, await shot('let-go'));
  assert.ok(again.difference < 0.05, `as built again: ${again.difference}`);
  assert.equal((await stats()).uploads, start.uploads, 'no uploads for picks');

  await page.evaluate(() => host.dispose());
  assert.equal((await stats()).liveObjects, 0);
  await healthy();
  await page.close();
  return `${mode}: ${header}, flight ${flight.difference.toFixed(1)}, ${places.length} buildings picked, least change ${least.toFixed(1)}`;
}

async function production(browser) {
  const {page, healthy, header} = await open(browser, 'scene.html');
  assert.equal(await page.locator('h1').textContent(), 'City Block Study');
  assert.equal(await page.evaluate(() => typeof window.host), 'undefined');
  assert.equal(await page.locator('#play').textContent(), 'Pause');
  await healthy();
  await page.close();
  return `scene.html: ${header}`;
}

const modes = process.argv.length > 2 ? process.argv.slice(2) : ['auto', 'webgpu', 'webgl2'];
await withBrowser(async browser => {
  const results = await Promise.allSettled([...modes.map(m => check(browser, m)), production(browser)]);
  for (const r of results) console.log(r.status === 'fulfilled' ? r.value : r.reason);
  if (results.some(r => r.status === 'rejected')) process.exitCode = 1;
});
