// Opens the built flange assembly from disk, offline and without a server, in
// desktop Chrome: auto, webgpu and webgl2 side by side. Checks the backend in
// the page header, the depth test of the lines pixel by pixel, near and from
// far away, picks by mouse, dragging, frame times and disposal.
// Captures go to dist/web-graphics/technical/captures.
import assert from 'node:assert/strict';
import {mkdirSync} from 'node:fs';
import {join} from 'node:path';
import {fileURLToPath} from 'node:url';
import {withBrowser} from '../../examples/web-graphics/test/launch.mjs';

const site = new URL('../../dist/web-graphics/technical/', import.meta.url);
const captures = join(fileURLToPath(site), 'captures');
mkdirSync(captures, {recursive: true});

// Eyes 60 units away that find many lines close behind thin parts.
const FAR = [[-15, 12, 28], [8, 6, 2], [-4, 9, 5]].map(v => v.map(x => 60 * x / Math.hypot(...v)));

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

// Sorts the contours of a far view by what the parts do to them, without
// trusting how far the ribbons were lifted: each ribbon is traced back to the
// edge of a part that it stands for. Seen ones are in the open. Covered ones
// lie behind a part by more than 0.1, yet by less than 0.35% of their distance:
// a lift that grows with the distance would carry them through it.
// Leaves window.only, which shows the ribbons of one kind alone. So any ink is
// theirs, though from afar every line has others beside it.
function sortFarLines(page) {
  return page.evaluate(() => {
    const {camera, scene} = host.view, V = camera.position.constructor, {width, height} = host.renderer().domElement;
    scene.updateMatrixWorld();
    const eye = camera.position.clone(), pieces = [], edges = [];
    const place = at => {
      const p = at.clone().project(camera);
      return [(p.x + 1) / 2 * width, (1 - p.y) / 2 * height];
    };
    for (let id = 30; id < 36; id++) {
      const mesh = host.view.get(id), {geometry} = mesh, {position} = geometry.attributes, names = new Map();
      const local = Array.from(geometry.index.array, i => new V().fromBufferAttribute(position, i));
      const name = local.map(v => {
        const key = v.toArray().join();
        if (!names.has(key)) names.set(key, names.size);
        return names.get(key);
      });
      for (let n = 0; n < mesh.count; n++) {
        const m = camera.matrix.clone(), faces = new Map();
        mesh.getMatrixAt(n, m);
        const p = local.map(v => v.clone().applyMatrix4(m).sub(eye));  // from the eye
        const center = geometry.boundingSphere.center.clone().applyMatrix4(m).sub(eye);
        pieces.push({center, radius: 1.001 * geometry.boundingSphere.radius, p});
        for (let i = 0; i < p.length; i += 3) {
          const sees = p[i + 1].clone().sub(p[i]).cross(p[i + 2].clone().sub(p[i])).dot(p[i]) < 0;
          for (let j = 0; j < 3; j++) {
            const a = i + j, b = i + (j + 1) % 3, key = [name[a], name[b]].sort().join();
            if (!faces.has(key)) faces.set(key, sees);
            else if (faces.get(key) !== sees) {
              const middle = p[a].clone().add(p[b]).multiplyScalar(0.5);
              edges.push({distance: middle.length(), along: p[b].clone().sub(p[a]).normalize(), at: place(middle.add(eye))});
            }
          }
        }
      }
    }
    // The distance to the nearest part behind a place in the picture.
    const u = new V(), v = new V(), s = new V(), q = new V();
    const reach = ([x, y]) => {
      const ray = new V(2 * x / width - 1, 1 - 2 * y / height, 0.5).unproject(camera).sub(eye).normalize();
      let best = Infinity;
      for (const {center, radius, p} of pieces) {
        if (center.lengthSq() - center.dot(ray) ** 2 > radius ** 2) continue;
        for (let i = 0; i < p.length; i += 3) {
          u.subVectors(p[i + 1], p[i]);
          v.subVectors(p[i + 2], p[i]);
          q.crossVectors(ray, v);
          const det = u.dot(q), a = -p[i].dot(q) / det;
          if (!(a >= 0 && a <= 1)) continue;
          s.copy(p[i]).negate().cross(u);
          const b = ray.dot(s) / det, t = v.dot(s) / det;
          if (b >= 0 && a + b <= 1 && t > 0 && t < best) best = t;
        }
      }
      return best;
    };
    const found = {seen: [], covered: []};
    for (let id = 100; host.view.get(id)?.isInstancedMesh; id++) {
      const {array} = host.view.get(id).instanceMatrix;
      for (let i = 0; i < array.length; i += 16) {
        const along = new V().fromArray(array, i), middle = new V().fromArray(array, i + 12);
        if (along.length() < 1e-5) continue;
        const at = place(middle), distance = middle.distanceTo(eye), direction = along.clone().normalize();
        // Edges at several depths can share a picture. What hides the nearest
        // of them hides the others, and what shows the farthest shows all.
        const from = edges.filter(e => Math.hypot(e.at[0] - at[0], e.at[1] - at[1]) < 2.5 && Math.abs(e.along.dot(direction)) > 0.999 &&
          e.distance > distance && e.distance - distance < 0.0035 * e.distance + 0.03).map(e => e.distance);
        if (!from.length) continue;
        const nearest = Math.min(...from), farthest = Math.max(...from);
        const kind = r => farthest - r < 0.02 ? 'seen' : nearest - r > 0.1 && nearest - r < 0.0035 * nearest - 0.02 ? 'covered' : undefined;
        const first = kind(reach(at));
        if (!first) continue;
        // The same along all of it, and a pixel to each side of its middle.
        const around = [-0.5, -0.25, 0.25, 0.5].map(k => place(middle.clone().addScaledVector(along, k)))
          .concat([[-1, 0], [1, 0], [0, -1], [0, 1]].map(([x, y]) => [at[0] + x, at[1] + y]));
        if (around.every(p => kind(reach(p)) === first)) found[first].push({id, i, at, lift: 0.9965 * nearest / distance});
      }
    }
    const before = new Map();
    for (let id = 100; id < 400; id++) {
      const mesh = host.view.get(id);
      if (mesh?.isInstancedMesh) before.set(id, mesh.instanceMatrix.array.slice());
    }
    window.only = (kind, uncapped) => {
      for (const [id, was] of before) {
        const {instanceMatrix} = host.view.get(id);
        if (kind) instanceMatrix.array.fill(0); else instanceMatrix.array.set(was);
        instanceMatrix.needsUpdate = true;
      }
      for (const {id, i, lift} of found[kind] ?? []) {
        const m = camera.matrix.clone().fromArray(before.get(id), i);
        // Scaled about the eye, to 0.35% of the distance from the edge.
        if (uncapped) m.premultiply(camera.matrix.clone().makeScale(lift, lift, lift).setPosition(eye.clone().multiplyScalar(1 - lift)));
        m.toArray(host.view.get(id).instanceMatrix.array, i);
      }
      host.pause(true);  // asks for a frame
    };
    return Object.fromEntries(Object.entries(found).map(([kind, list]) => [kind, list.map(r => r.at)]));
  });
}

