// Checks the orbit math in Node, then real mouse, wheel, touch and keyboard
// input in offline Chrome. The same gestures drive Three's OrbitControls, set
// up as in scene-host.mjs, on a second canvas. Both eyes must agree.
import test, {before, after} from 'node:test';
import assert from 'node:assert/strict';
import {mkdtempSync, rmSync, writeFileSync} from 'node:fs';
import {createRequire} from 'node:module';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {fileURLToPath, pathToFileURL} from 'node:url';
import {openChrome} from '../../examples/web-graphics/test/launch.mjs';
import {orbitEye} from '../../examples/web-graphics/direct/orbit.mjs';
import {directFrame} from '../../examples/web-graphics/direct/frame.mjs';
import {encodeInput, SceneRegistry} from '../../examples/web-graphics/scene-protocol.mjs';
import {camera, triangle, material, frame, record, words, floats} from './protocol-fixtures.mjs';

const near = (a, b, e = 1e-9) => {
  assert.equal(a.length, b.length);
  a.forEach((v, i) => assert.ok(Math.abs(v - b[i]) <= e, a + ' vs ' + b));
};
const length = (a, b) => Math.hypot(...a.map((v, i) => v - b[i]));

test('angles turn around +Y and the pole, and scale keeps the direction', () => {
  const target = [1,2,3], eye = [1,2,8];
  near(orbitEye(eye, target, {theta:Math.PI/2}), [6,2,3]);
  near(orbitEye(eye, target, {phi:-Math.PI/6}), [1,4.5,3 + 5*Math.cos(Math.PI/6)]);
  near(orbitEye(eye, target, {scale:2}), [1,2,13]);
  near(orbitEye([2,4,5], target, {scale:3}), [4,8,9]);
  assert.equal(orbitEye(eye, target), eye);
});

test('limits hold, and no input reaches a pole, the target or infinity', () => {
  const origin = [0,0,0], eye = [0,0,5];
  const scene = new SceneRegistry();
  scene.stage(frame(camera)).commit();
  for (const change of [{phi:-9}, {phi:9}, {scale:0}, {scale:Infinity}, {scale:0,phi:-9}, {scale:Infinity,phi:9}]) {
    const moved = orbitEye(eye, origin, change);
    assert.ok(moved[0] !== 0 || moved[2] !== 0);
    encodeInput(new Uint8Array(80), {width:1, height:1, eye:moved, target:origin});
    directFrame({...scene, camera:{...scene.camera, eye:moved}}, 1, 1, 'webgpu');
  }
  assert.equal(length(orbitEye(eye, origin, {scale:0}, {minDistance:2}), origin), 2);
  assert.equal(length(orbitEye(eye, origin, {scale:99}, {maxDistance:8}), origin), 8);
  near(orbitEye(eye, origin, {phi:3}, {maxPolarAngle:Math.PI/2}), eye);
  for (const bad of [{minDistance:-1}, {minDistance:3,maxDistance:2}, {maxDistance:NaN}, {maxDistance:0}, {maxPolarAngle:0}, {maxPolarAngle:4}]) {
    assert.throws(() => orbitEye(eye, origin, {}, bad), /Invalid orbit/);
  }
});

const entry = `
export {OrbitControls} from 'three/addons/controls/OrbitControls.js';
export {PerspectiveCamera} from 'three';
export {SceneRegistry} from './scene-protocol.mjs';
export {createRenderer} from './direct/renderer.mjs';
export {directFrame} from './direct/frame.mjs';
export {pick} from './direct/pick.mjs';
export {createOrbit} from './direct/orbit.mjs';
`;
const mesh = record(4, 4, words(0, 2, 3)), light = record(7, 6, floats(1,1,1,3));
const aim = record(9, 8, floats(2,2,4, 0.5,0.25,0, 0.8,0.1,100));
let browser, dir, url;

