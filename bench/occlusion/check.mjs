// Draws the gallery's first frame with the real direct renderer, without a
// shadow, and compares it with the picture that baking.kern traced of the
// same frame. baking.py --renderer calls it:
//
//     node check.mjs GALLERY.wasm TRACED.png
//
// It needs the web graphics dependencies and desktop Chrome. Outlines are
// smoothed in different ways, so a small share of the pixels may differ.
import assert from 'node:assert/strict';
import {createRequire} from 'node:module';
import {mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import {pathToFileURL} from 'node:url';
import {withBrowser} from '../../examples/web-graphics/test/launch.mjs';

const [wasm, traced] = process.argv.slice(2).map(f => readFileSync(f));
const web = resolve(import.meta.dirname,'../../examples/web-graphics');
const {build} = createRequire(join(web,'package.json'))('esbuild');
const source = `
import {openScene} from './scene-session.mjs';
import {directFrame} from './direct/frame.mjs';
import {createRenderer} from './direct/renderer.mjs';
const bytes = data => Uint8Array.from(atob(data),c => c.charCodeAt(0));
async function pixels(image, width, height) {
  const c = new OffscreenCanvas(width,height).getContext('2d');
  c.drawImage(image,0,0);
  return c.getImageData(0,0,width,height).data;
}
globalThis.compare = async (mode, wasm, png) => {
  const traced = await createImageBitmap(new Blob([bytes(png)],{type:'image/png'}));
  const {width, height} = traced, {canvas, renderer} = await createRenderer(mode);
  Object.assign(canvas,{width,height});
  const session = openScene(bytes(wasm));
  session.step({width,height}).commit();
  const frame = directFrame(session.registry,width,height,renderer.backend,{shading:'pbr',toneMapping:'neutral'});
  renderer.draw({...frame,background:[39/255,49/255,66/255]});
  const a = await pixels(canvas,width,height), b = await pixels(traced,width,height);
  const apart = [];
  for (let i = 0; i < a.length; i += 4) apart.push(Math.max(...[0,1,2].map(c => Math.abs(a[i+c]-b[i+c]))));
  const sorted = apart.slice().sort((x,y) => x-y);
  return {backend:renderer.backend,mean:apart.reduce((x,y) => x+y)/apart.length,
    median:sorted[sorted.length>>1],p95:sorted[Math.floor(.95*sorted.length)],within_3:apart.filter(x => x <= 3).length/apart.length};
};`;
const bundle = await build({stdin:{contents:source,resolveDir:web},bundle:true,write:false,format:'iife',target:'es2022',define:{TESTING:'false'}});
const dir = mkdtempSync(join(tmpdir(),'kern-occlusion-')), page = join(dir,'check.html');
writeFileSync(page,'<!doctype html><meta charset="utf-8"><script>'+bundle.outputFiles[0].text.replaceAll('</script','<\\/script')+'</script>');
try {
  await withBrowser(async browser => {
    for (const mode of ['webgl2','webgpu']) {
      const tab = await browser.newPage({offline:true}), errors = [];
      tab.on('pageerror',e => errors.push(e.message));
      await tab.goto(pathToFileURL(page).href);
      const found = await tab.evaluate(([mode,wasm,png]) => compare(mode,wasm,png),[mode,wasm.toString('base64'),traced.toString('base64')]);
      assert.deepEqual(errors,[]);
      console.log(JSON.stringify(found));
      assert.ok(found.median <= 1 && found.within_3 > .9,'The traced picture is not what the renderer draws');
      await tab.close();
    }
  },[]);
} finally { rmSync(dir,{recursive:true}); }
