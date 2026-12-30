// Exercise the public host API against a Kern fixture and a real renderer.
// Run with KERN=<compiler> node tests/web-graphics/metropolis/transport-browser.mjs
import {execFileSync} from 'node:child_process';
import assert from 'node:assert/strict';
import {mkdtempSync,readFileSync,rmSync,writeFileSync} from 'node:fs';
import {createRequire} from 'node:module';
import {join} from 'node:path';
import {tmpdir} from 'node:os';
import {fileURLToPath,pathToFileURL} from 'node:url';
import {withBrowser} from '../../../examples/web-graphics/test/launch.mjs';

const cwd = fileURLToPath(new URL('../../../',import.meta.url));
const web = join(cwd,'examples/web-graphics');
const {build} = createRequire(join(web,'package.json'))('esbuild');
const dir = mkdtempSync(join(tmpdir(),'met1-host-'));

async function verify(browser, mode, url) {
  const page = await browser.newPage({viewport:{width:640,height:480}});
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  try {
    await page.goto(url+'?renderer='+mode);
    await page.waitForFunction(()=>window.host?.stats.frameCount || window.failure);
    assert.equal(await page.evaluate(()=>window.failure),undefined);
    const initial = await page.evaluate(()=>host.stats);
    if (mode === 'auto') assert.ok(['webgpu','webgl2'].includes(initial.backend));
    else assert.equal(initial.backend,mode);
    assert.equal(initial.summary.seq,1);
    assert.ok(initial.stepMs >= 0 && initial.memoryBytes >= 65536);
    assert.deepEqual(await page.evaluate(()=>[viewCalls,host.view.scene.name,host.view.get(2).emissive.r]),[1,'MET1',1]);
    // Keep the camera turned when clicking the test object.
    const eye = ()=>page.evaluate(()=>host.view.camera.position.toArray());
    const original = await eye();
    await page.mouse.move(320,240);
    await page.mouse.down();
    await page.mouse.move(378,255,{steps:4});
    await page.mouse.up();
    assert.notDeepEqual(await eye(),original);
    assert.equal(await page.evaluate(()=>host.stats.summary.selected),166);
    await page.mouse.click(320,240);
    await page.waitForFunction(()=>host.stats.summary.selected===75);
    assert.equal(await page.evaluate(()=>host.stats.summary.tick),0);
    await page.evaluate(()=>host.focus([0,-1,0],[0,0,0]));
    assert.ok((await eye())[1]>0,'orbit limit permits underground focus');
    await page.evaluate(()=>host.home());
    assert.deepEqual(await eye(),original);
    assert.deepEqual(await page.evaluate(()=>{
      const accepted = Array.from({length:17},(_,i)=>host.command(2,i+1));
      return [accepted.filter(Boolean).length,host.stats.pendingCommands,accepted[16]];
    }),[16,16,false]);
    await page.waitForFunction(()=>host.stats.pendingCommands===0);
    assert.deepEqual(await page.evaluate(()=>historyOfActions),Array.from({length:16},(_,i)=>i+1));
    // A paused step queued during recovery must execute exactly once.
    await page.evaluate(async()=>{
      const recovering = host.recover();
      if (!host.command(7)) throw Error('rejected paused step');
      await recovering;
    });
    await page.waitForFunction(()=>host.stats.summary.seq===18);
    const restored = await page.evaluate(()=>[host.stats.summary.tick,host.stats.memoryBytes,viewCalls]);
    assert.deepEqual(restored,[1,initial.memoryBytes,1]);
    assert.deepEqual(await page.evaluate(()=>{
      host.pause(false);
      const bad = host.command(7);
      host.pause(true);
      return [bad,host.command(8),host.command(7,1)];
    }),[false,false,false]);
    await page.evaluate(()=>host.command(2,903));
    await page.waitForFunction(()=>host.stats.stopped);
    assert.equal(await page.evaluate(()=>window.failure),'FRAME');
    assert.equal(await page.evaluate(()=>host.stats.summary.seq),18);
    assert.equal(await page.locator('canvas').count(),1);
    await page.evaluate(()=>{host.dispose();host.dispose();});
    assert.equal(await page.locator('canvas').count(),0);
    assert.deepEqual(errors,[]);
    console.log('MET1',browser.browserType().name(),mode,initial.backend,'passed');
    return initial.backend === 'webgpu' || (mode === 'auto' &&
      await page.evaluate(async()=>!!await navigator.gpu?.requestAdapter()));
  } finally {
    await page.close();
  }
}

try {
  const kern = process.env.KERN || join(dir,'kern');
  if (!process.env.KERN) execFileSync('go',['build','-o',kern,'./cmd/kern'],{cwd});
  const output = join(dir,'fixture.wasm');
  execFileSync(kern,['build','--target=wasm32','--opt=release','-o',output,
    'tests/web-graphics/metropolis/transport.kern'],{cwd,stdio:'inherit'});
  const {outputFiles} = await build({absWorkingDir:web,entryPoints:['scene-host.mjs'],
    bundle:true,write:false,format:'iife',globalName:'graphics',define:{TESTING:'true'}});
  const path = join(dir,'fixture.html');
  writeFileSync(path,`<!doctype html><style>body{margin:0}main{width:100vw;height:100vh}</style>
    <main></main><script>${outputFiles[0].text}</script>
    <script>
      window.viewCalls=0; window.historyOfActions=[];
      window.host=graphics.mountScene(document.querySelector('main'),
        graphics.decode('${readFileSync(output).toString('base64')}'),{
          profile:'MET1', paused:true, mode:new URLSearchParams(location.search).get('renderer'),
          orbit:{minDistance:2,maxDistance:8,maxPolarAngle:1.4,enablePan:true},
          onView(v){viewCalls++;v.scene.name='MET1';v.get(2).emissive.r=1;},
          onSummary(s){if(s.seq===historyOfActions.length+2 && s.seq<=17)historyOfActions.push(s.selected);},
          onError(e){window.failure=e.code;}
        });
    </script>`);
  await withBrowser(async browser=>{
    const url = pathToFileURL(path).href;
    const webgpu = await verify(browser,'auto',url);
    await verify(browser,'webgl2',url);
    if (webgpu) await verify(browser,'webgpu',url);
    else console.log('No WebGPU adapter');
  });
} finally { rmSync(dir,{recursive:true,force:true}); }
