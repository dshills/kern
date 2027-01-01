// Opens the built flange assembly from disk, offline and without a server, in
// desktop Chrome: auto, webgpu and webgl2 side by side. Checks the backend in
// the page header, the depth test of the lines pixel by pixel, picks by
// mouse, dragging, frame times and disposal.
// Captures go to dist/web-graphics/technical/captures.
import assert from 'node:assert/strict';
import {mkdirSync} from 'node:fs';
import {join} from 'node:path';
import {fileURLToPath} from 'node:url';
import {withBrowser} from '../../examples/web-graphics/test/launch.mjs';

const site = new URL('../../dist/web-graphics/technical/', import.meta.url);
const captures = join(fileURLToPath(site), 'captures');
mkdirSync(captures, {recursive: true});

async function open(browser, file, {mode = 'auto', benchmark, ...options} = {}) {
  const page = await browser.newPage({viewport: {width: 1440, height: 900}, offline: true, ...options});
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  page.on('console', m => { if (m.type() === 'error') errors.push(m.text()); });
  const url = new URL(file, site);
  if (mode !== 'auto') url.searchParams.set('renderer', mode);
  if (benchmark) url.searchParams.set('benchmark', '1');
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

// Finds lines in the picture. Contours that show, and contours that a part
// covers, are looked up by their color at their middle. Rays against the
// parts say which is which.
function depthTest(page, png) {
  return page.evaluate(async data => {
    const image = new Image();
    image.src = 'data:image/png;base64,' + data;
    await image.decode();
    const c = Object.assign(document.createElement('canvas'), {width: image.width, height: image.height}).getContext('2d');
    c.drawImage(image, 0, 0);
    const pixels = c.getImageData(0, 0, image.width, image.height).data;
    const {camera, scene} = host.view, V = camera.position.constructor;
    // Hide the ribbons from the rays, which then meet only the parts.
    const lines = [];
    for (let id = 100; id < 400; id++) if (host.view.get(id)?.isInstancedMesh) lines.push(host.view.get(id));
    lines.forEach(l => { l.visible = false; });
    scene.updateMatrixWorld();
    const eye = camera.position, ribbons = [], centers = [], axis = (m, i, k) => new V().fromArray(m, 16*i + 4*k);
    const place = at => {
      const p = at.clone().project(camera);
      return {at, x: (p.x + 1) / 2 * image.width, y: (1 - p.y) / 2 * image.height};
    };
    // Contours, and the center lines, whose color is much like theirs.
    for (const id of [...Array(100).keys()].map(i => 100 + i).concat(300)) {
      const m = host.view.get(id)?.instanceMatrix?.array;
      for (let i = 0; m && i < m.length / 16; i++) {
        const along = axis(m, i, 0), at = axis(m, i, 3);
        if (along.length() < 1e-5) continue;
        (id < 200 ? ribbons : centers).push([-0.5, -0.25, 0, 0.25, 0.5].map(k => place(at.clone().addScaledVector(along, k))));
      }
    }
    const ink = ([r, g, b]) => g > 130 && g > r + 35 && g > b + 8;
    const near = (x, y) => {
      for (let i = -1; i <= 1; i++) for (let j = -1; j <= 1; j++) {
        const k = 4 * ((Math.round(y) + j) * image.width + Math.round(x) + i);
        if (ink(pixels.slice(k, k + 3))) return true;
      }
      return false;
    };
    // The distance along the ray to the nearest part.
    const reach = ({at}) => {
      const ray = at.clone().sub(eye).normalize();
      let best = Infinity;
      for (let id = 30; id < 36; id++) {
        const hits = [], mesh = host.view.get(id);
        caster.ray.origin.copy(eye);
        caster.ray.direction.copy(ray);
        mesh.raycast(caster, hits);
        for (const h of hits) best = Math.min(best, h.distance);
      }
      return best;
    };
    const caster = window.caster();
    // How far each point of a ribbon is in front of the parts.
    const clear = ribbons.map(r => r.map(p => reach(p) - p.at.distanceTo(eye)));
    lines.forEach(l => { l.visible = true; });
    const seen = ribbons.filter((_, i) => i % 5 === 0 && clear[i][2] > 0.02);
    // A covered line counts only away from every ribbon that may show, all
    // along that one: its ink is not the covered line's.
    const shows = ribbons.filter((_, i) => clear[i].some(c => c > -0.02)).concat(centers);
    const apart = (p, [a, , , , b]) => {
      const x = b.x - a.x, y = b.y - a.y, t = ((p.x - a.x) * x + (p.y - a.y) * y) / (x*x + y*y || 1);
      const k = Math.min(1, Math.max(0, t));
      return Math.hypot(a.x + k*x - p.x, a.y + k*y - p.y);
    };
    const covered = ribbons.filter((_, i) => clear[i].every(c => c < -0.02));
    const alone = covered.filter(r => shows.every(s => apart(r[2], s) > 5));
    const inked = list => list.filter(r => near(r[2].x, r[2].y)).length;
    return {seen: seen.length, drawn: inked(seen), hidden: alone.length, leaked: inked(alone)};
  }, png.toString('base64'));
}

async function check(browser, mode) {
  const {page, healthy, header, backend} = await open(browser, 'scene-test.html', {mode, reducedMotion: 'reduce'});
  const stage = page.locator('#stage');
  const settled = () => page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(() => requestAnimationFrame(r)))));
  const shot = async name => { await settled(); return stage.locator('canvas').screenshot({path: join(captures, `${mode}-${name}.png`)}); };
  const tap = async ([x, y]) => {
    const {materialUpdates, instanceUpdates} = await page.evaluate(() => host.stats);
    await page.mouse.click(x, y);
    await page.waitForFunction(([m, i]) => host.stats.materialUpdates > m || host.stats.instanceUpdates > i, [materialUpdates, instanceUpdates]);
    return page.locator('#selection').textContent();
  };
  await page.waitForFunction(() => host.stats.frameCount > 0);
  assert.equal(await page.evaluate(() => host.stats.backend), backend);
  // The page has no raycaster of its own to lend, so take one from a pick.
  await page.evaluate(() => {
    const mesh = host.view.get(30), {raycast} = mesh;
    let found;
    mesh.raycast = function(c, hits) { found = c; return raycast.call(this, c, hits); };
    host.view.pick(0, 0);
    delete mesh.raycast;
    found.near = 0.01;
    found.far = 1000;
    window.caster = () => found;
  });
  // A place on a part, whether or not a line runs over it.
  const find = id => page.evaluate(id => {
    const b = host.renderer().domElement.getBoundingClientRect(), seen = [], lines = [];
    for (let i = 100; i < 400; i++) if (host.view.get(i)?.isInstancedMesh) lines.push(host.view.get(i));
    lines.forEach(l => { l.visible = false; });
    for (let y = 0.04; y < 0.97; y += 0.02) for (let x = 0.04; x < 0.97; x += 0.02) {
      if (host.view.pick(2*x - 1, 1 - 2*y).id === id) seen.push([b.x + x*b.width, b.y + y*b.height]);
    }
    lines.forEach(l => { l.visible = true; });
    return seen[seen.length >> 1];
  }, id);
  const color = () => page.evaluate(() => host.view.get(6).color.getHexString());

  const images = {engraving: await shot('engraving')}, colors = [await color()], flange = await find(30);
  for (const name of ['hidden-lines', 'ink', 'contours']) {
    assert.match(await tap(flange), /^Node \d+/);
    images[name] = await shot(name);
    colors.push(await color());
  }
  assert.equal(new Set(colors).size, 4, 'four line styles');
  const depth = [await depthTest(page, images.contours)];
  await tap(await find(34));
  assert.equal(await color(), colors[3], 'a bolt does not change the style');
  depth.push(await depthTest(page, await shot('contours-apart')));
  for (const d of depth) {
    assert.ok(d.seen > 60 && d.hidden > 40, JSON.stringify(d));
    assert.ok(d.drawn >= 0.95 * d.seen, `visible contours are drawn: ${JSON.stringify(d)}`);
    assert.equal(d.leaked, 0, `covered contours are not: ${JSON.stringify(d)}`);
  }
  await tap(await find(30));
  assert.equal(await color(), colors[0], 'the first style again');
  const apart = await shot('engraving-apart');
  assert.ok(!apart.equals(images.engraving));

  // Dragging while paused redraws the lines for the new view.
  const box = await stage.boundingBox(), {frameCount} = await page.evaluate(() => host.stats);
  await page.mouse.move(box.x + 500, box.y + 400);
  await page.mouse.down();
  await page.mouse.move(box.x + 330, box.y + 350, {steps: 5});
  await page.mouse.up();
  await page.waitForFunction(n => host.stats.frameCount > n, frameCount);
  assert.ok(!(await shot('dragged')).equals(apart));
  const {geometryUpdates} = await page.evaluate(() => host.stats);
  assert.equal(geometryUpdates, 7, 'six parts and a square, sent once');
  await page.evaluate(() => host.dispose());
  assert.equal(await page.evaluate(() => host.stats.liveObjects), 0);
  await healthy();
  await page.close();
  return `${mode}: ${header}, drawn ${depth.map(d => `${d.drawn} of ${d.seen}`).join(' and ')}, leaked ${depth.map(d => `${d.leaked} of ${d.hidden}`).join(' and ')}`;
}

