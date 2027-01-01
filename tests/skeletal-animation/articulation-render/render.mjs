import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {createRequire} from 'node:module';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import {pathToFileURL} from 'node:url';
import {withBrowser} from '../../../examples/web-graphics/test/launch.mjs';

const root = resolve(import.meta.dirname,'../../..'), web = join(root,'examples/web-graphics');
const {build} = createRequire(join(web,'package.json'))('esbuild');
const capture = process.env.ARTICULATION_CAPTURE;
const scratch = mkdtempSync(join(tmpdir(),'articulation-render-'));
try {
  const kern = process.env.KERN || join(scratch,'kern');
  if (!process.env.KERN) execFileSync('go',['build','-o',kern,'./cmd/kern'],{cwd:root});
  const wasm = join(scratch,'scene.wasm');
  execFileSync(kern,['build','--target=wasm32','--opt=release','-o',wasm],
    {cwd:join(web,'articulation'),env:{...process.env,KERN_ROOT:root},stdio:'inherit'});
  const {outputFiles} = await build({entryPoints:[join(import.meta.dirname,'page.mjs')],
    bundle:true,write:false,format:'iife',globalName:'articulation',
    define:{WASM:JSON.stringify(readFileSync(wasm).toString('base64'))}});
  const file = join(scratch,'index.html');
  writeFileSync(file,'<!doctype html><body><script>'+outputFiles[0].text+'</script>');
  await withBrowser(async browser => {
    console.log('Chrome',browser.version());
    for (const mode of ['webgl2','webgpu']) {
      const page = await browser.newPage({offline:true});
      const errors = [];
      page.on('pageerror',e => errors.push(e.message));
      page.on('console',m => { if (m.type() === 'error') errors.push(m.text()); });
      try {
        await page.goto(pathToFileURL(file).href);
        const {png,...r} = await page.evaluate(args => articulation.run(...args),[mode,!!capture]);
        if (capture) writeFileSync(join(capture,mode+'.png'),Buffer.from(png.split(',')[1],'base64'));
        console.log(JSON.stringify(r));
        assert.deepEqual(errors,[]);
        assert.equal(r.backend,mode);
        assert.ok(!r.adapter.fallback && !/swiftshader|llvmpipe/i.test(JSON.stringify(r.adapter)),
          'Hardware rendering required');
        const poses = [r.bind,r.halfway,r.bent,r.folded];
        for (const [i,pose] of poses.entries()) {
          assert.deepEqual(pose.ids,poses.map((_,j) => i === j ? 5 : 0));
          assert.deepEqual(pose.sleeve,poses.map((_,j) => i === j));
        }
        assert.ok(r.lost > 1000 && r.gained > 1000,'cast shadow did not move');
        assert.deepEqual(r.idle,{bytes:16,uploads:0,changed:0});
      } finally { await page.close(); }
    }
  });
} finally { rmSync(scratch,{recursive:true,force:true}); }
