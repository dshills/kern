// Checks the gallery with baked ambient openness against the original, then
// draws both in offline desktop Chrome. From the repository root:
//
//   node examples/web-graphics/porcelain/openness/test.mjs
//
// It needs a direct renderer with the openness option. Set KERN to the
// absolute path of a compiler to skip building one. Captures of hollows,
// contacts and glides go to dist/web-graphics/porcelain/openness/captures.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdirSync, readFileSync, writeFileSync} from 'node:fs';
import {join, resolve} from 'node:path';
import {pathToFileURL} from 'node:url';
import {build} from 'esbuild';
import {openScene} from '../../scene-session.mjs';
import {directFrame} from '../../direct/frame.mjs';
import {withBrowser} from '../../test/launch.mjs';
import {variant} from './variant.mjs';

const root = resolve(import.meta.dirname,'../../../..'), work = join(root,'dist/web-graphics/porcelain/openness');
const kern = process.env.KERN || join(root,'dist/kern-porcelain');
if (!process.env.KERN) execFileSync('go',['build','-o',kern,'./cmd/kern'],{cwd:root,stdio:'inherit'});
const {wasm, meshes, baked, first} = variant(kern,work), original = readFileSync(join(work,'gallery.wasm'));
const size = {width:1440,height:900};

// The same clay in the same places, with the baked bytes in the first texture
// coordinate. A plinth stands where it stood, and its contact turns with it.
{
  const [a,b] = [original,wasm].map(openScene);
  const step = frame => [a,b].map(s => { const r = s.step({...size,...frame}); r.commit(); return r; });
  const [,setup] = step(), at = (s, id) => s.registry.objects.get(id);
  assert.ok(setup.bytes < .9*16777216,'the setup frame is close to the protocol limit');
  assert.ok(directFrame(b.registry,size.width,size.height,'webgl2',{openness:true}).openness,'this direct renderer has no openness option');
  meshes.forEach(({id,rows},m) => {
    const old = at(a,at(a,id).geometry), now = at(b,at(b,id).geometry), vessel = id >= 300;
    assert.equal(now.stride,8);
    assert.deepEqual(now.indices,old.indices);
    for (let v = 0; v < rows.length/11; v++) {
      for (let r = 0; r < 3; r++) {
        assert.equal(now.vertices[8*v+r],old.vertices[6*v+r],'the bake belongs to other vertices');
        if (vessel) assert.equal(now.vertices[8*v+3+r],rows[11*v+6+r],'a vessel has its true normals');
      }
      assert.ok(Math.abs(now.vertices[8*v+6]-(1-baked[first[m]+v]/255)) < 1e-6);
    }
  });
  const floor = () => at(b,10).vertices, kept = meshes.map(({id}) => at(b,at(b,id).geometry).vertices);
  const before = floor().slice();
  step({delta:1/60,pick:{id:310,instance:0xffffffff}});
  let frames = 0;
  for (let k = 0; k < 60; k++) {
    const [x,y] = step({delta:1/60}).map(r => r.records.map(c => c.id));
    assert.deepEqual(y,x,'a glide sends the same records as before');
    if (y.includes(10)) frames++;
  }
  assert.ok(frames > 50);
  meshes.forEach(({id},m) => assert.equal(at(b,at(b,id).geometry).vertices,kept[m],'no exhibit is sent again'));
  for (let i = 0; i < 4; i++) {
    assert.deepEqual(at(b,100+i).transform.translation,at(a,100+i).transform.translation);
    const [,down] = at(b,120+i).transform.translation, [,up] = at(b,130+i).transform.translation;
    assert.equal(up+down,0,'a plinth stands on the floor');
    assert.equal(at(b,120+i).parent,130+i);
  }
  // The floor is darkest beside a plinth, and that follows the stands.
  const nearest = v => {
    let least = Infinity, open = 0;
    for (let i = 0; i < v.length; i += 8) for (let e = 0; e < 4; e++) {
      const [x,,z] = at(b,100+e).transform.translation, away = Math.abs(Math.hypot(v[i]-x,v[i+2]-z)-.62);
      if (away < least) { least = away; open = v[i+6]; }
    }
    return open;
  };
  assert.ok(nearest(floor()) < .6 && Math.max(...floor().filter((_,i) => i%8 === 6)) === 1);
  assert.notDeepEqual(floor(),before);
  a.dispose(); b.dispose();
}
console.log(`The module is ${wasm.length} bytes, and ${original.length} without openness`);