// Runs alone. Frame times of the slowest style, hidden lines, and the first.
async function pace(browser, mode) {
  const {page, healthy} = await open(browser, 'scene-test.html', {mode, benchmark: true});
  const measure = async () => {
    await page.evaluate(() => { samples.length = 0; });
    await page.waitForFunction(() => samples.length >= 180, undefined, {timeout: 30000});
    return page.evaluate(() => {
      const s = samples.slice(0, 180), at = (v, q) => v.sort((a, b) => a - b)[Math.floor(q * v.length)];
      const gaps = s.slice(1).map((x, i) => x.now - s[i].now);
      return {cpu: at(s.map(x => x.cpu), 0.5), cpu95: at(s.map(x => x.cpu), 0.95), submit: at(s.map(x => x.submit), 0.5),
        gap: at(gaps, 0.5), gap95: at(gaps, 0.95), bytes: at(s.map(x => x.bytes), 0.5)};
    });
  };
  const lines = [];
  for (const name of ['engraving', 'hidden lines']) {
    const m = await measure();
    lines.push(`  ${name}: step ${m.cpu.toFixed(1)} ms (95% ${m.cpu95.toFixed(1)}), render ${m.submit.toFixed(1)} ms, frame ${m.gap.toFixed(1)} ms (95% ${m.gap95.toFixed(1)}), ${Math.round(m.bytes / 1024)} KB`);
    assert.ok(m.cpu + m.submit < 12, lines.at(-1));
    const was = await page.evaluate(() => host.stats.materialUpdates);
    const at = await page.evaluate(() => {
      const b = host.renderer().domElement.getBoundingClientRect();
      for (let y = 0.1; y < 0.9; y += 0.02) for (let x = 0.1; x < 0.9; x += 0.02) {
        if ([[0, 0], [0.01, 0], [0, 0.01], [-0.01, 0], [0, -0.01]].every(([i, j]) => host.view.pick(2*(x + i) - 1, 1 - 2*(y + j)).id === 30)) return [b.x + x*b.width, b.y + y*b.height];
      }
    });
    await page.mouse.click(...at);
    await page.waitForFunction(n => host.stats.materialUpdates > n, was);
    await page.waitForTimeout(700);
  }
  await healthy();
  await page.close();
  return `${mode} pace\n${lines.join('\n')}`;
}

async function production(browser) {
  const {page, healthy, header} = await open(browser, 'scene.html');
  assert.equal(await page.locator('h1').textContent(), 'Flange Assembly');
  assert.equal(await page.evaluate(() => typeof window.host), 'undefined');
  assert.equal(await page.locator('#play').textContent(), 'Pause');
  await healthy();
  await page.close();
  return `scene.html: ${header}`;
}

const modes = process.argv.length > 2 ? process.argv.slice(2) : ['auto', 'webgpu', 'webgl2'];
await withBrowser(async browser => {
  const report = results => {
    for (const r of results) console.log(r.status === 'fulfilled' ? r.value : r.reason);
    if (results.some(r => r.status === 'rejected')) process.exitCode = 1;
  };
  report(await Promise.allSettled([...modes.map(m => check(browser, m)), production(browser)]));
  for (const mode of modes.filter(m => m !== 'auto')) report(await Promise.allSettled([pace(browser, mode)]));
});
