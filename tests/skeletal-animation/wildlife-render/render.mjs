// CPU and PAL1 wildlife side by side in real Chrome. See README.md.
//
//   node tests/skeletal-animation/wildlife-render/render.mjs [cpu.wasm pal1.wasm]
//
// BACKEND is webgpu (default) or webgl2. CAPTURES names a directory for
// pictures and results. KERN and CHROME_BIN choose a compiler and a browser.
// PICKS is the distance in pixels between grid picks (18).
import assert from 'node:assert/strict';
import {execFile} from 'node:child_process';
import {mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {createRequire} from 'node:module';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import {pathToFileURL} from 'node:url';
import {promisify} from 'node:util';
import {withBrowser} from '../../../examples/web-graphics/test/launch.mjs';

const root = resolve(import.meta.dirname,'../../..'), web = join(root,'examples/web-graphics');
const {build} = createRequire(join(web,'package.json'))('esbuild');
const run = promisify(execFile);
const {CAPTURES, BACKEND = 'webgpu', PICKS = '18'} = process.env;
assert.ok(['webgpu','webgl2'].includes(BACKEND),'Unknown BACKEND '+BACKEND);
assert.ok(Number.isInteger(+PICKS) && +PICKS > 0,'Invalid PICKS '+PICKS);
if (CAPTURES) mkdirSync(CAPTURES,{recursive:true});

const PALETTE_BYTES = 29*48;
const scratch = mkdtempSync(join(tmpdir(),'wildlife-render-'));

async function compile() {
  let kern = process.env.KERN;
  if (!kern) await run('go',['build','-o',kern = join(scratch,'kern'),'./cmd/kern'],{cwd:root});
  return Promise.all([['cpu'],['pal1','palette/main.kern']].map(async ([name,...entry]) => {
    const out = join(scratch,name+'.wasm');
    await run(kern,['build','--target=wasm32','--opt=release','-o',out,...entry],
      {cwd:join(web,'wildlife'),env:{...process.env,KERN_ROOT:root}});
    return out;
  }));
}

function check(name, r, {moving, walking, still}) {
  assert.ok(r.deerPixels > 10000 && r.groundShadow > 1000,name+': the deer or its shadow is missing');
  // A vertex may round to another subpixel and move an edge sample. That
  // changes isolated pixels, never an area.
  const few = r.deerPixels/4000;
  for (const side of ['cpu','pal1']) {
    assert.deepEqual(r.idle[side],{uploads:0,depthPasses:0},name+': idle '+side);
    // Shadowed pictures of either build can vary by a few levels on the GPU.
    assert.ok(r.repeat[side].visible <= few/4,name+': '+side+' drew the same frame differently '+JSON.stringify(r.repeat[side]));
  }
  for (const [kind,count] of Object.entries({color:r.color.visible,shadow:r.shadow.visible,ids:r.ids,mask:r.shadowMask})) {
    assert.ok(count <= few,name+': '+count+' pixels differ in '+kind);
  }
  if (r.picks) {
    assert.ok(r.picks.hits > 50 && r.picks.drawn > 100,name+': too few picks');
    assert.equal(r.picks.disagree,0,name+': CPU and PAL1 picks differ');
    assert.equal(r.picks.wrong,0,name+': picks differ from the drawn meshes');
  }
  if (moving) {
    assert.deepEqual(r.cost.pal1.uploads,[PALETTE_BYTES,PALETTE_BYTES],name+': PAL1 uploads');
    assert.ok(r.cost.cpu.uploads[0] > 50*PALETTE_BYTES,name+': CPU uploads');
  }
  if (walking) {
    // One stale tick must stand out from the differences accepted above. A
    // standing deer moves too little in a tick to show this.
    assert.ok(r.stale.color.visible > 10*few,name+': insensitive to a stale pose');
    assert.ok(r.stale.ground.visible > 10*Math.max(1,r.ground.visible),name+': insensitive to a stale shadow');
  }
  if (still) assert.deepEqual([r.wasmBytes,r.cost.pal1.uploads],[{cpu:16,pal1:16},[0,0]],name+': expected an empty frame');
}

try {
  const given = process.argv.slice(2);
  assert.ok(given.length === 0 || given.length === 2,'Expected cpu.wasm and pal1.wasm, or neither');
  const wasm = given.length ? given : await compile();
  const [CPU_WASM,PAL1_WASM] = wasm.map(path => JSON.stringify(readFileSync(path).toString('base64')));
  const {outputFiles} = await build({entryPoints:[join(import.meta.dirname,'page.mjs')],bundle:true,write:false,
    format:'iife',globalName:'wildlife',define:{CPU_WASM,PAL1_WASM}});
  const file = join(scratch,'index.html');
  writeFileSync(file,'<!doctype html><title>Wildlife</title><body><script>'+outputFiles[0].text+'</script>');
  await withBrowser(async browser => {
    const page = await browser.newPage({offline:true}), errors = [], results = {};
    page.on('pageerror',error => errors.push(error.message));
    page.on('console',message => { if (message.type() === 'error') errors.push(message.text()); });
    await page.goto(pathToFileURL(file).href);
    const opened = await page.evaluate(args => wildlife.open(...args),[BACKEND,+PICKS]);
    console.log('Chrome',browser.version(),JSON.stringify(opened));
    assert.equal(opened.backend,BACKEND);
    assert.ok(!opened.adapter.fallback && !/swiftshader|llvmpipe/i.test(JSON.stringify(opened.adapter)),'Hardware rendering required');
    let live;
    async function take(name, call, expected = {}) {
      const {png,...r} = await call;
      if (png) writeFileSync(join(CAPTURES,BACKEND+'-'+name+'.png'),Buffer.from(png,'base64'));
      results[name] = r;
      console.log(name,JSON.stringify(r));
      if (CAPTURES) writeFileSync(join(CAPTURES,BACKEND+'.json'),JSON.stringify({chrome:browser.version(),...opened,results},null,2)+'\n');
      check(name,r,expected);
      live ??= r.live;
      assert.deepEqual(r.live,live,name+': resources grew or shrank');
      return r;
    }
    const phase = (name, ticks, expected, grid = true) =>
      take(name,page.evaluate(args => wildlife.phase(args),{ticks,grid,capture:!!CAPTURES}),expected);
    const moving = {moving:true}, walking = {moving:true,walking:true};
    const setup = await phase('setup',0);
    assert.equal(setup.z,0);
    // The same moments as tests/skeletal-animation/direct, at 30 Hz.
    const walk = await phase('walk',45,walking);
    const stride = await phase('stride',15,walking);
    assert.ok(stride.z < walk.z && walk.z < -.5);
    const stop = await phase('stop',81,moving);
    const listen = await phase('listen',30,moving);
    const turn = await phase('turn',24,moving);
    assert.ok(stop.z < stride.z && listen.z === stop.z && turn.z === stop.z);
    await phase('pause',0,{still:true});
    const resume = await phase('resume',75,walking);
    assert.ok(resume.z < stop.z);
    // Picking any part, from the front where all five show, restarts both.
    // These poses repeat, so they skip the grid of picks.
    for (const id of [30,31,32,33,34]) {
      const r = await take('replay-'+id,page.evaluate(args => wildlife.replay(...args),[id,!!CAPTURES]));
      assert.deepEqual([r.cpu,r.pal1,r.z,r.fromSetup],[id,id,0,true],'picking '+id);
      await phase('after-'+id,9,walking,false);
    }
    await take('orbit',page.evaluate(capture => wildlife.orbits(8,capture),!!CAPTURES),walking);
    const closed = await page.evaluate(() => wildlife.close());
    assert.deepEqual(closed,{errors:[],live:{cpu:{},pal1:{}}});
    assert.deepEqual(errors,[]);
  },[]);
} finally { rmSync(scratch,{recursive:true,force:true}); }
