import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {createRequire} from 'node:module';
import test from 'node:test';

const root = new URL('../../../examples/web-graphics/',import.meta.url);
const {chromium} = createRequire(new URL('package.json',root))('playwright');
const golden = name => [...readFileSync(new URL(
  '../../../specs/skeletal-animation/palette/golden/'+name+'.bin',import.meta.url))];

async function render(frames) {
  const {SceneRegistry} = await import('/scene-protocol.mjs');
  const {createRenderer} = await import('/direct/renderer.mjs');
  const {paletteDraws,checkPaletteViews} = await import('/direct/palette-preflight.mjs');
  const {collectLights,identity} = await import('/direct/scene.mjs');
  const {directionalShadow} = await import('/direct/shadow.mjs');
  const canvas = document.createElement('canvas'), copy = document.createElement('canvas');
  canvas.width = copy.width = 800;
  canvas.height = copy.height = 400;
  const ctx = copy.getContext('2d');
  let registry = new SceneRegistry({profile:'PAL1'});
  const writes = [], destroyed = [], errors = [];
  let device, passes = 0;
  // Observe the actual renderer's device, including asynchronous diagnostics.
  const request = GPUAdapter.prototype.requestDevice;
  GPUAdapter.prototype.requestDevice = async function(options) {
    if (this.info.isFallbackAdapter) throw Error('Hardware WebGPU required');
    device = await request.call(this,options);
    device.addEventListener('uncapturederror',e => errors.push(e.error.message));
    return device;
  };
  const write = GPUQueue.prototype.writeBuffer, destroy = GPUBuffer.prototype.destroy;
  GPUQueue.prototype.writeBuffer = function(buffer,...args) {
    if (!(buffer.usage & GPUBufferUsage.UNIFORM)) writes.push(buffer.size);
    return write.call(this,buffer,...args);
  };
  GPUBuffer.prototype.destroy = function() {
    destroyed.push(this.size);
    return destroy.call(this);
  };
  const begin = GPUCommandEncoder.prototype.beginRenderPass;
  GPUCommandEncoder.prototype.beginRenderPass = function(desc) {
    if (!desc.colorAttachments.length) passes++;
    return begin.call(this,desc);
  };
  const {renderer:ordinary} = await createRenderer('webgpu');
  const {renderer} = await createRenderer('webgpu',()=>canvas,{profile:'PAL1'});
  const results = [];
  try {
    for (const {bytes,mode,reset} of frames) {
      if (reset) registry = new SceneRegistry({profile:'PAL1'});
      if (bytes) registry.stage(new Uint8Array(bytes)).commit();
      const objects = new Map(registry.objects);
      // Separate the shadow from its caster. Keep the light volume fixed so
      // the pose alone must invalidate the map. One pixel is .01 world units.
      if (objects.has(5)) objects.set(5,{...objects.get(5),direction:[5/13,0,-12/13]});
      const leaves = paletteDraws(objects);
      const draws = leaves.map(d => ({...d,instances:1,albedo:[1,0,0],metalness:0,roughness:.5}));
      const node = objects.get(7);
      if (node) draws.push({node,geometry:objects.get(6),instances:1,world:identity,
        worldNormal:[1,0,0,0,1,0,0,0,1],albedo:[1,1,1],metalness:0,roughness:.5});
      const primary = node && mode !== 'plain' ? directionalShadow(objects,draws,
        {size:1024,casters:[12],softness:mode === 'pbr' ? .1 : 0},() => [[2,0,-1],[7,5,3]]) : undefined;
      // Split the same irradiance between two shadowed suns.
      const lights = collectLights(objects);
      const shadow = mode === 'multi' ? [primary,{...primary,sun:1,softness:4}] : primary;
      if (mode === 'multi') {
        lights.toSun.copyWithin(3,0,3);
        lights.sun[3] = lights.sun[4] = lights.sun[5] = lights.sun[0]/2;
        lights.sun.copyWithin(0,3,6);
      }
      const viewProjection = [.25,0,0,0, 0,.5,0,0, 0,0,-.1,0, -.5,0,.3,1];
      checkPaletteViews(leaves,viewProjection,shadow);
      const frame = {draws,shadow,viewProjection,...lights,background:[0,0,0],eye:registry.camera.eye,
        ...mode === 'pbr' && {shading:'pbr',toneMapping:'neutral',openness:true}};
      if (!results.length) {
        let rejected = false;
        try { ordinary.draw(frame); }
        catch (e) { rejected = /PAL1/.test(e.message); }
        if (!rejected) throw Error('Default renderer must reject PAL1');
      }
      writes.length = destroyed.length = passes = 0;
      renderer.draw(frame);
      ctx.drawImage(canvas,0,0);
      await device.queue.onSubmittedWorkDone();
      const pixels = [.3,1.8,2.3,3.3,4.4].map(x => [...ctx.getImageData(Math.round(200+100*x),180,1,1).data].slice(0,3));
      results.push({pixels,writes:[...writes],destroyed:[...destroyed],passes});
    }
    return {results,errors};
  } finally {
    ordinary.dispose();
    renderer.dispose();
  }
}

