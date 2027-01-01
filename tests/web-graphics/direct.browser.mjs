// Run with node tests/web-graphics/direct.browser.mjs after installing the
// web graphics dependencies. The test compiles an unmodified Kern scene.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {createRequire} from 'node:module';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {fileURLToPath} from 'node:url';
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
        export {directFrame} from './direct/frame.mjs';
        export {createRenderer} from './direct/webgl2.mjs';
      `},
    });
    assert.ok(!Object.keys(bundle.metafile.inputs).some(path => path.includes('node_modules')));
    const page = await browser.newPage({offline:true});
    try {
      await page.addScriptTag({content:bundle.outputFiles[0].text});
      const result = await page.evaluate(async bytes => {
        const canvas = document.createElement('canvas');
        const session = direct.openScene(Uint8Array.from(atob(bytes), c => c.charCodeAt(0)));
        const renderer = await direct.createRenderer(canvas);
        const gl = canvas.getContext('webgl2');
        function render(width,height,pick) {
          canvas.width = width;
          canvas.height = height;
          session.step({width,height,delta:0,pick}).commit();
          const frame = direct.directFrame(session.registry,width,height,renderer.backend);
          renderer.draw(frame);
          const pixels = new Uint8Array(8);
          gl.readPixels(width/2,height/2,1,1,gl.RGBA,gl.UNSIGNED_BYTE,pixels);
          gl.readPixels(0,0,1,1,gl.RGBA,gl.UNSIGNED_BYTE,pixels,4);
          return {pixels:[...pixels],stats:frame.stats,error:gl.getError()};
        }
        try {
          return {backend:renderer.backend, first:render(256,256),
            picked:render(480,300,{id:3,instance:0xffffffff})};
        } finally { renderer.dispose(); session.dispose(); }
      },bytes);
      assert.equal(result.backend,'webgl2');
      for (const {pixels,stats,error} of [result.first,result.picked]) {
        assert.equal(error,0);
        assert.deepEqual(stats,{draws:1,instances:1,triangles:12});
        assert.equal(pixels[3],255);
        assert.notDeepEqual(pixels.slice(0,3),pixels.slice(4,7));
      }
      assert.ok(result.first.pixels[1] > result.first.pixels[0]);
      assert.ok(result.picked.pixels[0] > result.picked.pixels[1]);
      assert.deepEqual(result.first.pixels.slice(4),result.picked.pixels.slice(4));
      console.log(browser.version(),result);
    } finally { await page.close(); }
  });
} finally { rmSync(scratch,{recursive:true,force:true}); }
