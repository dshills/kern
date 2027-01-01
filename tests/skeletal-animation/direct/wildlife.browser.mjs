// npm --prefix examples/web-graphics ci
// CAPTURES=/tmp/poses node tests/skeletal-animation/direct/wildlife.browser.mjs [scene.wasm]
// Both backends are required. CHROME_BIN selects the browser.
import assert from 'node:assert/strict';
import {mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {createRequire} from 'node:module';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {fileURLToPath, pathToFileURL} from 'node:url';
import {withBrowser} from '../../../examples/web-graphics/test/launch.mjs';

const web = fileURLToPath(new URL('../../../examples/web-graphics/',import.meta.url));
const {build} = createRequire(join(web,'package.json'))('esbuild');
const wasm = process.argv[2] ?? join(web,'../../dist/web-graphics/wildlife/scene.wasm');
const {CAPTURES} = process.env;
if (CAPTURES) mkdirSync(CAPTURES,{recursive:true});
const bundle = await build({
  entryPoints:[join(import.meta.dirname,'poses.mjs')], bundle:true, write:false,
  format:'iife', globalName:'wildlife', define:{WASM:JSON.stringify(readFileSync(wasm).toString('base64'))},
});
const scratch = mkdtempSync(join(tmpdir(),'direct-wildlife-'));
try {
  const file = join(scratch,'index.html');
  writeFileSync(file,'<!doctype html><title>Wildlife</title><body><script>'+bundle.outputFiles[0].text+'</script>');
  await withBrowser(async browser => {
    for (const mode of ['webgl2','webgpu']) {
      const page = await browser.newPage({offline:true});
      const errors = [];
      page.on('pageerror',error => errors.push(error.message));
      page.on('console',message => { if (message.type()==='error') errors.push(message.text()); });
      try {
        await page.goto(pathToFileURL(file).href);
        assert.equal(await page.evaluate(mode => wildlife.open(mode),mode),mode);
        async function pose(name,ticks,replay=false) {
          const result = await page.evaluate(args => wildlife.pose(...args),[ticks,replay,!!CAPTURES]);
          const {png,...metrics} = result;
          if (png) writeFileSync(join(CAPTURES,mode+'-'+name+'.png'),Buffer.from(png.split(',')[1],'base64'));
          console.log(mode,name,JSON.stringify(metrics));
          assert.ok(metrics.shadow > 100,'missing visible shadow');
          if (metrics.groundShadow !== undefined) assert.ok(metrics.groundShadow > 100,'missing cast shadow');
          return metrics;
        }
        const setup = await pose('setup',0);
        assert.equal(setup.z,0);
        const walk = await pose('walk',15);
        const stride = await pose('stride',5);
        assert.ok(stride.z < walk.z && walk.z < -0.5);
        assert.ok(walk.changed > 1000 && stride.changed > 1000,'frozen gait');
        // Four strides on the 8% grade stop at 4.65 seconds and resume at 7.65.
        const stop = await pose('stop',27);
        const listen = await pose('listen',10);
        const turn = await pose('turn',8);
        assert.ok(stop.z < stride.z);
        assert.equal(listen.z,stop.z);
        assert.equal(turn.z,stop.z);
        assert.ok(listen.changed > 100 && turn.changed > 100,'frozen listening pose');
        const paused = await pose('pause',0);
        assert.equal(paused.bytes,16);
        assert.equal(paused.different,0);
        const resumed = await pose('resume',25);
        assert.ok(resumed.z < stop.z);
        const replay = await pose('replay',0,true);
        assert.ok(replay.hit >= 30 && replay.hit < 35);
        assert.equal(replay.z,0);
        // Tracking accumulates f32 rounding in eye and target. Meshes must
        // match exactly, but allow a few rasterized edges to shift on replay.
        assert.ok(replay.fromSetup < 1500,'pick did not restore setup');
        await page.evaluate(() => wildlife.dispose());
        assert.deepEqual(errors,[]);
      } finally { await page.close(); }
    }
  });
} finally { rmSync(scratch,{recursive:true,force:true}); }
