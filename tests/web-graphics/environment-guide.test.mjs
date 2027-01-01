// Builds the scene printed in ENVIRONMENT.md as a reader would, from the box
// starter's kern.mod and the guide's own code, and plays it in the real host.
// environment-wire.test.mjs covers the bytes of the record itself.
import test from 'node:test';
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {copyFileSync, mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {fileURLToPath} from 'node:url';
import {openScene} from '../../examples/web-graphics/scene-session.mjs';

const cwd = fileURLToPath(new URL('../../', import.meta.url));
const web = join(cwd, 'examples/web-graphics');
const BOX = 3, SKY = 4;

// The texel nearest a direction. The host stores the south row first.
function texel({width, height, radiance}, [x, y, z]) {
  const column = Math.floor((Math.atan2(z, x)/(2*Math.PI) + .5)*width) % width;
  const row = Math.floor((Math.asin(y)/Math.PI + .5)*height);
  return [...radiance.subarray(3*(row*width + column)).subarray(0, 3)];
}
const key = sky => texel(sky, [-.64, -.6, .48]);
const rim = sky => texel(sky, [-.48, .6, -.64]);

test('the box scene in ENVIRONMENT.md swaps its key light on each pick', t => {
  const guide = readFileSync(join(web, 'ENVIRONMENT.md'), 'utf8');
  const blocks = [...guide.matchAll(/^```kern\n(.*?)^```$/gms)].map(m => m[1]);
  assert.equal(blocks.length, 2, 'the helper, then the scene');

  const dir = mkdtempSync(join(tmpdir(), 'kern-environment-guide-'));
  t.after(() => rmSync(dir, {recursive: true, force: true}));
  const kern = process.env.KERN || join(dir, 'kern');
  if (!process.env.KERN) execFileSync('go', ['build', '-o', kern, './cmd/kern'], {cwd, stdio: 'inherit'});
  copyFileSync(join(web, 'box/kern.mod'), join(dir, 'kern.mod'));
  writeFileSync(join(dir, 'main.kern'), blocks.join('\n'));
  const out = join(dir, 'scene.wasm');
  execFileSync(kern, ['build', '--target=wasm32', '--opt=release', '-o', out], {cwd: dir, stdio: 'inherit'});

  const session = openScene(readFileSync(out));
  t.after(() => session.dispose());
  const {registry} = session;
  function step(pick) {
    const {records, commit} = session.step({width: 960, height: 540, pick});
    commit();
    return records;
  }
  function repaint() {
    assert.deepEqual(step({id: BOX}).map(r => [r.op, r.id]), [[17, SKY]], 'a pick sends only the sky');
    return registry.environment;
  }
  function idle() {
    const sky = registry.environment;
    assert.deepEqual(step(), [], 'an idle frame sends nothing');
    assert.equal(registry.environment, sky);
  }

  step();
  const neutral = registry.environment;
  assert.deepEqual([neutral.id, neutral.width, neutral.height], [SKY, 64, 32]);
  assert.equal(registry.objects.get(registry.objects.get(BOX).material).metalness, 1);
  const [r, g, b] = key(neutral);
  assert.ok(Math.min(r, g, b) > 1 && Math.max(r, g, b) - Math.min(r, g, b) < .1, `neutral key ${[r, g, b]}`);
  idle();

  const warm = repaint();
  const [wr, wg, wb] = key(warm);
  assert.ok(wr > 2*wg && wg > 2*wb, `warm key ${[wr, wg, wb]}`);
  assert.deepEqual(rim(warm), rim(neutral), 'the rim light stays');
  idle();

  assert.deepEqual(repaint().radiance, neutral.radiance, 'the second pick restores the first sky');
  idle();
});
