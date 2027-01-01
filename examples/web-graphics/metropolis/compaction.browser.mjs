// Run after building Metropolis:
// node examples/web-graphics/metropolis/compaction.browser.mjs [--target wasm64]
// Check the plants that the GPU keeps against a separate scan of the scene,
// then shadows, picks, readbacks, device recovery, fallback and disposal.
import assert from 'node:assert/strict';
import {parseArgs} from 'node:util';
import {withBrowser} from '../test/launch.mjs';

const {values:{target}} = parseArgs({options:{target:{type:'string',default:'wasm32'}}});
const file = new URL('../../../dist/web-graphics/metropolis/index'+(target==='wasm64'?'64':'')+'-test.html',import.meta.url);

// Count what the page asks of WebGPU, without changing any of it.
function observe() {
  window.gpu = {maps:0,draws:0,dispatches:0,errors:[]};
  if (!window.GPUBuffer) return;
  const wrap = (type,name,key)=>{
    const call = type.prototype[name];
    type.prototype[name] = function(...args) { gpu[key]++; return call.apply(this,args); };
  };
  wrap(GPUBuffer,'mapAsync','maps');
  wrap(GPURenderPassEncoder,'drawIndexedIndirect','draws');
  wrap(GPUComputePassEncoder,'dispatchWorkgroups','dispatches');
  const request = GPUAdapter.prototype.requestDevice;
  GPUAdapter.prototype.requestDevice = async function(...args) {
    const device = await request.apply(this,args);
    device.addEventListener('uncapturederror',e=>gpu.errors.push(e.error.message));
    return device;
  };
}

async function open(browser, query) {
  const page = await browser.newPage({viewport:{width:800,height:500}}), errors = [];
  page.on('pageerror',e=>errors.push(e.message));
  page.on('console',m=>{ if (m.type()==='error') errors.push(m.text()); });
  await page.addInitScript(observe);
  await page.goto(file.href+'?paused=1&'+query);
  await page.waitForFunction(()=>document.documentElement.dataset.ready || !document.querySelector('#failure').hidden);
  await page.evaluate(()=>{
    window.settle = async()=>{ for (let i=0;i<3;i++) await new Promise(requestAnimationFrame); };
    window.look = async pose=>{
      const frame = metro.host.stats.frameCount;
      metro.host.focus(pose.slice(0,3),pose.slice(3));
      await settle();
      if (metro.host.stats.frameCount===frame) throw Error('paused focus did not render');
    };
    window.plantIds = [2525,2548,2551,2526,2549,2552,2527,2550,2553,2625,2648,2651,2626,2649,2652,2627,2650,2653,2554,2654];
    // Between frames only the original batches may be in the scene's view.
    window.canonical = ()=>{
      const {view} = metro.host;
      view.scene.traverse(mesh=>{
        if (mesh.visible && (mesh.userData.plants || mesh.userData.first!==undefined)) throw Error('culling mesh left visible');
      });
      for (const id of plantIds.slice(0,18)) if (!view.get(id).visible) throw Error('batch '+id+' left hidden');
    };
  });
  await page.evaluate(()=>settle());
  return {page,errors,done:async()=>{
    errors.push(...await page.evaluate(()=>gpu.errors));
    assert.deepEqual(errors,[]);
    await page.close();
  }};
}

async function identity(browser) {
  const {page,done} = await open(browser,'renderer=webgpu&cull=gpu');
  const result = await page.evaluate(async()=>{
    const {view} = metro.host, {camera} = view;
    if (!metro.cull || metro.cullStats().mode!=='gpu') throw Error('not in gpu mode');
    // f64 and no Kern code: 0.1 m of padding, side planes, clip w > 0.01.
    function scan(ids, slack) {
      const layers = ids.map(id=>view.get(id)), box = layers[0].geometry.boundingBox.clone();
      for (const mesh of layers) box.union(mesh.geometry.boundingBox);
      const min = box.min.toArray(), max = box.max.toArray(), m = layers[0].instanceMatrix.array;
      const e = camera.projectionMatrix.clone().multiply(camera.matrixWorldInverse).elements;
      const row = r=>[e[r],e[4+r],e[8+r],e[12+r]], w = row(3);
      const planes = [0,1].flatMap(r=>[1,-1].map(s=>row(r).map((x,c)=>w[c]+s*x)));
      planes.push([w[0],w[1],w[2],w[3]-.01]);
      const kept = [];
      for (let i=0;i<layers[0].count;i++) {
        const c = [], h = [];
        for (let r=0;r<3;r++) {
          c[r] = m[16*i+12+r];
          h[r] = .1+slack;
          for (let k=0;k<3;k++) {
            c[r] += m[16*i+4*k+r]*(min[k]+max[k])/2;
            h[r] += Math.abs(m[16*i+4*k+r])*(max[k]-min[k])/2;
          }
        }
        if (planes.every(p=>p[3]+p[0]*c[0]+p[1]*c[1]+p[2]*c[2]+Math.abs(p[0])*h[0]+Math.abs(p[1])*h[1]+Math.abs(p[2])*h[2]>=0)) kept.push(i);
      }
      return kept;
    }
    const poses = [[188,454,729,0,8,66],[68,99,85,0,1.5,-60],[101,3,39,84,2,10],[10,18,70,5,-6,-21],[900,40,800,2000,40,1800]];
    let seed = 1;
    const random = ()=>(seed = Math.imul(seed,48271)>>>0)/2**32;
    while (poses.length<40) {
      const x = random()*1600-800, y = 3+random()*random()*600, z = random()*1400-700;
      poses.push([x,y,z,x+random()*200-100,y-random()*90,z+random()*200-100]);
    }
    let partial = 0, across = 0, mirrors = 0;
    const totals = new Set();
    for (const pose of poses) {
      const before = {...gpu};
      await look(pose);
      if (gpu.maps!==before.maps) throw Error('a normal frame mapped a buffer');
      canonical();
      const stats = metro.cullStats(), read = await metro.cullRead();
      if (stats.main.visible!==null || stats.main.draws!==stats.main.baselineDraws) throw Error('unexpected statistics');
      for (const {ids,count,plants,draws} of read.main.batches) {
        const label = ids[0]+' at '+pose;
        if (draws.some(d=>d.instanceCount!==plants.length)) throw Error('layers differ: '+label);
        if (plants.some((x,i)=>i && x<=plants[i-1])) throw Error('order changed: '+label);
        const got = new Set(plants), most = new Set(scan(ids,.002));
        if (scan(ids,-.002).some(i=>!got.has(i))) throw Error('missing plant: '+label);
        if (plants.some(i=>!most.has(i))) throw Error('extra plant: '+label);
        if (plants.length && plants.length<count) partial++;
        if (plants.length>32) across++;
      }
      for (const pass of [read.main,read.reflection]) {
        if (pass && Math.abs(pass.visible-pass.expected)>1) throw Error('differs from Kern at '+pose);
      }
      if (read.reflection) mirrors++;
      totals.add(read.main.visible);
    }
    // Hidden originals would lose their shadow and could not be picked.
    await look([101,3,39,84,2,10]);
    let picks = 0;
    for (let y=-.8;y<.9;y+=.1) for (let x=-.9;x<1;x+=.1) if (plantIds.includes(view.pick(x,y).id)) picks++;
    return {poses:poses.length,partial,across,mirrors,distinct:totals.size,picks};
  });
  assert.ok(result.partial>50 && result.across>20 && result.mirrors>5 && result.distinct>20 && result.picks>10,JSON.stringify(result));
  await done();
  return result;
}

