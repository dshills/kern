// frame.photo in real Chrome, on WebGPU and WebGL 2. Each picture is compared
// with the CPU reference and with the other backend.
//
//   npm --prefix examples/web-graphics ci
//   node tests/web-graphics/direct-photo.browser.mjs
//
// CAPTURES names a directory for the pictures. CHROME_BIN chooses a browser.
// Without a WebGPU adapter only WebGL 2 runs, unless REQUIRE_WEBGPU is set.
// Arguments choose backends, as in: direct-photo.browser.mjs webgl2
import assert from 'node:assert/strict';
import {createRequire} from 'node:module';
import {mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {fileURLToPath, pathToFileURL} from 'node:url';
import {withBrowser} from '../../examples/web-graphics/test/launch.mjs';
import {unit} from './direct-material-reference.mjs';
import {display, shade, sky} from './direct-photo-reference.mjs';
import {floats, frame, record, words} from './protocol-fixtures.mjs';

const base = new URL('../../examples/web-graphics/',import.meta.url), {CAPTURES} = process.env;
const WIDTH = 400, HEIGHT = 240, BACKGROUND = [.13,.17,.23].map(x => Math.round(255*x));

// Runs in the page. It counts live textures, so that a leak shows.
const entry = `
import {createRenderer} from './direct/renderer.mjs';
import {directFrame} from './direct/frame.mjs';
import {SceneRegistry} from './scene-protocol.mjs';
import {paletteDraws} from './direct/palette-preflight.mjs';
import {collectLights, identity} from './direct/scene.mjs';
import {directionalShadow} from './direct/shadow.mjs';
const live = new Map(), uploads = {count:0};
function wrap(type, name, after) {
  if (!type) return;
  const original = type.prototype[name];
  type.prototype[name] = function(...args) { const out = original.apply(this,args); after(out,args,this); return out; };
}
wrap(window.WebGL2RenderingContext,'createTexture',t => live.set(t));
wrap(window.WebGL2RenderingContext,'deleteTexture',(_,[t]) => live.delete(t));
wrap(window.WebGL2RenderingContext,'texSubImage3D',() => uploads.count++);
wrap(window.GPUDevice,'createTexture',(t,_,device) => live.set(t,device));
wrap(window.GPUDevice,'destroy',(_,__,device) => live.forEach((owner,t) => { if (owner === device) live.delete(t); }));
wrap(window.GPUTexture,'destroy',(_,__,t) => live.delete(t));
wrap(window.GPUQueue,'writeTexture',(_,[to]) => { if (to.texture.depthOrArrayLayers > 1) uploads.count++; });
export const supported = async () => !!await navigator.gpu?.requestAdapter();
const bytes = text => Uint8Array.from(atob(text),c => c.charCodeAt(0));
const skies = new Map();
export function addSky(name, {id,width,height}, pixels) {
  skies.set(name,{id,width,height,pixels:new Float32Array(bytes(pixels).buffer)});
}
export async function open(mode, width, height, profile) {
  const {canvas,renderer} = await createRenderer(mode,() => Object.assign(document.createElement('canvas'),{width,height}),{profile});
  const make = (scene, options, photo) => {
    const registry = new SceneRegistry();
    registry.stage(bytes(scene)).commit();
    const frame = directFrame(registry,width,height,renderer.backend,options);
    if (photo) frame.photo = {gain:photo.gain ?? 1,environment:photo.sky ? skies.get(photo.sky) : null};
    return frame;
  };
  function read() { // In the same task, while the canvas still holds the picture.
    const copy = new OffscreenCanvas(width,height).getContext('2d');
    copy.drawImage(canvas,0,0);
    const pixels = Array.from(copy.getImageData(0,0,width,height).data,x => String.fromCharCode(x)).join('');
    return {pixels:btoa(pixels),png:canvas.toDataURL(),textures:live.size,uploads:uploads.count};
  }
  return {
    backend:renderer.backend,
    dispose() { renderer.dispose(); return live.size; },
    draw(...args) { const frame = make(...args); renderer.draw(frame); return {...read(),
      lights:{ambient:[...frame.ambient],sun:[...frame.sun],toSun:[...frame.toSun]}}; },
    async prepare(finish, ...args) {
      const ticket = await renderer.prepare(make(...args));
      if (finish === 'discard') { ticket.discard(); return live.size; }
      await ticket.submit();
      return live.size;
    },
    // A PAL1 actor over a receiver, as in palette-webgpu-render, with two
    // shadows. The first frame has ambient light and the second a white sky.
    skinned(steps) {
      const registry = new SceneRegistry({profile:'PAL1'});
      for (const step of steps) registry.stage(bytes(step)).commit();
      const objects = new Map(registry.objects);
      objects.set(5,{...objects.get(5),direction:[5/13,0,-12/13]});
      const draws = paletteDraws(objects).map(d => ({...d,instances:1,albedo:[1,.4,.2],metalness:.5,roughness:.4}));
      const skins = draws.length, node = objects.get(7);
      draws.push({node,geometry:objects.get(6),instances:1,world:identity,worldNormal:[1,0,0,0,1,0,0,0,1],albedo:[1,1,1],metalness:0,roughness:.5});
      const shadow = directionalShadow(objects,draws,{size:512,casters:[12],softness:.1},() => [[2,0,-1],[7,5,3]]);
      const frame = {draws,...collectLights(objects),background:[0,0,0],eye:[2,0,5],shading:'pbr',
        shadow:[shadow,{...shadow,softness:0}],viewProjection:[.25,0,0,0, 0,.5,0,0, 0,0,-.1,0, -.5,0,.3,1]};
      const draw = (ambient, environment) => { renderer.draw({...frame,ambient,photo:{gain:1,environment}}); return read().pixels; };
      return {skins,pixels:[draw([1,1,1],null),draw([0,0,0],skies.get('white')),draw([0,0,0],null)]};
    },
    async rejects(...args) {
      try { (await renderer.prepare(make(...args))).discard(); return ''; } catch (error) { return error.message; }
    },
  };
}`;

// A smooth ball. Interpolated normals stay within .0006 of the true sphere.
function ball(id, op = 13, rows = 48, columns = 96) {
  const vertices = [], indices = [];
  for (let i = 0; i <= rows; i++) for (let j = 0; j <= columns; j++) {
    const a = Math.PI*i/rows, b = 2*Math.PI*j/columns, p = [Math.sin(a)*Math.cos(b),Math.cos(a),-Math.sin(a)*Math.sin(b)];
    vertices.push(...p,...p,...op === 2 ? [] : [.5,0]);
    const k = i*(columns+1)+j;
    if (i < rows && j < columns) {
      if (i > 0) indices.push(k,k+columns+1,k+1);
      if (i < rows-1) indices.push(k+1,k+columns+1,k+columns+2);
    }
  }
  return record(op,id,words((rows+1)*(columns+1),indices.length),floats(...vertices),words(...indices));
}
const eye = [.6,1.2,7], target = [0,0,0], fov = .75, RADIUS = .68;
const camera = record(9,90,floats(...eye,...target,fov,.1,100));
// At the mirror end, on a filter layer, halfway between two, and on two more.
// LIMITS are codes of 255. A mix of two lobes is not quite the lobe between
// them, which shows along the edge of a hot spot.
const ROUGHNESS = [.05,.2,.35,.6,1], LIMITS = [3,4.5,7,3,3], METALNESS = [0,1];
const balls = METALNESS.flatMap((metalness,y) => ROUGHNESS.map((roughness,x) => ({metalness,roughness,
  albedo:y ? [1,.72,.3] : [.5,.55,.7],center:[1.5*(x-2),.8-1.6*y,0]})));
const materials = balls.flatMap(({albedo,roughness,metalness,center},i) => [
  record(3,200+i,floats(...albedo,roughness,metalness)),record(4,100+i,words(0,10,200+i)),
  record(6,100+i,floats(...center,0,0,0,1,RADIUS,RADIUS,RADIUS))]);
const fill = record(7,50,floats(.5,.7,1,.4));
const suns = [record(8,51,floats(1,.92,.8,2.4,...unit([-.6,-.7,-.8]))),record(8,52,floats(.3,.5,1,2.4,...unit([-1,-.04,-.06])))];
const scenes = {sky:frame(ball(10),...materials,camera),lit:frame(ball(10),...materials,fill,...suns,camera),
  coarse:frame(ball(10,2),...materials,camera)};

const dot = (a,b) => a[0]*b[0]+a[1]*b[1]+a[2]*b[2], sub = (a,b) => a.map((x,i) => x-b[i]);
const cross = (a,b) => [a[1]*b[2]-a[2]*b[1],a[2]*b[0]-a[0]*b[2],a[0]*b[1]-a[1]*b[0]];
// Pixels well inside a ball, a few hundred over all of them.
const probes = (() => {
  const back = unit(sub(eye,target)), right = unit(cross([0,1,0],back)), up = cross(back,right), t = Math.tan(fov/2), out = [];
  for (let y = 2; y < HEIGHT; y += 6) for (let x = 2; x < WIDTH; x += 6) {
    const sx = (2*(x+.5)/WIDTH-1)*t*WIDTH/HEIGHT, sy = (1-2*(y+.5)/HEIGHT)*t;
    const ray = unit([0,1,2].map(i => sx*right[i]+sy*up[i]-back[i]));
    for (const [i,{center}] of balls.entries()) {
      const from = sub(eye,center), b = dot(ray,from), d = b*b-dot(from,from)+RADIUS**2;
      if (d <= 0) continue;
      const n = unit(from.map((v,k) => v+ray[k]*(-b-Math.sqrt(d)))), v = ray.map(x => -x);
      if (dot(n,v) > .25) out.push({at:y*WIDTH+x,ball:i,n,v});
    }
  }
  return out;
})();

const PAL1 = ['lit','lit-pose'].map(name => readFileSync(new URL('../../specs/skeletal-animation/palette/golden/'+name+'.bin',import.meta.url)).toString('base64'));

const decode = result => Buffer.from(result.pixels,'base64');
// Names end with the backend.
function compare(name, pixels, expected, limit, mean = 1) {
  const errors = probes.map(({at},i) => Math.max(...[0,1,2].map(k => Math.abs(pixels[4*at+k]-expected(i,at,k)))));
  const byBall = ROUGHNESS.map((_,x) => Math.max(...errors.filter((_,i) => probes[i].ball%ROUGHNESS.length === x)));
  const average = errors.reduce((a,b) => a+b)/errors.length;
  console.log('  '+name+': mean '+average.toFixed(2)+', worst by roughness '+byBall.map(x => x.toFixed(1)).join(' ')+' of 255');
  assert.ok(byBall.every((x,i) => x <= (limit[i] ?? limit)) && average <= mean,name+' differs');
}

const skies = {first:sky(1),second:{...sky(1),pixels:sky(1).pixels.map((x,i) => i%3 ? .5*x : 2*x)},large:sky(2,128),tiny:sky(3,1),
  white:{...sky(4),pixels:sky(4).pixels.map(() => 1)}};
const references = new Map();
function reference(name, lights, environment, {gain = 1, openness = 1} = {}) {
  if (!references.has(name)) references.set(name,probes.map(({ball,n,v}) =>
    display(shade(balls[ball],n,v,{...lights,openness},environment),gain)));
  const colors = references.get(name);
  return (i, _, k) => colors[i][k];
}

async function checkMode(page, mode, drawn) {
  const host = await page.evaluateHandle(([m,w,h]) => fixture.open(m,w,h),[mode,WIDTH,HEIGHT]);
  assert.equal(await host.evaluate(h => h.backend),mode);
  const args = (scene, photo, options) => [scenes[scene].toString('base64'),{shading:'pbr',...options},photo];
  const draw = async (name, scene, photo, options) => {
    const result = await host.evaluate((h,a) => h.draw(...a),args(scene,photo,options));
    if (CAPTURES) writeFileSync(join(CAPTURES,name+'-'+mode+'.png'),Buffer.from(result.png.split(',')[1],'base64'));
    return drawn[name+mode] = {...result,pixels:decode(result)};
  };
  const same = (name, ...rest) => compare(name+' '+mode,...rest);
  const against = (name, result, environment, options, limit = LIMITS) =>
    same(name+' and the CPU',result.pixels,reference(name,result.lights,environment,options),limit);

  const plain = await draw('plain','lit');
  const corner = [0,WIDTH-1,(HEIGHT-1)*WIDTH,HEIGHT*WIDTH-1];
  against('output',await draw('output','lit',{gain:1.1}),null,{gain:1.1});
  const first = await draw('sky','sky',{sky:'first'});
  against('sky',first,skies.first);
  for (const at of corner) assert.deepEqual([...first.pixels.subarray(4*at,4*at+4)],[...BACKGROUND,255],'The background changed');
  // An unchanged object uploads nothing. A new one replaces the textures.
  const again = await draw('again','sky',{sky:'first'});
  assert.ok(again.pixels.equals(first.pixels) && again.uploads === first.uploads && again.textures === first.textures);
  const second = await draw('second','sky',{sky:'second'});
  against('second',second,skies.second);
  assert.deepEqual([second.uploads,second.textures],[first.uploads+1,first.textures]);
  against('lit',await draw('lit','lit',{sky:'first',gain:.9}),skies.first,{gain:.9});
  against('large',await draw('large','sky',{sky:'large'}),skies.large);
  against('tiny',await draw('tiny','sky',{sky:'tiny'}),skies.tiny);

  // Uniform radiance 1 must match ambient light of irradiance pi.
  const white = await draw('white','sky',{sky:'white'});
  same('white and ambient',white.pixels,reference('white',{ambient:[1,1,1],sun:Array(12).fill(0),toSun:Array(12).fill(0)}),1.5);
  const dimmed = await draw('openness','lit',{sky:'first'},{openness:true});
  against('openness',dimmed,skies.first,{openness:.5});
  const coarse = await draw('coarse','coarse',{sky:'first'},{openness:true});
  same('no texture coordinates',coarse.pixels,(_,at,k) => first.pixels[4*at+k],1);

  // Shadows take light from suns only, and the sky goes with one map or more.
  const lit = drawn['lit'+mode].pixels, away = {bounds:{center:[0,500,0],radius:1}};
  const empty = await draw('empty shadow','lit',{sky:'first',gain:.9},{shadow:away});
  same('empty shadow',empty.pixels,(_,at,k) => lit[4*at+k],1);
  const shadow = [{light:51,size:512,softness:.1},{light:52,size:512}];
  for (const [name,cast] of [['shadow',shadow[1]],['two shadows',shadow]]) {
    const {pixels} = await draw(name,'lit',{sky:'first',gain:.9},{shadow:cast});
    const darker = probes.filter(({at}) => [0,1,2].some(k => pixels[4*at+k] < lit[4*at+k]-8)).length;
    const brighter = probes.filter(({at}) => [0,1,2].some(k => pixels[4*at+k] > lit[4*at+k]+2)).length;
    console.log('  '+name+' '+mode+': '+darker+' probes darker, '+brighter+' brighter');
    assert.ok(darker > 10 && brighter === 0);
  }

  // Removal frees the textures and leaves no trace in the old shading.
  const removed = await draw('removed','lit');
  assert.ok(removed.pixels.equals(plain.pixels),'Photo leaked into an ordinary frame');
  assert.equal(removed.textures,plain.textures);

  // Transactions: a discarded sky is freed, and a submitted one replaces.
  const before = await host.evaluate((h,a) => h.draw(...a).textures,args('sky',{sky:'first'}));
  const settled = await host.evaluate((h,a) => h.prepare('submit',...a),args('sky',{sky:'first'}));
  for (const sky of ['second','first']) {
    assert.equal(await host.evaluate((h,a) => h.prepare('discard',...a),args('sky',{sky})),settled);
  }
  assert.equal(await host.evaluate((h,a) => h.prepare('submit',...a),args('sky',{sky:'second'})),settled);
  const after = await draw('after','sky',{sky:'second'});
  assert.ok(after.pixels.equals(second.pixels),'The submitted sky was not kept');
  assert.equal(after.textures,before);
  for (const [photo,options,message] of [[{gain:-1},{},/Invalid photo gain/],[{},{shading:'diffuse'},/needs shading/],
    [{},{toneMapping:'neutral'},/its own tone mapping/],[{sky:'broken'},{},/Environment 9 has invalid radiance/]]) {
    assert.match(await host.evaluate((h,a) => h.rejects(...a),args('sky',photo,options)),message);
  }
  const survived = await draw('survived','sky',{sky:'second'});
  assert.ok(survived.pixels.equals(second.pixels),'A rejected frame changed the picture');
  assert.equal(await host.evaluate(h => h.dispose()),0,'Textures outlived the renderer');

  const posed = await page.evaluateHandle(([m,w,h]) => fixture.open(m,w,h,'PAL1'),[mode,WIDTH,HEIGHT]);
  const {skins,pixels} = await posed.evaluate((h,steps) => h.skinned(steps),PAL1);
  const [filled,skied,dark] = pixels.map(p => Buffer.from(p,'base64'));
  const error = filled.reduce((most,x,i) => Math.max(most,Math.abs(x-skied[i])),0), moved = filled.filter((x,i) => x > dark[i]+20).length;
  console.log('  PAL1 '+mode+': '+skins+' skinned draws, white sky within '+error+' of ambient, '+moved+' channels lit by it');
  assert.ok(skins && error <= 1 && moved > 10000);
  assert.equal(await posed.evaluate(h => h.dispose()),0);
}

await withBrowser(async browser => {
  const {build} = createRequire(new URL('package.json',base))('esbuild');
  const bundle = await build({stdin:{contents:entry,resolveDir:fileURLToPath(base)},
    bundle:true,write:false,metafile:true,target:'es2022',format:'iife',globalName:'fixture'});
  assert.ok(!Object.keys(bundle.metafile.inputs).some(path => path.includes('node_modules')));
  const dir = mkdtempSync(join(tmpdir(),'kern-direct-photo-')), errors = [];
  if (CAPTURES) mkdirSync(CAPTURES,{recursive:true});
  try {
    writeFileSync(join(dir,'index.html'),'<!doctype html><meta charset="utf-8"><title>Direct photo</title>');
    const broken = sky(9);
    broken.pixels[7] = -1;
    async function open() {
      const page = await browser.newPage({offline:true});
      page.on('pageerror',e => errors.push(e.message));
      page.on('console',m => { if (['error','warning'].includes(m.type())) errors.push(m.text()); });
      await page.goto(pathToFileURL(join(dir,'index.html')).href);
      await page.addScriptTag({content:bundle.outputFiles[0].text});
      for (const [name,{pixels,...rest}] of Object.entries({...skies,broken})) {
        await page.evaluate(([n,r,p]) => fixture.addSky(n,r,p),[name,rest,Buffer.from(pixels.buffer).toString('base64')]);
      }
      return page;
    }
    const first = await open(), available = await first.evaluate(() => fixture.supported());
    if (process.env.REQUIRE_WEBGPU) assert.ok(available,'This browser has no WebGPU adapter');
    if (!available) console.log('No WebGPU adapter. Only WebGL 2 is checked.');
    const wanted = process.argv.slice(2), drawn = {};
    const modes = ['webgl2','webgpu'].filter(m => (available || m === 'webgl2') && (!wanted.length || wanted.includes(m)));
    assert.ok(modes.length);
    // Each backend has a page, and they share the CPU references.
    console.log('Chrome '+browser.version()+' '+modes.join(', '));
    await Promise.all(modes.map(async (mode,i) => checkMode(i ? await open() : first,mode,drawn)));
    if (modes.length === 2) for (const name of ['output','sky','second','lit','large','tiny','white','openness','two shadows']) {
      const gl = drawn[name+'webgl2'].pixels;
      compare(name+' on WebGPU and WebGL 2',drawn[name+'webgpu'].pixels,(_,at,k) => gl[4*at+k],name === 'two shadows' ? 3 : 2);
    }
    assert.deepEqual(errors,[]);
  } finally {
    rmSync(dir,{recursive:true,force:true});
  }
});
