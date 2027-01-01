// node --test tests/skeletal-animation/wildlife-picks/wildlife-picks.test.mjs
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import test from 'node:test';
import {pick} from '../../../examples/web-graphics/direct/pick.mjs';
import {openScene} from '../../../examples/web-graphics/scene-session.mjs';

const root = resolve(import.meta.dirname, '../../..');
const dir = mkdtempSync(join(tmpdir(), 'wildlife-picks-'));
test.after(() => rmSync(dir, {recursive: true, force: true}));
const kern = process.env.KERN || join(dir, 'kern');
if (!process.env.KERN) execFileSync('go', ['build', '-o', kern, './cmd/kern'], {cwd: root, stdio: 'inherit'});

const width = 1280, height = 720;
const coat = 30, sky = 0;
// Pixel centres on opposite sides of the moving silhouette, found by
// scanning the CPU build. Require the whole 5x5 patch to agree on both paths.
function patch(scene, x, y, id, phase) {
  let center;
  for (let j = y-2; j <= y+2; j++) for (let i = x-2; i <= x+2; i++) {
    const hit = pick(scene, width, height, 2*(i+.5)/width-1, 1-2*(j+.5)/height);
    assert.deepEqual(hit, {id, instance: 0xffffffff}, `${phase} at (${i}, ${j})`);
    if (i === x && j === y) center = hit;
  }
  return center;
}

function silhouette(scene, moved, phase) {
  const left = patch(scene, 742, 112, moved ? coat : sky, phase);
  const right = patch(scene, 768, 116, moved ? sky : coat, phase);
  return {left, right};
}

for (const palette of [false, true]) {
  const name = palette ? 'PAL1' : 'CPU';
  test(`Wildlife ${name} picks follow deformation and replay`, t => {
    const out = join(dir, name + '.wasm');
    execFileSync(kern, ['build', '--target=wasm32', '--opt=release', '-o', out,
      ...(palette ? ['palette/main.kern'] : [])], {
      cwd: join(root, 'examples/web-graphics/wildlife'), env: {...process.env, KERN_ROOT: root}, stdio: 'inherit',
    });
    // Registry-only picks need no GPU resource checks.
    const session = openScene(readFileSync(out), palette ? {profile: 'PAL1', preflight: () => true} : {});
    t.after(() => session.dispose());
    const {registry} = session;
    function step(delta, pick, eye = registry.camera?.eye) {
      const frame = session.step({width, height, delta, pick, eye, target: registry.camera?.target});
      frame.commit();
      return frame.bytes;
    }
    step(0);
    const actor = () => registry.objects.get(1).transform.translation;
    const start = actor();
    // Lower the tracking eye so misses see sky even with the clearing present.
    step(.1, undefined, [2.75, .12, -1.58]);
    silhouette(registry, false, 'first tick');
    const previous = new Map(registry.objects);
    for (let i = 0; i < 20; i++) step(.1);
    const walking = actor();
    assert.ok(walking[2] < start[2] - 1);
    const {left: hit, right: miss} = silhouette(registry, true, 'walk');

    // Keep the current actor, camera and scenery. Only rewind deformation.
    // A stale picker would both miss the new hit and replay on empty sky.
    const objects = new Map(registry.objects);
    for (const id of palette ? [50] : [10, 11, 12, 13, 14]) objects.set(id, previous.get(id));
    silhouette({objects, camera: registry.camera}, false, 'stale control');

    assert.equal(step(0, miss), 16, 'paused miss must emit an empty frame');
    assert.deepEqual(actor(), walking);
    step(0, hit);
    assert.deepEqual(actor(), start);
    silhouette(registry, false, 'replay');
  });
}