test('PAL1 vertex lighting, shadow cache and shared uploads in Chrome', {timeout:60000}, async () => {
  const browser = await chromium.launch({channel:'chrome',chromiumSandbox:true,args:['--disable-updater-scheduler']});
  try {
    const page = await browser.newPage();
    await page.route('https://palette.test/**',route => {
      const path = new URL(route.request().url()).pathname.slice(1);
      if (!path) return route.fulfill({contentType:'text/html',body:'<!doctype html>'});
      if (!/^(direct\/)?[a-z0-9-]+\.mjs$/.test(path)) return route.abort();
      return route.fulfill({contentType:'text/javascript',body:readFileSync(new URL(path,root))});
    });
    await page.goto('https://palette.test/');
    const attempts = await page.evaluate(async()=>{
      const {createRenderer} = await import('/direct/renderer.mjs');
      const canvases = new Set(), backends = [];
      const result = await createRenderer('auto',()=>{
        const canvas = document.createElement('canvas');
        canvases.add(canvas);
        return canvas;
      },{profile:'PAL1',async qualify(renderer) {
        backends.push(renderer.backend);
        if (renderer.backend === 'webgpu') throw Error('warmup rejected');
      }});
      result.renderer.dispose();
      return [canvases.size,backends,result.fallback?.message];
    });
    assert.deepEqual(attempts,[2,['webgpu','webgl2'],'warmup rejected']);
    const blend = Buffer.from(golden('lit-pose'));
    [1,0,0,0, 0,1,0,0, 0,0,1,0].forEach((x,i) => blend.writeFloatLE(x,16+20+48+i*4));
    const {results,errors} = await page.evaluate(render,[
      {bytes:golden('lit')},{},{bytes:golden('lit-pose')},{},{bytes:golden('lit-pose')},{mode:'multi'},
      {mode:'plain'},{mode:'pbr'},{bytes:[...blend]},{bytes:golden('lit-pose')},
      {bytes:golden('lit-parent')},{bytes:golden('retire')},
      {bytes:golden('setup'),reset:true},{bytes:golden('share')},{bytes:golden('single')},{bytes:golden('unshare')},
    ]);
    console.log('Chrome',browser.version());
    assert.deepEqual(errors,[]);
    const [rest,idle,pose,repeat,equal,multi,plain,pbr,mixed,again,parent,retire,setup,share,single,unshare] = results;
    const pixel = ({pixels},i,expected) => pixels[i].forEach((v,k) =>
      assert.ok(Math.abs(v-expected[k]) <= 2, 'pixel '+i+' got '+pixels[i]+' expected '+expected));
    // Lambert, white irradiance 1, light (-5,0,12)/13. The posed
    // normal is (.8,0,.6), the equal blend with identity is (1,0,2)/sqrt(5).
    const red = dot => [255*(1.055*(dot/Math.PI)**(1/2.4)-.055),0,0];
    const lit = Array(3).fill(red(12/13)[0]), black = [0,0,0];
    pixel(rest,0,red(12/13));
    pixel(rest,2,black);
    pixel(rest,4,lit);
    pixel(pose,0,lit);
    pixel(pose,2,lit);
    pixel(pose,3,red(3.2/13));
    pixel(pose,4,black);
    pixel(multi,3,red(3.2/13));
    pixel(multi,4,black);
    assert.deepEqual(equal.pixels,pose.pixels);
    pixel(plain,3,red(3.2/13));
    pixel(plain,4,lit);
    assert.ok(pbr.pixels[3][0] > 50 && pbr.pixels[3][1] < 10);
    pixel(pbr,4,black);
    pixel(mixed,1,red(19/(13*Math.sqrt(5))));
    pixel(mixed,3,black);
    pixel(parent,0,red(3.2/13));
    pixel(parent,3,lit);
    pixel(retire,0,lit);
    assert.deepEqual(again.pixels,pose.pixels);
    assert.deepEqual(repeat.pixels,pose.pixels);
    assert.deepEqual(idle.pixels,rest.pixels);
    assert.deepEqual(results.slice(0,12).map(r => r.passes),[1,0,1,0,1,1,0,1,1,1,1,0]);
    for (const r of [idle,repeat,multi,plain,pbr,parent,retire,unshare]) assert.deepEqual(r.writes,[]);
    for (const r of [pose,equal,mixed,again,single]) {
      assert.deepEqual(r.writes,[3072]);
      assert.deepEqual(r.destroyed,[3072]);
    }
    const sorted = a => [...a].sort((a,b) => a-b);
    assert.deepEqual(sorted(rest.writes),[12,24,24,48,96,144,3072]);
    assert.deepEqual(sorted(retire.destroyed),[12,24,48,96,144,3072]);
    assert.deepEqual(sorted(setup.writes),[12,24,48,72,3072,3072]);
    assert.deepEqual(sorted(share.writes),[24,48]);
    assert.deepEqual(sorted(unshare.destroyed),[24,48]);
  } finally {
    await browser.close();
  }
});