before(async () => {
  const base = new URL('../../examples/web-graphics/', import.meta.url);
  const {build} = createRequire(new URL('package.json', base))('esbuild');
  const options = {absWorkingDir:fileURLToPath(base), bundle:true, write:false, metafile:true, format:'iife', globalName:'lib'};
  const alone = await build({...options, entryPoints:['direct/orbit.mjs']});
  assert.deepEqual(Object.keys(alone.metafile.inputs), ['direct/orbit.mjs']);
  const bundle = await build({...options, stdin:{contents:entry, resolveDir:fileURLToPath(base)}});
  dir = mkdtempSync(join(tmpdir(), 'kern-direct-orbit-'));
  const path = join(dir, 'index.html');
  // Tall enough to scroll, so a gesture that leaks to the page shows.
  writeFileSync(path, `<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width">
<style>body{margin:0;height:4000px}canvas{position:absolute;top:20px;left:20px;width:300px;height:240px}#three{left:340px}button{position:absolute;top:300px}</style>
<canvas id="three"></canvas><button>Reset view</button><script>${bundle.outputFiles[0].text}</script>`);
  url = pathToFileURL(path).href;
  browser = await openChrome();
});
after(async () => {
  await browser?.close();
  if (dir) rmSync(dir, {recursive:true, force:true});
});

async function open(limits = {}) {
  const context = await browser.newContext({offline:true, hasTouch:true, viewport:{width:700,height:500}});
  const page = await context.newPage(), errors = [];
  page.on('pageerror', e => errors.push(e.message));
  page.on('console', m => { if (m.type() === 'error') errors.push(m.text()); });
  await page.goto(url);
  const frames = [frame(triangle, material, mesh, light, aim), frame(aim)].map(b => [...b]);
  await page.evaluate(async ({frames, limits}) => {
    const registry = new lib.SceneRegistry();
    const commit = i => registry.stage(Uint8Array.from(frames[i])).commit();
    const taps = [], log = {changes:0};
    const {canvas, renderer} = await lib.createRenderer('webgl2');
    canvas.id = 'direct';
    canvas.width = 600;
    canvas.height = 480;
    canvas.style.touchAction = 'pan-y';
    document.body.prepend(canvas);
    const orbit = lib.createOrbit(canvas, {
      ...limits, resetButton:document.querySelector('button'),
      onChange() { log.changes++; },
      onTap(x, y) { taps.push({x, y, ...lib.pick(orbit.view(registry), 600, 480, x, y)}); },
    });
    log.early = [orbit.eye, orbit.target];
    commit(0);
    const {eye, target, fov} = registry.camera;
    log.exact = orbit.view(registry).camera.eye.every((v, i) => v === eye[i]);
    const other = new lib.PerspectiveCamera(fov*180/Math.PI, 1.25, 0.1, 100);
    other.position.fromArray(eye);
    const controls = new lib.OrbitControls(other, document.querySelector('#three'));
    Object.assign(controls, {enablePan:false, ...limits});
    controls.target.fromArray(target);
    controls.update();
    controls.saveState();
    // Draws the orbited scene and reads one pixel back, in device coordinates.
    function pixel(x, y) {
      renderer.draw(lib.directFrame(orbit.view(registry), 600, 480, 'webgl2'));
      const c = new OffscreenCanvas(600, 480).getContext('2d');
      c.drawImage(canvas, 0, 0);
      return [...c.getImageData(Math.floor((x+1)*300), Math.floor((1-y)*240), 1, 1).data];
    }
    window.t = {registry, commit, taps, log, canvas, renderer, orbit, controls, pixel,
      state:() => ({eye:orbit.eye, target:orbit.target, three:other.position.toArray(),
        changes:log.changes, taps:taps.length, scroll:scrollY})};
  }, {frames, limits});
  const cdp = await context.newCDPSession(page);
  const state = () => page.evaluate(() => t.state());
  // Left edges of the two canvases. Gestures use canvas coordinates.
  const both = async run => { for (const left of [20, 340]) await run((x, y) => [left + x, 20 + y]); };
  const touch = (type, points) => cdp.send('Input.dispatchTouchEvent', {type,
    touchPoints:points.map(([x, y], id) => ({x, y, id}))});
  const agree = async () => {
    const s = await state();
    near(s.eye, s.three, 1e-8);
    assert.equal(s.scroll, 0);
    return s;
  };
  async function drag(at, from, to, steps = 5) {
    await page.mouse.move(...at(...from));
    await page.mouse.down();
    await page.mouse.move(...at(...to), {steps});
    await page.mouse.up();
  }
  const close = async () => { await context.close(); assert.deepEqual(errors, []); };
  return {page, cdp, state, both, touch, agree, drag, close};
}
const direct = (x, y) => [20 + x, 20 + y];

