import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {createRequire} from 'node:module';
import test from 'node:test';
import {paletteProbe} from '../../web-graphics/palette-probe.mjs';

const root = new URL('../../../examples/web-graphics/',import.meta.url);
const {chromium} = createRequire(new URL('package.json',root))('playwright');

async function exercise({cause,probe}) {
  const {SceneRegistry} = await import('/scene-protocol.mjs');
  const {palettePlayer} = await import('/direct/palette-player.mjs');
  const {createRenderer} = await import('/direct/webgl2.mjs');
  const canvas = document.createElement('canvas');
  const renderer = await createRenderer(canvas);
  const gl = canvas.getContext('webgl2');
  const loss = gl.getExtension('WEBGL_lose_context');
  const {width,height} = canvas;

  // Each case owns a fresh page. Observe actual CPU publication separately
  // from the eventual rejection, which can also happen during submission.
  let commits = 0;
  const stage = SceneRegistry.prototype.stage;
  SceneRegistry.prototype.stage = function(bytes) {
    const staged = stage.call(this,bytes);
    return {...staged,commit() {
      staged.commit();
      commits++;
    }};
  };
  let setup, preparations = 0;
  const prepare = renderer.prepare.bind(renderer);
  renderer.prepare = frame => {
    if (++preparations === 1) setup = frame;
    return prepare(frame);
  };
  const player = palettePlayer(new Uint8Array(probe),renderer);
  try {
    await player.step({width,height});
    if (commits !== 1) throw Error('Expected setup commit');
    const pending = player.step({width,height,pick:{id:12,instance:0xffffffff}});
    // No await here. Invalidate the ticket before present resumes from prepare.
    if (preparations !== 2 || player.phase !== 'preparing') throw Error('Expected pending single');
    if (cause === 'loss') {
      loss.loseContext();
      if (!gl.isContextLost()) throw Error('Context still live');
    } else if (cause === 'draw') renderer.draw(setup);
    else renderer.dispose();
    const rejected = await pending.then(() => false,() => true);
    return {rejected,phase:player.phase,commits};
  } finally { player.dispose(); }
}

test('WebGL 2 stops PAL1 before committing stale preparation', async t => {
  const browser = await chromium.launch({channel:'chrome'});
  t.after(() => browser.close());
  for (const cause of ['loss','draw','dispose']) await t.test(cause,async t => {
    const page = await browser.newPage();
    t.after(() => page.close());
    await page.route('https://palette.test/**',route => {
      const path = new URL(route.request().url()).pathname.slice(1);
      if (!path) return route.fulfill({contentType:'text/html',body:'<!doctype html>'});
      if (!/^(direct\/|wasm64\/)?[a-z0-9-]+\.mjs$/.test(path)) return route.abort();
      const file = path === 'wasm64/host.mjs' ? '../'+path : path;
      return route.fulfill({contentType:'text/javascript',body:readFileSync(new URL(file,root))});
    });
    await page.goto('https://palette.test/');
    const result = await page.evaluate(exercise,{cause,probe:[...paletteProbe]});
    assert.deepEqual(result,{rejected:true,phase:'stopped',commits:1});
  });
});
