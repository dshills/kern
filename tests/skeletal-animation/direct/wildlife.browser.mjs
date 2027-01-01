// npm --prefix examples/web-graphics ci
// CAPTURES=/tmp/poses node tests/skeletal-animation/direct/wildlife.browser.mjs [scene.wasm]
// Both hardware backends are required. KERN and CHROME_BIN select compiler and browser.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import {existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {createRequire} from 'node:module';
import {arch, platform, release, tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import {fileURLToPath, pathToFileURL} from 'node:url';
import {withBrowser} from '../../../examples/web-graphics/test/launch.mjs';

const root = resolve(import.meta.dirname,'../../..');
const web = fileURLToPath(new URL('../../../examples/web-graphics/',import.meta.url));
const {build} = createRequire(join(web,'package.json'))('esbuild');
const {CAPTURES} = process.env;
if (CAPTURES) mkdirSync(CAPTURES,{recursive:true});

const scratch = mkdtempSync(join(tmpdir(),'direct-wildlife-'));

function resolveWasm() {
  if (process.argv[2]) return {path:resolve(process.argv[2]),source:'arg'};
  const built = join(root,'dist/web-graphics/wildlife/scene.wasm');
  if (existsSync(built) && !process.env.KERN) return {path:built,source:'dist'};
  const kern = process.env.KERN || join(scratch,'kern');
  if (!process.env.KERN) execFileSync('go',['build','-o',kern,'./cmd/kern'],{cwd:root,stdio:'inherit'});
  const out = join(scratch,'scene.wasm');
  execFileSync(kern,['build','--target=wasm32','--opt=release','-o',out],
    {cwd:join(web,'wildlife'),env:{...process.env,KERN_ROOT:root},stdio:'inherit'});
  return {path:out,source:process.env.KERN ? 'KERN' : 'go-seed'};
}

const WIDTH = 960, HEIGHT = 540;

function compareRgb(a,b) {
  assert.equal(a.length,b.length,'RGB buffer size mismatch');
  let visible = 0, any = 0, maxDiff = 0;
  let interiorTotal = 0, interiorVisible = 0, interiorSum = 0;
  for (let i=0;i<a.length;i+=3) {
    const dr = Math.abs(a[i]-b[i]), dg = Math.abs(a[i+1]-b[i+1]), db = Math.abs(a[i+2]-b[i+2]);
    const peak = Math.max(dr,dg,db);
    if (peak > maxDiff) maxDiff = peak;
    if (peak > 0) any++;
    if (dr+dg+db > 8) visible++;
  }
  // Compare locally uniform interior pixels across backends so WebGL 2 and
  // WebGPU MSAA sample-pattern differences along foliage edges do not hide
  // real shading or geometry drift.
  for (let y=1;y<HEIGHT-1;y++) for (let x=1;x<WIDTH-1;x++) {
    const i = (y*WIDTH+x)*3;
    let uniform = true;
    for (let dy=-1;dy<=1 && uniform;dy++) for (let dx=-1;dx<=1 && uniform;dx++) {
      const j = ((y+dy)*WIDTH+(x+dx))*3;
      if (Math.abs(a[i]-a[j])+Math.abs(a[i+1]-a[j+1])+Math.abs(a[i+2]-a[j+2]) > 6) uniform = false;
    }
    if (!uniform) continue;
    interiorTotal++;
    const l1 = Math.abs(a[i]-b[i])+Math.abs(a[i+1]-b[i+1])+Math.abs(a[i+2]-b[i+2]);
    interiorSum += l1/3;
    if (l1 > 8) interiorVisible++;
  }
  return {
    visible,any,maxDiff,
    interiorTotal,
    interiorVisible,
    interiorMean:+(interiorSum/Math.max(1,interiorTotal)).toFixed(4),
  };
}

const NONE = 0xffffffff;
const CHECKPOINTS = new Set(['setup','stride','recovered','turn','miss','resume','replay']);

function assertHardware(adapter, label) {
  assert.ok(adapter && !adapter.fallback && !/swiftshader|llvmpipe/i.test(JSON.stringify(adapter)),
    `${label}: hardware rendering required (${JSON.stringify(adapter)})`);
}

function assertPicks(picks, label) {
  assert.equal(picks.center.instance,NONE,`${label}: center pick instance`);
  assert.ok(picks.center.id >= 30 && picks.center.id < 35,`${label}: center pick missed deer (${JSON.stringify(picks.center)})`);
  assert.equal(picks.ground.id,1021,`${label}: ground pick mismatch (${JSON.stringify(picks.ground)})`);
  assert.equal(picks.ground.instance,NONE,`${label}: ground pick instance`);
  assert.deepEqual(picks.miss,{id:0,instance:NONE},`${label}: expected sky miss`);
}

try {
  const wasmInfo = resolveWasm();
  const wasmBytes = readFileSync(wasmInfo.path);
  const wasmSha256 = createHash('sha256').update(wasmBytes).digest('hex');
  const bundle = await build({
    entryPoints:[join(import.meta.dirname,'poses.mjs')], bundle:true, write:false,
    format:'iife', globalName:'wildlife', define:{WASM:JSON.stringify(wasmBytes.toString('base64'))},
  });
  const file = join(scratch,'index.html');
  writeFileSync(file,'<!doctype html><title>Wildlife</title><body><script>'+bundle.outputFiles[0].text+'</script>');

  await withBrowser(async browser => {
    const envSummary = {
      browser:browser.browserType().name(),
      version:browser.version(),
      chromeBin:process.env.CHROME_BIN || null,
      os:{platform:platform(),release:release(),arch:arch()},
      node:process.version,
      wasm:{source:wasmInfo.source,bytes:wasmBytes.byteLength,sha256:wasmSha256},
    };
    console.log('environment',JSON.stringify(envSummary));

    const modes = ['webgl2','webgpu','auto','fallback'];
    const runs = {};

    for (const mode of modes) {
      const page = await browser.newPage({offline:true});
      const errors = [];
      page.on('pageerror',error => errors.push(error.message));
      page.on('console',message => { if (message.type()==='error') errors.push(message.text()); });
      try {
        await page.goto(pathToFileURL(file).href);
        const opened = await page.evaluate(mode => wildlife.open(mode),mode);
        console.log(mode,'open',JSON.stringify(opened));
        const expectedBackend = mode === 'webgpu' || mode === 'auto' ? 'webgpu' : 'webgl2';
        assert.equal(opened.backend,expectedBackend,`${mode}: unexpected backend`);
        assertHardware(opened.adapter,mode);
        if (mode === 'fallback') {
          assert.equal(opened.attempts,2);
          assert.match(opened.fallback,/cannot draw/);
          assert.equal(opened.noAdapterFallback.backend,'webgl2');
          assert.match(opened.noAdapterFallback.fallback,/WebGPU is unavailable/);
          assert.match(opened.noAdapterFallback.forcedRejection,/WebGPU is unavailable/);
        } else {
          assert.equal(opened.attempts,1);
          assert.equal(opened.fallback,undefined);
        }
        if (mode === 'webgpu') {
          assert.match(opened.forcedWebgpuRejection,/cannot draw/);
        }

        const record = {opened,poses:{},rgb:{}};
        async function pose(name,ticks,action) {
          const wantRgb = CHECKPOINTS.has(name);
          const result = await page.evaluate(args => wildlife.pose(...args),[ticks,action,!!CAPTURES,wantRgb]);
          const {png,rgb,...metrics} = result;
          if (png) writeFileSync(join(CAPTURES,mode+'-'+name+'.png'),Buffer.from(png.split(',')[1],'base64'));
          if (rgb) record.rgb[name] = Buffer.from(rgb,'base64');
          record.poses[name] = metrics;
          console.log(mode,name,JSON.stringify(metrics));
          assert.ok(metrics.shadow > 100,'missing visible shadow');
          if (metrics.groundShadow !== undefined) assert.ok(metrics.groundShadow > 100,'missing cast shadow');
          assertPicks(metrics.picks,`${mode} ${name}`);
          return metrics;
        }

        const setup = await pose('setup',0);
        assert.equal(setup.z,0);
        const walk = await pose('walk',15);
        const stride = await pose('stride',5);
        assert.ok(stride.z < walk.z && walk.z < -0.5);
        assert.ok(walk.changed > 1000 && stride.changed > 1000,'frozen gait');
        assert.notEqual(stride.picks.upper.id,setup.picks.upper.id,'picks did not move with gait deformation');

        // Exercise CPU-v1 context/device loss mid-walk and redraw from the
        // unchanged committed registry on a fresh renderer before advancing.
        const rawRecovered = await page.evaluate(args => wildlife.recover(...args),[!!CAPTURES,true]);
        const {png:recPng,rgb:recRgb,...recovered} = rawRecovered;
        if (recPng) writeFileSync(join(CAPTURES,mode+'-recovered.png'),Buffer.from(recPng.split(',')[1],'base64'));
        record.rgb.recovered = Buffer.from(recRgb,'base64');
        record.recovery = recovered;
        record.poses.recovered = {z:recovered.z,picks:recovered.afterPicks,shadow:recovered.shadow,groundShadow:recovered.groundShadow};
        console.log(mode,'recover',JSON.stringify(recovered));
        assert.equal(recovered.backend,expectedBackend);
        assert.equal(recovered.previousBackend,expectedBackend);
        assertHardware(recovered.adapter,`${mode} recover`);
        assert.match(recovered.lossReason,expectedBackend === 'webgl2' ? /context was lost/i : /device was lost/i);
        assert.match(recovered.drawAfterLoss,expectedBackend === 'webgl2' ? /context was lost/i : /device was lost/i);
        assert.equal(recovered.freshRenderer,true,'recovery did not create a fresh renderer');
        assert.equal(recovered.freshCanvas,true,'recovery did not create a fresh canvas');
        if (expectedBackend === 'webgpu') assert.equal(recovered.freshDevice,true,'recovery did not create a fresh GPUDevice');
        if (mode === 'fallback') {
          assert.equal(recovered.attempts,2);
          assert.match(recovered.fallback,/cannot draw/);
        }
        assert.equal(recovered.unchangedWhileLost,true,'committed registry changed during loss');
        assert.equal(recovered.unchangedAfterRecover,true,'committed registry changed during recovery');
        assert.equal(recovered.z,stride.z,'recovery changed actor position');
        assert.deepEqual(recovered.beforePicks,stride.picks,'pre-loss picks differed from stride');
        assert.deepEqual(recovered.lostPicks,stride.picks,'picks changed while renderer was lost');
        assert.deepEqual(recovered.afterPicks,stride.picks,'recovered picks differed from pre-loss picks');
        assert.ok(recovered.shadow > 100,'missing visible shadow after recovery');
        if (recovered.groundShadow !== undefined) assert.ok(recovered.groundShadow > 100,'missing cast shadow after recovery');
        assert.equal(recovered.pictureDiff.visible,0,'recovered picture differed from pre-loss picture');
        assert.equal(recovered.isolatedDiff.visible,0,'recovered deer differed from pre-loss deer');
        assert.equal(recovered.litDiff.visible,0,'recovered lit picture differed from pre-loss lit picture');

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

        // A sky miss while paused must emit an empty frame and keep the pose.
        const miss = await pose('miss',0,'miss');
        assert.deepEqual(miss.hit,{id:0,instance:NONE},'miss step did not send sky miss');
        assert.equal(miss.bytes,16,'paused miss did not emit an empty frame');
        assert.equal(miss.z,stop.z,'paused miss moved or reset the actor');
        assert.equal(miss.different,0,'paused miss changed rendered pixels');
        assert.deepEqual(miss.picks,paused.picks,'paused miss changed picks');

        const resumed = await pose('resume',25);
        assert.ok(resumed.z < stop.z);

        const replay = await pose('replay',0,'replay');
        assert.ok(replay.hit.id >= 30 && replay.hit.id < 35 && replay.hit.instance === NONE);
        assert.equal(replay.z,0);
        // Tracking accumulates f32 rounding in eye and target. Meshes must
        // match exactly, but allow a few rasterized edges to shift on replay.
        assert.ok(replay.fromSetup < 1500,'pick did not restore setup');

        await page.evaluate(() => wildlife.dispose());
        assert.deepEqual(errors,[]);
        runs[mode] = record;
      } finally { await page.close(); }
    }

    // Compare outputs and picks across all four startup modes.
    const comparisons = {};
    for (const name of Object.keys(runs.webgl2.poses)) {
      const ref = runs.webgl2.poses[name];
      for (const mode of ['webgpu','auto','fallback']) {
        const cur = runs[mode].poses[name];
        assert.equal(cur.z,ref.z,`${mode} ${name}: z mismatch`);
        if (ref.bytes !== undefined) assert.equal(cur.bytes,ref.bytes,`${mode} ${name}: byte size mismatch`);
        assert.deepEqual(cur.picks,ref.picks,`${mode} ${name}: pick mismatch vs webgl2`);
      }
    }
    for (const [a,b,limit] of [['auto','webgpu',0],['fallback','webgl2',0]]) {
      comparisons[`${a}-vs-${b}`] = {};
      for (const name of CHECKPOINTS) {
        const diff = compareRgb(runs[a].rgb[name],runs[b].rgb[name]);
        comparisons[`${a}-vs-${b}`][name] = diff;
        assert.ok(diff.visible <= limit,`${a} vs ${b} at ${name}: ${JSON.stringify(diff)} exceeds ${limit}`);
      }
    }
    comparisons['webgpu-vs-webgl2'] = {};
    for (const name of CHECKPOINTS) {
      const diff = compareRgb(runs.webgpu.rgb[name],runs.webgl2.rgb[name]);
      comparisons['webgpu-vs-webgl2'][name] = diff;
      assert.ok(diff.interiorTotal > 250000,`webgpu vs webgl2 at ${name}: too few interior pixels`);
      assert.ok(diff.interiorVisible <= 500,`webgpu vs webgl2 at ${name}: ${JSON.stringify(diff)}`);
      assert.ok(diff.interiorMean < 0.25,`webgpu vs webgl2 at ${name}: ${JSON.stringify(diff)}`);
    }
    console.log('compare',JSON.stringify(comparisons));

    if (CAPTURES) {
      const report = {
        environment:envSummary,
        modes:Object.fromEntries(modes.map(m => [m,{opened:runs[m].opened,poses:runs[m].poses,recovery:runs[m].recovery}])),
        comparisons,
      };
      writeFileSync(join(CAPTURES,'report.json'),JSON.stringify(report,null,2)+'\n');
    }
  });
} finally { rmSync(scratch,{recursive:true,force:true}); }