test('mouse drags match the standard host and never pick', async () => {
  const p = await open();
  const start = await p.agree();
  assert.deepEqual(await p.page.evaluate(() => [t.log.exact, ...t.log.early.map(v => v === undefined)]), [true,true,true]);
  await p.both(at => p.drag(at, [150,120], [210,90]));
  const turned = await p.agree();
  assert.ok(length(turned.eye, start.eye) > 1);
  assert.equal(turned.taps, 0);
  assert.ok(Math.abs(length(turned.eye, turned.target) - length(start.eye, start.target)) < 1e-9);
  // Past both poles, and out of the canvas while captured.
  await p.both(at => p.drag(at, [150,20], [150,420]));
  await p.agree();
  await p.both(at => p.drag(at, [150,220], [150,-15], 2));
  await p.both(at => p.drag(at, [150,220], [150,-15], 2));
  await p.agree();
  const before = await p.state();
  // Reserved for panning in the standard host, which disables it.
  await p.page.keyboard.down('Shift');
  await p.both(at => p.drag(at, [100,100], [180,140]));
  await p.page.keyboard.up('Shift');
  await p.page.mouse.move(...direct(80,80));
  await p.page.mouse.down({button:'right'});
  await p.page.mouse.move(...direct(140,90));
  await p.page.mouse.up({button:'right'});
  assert.deepEqual((await p.agree()).eye, before.eye);
  assert.equal((await p.state()).taps, 0);
  await p.close();
});

test('wheel, line and page steps and trackpad pinches match the standard host', async () => {
  const p = await open({minDistance:1, maxDistance:12});
  for (const delta of [-120, 360, 35]) {
    const was = await p.state();
    await p.both(async at => {
      await p.page.mouse.move(...at(100,100));
      await p.page.mouse.wheel(0, delta);
      await p.page.waitForTimeout(60);
    });
    const now = await p.agree();
    assert.equal(Math.sign(length(now.eye, now.target) - length(was.eye, was.target)), Math.sign(delta));
  }
  const send = init => p.page.evaluate(init => ['#direct','#three'].map(s =>
    document.querySelector(s).dispatchEvent(new WheelEvent('wheel', {cancelable:true, bubbles:true, ...init}))), init);
  for (const init of [{deltaY:-3,deltaMode:1}, {deltaY:1,deltaMode:2}, {deltaY:-4,ctrlKey:true}]) {
    const was = await p.state();
    assert.deepEqual(await send(init), [false,false]);
    assert.notDeepEqual((await p.agree()).eye, was.eye);
  }
  const was = await p.state();
  await p.page.keyboard.down('Control'); // really held, so no pinch
  await send({deltaY:-40, ctrlKey:true});
  await p.page.keyboard.up('Control');
  const now = await p.agree();
  assert.ok(Math.abs(length(now.eye, now.target)/length(was.eye, was.target) - 0.95**0.4) < 1e-9);
  for (const [deltaY, limit] of [[-1e6,1], [1e6,12]]) {
    await send({deltaY});
    const s = await p.agree();
    assert.ok(Math.abs(length(s.eye, s.target) - limit) < 1e-9);
  }
  await p.close();
});

