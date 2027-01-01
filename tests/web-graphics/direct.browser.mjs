// Run with node tests/web-graphics/direct.browser.mjs after installing the
// web graphics dependencies. The test compiles an unmodified Kern scene.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {writeFileSync, mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {createRequire} from 'node:module';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {fileURLToPath, pathToFileURL} from 'node:url';
import {withBrowser} from '../../examples/web-graphics/test/launch.mjs';

const web = fileURLToPath(new URL('../../examples/web-graphics/',import.meta.url));
const {build} = createRequire(join(web,'package.json'))('esbuild');
const scratch = mkdtempSync(join(tmpdir(),'kern-direct-'));
try {
  const kern = process.env.KERN || join(scratch,'kern');
  if (!process.env.KERN) execFileSync('go',['build','-o',kern,'./cmd/kern'],{cwd:join(web,'../..')});
  const wasm = join(scratch,'box.wasm');
  execFileSync(kern,['build','--target=wasm32','--opt=release','-o',wasm],{cwd:join(web,'box')});
  const bytes = readFileSync(wasm).toString('base64');
  await withBrowser(async browser => {
    const bundle = await build({
      absWorkingDir:web, bundle:true, write:false, metafile:true, format:'iife',
      globalName:'direct', stdin:{resolveDir:web,contents:`
        export {openScene} from './scene-session.mjs';
        export {pick} from './direct/pick.mjs';
        export {directFrame} from './direct/frame.mjs';
        export {createRenderer} from './direct/renderer.mjs';
      `},
    });
    assert.ok(!Object.keys(bundle.metafile.inputs).some(path => path.includes('node_modules')));
    const page = await browser.newPage({offline:true});
    try {
      const index = join(scratch,'index.html');
      writeFileSync(index,'<!doctype html><title>Direct rendering</title>');
      await page.goto(pathToFileURL(index).href);
      await page.addScriptTag({content:bundle.outputFiles[0].text});
      const available = await page.evaluate(async () => !!await navigator.gpu?.requestAdapter());
      const modes = available ? ['webgl2','auto','webgpu','fallback'] : ['webgl2','auto'];
      let reference;
      for (const mode of modes) {
        const result = await page.evaluate(async ({bytes,mode}) => {
          let attempts = 0;
          const {canvas,renderer,fallback} = await direct.createRenderer(mode === 'fallback' ? 'auto' : mode, () => {
            if (++attempts === 1 && mode === 'fallback') return {getContext:() => null};
            return document.createElement('canvas');
          });
          const session = direct.openScene(Uint8Array.from(atob(bytes), c => c.charCodeAt(0)));
          const gl = renderer.backend === 'webgl2' && canvas.getContext('webgl2');
          function render(width,height,pick) {
            canvas.width = width;
            canvas.height = height;
            session.step({width,height,delta:0,pick}).commit();
            const frame = direct.directFrame(session.registry,width,height,renderer.backend);
            renderer.draw(frame);
            const ctx = new OffscreenCanvas(width,height).getContext('2d',{willReadFrequently:true});
            ctx.drawImage(canvas,0,0);
            const pixel = (x,y) => ctx.getImageData(x,y,1,1).data;
            return {pixels:[...pixel(width/2,height/2),...pixel(0,0)],stats:frame.stats,error:gl ? gl.getError() : 0};
          }
          try {
            const first = render(256,256);
            const hit = direct.pick(session.registry,canvas.width,canvas.height,0,0);
            const miss = direct.pick(session.registry,canvas.width,canvas.height,-0.99,0.99);
            return {backend:renderer.backend, fallback:fallback?.message, first, hit, miss,
              picked:render(480,300,hit)};
          } finally { renderer.dispose(); session.dispose(); }
        },{bytes,mode});
        assert.equal(result.backend,available && ['auto','webgpu'].includes(mode) ? 'webgpu' : 'webgl2');
        if (mode === 'fallback') assert.match(result.fallback,/cannot draw/);
        assert.deepEqual(result.hit,{id:3,instance:0xffffffff});
        assert.deepEqual(result.miss,{id:0,instance:0xffffffff});
        reference ??= result;
        for (const key of ['first','picked']) {
          result[key].pixels.forEach((value,i) => assert.ok(Math.abs(value-reference[key].pixels[i]) <= 2));
        }
        for (const {pixels,stats,error} of [result.first,result.picked]) {
          assert.equal(error,0);
          assert.deepEqual(stats,{draws:1,instances:1,triangles:12});
          assert.equal(pixels[3],255);
          assert.notDeepEqual(pixels.slice(0,3),pixels.slice(4,7));
        }
        assert.ok(result.first.pixels[1] > result.first.pixels[0]);
        assert.ok(result.picked.pixels[0] > result.picked.pixels[1]);
        assert.deepEqual(result.first.pixels.slice(4),result.picked.pixels.slice(4));
        console.log(browser.version(),mode,result.backend,result.first.pixels,result.picked.pixels);
      }
    } finally { await page.close(); }
  });
} finally { rmSync(scratch,{recursive:true,force:true}); }