// How many of these places in the picture have the color of a contour.
function countInked(page, png, places) {
  return page.evaluate(async ([data, places]) => {
    const image = new Image();
    image.src = 'data:image/png;base64,' + data;
    await image.decode();
    const c = Object.assign(document.createElement('canvas'), {width: image.width, height: image.height}).getContext('2d');
    c.drawImage(image, 0, 0);
    const k = image.width / host.renderer().domElement.width;
    return places.filter(([x, y]) => {
      const [r, g, b] = c.getImageData(Math.floor(k * x), Math.floor(k * y), 1, 1).data;
      return g > 130 && g > r + 35 && g > b + 8;
    }).length;
  }, [png.toString('base64'), places]);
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

  // From 60 units away, where 0.35% of the distance is 0.21.
  const far = [];
  for (const [i, eye] of FAR.entries()) {
    await page.evaluate(eye => host.focus(eye, [0, 0, 0]), eye);
    await shot(`far-${i}`);
    const {seen, covered} = await sortFarLines(page);
    const inked = async (places, name, ...kind) => {
      await page.evaluate(kind => only(...kind), kind);
      return countInked(page, await shot(`far-${i}-${name}`), places);
    };
    far.push({seen: seen.length, drawn: await inked(seen, 'seen', 'seen'),
      covered: covered.length, leaked: await inked(covered, 'covered', 'covered'),
      uncapped: await inked(covered, 'uncapped', 'covered', true)});
    await page.evaluate(() => only());
  }
  for (const f of far) {
    assert.ok(f.seen > 200 && f.covered >= 10, JSON.stringify(f));
    assert.ok(f.drawn >= 0.95 * f.seen, `visible far contours are drawn: ${JSON.stringify(f)}`);
    assert.equal(f.leaked, 0, `covered far contours are not: ${JSON.stringify(f)}`);
    // The same lines without the limit: this check can see a leak.
    assert.ok(f.uncapped >= 0.8 * f.covered, `the limit is what hides them: ${JSON.stringify(f)}`);
  }
  await page.evaluate(() => host.home());
  await settled();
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
  return `${mode}: ${header}, drawn ${depth.map(d => `${d.drawn} of ${d.seen}`).join(' and ')}, leaked ${depth.map(d => `${d.leaked} of ${d.hidden}`).join(' and ')}, far ${far.map(f => `${f.drawn} of ${f.seen} drawn, ${f.leaked} of ${f.covered} leaked (${f.uncapped} uncapped)`).join('; ')}`;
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