test('touches turn with one finger and zoom with two, without a jump or a tap', async () => {
  const p = await open();
  await p.both(async at => {
    await p.touch('touchStart', [at(150,120)]);
    await p.touch('touchMove', [at(150,160)]);
    await p.touch('touchMove', [at(190,160)]);
    await p.touch('touchEnd', []);
  });
  const turned = await p.agree();
  assert.equal(turned.taps, 0);
  await p.both(async at => {
    await p.touch('touchStart', [at(120,120)]);
    await p.touch('touchStart', [at(120,120), at(180,120)]);
    await p.touch('touchMove', [at(90,120), at(180,120)]);
    await p.touch('touchMove', [at(90,120), at(210,120)]);
    await p.touch('touchEnd', []);
  });
  const pinched = await p.agree();
  assert.ok(Math.abs(length(pinched.eye, pinched.target)/length(turned.eye, turned.target) - 0.5) < 1e-9);
  // Lift one finger of a pinch and turn with the other.
  await p.both(async at => {
    await p.touch('touchStart', [at(100,100)]);
    await p.touch('touchStart', [at(100,100), at(200,100)]);
    await p.touch('touchMove', [at(100,100), at(180,100)]);
    await p.touch('touchEnd', [at(100,100)]);
    await p.touch('touchMove', [at(130,110)]);
    await p.touch('touchEnd', []);
  });
  const lifted = await p.agree();
  assert.equal(lifted.taps, 0);
  // Two still fingers are not a tap either.
  await p.touch('touchStart', [direct(100,100)]);
  await p.touch('touchStart', [direct(100,100), direct(160,100)]);
  await p.touch('touchEnd', []);
  // Nor is a touch the system takes away. It must not leave a finger behind.
  await p.touch('touchStart', [direct(100,100)]);
  await p.touch('touchCancel', []);
  assert.equal((await p.state()).taps, 0);
  assert.deepEqual((await p.state()).eye, lifted.eye);
  await p.page.touchscreen.tap(...direct(150,120));
  assert.equal((await p.state()).taps, 1);
  await p.close();
});

test('taps pick what the orbited view draws and do not move it', async () => {
  const p = await open();
  const hit = direct(150,120);
  const check = async expected => {
    const {tap, pixel, corner} = await p.page.evaluate(() => {
      const tap = t.taps.at(-1);
      return {tap, pixel:t.pixel(tap.x, tap.y), corner:t.pixel(-0.99, 0.99)};
    });
    assert.equal(tap.id, expected);
    assert[expected ? 'notDeepEqual' : 'deepEqual'](pixel, corner);
    return tap;
  };
  const start = await p.state();
  await p.page.mouse.move(...hit);
  await p.page.mouse.down();
  await p.page.mouse.move(hit[0] + 3, hit[1] - 2);
  await p.page.mouse.move(...hit);
  await p.page.mouse.up();
  const tapped = await p.state();
  assert.deepEqual([tapped.taps, tapped.changes, tapped.eye], [1, 0, start.eye]);
  const tap = await check(4);
  near([tap.x, tap.y], [0,0]);
  // Half a turn shows the culled back of the triangle.
  await p.drag(direct, [100,120], [220,120]);
  await p.page.touchscreen.tap(...hit);
  await check(0);
  await p.drag(direct, [220,120], [110,120]);
  await p.page.touchscreen.tap(...hit);
  await check(4);
  // A drag that returns to its start is still a drag.
  await p.page.mouse.down();
  await p.page.mouse.move(hit[0] + 30, hit[1]);
  await p.page.mouse.move(...hit);
  await p.page.mouse.up();
  assert.equal((await p.state()).taps, 3);
  await p.close();
});