const source = `
import {openScene} from '../../scene-session.mjs';
import {directFrame} from '../../direct/frame.mjs';
import {createRenderer} from '../../direct/renderer.mjs';
const size = ${JSON.stringify(size)}, sessions = {};
let canvas, renderer;
const pixels = () => {
  const c = new OffscreenCanvas(size.width,size.height).getContext('2d');
  c.drawImage(canvas,0,0);
  return c;
};
globalThis.begin = async (mode, modules) => {
  ({canvas, renderer} = await createRenderer(mode));
  Object.assign(canvas,size);
  const times = {};
  for (const [name,data] of Object.entries(modules)) {
    const bytes = Uint8Array.from(atob(data),c => c.charCodeAt(0)), before = performance.now();
    sessions[name] = openScene(bytes);
    sessions[name].step(size).commit();
    times[name] = Math.round(performance.now()-before);
  }
  return {backend:renderer.backend,times};
};
globalThis.step = (count, pick) => {
  for (const s of Object.values(sessions)) for (let i = 0; i < count; i++) {
    const {eye, target} = s.registry.camera;
    s.step({...size,eye,target,delta:1/60,pick:i ? undefined : pick}).commit();
  }
};
// Places in a view are relative to the top of an exhibit's plinth.
globalThis.shot = async (name, view, multi = false) => {
  const {objects, environment, camera} = sessions[name].registry, moved = {...camera};
  if (view) {
    const [x,,z] = objects.get(100+view.exhibit).transform.translation, [,y] = objects.get(130+view.exhibit).transform.translation;
    for (const k of ['eye','target']) moved[k] = view[k].map((v,r) => v+[x,y,z][r]);
    Object.assign(moved,{fov:.42,near:.05});
  }
  const lamp = {softness:.18,bounds:{center:[0,1,0],radius:13}};
  const shadow = multi ? [3,4,5,6].map(light => ({...lamp,light,size:1024})) : lamp;
  const frame = directFrame({objects,environment,camera:moved},size.width,size.height,renderer.backend,
    {shading:'pbr',toneMapping:'neutral',shadow,openness:name === 'openness'});
  renderer.draw({...frame,background:[39/255,49/255,66/255]});
  const c = pixels(), blob = await c.canvas.convertToBlob(), reader = new FileReader();
  await new Promise(done => { reader.onload = done; reader.readAsDataURL(blob); });
  return reader.result.split(',')[1];
};
globalThis.apart = async pair => {
  const [a,b] = await Promise.all(pair.map(async data => {
    const image = await createImageBitmap(await (await fetch('data:image/png;base64,'+data)).blob());
    const c = new OffscreenCanvas(image.width,image.height).getContext('2d');
    c.drawImage(image,0,0);
    return c.getImageData(0,0,image.width,image.height).data;
  }));
  return a.reduce((sum,x,i) => sum+Math.abs(x-b[i]),0)/(a.length*.75);
};`;
const bundle = await build({stdin:{contents:source,resolveDir:import.meta.dirname},bundle:true,write:false,format:'iife',target:'es2022',define:{TESTING:'false'}});
const page = join(work,'compare.html'), out = join(work,'captures');
mkdirSync(out,{recursive:true});
writeFileSync(page,`<!doctype html><meta charset="utf-8"><script>${bundle.outputFiles[0].text.replaceAll('</script','<\\/script')}</script>`);

const down = (exhibit, mouth) => ({exhibit,eye:[.9,mouth+3,1.6],target:[0,mouth,0]});
const foot = exhibit => ({exhibit,eye:[1.3,1.1,3.6],target:[0,.1,0]});
const still = {rest:undefined,'hollow-meridian':down(0,2.3),'hollow-oculus':down(1,1.9),'hollow-corolla':down(2,1.4),'hollow-sway':down(3,2.6),
  'contact-oculus':foot(1),'contact-sway':foot(3),'contact-floor':{exhibit:0,eye:[1.6,.55,4],target:[0,-.95,0]}};
const moving = {glide:undefined,'glide-contact':foot(1)};
await withBrowser(async browser => {
  const taken = {};
  for (const mode of ['webgpu','webgl2']) {
    const tab = await browser.newPage({offline:true}), errors = [];
    tab.on('pageerror',e => errors.push(e.message));
    tab.on('console',m => { if (m.type() === 'error') errors.push(m.text()); });
    await tab.goto(pathToFileURL(page).href);
    const begun = await tab.evaluate(([mode,modules]) => begin(mode,modules),
      [mode,{original:original.toString('base64'),openness:wasm.toString('base64')}]);
    assert.equal(begun.backend,mode);
    console.log(`${mode}: setup ${begun.times.openness} ms, and ${begun.times.original} ms for the original`);
    const take = async views => {
      for (const [view,camera] of Object.entries(views)) {
        const pair = [];
        for (const name of ['original','openness']) {
          const data = await tab.evaluate(([name,camera]) => shot(name,camera),[name,camera]);
          pair.push(data);
          writeFileSync(join(out,`${view}-${mode}-${name}.png`),Buffer.from(data,'base64'));
        }
        const changed = await tab.evaluate(pair => apart(pair),pair);
        assert.ok(changed > .5,`${view} looks the same with openness`);
        if (taken[view]) {
          const backends = await tab.evaluate(pair => apart(pair),[taken[view],pair[1]]);
          assert.ok(backends < .5,`The backends differ by ${backends} in ${view}`);
        }
        taken[view] ??= pair[1];
      }
    };
    await take(still);
    // Exercise all four light varyings alongside vertex openness.
    const multi = await tab.evaluate(() => shot('openness',undefined,true));
    const difference = other => tab.evaluate(pair => apart(pair),[other,multi]);
    const single = await tab.evaluate(() => shot('openness'));
    assert.ok(await difference(single) > .1,'Extra shadow maps had no visible effect');
    if (taken.multi) assert.ok(await difference(taken.multi) < .5,'Multi-light backends disagree');
    taken.multi = multi;
    await tab.evaluate(() => step(45,{id:312,instance:0xffffffff}));
    await take(moving);
    assert.deepEqual(errors,[]);
    await tab.close();
  }
},[]);
console.log('Captures: '+out);