async function recovery(browser) {
  const {page,done} = await open(browser,'renderer=auto&cull=gpu');
  const result = await page.evaluate(async()=>{
    const pose = [68,99,85,0,1.5,-60], {host} = metro;
    const total = r=>r.main.visible+r.reflection.visible;
    await look(pose);
    const first = total(await metro.cullRead()), device = host.renderer().backend.device;
    await host.recover();
    await settle();
    if (host.renderer().backend.device===device) throw Error('device was not replaced');
    if (metro.cullStats().mode!=='gpu' || total(await metro.cullRead())!==first) throw Error('recovery changed the planting');
    // A camera without a projection draws everything through the originals.
    const {camera} = host.view, good = camera.projectionMatrix.clone(), draws = gpu.draws;
    camera.projectionMatrix.elements.fill(0);
    host.renderer().render(host.view.scene,camera);
    camera.projectionMatrix.copy(good);
    if (!metro.cullStats().fallbacks || metro.cullStats().main.submitted===null) throw Error('no fallback for a bad camera');
    await look(pose);
    // Lose the device while WebGPU is unavailable: WebGL 2 takes over.
    navigator.gpu.requestAdapter = async()=>null;
    await host.recover();
    await look([101,3,39,84,2,10]);
    const stats = metro.cullStats(), count = gpu.draws;
    await look(pose);
    if (gpu.draws!==count) throw Error('indirect draw after fallback');
    canonical();
    return {backend:host.stats.backend,mode:stats.mode,submitted:metro.cullStats().main.submitted,
      instances:metro.cullStats().main.instances,read:await metro.cullRead()};
  });
  assert.equal(result.backend,'webgl2');
  assert.equal(result.mode,'chunks');
  assert.ok(result.submitted<result.instances);
  assert.equal(result.read,null);
  // Three logs the failed adapter request before the shared host falls back.
  await done();
}

async function lifetime(browser) {
  const {page,done} = await open(browser,'renderer=webgpu&cull=gpu');
  await page.evaluate(async()=>{
    for (let i=0;i<3;i++) {
      const {host} = metro, {scene} = host.view;
      delete document.documentElement.dataset.ready;
      metro.reset();
      if (scene.children.length) throw Error(scene.children.length+' objects outlived the scene');
      while (!document.documentElement.dataset.ready) await new Promise(requestAnimationFrame);
      await look([68,99,85,0,1.5,-60]);
      if (metro.cullStats().mode!=='gpu' || !(await metro.cullRead()).main.visible) throw Error('reset lost the planting');
    }
    // Play for a while, then check that no frame waited for a result.
    const maps = gpu.maps, {frameCount} = metro.host.stats, draws = gpu.draws;
    document.querySelector('#pause').click();
    while (metro.host.stats.frameCount<frameCount+60) await new Promise(requestAnimationFrame);
    document.querySelector('#pause').click();
    if (gpu.maps!==maps || gpu.draws===draws) throw Error('playback read back or stopped drawing');
  });
  await done();
}

async function modes(browser) {
  for (const [query,cull,mode] of [['renderer=webgl2&cull=gpu',true,'chunks'],['renderer=webgpu&cull=1',true,'chunks'],
    ['renderer=webgpu&cull=0',false,'off'],['renderer=webgpu',false,'off']]) {
    const {page,done} = await open(browser,query);
    const got = await page.evaluate(async()=>[metro.cull,metro.cullStats().mode,gpu.draws,gpu.dispatches,await metro.cullRead()]);
    assert.deepEqual(got,[cull,mode,0,0,null],query);
    await done();
  }
}

await withBrowser(async browser=>{
  const [result] = await Promise.all([identity(browser),recovery(browser),lifetime(browser),modes(browser)]);
  console.log(target,'planting compaction passed',JSON.stringify(result));
},[]);