test('the reset button works by keyboard, and scene cameras take over', async () => {
  const p = await open();
  const start = await p.state();
  const button = p.page.getByRole('button', {name:'Reset view'});
  for (const key of ['Enter', 'Space']) {
    await p.drag(direct, [100,100], [160,130]);
    assert.notDeepEqual((await p.state()).eye, start.eye);
    await button.focus();
    await p.page.keyboard.press(key);
    const s = await p.state();
    assert.deepEqual(s.eye, start.eye);
    await p.page.keyboard.press(key); // already there
    assert.equal((await p.state()).changes, s.changes);
  }
  // Reset ends a drag in progress.
  await p.page.mouse.move(...direct(100,100));
  await p.page.mouse.down();
  await p.page.mouse.move(...direct(140,100));
  await p.page.evaluate(() => t.orbit.reset());
  await p.page.mouse.move(...direct(180,100));
  await p.page.mouse.up();
  assert.deepEqual((await p.state()).eye, start.eye);
  assert.equal((await p.state()).taps, 0);
  await p.drag(direct, [100,100], [160,130]);
  const view = await p.page.evaluate(() => {
    const kept = t.orbit.view(t.registry).camera, authored = t.registry.camera;
    t.commit(1); // the same values again
    return {kept, authored, set:t.orbit.view(t.registry).camera};
  });
  assert.notDeepEqual(view.kept.eye, view.authored.eye);
  assert.deepEqual(view.kept, {...view.authored, eye:view.kept.eye});
  assert.deepEqual(view.set, view.authored);
  await p.close();
});

test('a new canvas keeps the view, and disposal leaves nothing behind', async () => {
  const p = await open();
  const listeners = async expression => {
    const {result} = await p.cdp.send('Runtime.evaluate', {expression});
    const {listeners} = await p.cdp.send('DOMDebugger.getEventListeners', {objectId:result.objectId});
    return listeners.filter(l => !l.type.startsWith('webgl')).length; // the renderer's
  };
  const places = ['t.canvas', 'document', 'window', 'document.querySelector("button")'];
  const count = () => Promise.all(places.map(listeners));
  await p.page.evaluate(() => t.controls.dispose());
  const active = await count();
  assert.ok(active.every(n => n > 0));
  await p.drag(direct, [100,100], [160,130]);
  const moved = await p.state();
  // Switch in the middle of a drag.
  await p.page.mouse.down();
  await p.page.evaluate(() => {
    const next = document.createElement('canvas');
    t.old = t.canvas;
    t.old.replaceWith(next);
    t.orbit.connect(t.canvas = next);
  });
  await p.page.mouse.move(...direct(200,130));
  await p.page.mouse.up();
  assert.deepEqual((await p.state()).eye, moved.eye);
  assert.deepEqual(await count(), active);
  assert.equal(await listeners('t.old'), 0);
  assert.deepEqual(await p.page.evaluate(() => [t.old.style.touchAction, t.canvas.style.touchAction]), ['pan-y','none']);
  await p.drag(direct, [100,100], [160,130]);
  const last = await p.state();
  assert.notDeepEqual(last.eye, moved.eye);
  // Dispose in the middle of a drag too.
  await p.page.mouse.move(...direct(100,100));
  await p.page.mouse.down();
  await p.page.evaluate(() => { t.orbit.dispose(); t.orbit.dispose(); });
  await p.page.mouse.move(...direct(160,140));
  await p.page.mouse.up();
  await p.page.mouse.click(...direct(50,50));
  await p.page.getByRole('button').click();
  await p.page.evaluate(() => t.orbit.reset());
  assert.deepEqual(await p.state(), last);
  assert.deepEqual(await count(), [0,0,0,0]);
  assert.equal(await p.page.evaluate(() => t.canvas.style.touchAction), '');
  assert.equal(await p.page.evaluate(() => t.canvas.dispatchEvent(new WheelEvent('wheel', {cancelable:true}))), true);
  assert.match(await p.page.evaluate(() => { try { t.orbit.connect(t.canvas); } catch (e) { return e.message; } }), /Disposed/);
  await p.close();
});
