// The direct WebGPU backend in real Chrome, offline and without a server. Wire
// frames go through the scene registry, and each picture is compared with a CPU
// ray caster that shares no code with the shader. Skips only without WebGPU.
//
//   npm --prefix examples/web-graphics ci
//   node --test tests/web-graphics/direct-webgpu.test.mjs
//
// CAPTURES names a directory for the pictures. CHROME_BIN chooses a browser.
import {before, after, describe, test} from 'node:test';
import assert from 'node:assert/strict';
import {createRequire} from 'node:module';
import {mkdtempSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {fileURLToPath, pathToFileURL} from 'node:url';
import {openChrome} from '../../examples/web-graphics/test/launch.mjs';
import {frame, record, words, floats} from './protocol-fixtures.mjs';

const base = new URL('../../examples/web-graphics/',import.meta.url);
let browser, dir, url, available;

// Runs in the page, beside the bundled modules.
const entry = `
import {createRenderer} from './direct/webgpu.mjs';
import {SceneRegistry} from './scene-protocol.mjs';
import {collectDraws, collectLights} from './orbital/diagnostic/scene.mjs';

// Count at the browser's prototypes, so the renderer cannot misreport.
const calls = {made:0,written:[],draws:0,live:new Set()};
let device;
function watch(prototype, name, note) {
  const original = prototype[name];
  prototype[name] = function(...args) {
    const result = original.apply(this,args);
    return note.call(this,result,...args) ?? result;
  };
}
if (window.GPUDevice) {
  watch(GPUAdapter.prototype,'requestDevice',made => made.then(d => device = d));
  watch(GPUDevice.prototype,'createBuffer',b => { calls.made++; calls.live.add(b); });
  watch(GPUDevice.prototype,'createTexture',t => { calls.live.add(t); });
  watch(GPUBuffer.prototype,'destroy',function() { calls.live.delete(this); });
  watch(GPUTexture.prototype,'destroy',function() { calls.live.delete(this); });
  watch(GPUDevice.prototype,'destroy',() => { calls.live.clear(); });
  watch(GPUQueue.prototype,'writeBuffer',(_,buffer,offset,data) => {
    if (!(buffer.usage & GPUBufferUsage.UNIFORM)) calls.written.push(data.byteLength);
  });
  watch(GPURenderPassEncoder.prototype,'drawIndexed',() => { calls.draws++; });
}

export const supported = async () => !!await navigator.gpu?.requestAdapter();
export function open(width, height) {
  const canvas = Object.assign(document.createElement('canvas'),{width,height});
  document.body.replaceChildren(canvas);
  let registry = new SceneRegistry(), renderer;
  const scene = (view, background) => ({...collectDraws(registry.objects),...collectLights(registry.objects),
    viewProjection:new Float32Array(view.matrix),eye:view.eye,background});
  return {
    canvas, calls, get device() { return device; }, get renderer() { return renderer; },
    async create() { renderer = await createRenderer(canvas); return renderer.backend; },
    commit(bytes) { registry.stage(new Uint8Array(bytes)).commit(); },
    scene,
    draw(view, background) {
      const made = calls.made, drawn = calls.draws, input = scene(view,background);
      calls.written = [];
      renderer.draw(input);
      // Read in the same task, while the canvas still holds the picture.
      const copy = new OffscreenCanvas(canvas.width,canvas.height).getContext('2d');
      copy.drawImage(canvas,0,0);
      // One string crosses to Node much faster than an array of numbers.
      const pixels = Array.from(copy.getImageData(0,0,canvas.width,canvas.height).data,x => String.fromCharCode(x)).join('');
      return {pixels:btoa(pixels),
        png:canvas.toDataURL(), made:calls.made-made, written:calls.written, draws:calls.draws-drawn, live:calls.live.size,
        input:{...input,sun:[...input.sun],toSun:[...input.toSun],draws:input.draws.map(d => ({world:[...d.world],albedo:d.albedo,
          stride:d.geometry.stride,vertices:[...d.geometry.vertices],indices:[...d.geometry.indices],
          matrices:d.node.matrices && [...d.node.matrices]}))}};
    },
  };
}`;

before(async () => {
  const {build} = createRequire(new URL('package.json',base))('esbuild');
  const bundle = await build({stdin:{contents:entry,resolveDir:fileURLToPath(base)},
    bundle:true,write:false,metafile:true,target:'es2022',format:'iife',globalName:'fixture'});
  assert.deepEqual(Object.keys(bundle.metafile.inputs).filter(path => path.includes('node_modules')),[]);
  dir = mkdtempSync(join(tmpdir(),'kern-direct-webgpu-'));
  const path = join(dir,'direct.html');
  writeFileSync(path,'<!doctype html><meta charset="utf-8"><body><script>'+bundle.outputFiles[0].text+'</script>');
  url = pathToFileURL(path).href;
  browser = await openChrome();
  const page = await browser.newPage({offline:true});
  await page.goto(url);
  available = await page.evaluate(() => fixture.supported());
  await page.close();
  console.log('Chrome',browser.version(),available ? '' : 'has no WebGPU adapter');
});
after(async () => {
  await browser?.close();
  if (dir) rmSync(dir,{recursive:true,force:true});
});

function check(name, body) {
  test(name,async t => {
    if (!available) return t.skip('This browser has no WebGPU adapter');
    const page = await browser.newPage({offline:true}), errors = [];
    page.on('pageerror',e => errors.push(e.message));
    page.on('console',m => { if (['error','warning'].includes(m.type())) errors.push(m.text()); });
    await page.goto(url);
    try { await body(page,errors); } finally { await page.close(); }
  });
}

// --- Scene content ---
const unit = v => v.map(x => x/Math.hypot(...v));
const sub = (a,b) => a.map((x,i) => x-b[i]);
const dot = (a,b) => a[0]*b[0]+a[1]*b[1]+a[2]*b[2];
const cross = (a,b) => [a[1]*b[2]-a[2]*b[1],a[2]*b[0]-a[0]*b[2],a[0]*b[1]-a[1]*b[0]];
const turn = (axis, angle) => [...unit(axis).map(x => x*Math.sin(angle/2)),Math.cos(angle/2)];

// Flat faces, or smooth normals that point away from the center.
function solid(id, op, faces, smooth) {
  const vertices = [], indices = [];
  for (const face of faces) {
    const normal = unit(cross(sub(face[1],face[0]),sub(face[2],face[0]))), first = vertices.length;
    for (const p of face) vertices.push([...p,...smooth ? unit(p) : normal,
      ...op === 2 ? [] : [.5,.5],...op === 14 ? [...unit(sub(face[1],face[0])),1] : []]);
    for (let i = 2; i < face.length; i++) indices.push(first,first+i-1,first+i);
  }
  return record(op,id,words(vertices.length,indices.length),floats(...vertices.flat()),words(...indices));
}
const cube = s => [[0,1,2],[1,2,0],[2,0,1]].flatMap(([a,b,c]) => [1,-1].map(side => {
  const face = [[-1,-1],[1,-1],[1,1],[-1,1]].map(([x,y]) => { const p = []; p[a] = side*s; p[b] = x*s; p[c] = y*s; return p; });
  return side > 0 ? face : face.reverse();
}));
const gem = [1,-1].flatMap(x => [1,-1].flatMap(y => [1,-1].map(z => {
  const face = [[x,0,0],[0,y,0],[0,0,z]];
  return x*y*z > 0 ? face : face.reverse();
})));
const node = (op, id, ...parts) => record(op,id,...parts);
const group = (id, parent) => node(1,id,words(parent));
const mesh = (id, parent, geometry, material) => node(4,id,words(parent,geometry,material));
const material = (id, ...rgb) => node(3,id,floats(...rgb,.4,.2));
const transform = (id, move, rotation, scale) => node(6,id,floats(...move,...rotation,...scale));
const remove = id => record(11,id);
const camera = record(9,90,floats(0,0,5, 0,0,0, 1,.1,100));
function instance(move, [x,y,z,w], [a,b,c]) {
  return [a*(1-2*(y*y+z*z)),a*2*(x*y+z*w),a*2*(x*z-y*w),0, b*2*(x*y-z*w),b*(1-2*(x*x+z*z)),b*2*(y*z+x*w),0,
    c*2*(x*z+y*w),c*2*(y*z-x*w),c*(1-2*(x*x+y*y)),0, ...move,1];
}
const batch = phase => [0,1,2,3].flatMap(i => instance([-2.4+1.6*i,-1.7+.1*phase,.3*i],turn([1,i,.5],.6*i+phase),[.25+.1*i,.7,.15]));

const setup = frame(
  group(1,0),group(2,1),
  solid(10,2,gem,true),solid(11,13,cube(.6)),solid(12,14,cube(.5)),
  material(20,.8,.25,.1),material(21,.002,.003,.02),material(22,1,1,.9),
  // One open panel. It faces away from the camera, so nothing of it may show.
  solid(13,2,cube(.5).slice(5)),mesh(35,0,13,22),transform(35,[1.7,-1,1],[0,0,0,1],[1,1,1]),
  // Nonuniform scales above rotations shear the cube, so its normals need the
  // full inverse transpose.
  transform(1,[0,.5,0],turn([0,0,1],.5),[1.6,.7,1]),transform(2,[.2,0,-.3],turn([1,1,0],.9),[1,.6,1.4]),
  mesh(30,2,11,20),mesh(31,0,10,22),mesh(32,1,10,21),
  transform(31,[-1.5,.9,.4],turn([0,1,0],.4),[.9,.4,.9]),transform(32,[1.5,0,0],turn([1,0,0],.3),[.7,1.2,.7]),
  node(5,33,words(0,12,20,4),floats(...batch(0))),
  // Squares of these instance scales underflow in f32.
  group(3,0),transform(3,[0,0,0],[0,0,0,1],[1e25,1e25,1e25]),
  node(5,34,words(3,11,22,1),floats(...instance([0,1.9e-25,0],turn([1,1,0],.7),[9e-26,3e-26,6e-26]))),
  node(7,40,floats(.5,.7,1,.6)),
  node(8,41,floats(1,.9,.8,2.2,...unit([-.5,-.7,-.8]))),node(8,42,floats(.2,.4,1,1.5,...unit([1,.1,-.3]))),
  camera);

// --- Reference picture ---
function look(eye, target, fov, aspect, near = .1, far = 100) {
  const back = unit(sub(eye,target)), right = unit(cross([0,1,0],back)), up = cross(back,right), f = 1/Math.tan(fov/2);
  const d = far/(near-far), row = (v, s) => [...v.map(x => x*s),-dot(v,eye)*s];
  const rows = [row(right,f/aspect),row(up,f),row(back,d),row(back,-1)];
  rows[2][3] += near*d;
  return {eye,right,up,back,f,aspect,matrix:[0,1,2,3].flatMap(c => rows.map(r => r[c]))};
}
const apply = (m, v, w) => [0,1,2].map(r => m[r]*v[0]+m[4+r]*v[1]+m[8+r]*v[2]+m[12+r]*w);
const multiply = (a,b) => [0,4,8,12].flatMap(c => [0,1,2,3].map(r => [0,1,2,3].reduce((s,k) => s+a[4*k+r]*b[c+k],0)));
function inverseTranspose(m, n) {
  const x = m.slice(0,3), y = m.slice(4,7), z = m.slice(8,11), d = dot(x,cross(y,z));
  return [0,1,2].map(i => (cross(y,z)[i]*n[0]+cross(z,x)[i]*n[1]+cross(x,y)[i]*n[2])/d);
}
const encode = x => { const c = Math.min(1,x); return c < .0031308 ? 12.92*c : 1.055*c**(1/2.4)-.055; };

// Closest front face at each pixel center. All rays leave the eye, so each
// triangle needs its cross products only once. Triangle -1 is the background.
function trace({draws, ambient, toSun, sun}, view, background, width, height) {
  const triangles = draws.flatMap(d => {
    const all = d.matrices ?? [1,0,0,0, 0,1,0,0, 0,0,1,0, 0,0,0,1], out = [];
    for (let at = 0; at < all.length; at += 16) {
      const m = multiply(d.world,all.slice(at,at+16));
      for (let i = 0; i < d.indices.length; i += 3) {
        const corner = d.indices.slice(i,i+3).map(k => d.vertices.slice(k*d.stride,k*d.stride+6));
        const [a,b,c] = corner.map(v => apply(m,v,1)), ab = sub(b,a), ac = sub(c,a), face = cross(ab,ac);
        const from = sub(view.eye,a);
        if (dot(face,from) > 0) out.push({face,height:dot(from,face),atU:cross(ac,from),atV:cross(from,ab),albedo:d.albedo,normals:corner.map(v => inverseTranspose(m,v.slice(3)))});
      }
    }
    return out;
  });
  const colors = new Float64Array(3*width*height), ids = new Int32Array(width*height).fill(-1);
  for (let y = 0; y < height; y++) for (let x = 0; x < width; x++) {
    const sx = (2*(x+.5)/width-1)*view.aspect/view.f, sy = (1-2*(y+.5)/height)/view.f;
    const ray = [0,1,2].map(i => sx*view.right[i]+sy*view.up[i]-view.back[i]);
    let nearest = Infinity, color = background;
    triangles.forEach(({face,height,atU,atV,albedo,normals},id) => {
      const d = -dot(ray,face), t = height/d, u = dot(ray,atU)/d, v = dot(ray,atV)/d;
      if (!(d > 0) || u < 0 || v < 0 || u+v > 1 || t >= nearest) return;
      nearest = t;
      ids[y*width+x] = id;
      const n = unit([0,1,2].map(i => (1-u-v)*normals[0][i]+u*normals[1][i]+v*normals[2][i]));
      color = albedo.map((a,i) => encode(a*(ambient[i]+[0,1,2,3].reduce((s,k) =>
        s+sun[3*k+i]*Math.max(0,dot(n,toSun.slice(3*k,3*k+3))),0))));
    });
    colors.set(color,3*(y*width+x));
  }
  return {colors,ids};
}

// Antialiasing blends the pixels along edges. Compare all the others.
function compare(name, result, view, background, width, height) {
  if (process.env.CAPTURES) writeFileSync(join(process.env.CAPTURES,name+'.png'),Buffer.from(result.png.split(',')[1],'base64'));
  const pixels = Buffer.from(result.pixels,'base64');
  assert.equal(pixels.length,4*width*height);
  const {colors,ids} = trace(result.input,view,background,width,height);
  let worst = 0, surface = 0, empty = 0;
  for (let y = 1; y < height-1; y++) for (let x = 1; x < width-1; x++) {
    const at = y*width+x;
    if ([-1,0,1].some(dy => [-1,0,1].some(dx => ids[at+dy*width+dx] !== ids[at]))) continue;
    if (ids[at] < 0) empty++; else surface++;
    for (let i = 0; i < 3; i++) {
      const error = Math.abs(pixels[4*at+i]-255*colors[3*at+i]);
      if (error > worst) worst = error;
    }
  }
  const seen = new Set(ids).size-1;
  console.log(name+': '+surface+' surface and '+empty+' background pixels, '+seen+' triangles seen, worst error '+worst.toFixed(2)+'/255');
  assert.ok(worst <= 1.5,name+': worst error '+worst);
  return {surface,empty};
}

const background = [.13,.17,.23];
const start = (page, width, height) => page.evaluateHandle(([w,h]) => fixture.open(w,h),[width,height]);
const commit = (host, bytes) => host.evaluate((h,b) => h.commit(b),[...bytes]);
const draw = (host, view, back = background) => host.evaluate((h,[v,b]) => h.draw(v,b),[view,back]);

describe('direct WebGPU',{concurrency:true},() => {
check('draws, updates, resizes and deletes a registry',async (page,errors) => {
  let width = 240, height = 180, view = look([1.2,1.1,5],[0,0,0],.9,width/height);
  const host = await start(page,width,height);
  assert.equal(await host.evaluate(h => h.create()),'webgpu');
  await commit(host,setup);
  const first = await draw(host,view);
  assert.deepEqual(first.input.draws.map(d => d.stride),[6,8,6,6,12,8]);
  assert.equal(first.draws,6);
  assert.ok(compare('setup',first,view,background,width,height).surface > 5000);

  const again = await draw(host,view);
  assert.deepEqual([again.made,again.written],[0,[]]);
  assert.deepEqual(again.pixels,first.pixels);

  // Transforms, colors and lights travel in the uniforms. A batch keeps its buffer.
  await commit(host,frame(transform(2,[0,.1,.2],turn([0,1,1],2),[.5,1.3,1]),material(20,.1,.7,.3),
    node(7,40,floats(1,1,1,.3)),record(12,33,words(4),floats(...batch(.8)))));
  const moved = await draw(host,view);
  assert.deepEqual([moved.made,moved.written],[0,[256]]);
  compare('moved',moved,view,background,width,height);

  // The same size rewrites in place, without indices that are the same.
  // Another size or stride replaces.
  await commit(host,frame(solid(11,13,cube(.8))));
  const reshaped = await draw(host,view);
  assert.deepEqual([reshaped.made,reshaped.written],[0,[24*32]]);
  compare('reshaped',reshaped,view,background,width,height);
  // Turn the last triangle around, and then back.
  const flipped = Buffer.from(solid(11,13,cube(.8)));
  flipped.subarray(-8).swap64();
  flipped.subarray(-8).swap32();
  for (const [name,bytes] of [['flipped',flipped],['restored',solid(11,13,cube(.8))]]) {
    await commit(host,frame(bytes));
    const turned = await draw(host,view);
    assert.deepEqual([turned.made,turned.written],[0,[24*32,4*36]]);
    compare(name,turned,view,background,width,height);
    assert.deepEqual((await draw(host,view)).written,[]);
  }
  await commit(host,frame(solid(11,2,gem)));
  const replaced = await draw(host,view);
  assert.deepEqual([replaced.made,replaced.written.length,replaced.live],[2,2,first.live]);
  compare('replaced',replaced,view,background,width,height);

  [width,height] = [150,260];
  view = look([-3,2,4],[0,0,0],1.1,width/height);
  await host.evaluate((h,size) => Object.assign(h.canvas,size),{width,height});
  const resized = await draw(host,view,[.9,.5,.02]);
  assert.deepEqual([resized.made,resized.written,resized.live],[0,[],first.live]);
  compare('resized',resized,view,[.9,.5,.02],width,height);

  // Geometry 10 still has a user, so only the batch and geometry 12 go.
  await commit(host,frame(remove(33),remove(12),remove(31)));
  const fewer = await draw(host,view);
  assert.deepEqual([fewer.draws,fewer.made,fewer.live],[4,0,first.live-3]);
  compare('fewer',fewer,view,background,width,height);
  await commit(host,frame(...[30,32,34,35,13,11,10].map(remove)));
  const none = await draw(host,view);
  assert.deepEqual([none.draws,none.live],[0,first.live-10]);
  assert.equal(compare('none',none,view,background,width,height).surface,0);

  // The uniforms grow with the draw count.
  await commit(host,frame(solid(50,2,cube(.2)),...Array.from({length:80},(_,i) => [mesh(100+i,0,50,20+i%3),
    transform(100+i,[i%10*.6-3,Math.floor(i/10)*.6-2,0],turn([1,1,1],i),[1,1,1])]).flat()));
  const many = await draw(host,view);
  assert.equal(many.draws,80);
  compare('many',many,view,background,width,height);

  await host.evaluate(h => { h.renderer.dispose(); h.renderer.dispose(); });
  assert.equal(await host.evaluate(h => h.calls.live.size),0);
  await assert.rejects(draw(host,view),/disposed/);
  assert.deepEqual(errors,[]);
});

check('reports failures, releases resources and recovers on the same canvas',async (page,errors) => {
  const width = 160, height = 120, view = look([1.2,1.1,5],[0,0,0],.9,width/height);
  const host = await start(page,width,height);
  const live = () => host.evaluate(h => h.calls.live.size);
  let everything;
  async function fresh(name) {
    assert.equal(await host.evaluate(h => h.create()),'webgpu');
    const result = await draw(host,view);
    compare(name,result,view,background,width,height);
    // A new device holds nothing, even if the scene is the same as before.
    assert.deepEqual(result.written,everything ??= result.written);
    assert.equal(result.written.length,10); // Four meshes with two buffers each, and two batches.
  }
  await commit(host,setup);
  await fresh('before loss');
  await host.evaluate(async h => { h.device.destroy(); await h.device.lost; });
  await assert.rejects(draw(host,view),/device was lost/);
  await fresh('after loss');

  await host.evaluate(h => { h.canvas.width = 1e5; });
  await assert.rejects(draw(host,view),/100000 by 120 canvas/);
  assert.equal(await live(),0);
  await assert.rejects(draw(host,view),/100000 by 120 canvas/); // Failures are final.
  await host.evaluate((h,width) => { h.canvas.width = width; },width);
  await fresh('after oversize');

  await assert.rejects(host.evaluate((h,[v,b]) => {
    const input = h.scene(v,b);
    const draw = input.draws.find(d => d.geometry.id === 12);
    draw.geometry = {...draw.geometry,stride:7};
    h.renderer.draw(input);
  },[view,background]),/stride 7 \(ID 12\)/);
  assert.equal(await live(),0);
  await fresh('after bad stride');
  assert.deepEqual(errors,[]);

  // An asynchronous validation error reaches the next draw.
  await host.evaluate(async h => {
    h.device.createBuffer({size:4,usage:GPUBufferUsage.MAP_READ|GPUBufferUsage.VERTEX});
    await h.device.queue.onSubmittedWorkDone();
    await new Promise(done => setTimeout(done,50));
  });
  await assert.rejects(draw(host,view),/WebGPU: /);
  assert.equal(await live(),0);
  await fresh('after validation error');
  await host.evaluate(h => h.renderer.dispose());

  await assert.rejects(host.evaluate(async h => {
    const original = GPUDevice.prototype.createShaderModule;
    GPUDevice.prototype.createShaderModule = function() { return original.call(this,{code:'not a shader'}); };
    try { await h.create(); } finally { GPUDevice.prototype.createShaderModule = original; }
  }));
  assert.equal(await live(),0);
  await assert.rejects(host.evaluate(async h => {
    const original = GPU.prototype.requestAdapter;
    GPU.prototype.requestAdapter = async () => null;
    try { await h.create(); } finally { GPU.prototype.requestAdapter = original; }
  }),/WebGPU is unavailable/);
  await fresh('after failed starts');

  const taken = await start(page,8,8);
  await taken.evaluate(h => { h.canvas.getContext('2d'); });
  await assert.rejects(taken.evaluate(h => h.create()),/cannot draw to this canvas/);
});
});
