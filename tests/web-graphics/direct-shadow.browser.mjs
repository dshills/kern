// Directional shadows in real Chrome, offline, on WebGPU and WebGL 2. A CPU ray
// caster that knows nothing about shadow maps decides which pixels are lit and
// which are in full shadow. Both must have the exact shaded color.
//
//   npm --prefix examples/web-graphics ci
//   node tests/web-graphics/direct-shadow.browser.mjs [pictures] [reuse] [acne] [soft] [several] [kept]
//   node tests/web-graphics/direct-shadow.browser.mjs --measure
//
// Names select parts, which can run side by side. The default is all of them.
// --measure reports frame times instead. CAPTURES names a directory for the
// pictures. CHROME_BIN chooses a browser. Without a WebGPU adapter only
// WebGL 2 runs, unless REQUIRE_WEBGPU is set.
import assert from 'node:assert/strict';
import {createRequire} from 'node:module';
import {mkdirSync, mkdtempSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {fileURLToPath, pathToFileURL} from 'node:url';
import {withBrowser} from '../../examples/web-graphics/test/launch.mjs';
import {dot, picture, unit} from './direct-material-reference.mjs';
import {floats, frame, record, words} from './protocol-fixtures.mjs';

const base = new URL('../../examples/web-graphics/',import.meta.url), {CAPTURES} = process.env;
const WIDTH = 320, HEIGHT = 240, SIZE = 1024;
const GRID = 4; // Reference rays every two texels find narrow gaps between shadows.

// Runs in the page. Resources and draws are counted at the browser's prototypes.
const entry = `
import {createRenderer} from './direct/webgl2.mjs';
import {createRenderer as createWebGPU} from './direct/webgpu.mjs';
import {directFrame} from './direct/frame.mjs';
import {SceneRegistry} from './scene-protocol.mjs';
const live = new Map();
let device, context, depthDraws = 0;
function watch(prototype, name, note) {
  const original = prototype[name];
  prototype[name] = function(...args) {
    const result = original.apply(this,args);
    note(result,this,args);
    return result;
  };
}
for (const kind of ['Buffer','Texture','Framebuffer','VertexArray','Program','Shader']) {
  watch(WebGL2RenderingContext.prototype,'create'+kind,(made,gl) => { context = gl; live.set(made,kind); });
  watch(WebGL2RenderingContext.prototype,'delete'+kind,(_,gl,[old]) => live.delete(old));
}
let target = null;
watch(WebGL2RenderingContext.prototype,'bindFramebuffer',(_,gl,[,bound]) => { target = bound; });
watch(WebGL2RenderingContext.prototype,'drawElementsInstanced',() => { if (target) depthDraws++; });
if (window.GPUDevice) {
  const passes = new WeakSet();
  watch(GPUCommandEncoder.prototype,'beginRenderPass',(pass,_,[{colorAttachments}]) => { if (!colorAttachments.length) passes.add(pass); });
  watch(GPURenderPassEncoder.prototype,'drawIndexed',(_,pass) => { if (passes.has(pass)) depthDraws++; });
  watch(GPUAdapter.prototype,'requestDevice',made => made.then(d => { device = d; }));
  for (const kind of ['Buffer','Texture']) {
    watch(GPUDevice.prototype,'create'+kind,made => live.set(made,kind));
    watch(window['GPU'+kind].prototype,'destroy',(_,old) => live.delete(old));
  }
  watch(GPUDevice.prototype,'destroy',() => live.clear());
}
const plainShadow = s => Array.isArray(s) ? s.map(plainShadow) : s && {...s,matrix:[...s.matrix]};
export const supported = async () => !!await navigator.gpu?.requestAdapter();
export async function open(mode, width, height) {
  const canvas = Object.assign(document.createElement('canvas'),{width,height});
  let registry = new SceneRegistry();
  const create = () => (mode === 'webgpu' ? createWebGPU : createRenderer)(canvas);
  let renderer = await create();
  function shoot(renderer, canvas, options) {
    renderer.draw(directFrame(registry,width,height,mode,options));
    const copy = new OffscreenCanvas(width,height).getContext('2d');
    copy.drawImage(canvas,0,0);
    return copy.getImageData(0,0,width,height).data;
  }
  let last, other;
  return {
    // Draw, and compare with a new renderer that has no map yet. Returns the
    // number of depth draws, and how many color values differ from the new
    // renderer and from the picture before.
    async probe(options) {
      depthDraws = 0;
      const pixels = shoot(renderer,canvas,options), draws = depthDraws, kept = [device,context];
      // One canvas for all, because Chrome keeps only 16 WebGL contexts.
      other ??= Object.assign(document.createElement('canvas'),{width,height});
      const cold = await (mode === 'webgpu' ? createWebGPU : createRenderer)(other);
      const expected = shoot(cold,other,options);
      cold.dispose();
      [device,context] = kept;
      const differ = (a,b) => a.reduce((n,x,i) => n+(x !== b[i]),0);
      const result = {draws,wrong:differ(pixels,expected),changed:last ? differ(pixels,last) : 0};
      last = pixels;
      return result;
    },
    dispose() { renderer.dispose(); },
    async recreate() { renderer = await create(); },
    async lose() {
      if (mode === 'webgpu') { device.destroy(); await device.lost; return; }
      const extension = context.getExtension('WEBGL_lose_context');
      const lost = new Promise(done => canvas.addEventListener('webglcontextlost',done,{once:true}));
      extension.loseContext();
      await lost;
      setTimeout(() => extension.restoreContext(),50);
    },
    live() { return [...live.values()].sort().join(); },
    textures() { return [...live].filter(([,kind]) => kind === 'Texture').map(([t]) => t.width ?? 0).sort().join(); },
    reset() { registry = new SceneRegistry(); },
    commit(bytes) { registry.stage(Uint8Array.from(atob(bytes),c => c.charCodeAt(0))).commit(); },
    draw(options) {
      const frame = directFrame(registry,width,height,mode,options);
      renderer.draw(frame);
      // Read in the same task, while the canvas still holds the picture.
      const copy = new OffscreenCanvas(width,height).getContext('2d');
      copy.drawImage(canvas,0,0);
      const pixels = Array.from(copy.getImageData(0,0,width,height).data,x => String.fromCharCode(x)).join('');
      return {pixels:btoa(pixels),png:canvas.toDataURL(),frame:{...frame,sun:[...frame.sun],toSun:[...frame.toSun],
        shadow:plainShadow(frame.shadow),draws:frame.draws.map(d => ({world:[...d.world],
          albedo:d.albedo,metalness:d.metalness,roughness:d.roughness,stride:d.geometry.stride,
          vertices:[...d.geometry.vertices],indices:[...d.geometry.indices],matrices:d.node.matrices && [...d.node.matrices]}))}};
    },
    // Median milliseconds per frame for each choice of options, and the part
    // that the CPU spends here. Every round visits all of them, so that a
    // change of the clock speed or of other load reaches them alike. A choice
    // that is a list takes turns.
    async time(choices, frames, rounds) {
      const pixel = new Uint8Array(4), taken = choices.map(() => ({total:[],submit:[]}));
      const finish = async () => mode === 'webgpu' ? device.queue.onSubmittedWorkDone()
        : context.readPixels(0,0,1,1,context.RGBA,context.UNSIGNED_BYTE,pixel);
      for (let round = -2; round < rounds; round++) for (const [k,options] of choices.entries()) { // Two to warm up
        const turn = i => Array.isArray(options) ? options[i%options.length] : options;
        renderer.draw(directFrame(registry,width,height,mode,turn(1))); // This may create a map.
        await finish();
        const start = performance.now();
        for (let i = 0; i < frames; i++) renderer.draw(directFrame(registry,width,height,mode,turn(i)));
        const sent = performance.now();
        await finish();
        if (round < 0) continue;
        taken[k].submit.push((sent-start)/frames);
        taken[k].total.push((performance.now()-start)/frames);
      }
      const middle = list => list.sort((a,b) => a-b)[list.length>>1];
      return taken.map(({total,submit}) => [middle(total),middle(submit)]);
    },
  };
}`;

// --- Scene content ---
const sub = (a,b) => a.map((x,i) => x-b[i]);
const cross = (a,b) => [a[1]*b[2]-a[2]*b[1],a[2]*b[0]-a[0]*b[2],a[0]*b[1]-a[1]*b[0]];
const pad = op => op === 2 ? [] : op === 13 ? [0,0] : [0,0,1,0,0,1];
function faces(id, op, list) {
  const vertices = [], indices = [];
  for (const face of list) {
    const normal = unit(cross(sub(face[1],face[0]),sub(face[2],face[0]))), first = vertices.length;
    for (const p of face) vertices.push([...p,...normal,...op === 14 ? [0,0,...unit(sub(face[1],face[0])),1] : pad(op)]);
    indices.push(first,first+1,first+2,first,first+2,first+3);
  }
  return record(op,id,words(vertices.length,indices.length),floats(...vertices.flat()),words(...indices));
}
const cube = [[0,1,2],[1,2,0],[2,0,1]].flatMap(([a,b,c]) => [1,-1].map(side => {
  const face = [[-1,-1],[1,-1],[1,1],[-1,1]].map(([x,y]) => { const p = []; p[a] = side; p[b] = x; p[c] = y; return p; });
  return side > 0 ? face : face.reverse();
}));
function ball(id, rows, columns) {
  const vertices = [], indices = [];
  for (let i = 0; i <= rows; i++) for (let j = 0; j <= columns; j++) {
    const a = Math.PI*i/rows, b = 2*Math.PI*j/columns, p = [Math.sin(a)*Math.cos(b),Math.cos(a),-Math.sin(a)*Math.sin(b)];
    vertices.push(...p,...p);
    const k = i*(columns+1)+j;
    if (i < rows && j < columns) {
      if (i > 0) indices.push(k,k+columns+1,k+1);
      if (i < rows-1) indices.push(k+1,k+columns+1,k+columns+2);
    }
  }
  return record(2,id,words((rows+1)*(columns+1),indices.length),floats(...vertices),words(...indices));
}
// A sheet with flutes along y. Its rows of points are staggered, so that no two
// neighboring facets have the same normal. The shading normals are smooth.
function flutes(id, rows, columns, height, waves) {
  const vertices = [], indices = [], k = 2*Math.PI*waves;
  for (let i = 0; i <= rows; i++) for (let j = 0; j <= columns; j++) {
    const x = Math.min(1,Math.max(0,(j+.5*(i%2))/columns));
    vertices.push(2*x-1,2*i/rows-1,height*Math.cos(k*x),...unit([height*k/2*Math.sin(k*x),0,1]));
    const a = i*(columns+1)+j, b = a+columns+1;
    if (i < rows && j < columns) indices.push(...i%2 ? [a,a+1,b+1,a,b+1,b] : [a,a+1,b,a+1,b+1,b]);
  }
  return record(2,id,words((rows+1)*(columns+1),indices.length),floats(...vertices),words(...indices));
}
const material = (id, rgb, roughness, metalness) => record(3,id,floats(...rgb,roughness,metalness));
const mesh = (id, geometry, material) => record(4,id,words(0,geometry,material));
const transform = (id, move, scale, rotation = [0,0,0,1]) => record(6,id,floats(...move,...rotation,...scale));
const sun = (id, rgb, intensity, direction) => record(8,id,floats(...rgb,intensity,...unit(direction)));
const view = (eye, target = [0,.5,0], fov = .8) => ({eye,target,fov,record:record(9,90,floats(...eye,...target,fov,.1,100))});
const still = view([2.5,5,7.5]), orbited = view([6.5,5,-3.5]);
const batch = phase => floats(...Array.from({length:5},(_,i) => {
  const a = .5*i+phase, s = .28, c = s*Math.cos(a), d = s*Math.sin(a);
  return [c,0,-d,0, 0,s,0,0, d,0,c,0, .9*i-1.8,.9+.35*(i%2),1.6+phase,1];
}).flat());
const ground = [mesh(30,10,20),transform(30,[0,-.1,0],[4,.1,4])];
const scene = frame(
  faces(10,2,cube),faces(11,13,cube),faces(12,14,cube.slice(5)),ball(13,10,16),
  material(20,[.7,.72,.75],.6,0),material(21,[.9,.35,.15],.35,0),material(22,[.95,.75,.3],.3,.8),
  ...ground,mesh(31,11,21),transform(31,[-1.6,1,-.6],[.4,1,.4]),
  mesh(32,13,22),transform(32,[1.2,1.1,-.8],[.7,.7,.7]),
  // One panel that faces away from both the camera and the sun. It is unseen
  // and still casts a shadow.
  mesh(33,12,21),transform(33,[2.6,.6,1.9],[.6,.6,.6]),
  record(1,2,words(0)),transform(2,[.2,0,.3],[1,1,1]),
  record(5,34,words(2,11,22,5),batch(0)),
  record(7,50,floats(.5,.7,1,.5)),sun(51,[.4,.5,1],.8,[1,-.6,.2]),sun(52,[1,.92,.8],2.6,[.5,-1,-.45]),still.record);

// --- Reference shadows ---
const multiply = (a,b) => [0,4,8,12].flatMap(c => [0,1,2,3].map(r => [0,1,2,3].reduce((s,k) => s+a[4*k+r]*b[c+k],0)));
const apply = (m, v) => [0,1,2].map(r => m[r]*v[0]+m[4+r]*v[1]+m[8+r]*v[2]+m[12+r]);
function solids({draws}) {
  return draws.flatMap(d => {
    const all = d.matrices ?? [1,0,0,0, 0,1,0,0, 0,0,1,0, 0,0,0,1], out = [];
    for (let at = 0; at < all.length; at += 16) {
      const m = multiply(d.world,all.slice(at,at+16)), points = [];
      for (let i = 0; i < d.vertices.length; i += d.stride) points.push(apply(m,d.vertices.slice(i,i+3)));
      for (let i = 0; i < d.indices.length; i += 3) {
        const [a,b,c] = d.indices.slice(i,i+3).map(k => points[k]), u = sub(b,a), v = sub(c,a);
        out.push({a,u,v,n:cross(u,v)});
      }
    }
    return out;
  });
}
// The distance along a ray from either side, or Infinity.
function hit({a,u,v,n}, from, ray) {
  const d = -(ray[0]*n[0]+ray[1]*n[1]+ray[2]*n[2]);
  if (Math.abs(d) < 1e-12) return Infinity;
  const x = from[0]-a[0], y = from[1]-a[1], z = from[2]-a[2], t = (x*n[0]+y*n[1]+z*n[2])/d;
  if (t <= 0) return Infinity;
  const ex = y*ray[2]-z*ray[1], ey = z*ray[0]-x*ray[2], ez = x*ray[1]-y*ray[0]; // from-a cross ray
  const p = (v[0]*ex+v[1]*ey+v[2]*ez)/d, q = -(u[0]*ex+u[1]*ey+u[2]*ez)/d;
  return p < 0 || q < 0 || p+q > 1 ? Infinity : t;
}
// For each pixel 1 if lit, 0 if shadowed, -1 if the map may blur it or if there
// is nothing. The rays spread over more than the filter and the bias reach. The
// soft filter may also miss casters that are close to the receiver.
function shadows(frame, {eye, target, fov}, ids) {
  const {matrix:m,size,sun} = frame.shadow, all = solids(frame), toSun = frame.toSun.slice(3*sun,3*sun+3);
  const x = unit([m[0],m[4],m[8]]), y = unit([m[1],m[5],m[9]]), half = 1/Math.hypot(m[0],m[4],m[8]); // in the world
  const {softness} = frame.shadow, spread = (softness ? 7.5 : 8)*2/size; // in light space
  const close = softness ? (4*Math.SQRT2*softness+10)*2/size*half : 0; // along the sun, in the world
  const back = unit(sub(eye,target)), right = unit(cross([0,1,0],back)), up = cross(back,right), t = Math.tan(fov/2);
  const out = new Int8Array(WIDTH*HEIGHT).fill(-1);
  // Only triangles over the spread of a pixel's rays can block any of them.
  for (const s of all) {
    const corners = [s.a,s.a.map((v,i) => v+s.u[i]),s.a.map((v,i) => v+s.v[i])].map(c => apply(m,c));
    s.low = [0,1].map(k => Math.min(...corners.map(c => c[k]))-1.01*spread);
    s.high = [0,1].map(k => Math.max(...corners.map(c => c[k]))+1.01*spread);
  }
  for (const at of inner(ids)) {
    if (ids[at] < 0) continue;
    const sx = (2*(at%WIDTH+.5)/WIDTH-1)*t*WIDTH/HEIGHT, sy = (1-2*(Math.floor(at/WIDTH)+.5)/HEIGHT)*t;
    const ray = [0,1,2].map(i => sx*right[i]+sy*up[i]-back[i]);
    let nearest = Infinity, own;
    for (const s of all) if (dot(s.n,ray) < 0) {
      const d = hit(s,eye,ray);
      if (d < nearest) { nearest = d; own = s; }
    }
    const p = ray.map((v,i) => eye[i]+nearest*v), n = unit(own.n), facing = dot(n,toSun);
    if (facing < .05) {
      // A flat face gets no sunlight either way. Smooth normals may disagree.
      out[at] = facing < -.3 ? 0 : -1;
      continue;
    }
    const q = apply(m,p), inMap = Math.max(Math.abs(q[0]),Math.abs(q[1]));
    if (inMap > 1) { out[at] = inMap > 1+16/size ? 1 : -1; continue; }
    const over = all.filter(s => s !== own && [0,1].every(k => q[k] > s.low[k] && q[k] < s.high[k]));
    let blocked = 0, rays = 0;
    for (let i = -GRID; i <= GRID && over.length; i++) for (let j = -GRID; j <= GRID; j++) {
      if (blocked !== 0 && blocked !== rays) break; // Blurred already
      rays++;
      const aside = [0,1,2].map(k => spread*half*(i*x[k]+j*y[k])/GRID), rise = -dot(n,aside)/facing;
      const from = [0,1,2].map(k => p[k]+aside[k]+rise*toSun[k]+1e-6*n[k]);
      const top = Math.max(0,...over.map(s => hit(s,from,toSun)).filter(d => d < Infinity));
      if (top > close) blocked++;
      else if (top) blocked = NaN; // Neither 0 nor all
    }
    out[at] = inMap > 1-16/size ? -1 : blocked === 0 ? 1 : blocked === rays ? 0 : -1;
  }
  return out;
}

const decode = result => Buffer.from(result.pixels,'base64');
function capture(name, result) {
  if (!CAPTURES) return;
  mkdirSync(CAPTURES,{recursive:true});
  writeFileSync(join(CAPTURES,name+'.png'),Buffer.from(result.png.split(',')[1],'base64'));
}
// Antialiasing blends the pixels along edges, so those do not count.
function inner(ids) {
  const out = [];
  for (let y = 1; y < HEIGHT-1; y++) for (let x = 1; x < WIDTH-1; x++) {
    const at = y*WIDTH+x;
    if ([-1,0,1].every(dy => [-1,0,1].every(dx => ids[at+dy*WIDTH+dx] === ids[at]))) out.push(at);
  }
  return out;
}
function worst(a, b, places, step = 4) {
  let most = 0;
  for (const at of places) for (let i = 0; i < 3; i++) most = Math.max(most,Math.abs(a[4*at+i]-b[step*at+i]));
  return most;
}
const references = new Map();
function compare(name, result, camera, least = 1500) {
  let reference = references.get(name);
  if (!reference) {
    const {frame} = result, {sun} = frame.shadow;
    const lit = picture(frame,camera,WIDTH,HEIGHT);
    const dark = picture({...frame,sun:frame.sun.map((x,i) => Math.floor(i/3) === sun ? 0 : x)},camera,WIDTH,HEIGHT);
    const seen = shadows(frame,camera,lit.ids), places = [0,1].map(k => [...seen.keys()].filter(at => seen[at] === k));
    references.set(name,reference = {lit,dark,places});
  }
  const {lit,dark,places:[shade,light]} = reference, pixels = decode(result);
  const errors = [worst(pixels,lit.colors,light,3),worst(pixels,dark.colors,shade,3)];
  // A shadow that changes nothing would prove nothing.
  const visible = shade.filter(at => [0,1,2].some(i => lit.colors[3*at+i]-dark.colors[3*at+i] > 8)).length;
  console.log('  '+name+': '+light.length+' lit pixels within '+errors[0].toFixed(2)+', '+visible+' visibly shadowed of '+
    shade.length+' within '+errors[1].toFixed(2)+' of 255');
  assert.ok(light.length > 5000 && visible > least,name+' shows too little');
  assert.ok(Math.max(...errors) <= 2,name+' differs by '+errors);
}

async function checkPictures(mode, host) {
  const commit = bytes => host.evaluate((h,b) => h.commit(b),bytes.toString('base64'));
  const draw = options => host.evaluate((h,o) => h.draw(o),options);
  const live = () => host.evaluate(h => h.live()), textures = () => host.evaluate(h => h.textures());
  const taken = {}, shadow = {light:52,size:SIZE};
  const take = async (name, camera, options = {shadow}, least) => {
    const result = taken[name] = await draw(options);
    capture(name+'-'+mode,result);
    if (camera) compare(name,result,camera,least);
    return result;
  };
  await commit(scene);
  const plain = await draw(), before = await live(), size = await textures();

  await take('diffuse',still);
  const full = await live();
  assert.notEqual(full,before);
  const selected = await draw({shadow:{...shadow,casters:[34]}});
  assert.ok(!decode(selected).equals(decode(taken.diffuse)),'excluded meshes still cast');
  assert.ok(!decode(selected).equals(decode(plain)),'selected instances lost their shadows');
  assert.ok(decode(await draw({shadow:{...shadow,casters:[]}})).equals(decode(plain)));
  const physical = {shading:'pbr',shadow};
  await take('pbr',still,physical);
  await take('soft',still,{shading:'pbr',shadow:{...shadow,softness:9}},500);
  assert.deepEqual(taken.soft.frame.shadow.matrix,taken.pbr.frame.shadow.matrix);
  // The other light, which the first one in the scene is by default.
  await take('first light',still,{shadow:{size:SIZE}},500);
  // A small map on the middle. The tower stands partly outside of it.
  await take('bounds',still,{shadow:{...shadow,bounds:{center:[-.6,0,-.9],radius:1.2}}},300);

  // Neither the camera nor an object inside the scene moves the map.
  const {matrix} = taken.diffuse.frame.shadow;
  await commit(frame(orbited.record));
  assert.deepEqual((await take('orbited',orbited)).frame.shadow.matrix,matrix);
  await commit(frame(still.record,transform(31,[-.9,1,-1.4],[.3,1,.5]),record(12,34,words(5),batch(.45))));
  const moved = await take('moved',still,physical);
  assert.deepEqual(moved.frame.shadow.matrix,matrix);
  assert.ok(worst(decode(moved),decode(taken.pbr),[...Array(WIDTH*HEIGHT).keys()]) > 60,'The shadows did not move');
  await commit(frame(sun(52,[1,.92,.8],2.6,[-.7,-.8,-.1])));
  await take('light moved',still,physical);

  // The same scene gives the same pixels again, with no trace of a shadow.
  await host.evaluate(h => h.reset());
  await commit(scene);
  assert.ok(decode(await draw({shadow})).equals(decode(taken.diffuse)),'The first picture did not come back');
  assert.ok(decode(await draw()).equals(decode(plain)),'A shadow leaked into a default frame');
  assert.equal(await textures(),size,'A frame without a shadow keeps its map');

  // Resizing and steady frames hold one map, with either filter.
  await draw({shadow:{...shadow,softness:.1}});
  const held = [];
  for (const size of [SIZE,SIZE,512,2048,SIZE]) for (const softness of [0,.1]) {
    await draw({shadow:{light:52,size,softness}});
    held.push(await live());
  }
  assert.equal(new Set(held).size,1,held.join('\n'));
  await host.evaluate(h => h.lose());
  await assert.rejects(draw({shadow}),/lost/);
  assert.equal(await live(),'');
  await host.evaluate(h => h.recreate());
  assert.ok(decode(await draw({shadow})).equals(decode(taken.diffuse)),'Recovery changed the picture');
  return taken;
}

// The map is drawn again only when it must be, and is never stale.
async function checkReuse(mode, host) {
  const commit = (...records) => host.evaluate((h,b) => h.commit(b),frame(...records).toString('base64'));
  const shadow = {light:52,size:SIZE}, all = 5;
  // Every picture must equal that of a new renderer. A change that should
  // show must show, or a stale map would pass too.
  async function expect(name, draws, options = {shadow}, shows = true) {
    const first = await host.evaluate((h,o) => h.probe(o),options);
    assert.deepEqual([first.draws,first.wrong],[draws,0],name+': depth draws and wrong values');
    if (shows) assert.ok(first.changed > 50,name+' changes only '+first.changed+' values');
    const again = await host.evaluate((h,o) => h.probe(o),options);
    assert.deepEqual(again,{draws:0,wrong:0,changed:0},name+', repeated');
  }
  await host.evaluate((h,b) => h.commit(b),scene.toString('base64'));
  await expect('first frame',all,{shadow},false);
  for (let i = 1; i <= 12; i++) {
    const a = i*Math.PI/6;
    await commit(view([7.5*Math.sin(a),4+2*Math.sin(3*a),7.5*Math.cos(a)]).record);
    await expect('orbit '+i,0);
  }
  await commit(still.record);
  await expect('back from orbit',0);

  // What only the color pass reads.
  await expect('shading',0,{shading:'pbr',shadow});
  await expect('bias',0,{shadow:{...shadow,bias:12}});
  await expect('softness',0,{shadow:{...shadow,softness:.06}});
  await expect('more softness',0,{shadow:{...shadow,softness:.12}});
  await expect('soft physical shading',0,{shading:'pbr',shadow:{...shadow,softness:.12}});
  await expect('the default filter again',0);
  await commit(material(20,[.3,.6,.4],.6,0),sun(52,[1,.5,.5],2,[.5,-1,-.45]));
  await expect('colors',0);

  // What the depth pass reads.
  await commit(transform(31,[-1.2,1,-.9],[.4,1,.4]));
  await expect('transform',all);
  await commit(transform(2,[-.2,.3,.1],[1,1,1]));
  await expect('parent transform',all);
  await commit(record(12,34,words(5),batch(.45)));
  await expect('instance matrices',all);
  const slab = cube.map(face => face.map(([x,y,z]) => [.3*x,y,z]));
  await commit(faces(11,13,slab)); // The same byte sizes and scene box
  await expect('geometry',all);
  await commit(faces(11,2,slab.slice(0,4)));
  await expect('vertex layout and count',all);
  await commit(sun(52,[1,.5,.5],2,[-.4,-1,-.3]));
  await expect('light direction',all);
  await expect('another light',all,{shadow:{size:SIZE}});
  await expect('the first light again',all);
  await commit(mesh(35,10,21),transform(35,[.2,1.6,.4],[.3,.1,.3]));
  await expect('new node',all+1);
  await commit(record(11,35));
  await expect('removed node',all);

  // The set of casters, including a swap that keeps the count.
  const only = (...casters) => ({shadow:{...shadow,casters}});
  await expect('one caster',1,only(31));
  await expect('another caster',1,only(32));
  await expect('two casters',2,only(31,32));
  await expect('the same casters in another order',0,only(32,31),false);
  await commit(transform(2,[.1,.1,.2],[1,1,1]));
  await expect('a node that casts nothing moves',0,only(31,32));
  await commit(transform(32,[.9,1.3,-.5],[.7,.7,.7]));
  await expect('a caster moves',2,only(31,32));
  await expect('all casters',all);

  await expect('bounds',all,{shadow:{...shadow,bounds:{center:[-.6,0,-.9],radius:1.2}}});
  await expect('moved bounds',all,{shadow:{...shadow,bounds:{center:[.6,0,.3],radius:1.2}}});
  // Bounds hold the matrix still, but the depth range follows the whole scene.
  const pinned = {shadow:{...shadow,casters:[31],bounds:{center:[0,0,0],radius:5}}};
  await expect('pinned bounds',1,pinned);
  await commit(transform(33,[40,.6,1.9],[.6,.6,.6]));
  await expect('depth range',1,pinned,false);
  await commit(transform(33,[2.6,.6,1.9],[.6,.6,.6]));
  await expect('depth range again',1,pinned,false);
  await expect('smaller map',all,{shadow:{...shadow,size:256}});
  await expect('original size',all);
  await expect('no shadow',0,{});
  await expect('shadow again',all);
  // Edits while there is no map, or between two draws of the same map.
  await expect('no shadow again',0,{});
  await commit(transform(31,[-.9,1,-1.4],[.3,1,.5]));
  await expect('edit without a map',all);
  await commit(transform(31,[-1.6,1,-.6],[.4,1,.4]));
  await commit(transform(31,[-.9,1,-1.4],[.3,1,.5]));
  await expect('edit and undo',0,{shadow},false);

  await host.evaluate(h => h.lose());
  await assert.rejects(host.evaluate((h,o) => h.probe(o),{shadow}),/lost/);
  await host.evaluate(h => h.recreate());
  await expect('recovery',all,{shadow},false);
  await host.evaluate(h => { h.dispose(); });
  await host.evaluate(h => h.recreate());
  await expect('new renderer on the same canvas',all,{shadow},false);
  console.log('  '+mode+' orbits without depth draws and redraws the map after edits');
}

// Nothing occludes a tilted floor. Any dark pixel there is acne.
async function checkAcne(mode, host) {
  const commit = bytes => host.evaluate((h,b) => h.commit(b),bytes.toString('base64'));
  const camera = view([1,3,7],[0,0,0]);
  await commit(frame(faces(10,2,cube),material(20,[.8,.8,.8],.5,0),mesh(30,10,20),
    transform(30,[0,0,0],[2.5,.1,2.5],[Math.sin(.15),0,0,Math.cos(.15)]),record(7,50,floats(1,1,1,.3)),camera.record));
  const found = [], low = [];
  for (const size of [256,2048]) for (const elevation of [3,8,12,20,45,70,90]) for (const turn of elevation === 90 ? [0] : [.3,1.9,4]) {
    const a = elevation*Math.PI/180, down = [Math.cos(a)*Math.cos(turn),-Math.sin(a),Math.cos(a)*Math.sin(turn)];
    await commit(frame(sun(51,[1,1,1],2.5,down)));
    const plain = decode(await host.evaluate(h => h.draw())), every = [...Array(WIDTH*HEIGHT).keys()];
    for (const softness of [0,1e-9,99]) {
      const shaded = decode(await host.evaluate((h,shadow) => h.draw({shadow}),{size,softness}));
      // The soft filter gives up when the sun is less than 6 degrees above the
      // floor, which leans by .3.
      const height = -down[1]*Math.cos(.3)-down[2]*Math.sin(.3);
      (softness && height < Math.sin(6*Math.PI/180) ? low : found).push(worst(shaded,plain,every));
    }
  }
  console.log('  '+mode+' acne on a floor in '+(found.length+low.length)+' tests with 3 filters: worst '+Math.max(...found)+' of 255, and '+Math.max(...low)+' for soft shadows when the sun is less than 6 degrees above it');
  assert.ok(Math.max(...found) <= 1,found.join());
}

// The soft filter on flat receivers. Without ambient light, the part of the sun
// that reaches a pixel is the quotient of two linear colors.
const linear = x => x <= 10.31475 ? x/3294.6 : ((x/255+.055)/1.055)**2.4;
async function checkSoft(mode, host) {
  const commit = (...records) => host.evaluate((h,b) => h.commit(b),frame(...records).toString('base64'));
  const draw = async (name, options) => {
    const result = await host.evaluate((h,o) => h.draw(o),options);
    if (name) capture(name+'-'+mode,result);
    return result;
  };
  let plain;
  const sunlight = result => {
    const pixels = decode(result);
    return Float64Array.from({length:WIDTH*HEIGHT},(_,at) => linear(pixels[4*at+1])/linear(plain[4*at+1]));
  };
  const setup = async (camera, ...records) => {
    await host.evaluate(h => h.reset());
    await commit(faces(10,2,cube),material(20,[.8,.8,.8],.5,0),record(7,50,floats(1,1,1,0)),camera.record,...records);
    plain = decode(await draw());
  };
  const tilt = a => [Math.sin(a/2),0,0,Math.cos(a/2)], size = 512;

  // A slab above a floor. The reference sends many rays toward the sun from the
  // receiver's plane and weighs them by a tent. It knows no map, texels or bias.
  const high = [[-.3,1.2,.2],[.5,.08,.4]];
  for (const [name,angle,down,[place,half] = high] of [['level',0,[.5,-1,-.45]],['tilted',.5,[.3,-1,-.5]],
    ['low sun',0,[1,-.35,-.2],[[-1,.5,.2],[.5,.08,.4]]],['contact',0,[.5,-1,-.45],[[-.3,.55,.2],[.4,.45,.3]]]]) {
    const camera = view([0,4.5,2.2],[0,0,0],.75);
    await setup(camera,mesh(30,10,20),transform(30,[0,0,0],[2,.1,2],tilt(angle)),
      mesh(31,10,20),transform(31,place,half,[0,Math.sin(.2),0,Math.cos(.2)]),sun(51,[1,1,1],1,down));
    for (const softness of [.09,.15]) {
      const shadow = {size,softness}, result = await draw(name+' '+softness,{shadow}), seen = sunlight(result);
      const {matrix:m,softness:reach} = result.frame.shadow, [floor,slab] = result.frame.draws.map(d => solids({draws:[d]}));
      const toSun = result.frame.toSun.slice(0,3), {ids} = picture(result.frame,camera,WIDTH,HEIGHT);
      const x = unit([m[0],m[4],m[8]]), y = unit([m[1],m[5],m[9]]), texel = 2/size/Math.hypot(m[0],m[4],m[8]);
      assert.ok(Math.abs(2*reach*texel-softness) < 1e-6,'The penumbra has another width');
      const back = unit(sub(camera.eye,camera.target)), right = unit(cross([0,1,0],back)), up = cross(back,right), t = Math.tan(camera.fov/2);
      let count = 0, sum = 0, most = 0, levels = new Set();
      for (const at of inner(ids)) {
        if (name !== 'contact' && at%3) continue;
        const sx = (2*(at%WIDTH+.5)/WIDTH-1)*t*WIDTH/HEIGHT, sy = (1-2*(Math.floor(at/WIDTH)+.5)/HEIGHT)*t;
        const ray = [0,1,2].map(i => sx*right[i]+sy*up[i]-back[i]);
        const near = (list, from, ray) => list.reduce((best,s) => { const d = hit(s,from,ray); return d < best.d ? {d,s} : best; },{d:Infinity});
        const ground = near(floor,camera.eye,ray);
        if (!(ground.d < near(slab,camera.eye,ray).d)) continue;
        const n = unit(ground.s.n), facing = dot(n,toSun), p = ray.map((v,i) => camera.eye[i]+ground.d*v);
        if (facing < .2) continue;
        // Away from the slab's blur, 1 or 0 is known already from the corners.
        const GRID = 16;
        const clear = (a,b) => { // to the slab, if anything
          const aside = [0,1,2].map(k => texel*reach*(a*x[k]+b*y[k])), rise = -dot(n,aside)/facing;
          return near(slab,[0,1,2].map(k => p[k]+aside[k]+rise*toSun[k]),toSun).d;
        };
        const rim = [-1,0,1].flatMap(a => [-1,0,1].map(b => clear(a,b) === Infinity));
        if (rim.every(v => v === rim[0])) continue;
        // Rays from inside a caster on the floor only mean something in its
        // shadow. Next to a low edge, the bias may lighten it.
        if (name === 'contact' && (rim[4] || clear(0,0) < 3*softness)) continue;
        let weight = 0, light = 0;
        for (let i = .5-GRID; i < GRID; i++) for (let j = .5-GRID; j < GRID; j++) {
          const w = (1-Math.abs(i)/GRID)*(1-Math.abs(j)/GRID);
          weight += w;
          light += w*(clear(i/GRID,j/GRID) === Infinity);
        }
        const error = Math.abs(seen[at]-light/weight);
        count++; sum += error; most = Math.max(most,error); levels.add(Math.round(seen[at]*50));
      }
      console.log('  '+mode+' '+name+', softness '+softness+' ('+reach.toFixed(2)+' texels): '+count+' penumbra pixels, mean error '+
        (100*sum/count).toFixed(2)+'%, worst '+(100*most).toFixed(1)+'% of the sunlight, '+levels.size+' of 51 levels');
      assert.ok(count > (name === 'contact' ? 100 : 200) && levels.size > (name === 'contact' ? 20 : 45),name+' has no smooth penumbra');
      // The map knows edges to half a texel, which the tent turns into this
      // much. The reference adds a step of its rays. Edges along the texels are
      // off by the same amount everywhere, as under the low sun.
      assert.ok(sum/count < .025 && most < (.5+reach/16)/reach,name+' is not the tent filter');
    }
  }

  // Two lit sides of a crease must not shade each other.
  await setup(view([0,2.5,5],[0,.4,0],.5),mesh(30,10,20),transform(30,[0,-1,0],[2,1,2]),
    mesh(31,10,20),transform(31,[0,.5,-1.5],[2,.5,1]),sun(51,[1,1,1],1,[0,-1,-1]));
  const crease = [];
  for (const softness of [0,.05,99]) {
    const seen = sunlight(await draw('crease '+softness,{shadow:{size,softness}}));
    // The middle columns keep clear of the outer edges.
    let least = 1, count = 0;
    for (let y = 1; y < HEIGHT-1; y++) for (let x = 120; x < 200; x++) if (plain[4*(y*WIDTH+x)+1] > 100) { count++; least = Math.min(least,seen[y*WIDTH+x]); }
    assert.ok(count > 10000,'The crease is not lit');
    crease.push(least);
  }
  console.log('  '+mode+' crease keeps '+crease.map(x => (100*x).toFixed(1)+'%').join(', ')+' of its sunlight with the default filter, little and full softness');
  assert.ok(Math.min(...crease.slice(1)) > .97,'The sides of a crease shade each other');

  // Flutes that shade each other. Their light is the same all along them, unless
  // the facets show.
  await setup(view([0,0,12],[0,0,0],.15),flutes(11,67,64,.07,7),mesh(30,11,20),transform(30,[0,0,0],[1,1,1]),
    sun(51,[1,1,1],1,[1,-.55,-.55]));
  const ragged = [];
  for (const softness of [0,.06,.12]) {
    const pixels = decode(await draw('flutes '+softness,{shadow:{size:256,softness}}));
    let sum = 0, count = 0;
    for (let x = 80; x < 240; x++) {
      const column = Array.from({length:120},(_,y) => linear(pixels[4*((y+60)*WIDTH+x)+1])/(.8/Math.PI)); // White light on this material
      const mean = column.reduce((a,b) => a+b)/column.length;
      sum += column.reduce((a,b) => a+(b-mean)**2,0);
      count += column.length;
    }
    ragged.push(100*Math.sqrt(sum/count));
  }
  console.log('  '+mode+' flutes vary by '+ragged.map(v => v.toFixed(2)+'%').join(', ')+' of the sunlight along them with the default filter and softness .06 and .12');
  assert.ok(Math.max(...ragged.slice(1)) < .75*ragged[0],'The facets of the flutes show');

  // A shadow along a row of pixels that crosses the border of the map. It is
  // full inside the bounds and gone outside the map. In between it fades.
  const radius = 1, above = view([0,5,.001],[0,0,0],.6);
  await setup(above,mesh(30,10,20),transform(30,[0,-.1,0],[3,.1,3]),
    mesh(31,10,20),transform(31,[1,2,1.8],[.9,.05,.6]),sun(51,[1,1,1],1,[0,-1,-1]));
  const unit5 = 10*Math.tan(.3)/HEIGHT; // The size of a pixel on the floor
  for (const size of [64,256]) {
    const result = await draw('border '+size,{shadow:{size,softness:99,bounds:{center:[0,0,0],radius}}});
    const seen = sunlight(result), m = result.frame.shadow.matrix, row = [];
    for (let px = 0; px < WIDTH; px++) for (let py = 0; py < HEIGHT; py++) {
      const at = py*WIDTH+px, x = (px+.5-WIDTH/2)*unit5, z = (py+.5-HEIGHT/2)*unit5, q = apply(m,[x,0,z]);
      const inside = (1-Math.max(Math.abs(q[0]),Math.abs(q[1])))*size/2; // texels from the border
      if (inside < -2 && py < HEIGHT/2) assert.equal(seen[at],1,'A shadow outside of the map');
      if (py === Math.round(HEIGHT/2-.2/unit5) && x > .6) row.push({x,inside,light:seen[at]});
    }
    const steps = row.slice(1).map(({light},i) => light-row[i].light), fade = row.filter(r => r.inside > 0 && r.inside < 7);
    console.log('  '+mode+' border of a map of '+size+': fades over '+fade.length+' pixels in steps of at most '+(100*Math.max(...steps)).toFixed(1)+'%');
    assert.ok(row.filter(r => r.x < radius).every(r => r.light < .01),'The shadow inside the bounds is not full');
    assert.ok(Math.min(...steps) > -.01,'The fade is not monotonic');
    assert.ok(Math.max(...steps) < 1.6/fade.length,'The border is hard');
  }
}

// Several lights cast, each into a map of its own. The CPU decides for every
// light on its own which pixels it reaches.
const four = [sun(53,[.6,1,.5],1.1,[-.8,-1,.3]),sun(54,[1,.6,.9],.7,[.1,-1,.9])];
const casting = [52,51,53,54].map(light => ({light,size:SIZE})), list = (...shadow) => ({shadow});
const masked = new Map();
// Both backends and several pictures of the same scene share references.
function remember(key, make) {
  if (!masked.has(key)) masked.set(key,make());
  return masked.get(key);
}
function compareSeveral(name, result, camera) {
  const {frame} = result, paint = mask => remember(frame.shading+mask,() =>
    picture({...frame,sun:frame.sun.map((x,i) => mask>>Math.floor(i/3)&1 ? 0 : x)},camera,WIDTH,HEIGHT));
  const reference = remember(name,() => {
    const {ids} = paint(0), groups = new Map();
    const seen = frame.shadow.map(shadow => remember([shadow.sun,shadow.size,shadow.softness].join(),
      () => shadows({...frame,shadow},camera,ids)));
    for (let at = 0; at < ids.length; at++) {
      if (seen.some(s => s[at] < 0)) continue;
      const mask = seen.reduce((m,s,i) => s[at] ? m : m|1<<frame.shadow[i].sun,0);
      if (!groups.has(mask)) groups.set(mask,[]);
      groups.get(mask).push(at);
    }
    return [...groups].map(([mask,places]) => ({mask,places,colors:paint(mask).colors}));
  });
  const pixels = decode(result), errors = reference.map(({colors,places}) => worst(pixels,colors,places,3));
  const dark = frame.shadow.map(({sun}) =>
    reference.reduce((n,{mask,places}) => n+(mask>>sun&1 ? places.length : 0),0));
  console.log('  '+name+': '+reference.reduce((n,r) => n+r.places.length,0)+' pixels in '+reference.length+
    ' combinations of lights within '+Math.max(...errors).toFixed(2)+' of 255, dark pixels for each light '+dark.join(', '));
  assert.ok(Math.max(...errors) <= 2,name+' differs by '+errors);
  assert.ok(reference.length >= 2**frame.shadow.length/2 && Math.min(...dark) > 300,name+' shows too little');
}
async function checkSeveral(mode, host) {
  const commit = (...records) => host.evaluate((h,b) => h.commit(b),frame(...records).toString('base64'));
  const draw = async (name, options) => {
    const result = await host.evaluate((h,o) => h.draw(o),options);
    if (name) capture(name+'-'+mode,result);
    return result;
  };
  const taken = {};
  await host.evaluate((h,b) => h.commit(b),scene.toString('base64'));
  await commit(...four);
  const [a,b,c,d] = casting;
  const same = async (x, y, name) => assert.ok(decode(await draw('',x)).equals(decode(await draw('',y))),name);
  await same(list(a),{shadow:a},'A list of one differs from one shadow');
  await same(list(),{},'An empty list casts');
  await same(list(a,{...b,casters:[]}),{shadow:a},'A light without casters counts');
  await same(list(a,b,c),list(c,a,b),'The order of the list matters');

  for (const [name,options] of [['two lights',list(a,b)],['three lights, pbr',{shading:'pbr',shadow:[a,b,c]}],
    ['four lights',list(a,b,c,d)],['four lights, pbr',{shading:'pbr',shadow:[a,b,c,d]}],
    ['mixed filters, pbr',{shading:'pbr',shadow:[a,{...b,softness:.1},{light:53,size:512},{...d,softness:.06}]}]]) {
    compareSeveral(name,taken[name] = await draw(name,options),still);
  }
  return taken;
}
async function checkSeveralKept(mode, host) {
  const commit = (...records) => host.evaluate((h,b) => h.commit(b),frame(...records).toString('base64'));
  const draw = options => host.evaluate((h,o) => h.draw(o),options);
  const textures = () => host.evaluate(h => h.textures()), all = 5;
  await host.evaluate((h,b) => h.commit(b),scene.toString('base64'));
  await commit(...four);
  const [a,b,c,d] = casting;

  // One texture for each light, and none when they are off.
  const count = async options => { await draw(options); return (await textures()).split(',').filter(Boolean).length; };
  const rest = await count({});
  for (const lights of [[a],[a,b,c,d],[a,b],[{...a,size:256},b,c],[]]) assert.equal(await count(list(...lights))-rest,lights.length);

  // Each light keeps its map while the others change. Every picture equals that
  // of a new renderer.
  async function expect(name, draws, options, shows = true) {
    const first = await host.evaluate((h,o) => h.probe(o),options);
    assert.deepEqual([first.draws,first.wrong],[draws,0],name+': depth draws and wrong values');
    if (shows) assert.ok(first.changed > 50,name+' changes only '+first.changed+' values');
    assert.deepEqual(await host.evaluate((h,o) => h.probe(o),options),{draws:0,wrong:0,changed:0},name+', repeated');
  }
  await expect('no shadow',0,{},false);
  await expect('first of four',4*all,list(a,b,c,d));
  await commit(orbited.record);
  await expect('orbit',0,list(a,b,c,d));
  await commit(still.record,material(20,[.3,.6,.4],.6,0));
  await expect('material',0,list(a,b,c,d));
  await expect('softness of one',0,list(a,{...b,softness:.1},c,d));
  await expect('without the second',0,list(a,c,d));
  await expect('one left',0,list(d));
  await expect('two more',2*all,list(a,b,d));
  await commit(sun(51,[.4,.5,1],.8,[.8,-.7,.3]));
  await expect('one light turns',all,list(a,b,d));
  await expect('casters of one',1,list({...a,casters:[31]},b,d));
  await expect('size of one',all,list({...a,casters:[31]},{...b,size:512},d));
  await commit(transform(31,[-1.2,1,-.9],[.4,1,.4]));
  await expect('a caster of all moves',1+2*all,list({...a,casters:[31]},{...b,size:512},d));

  await draw(list(a,b,c,d));
  await host.evaluate(h => h.lose());
  await assert.rejects(draw(list(a,b)),/lost/);
  assert.equal(await host.evaluate(h => h.live()),'');
  await host.evaluate(h => h.recreate());
  await expect('recovery',2*all,list(a,b),false);
  // Without the first light, every other one has a new place in the frame.
  await commit(record(11,51));
  await expect('a light is gone',0,list(a),false);

  // Nothing occludes a floor, whatever the number of lights.
  await host.evaluate(h => h.reset());
  await commit(faces(10,2,cube),material(20,[.8,.8,.8],.5,0),mesh(30,10,20),transform(30,[0,0,0],[2.5,.1,2.5]),
    record(7,50,floats(1,1,1,.3)),sun(51,[1,1,1],.5,[1,-.2,.3]),sun(52,[1,1,1],.5,[-.4,-1,.2]),
    sun(53,[1,1,1],.5,[.2,-.4,-1]),sun(54,[1,1,1],.5,[0,-1,0]),view([1,3,7],[0,0,0]).record);
  const open = decode(await draw({}));
  for (const softness of [0,.1]) {
    const shaded = decode(await draw(list(...[a,b,c,d].map(s => ({...s,softness})))));
    assert.ok(worst(shaded,open,[...Array(WIDTH*HEIGHT).keys()]) <= 1,'Four shadows show acne');
  }
  console.log('  '+mode+' keeps one map for each light and redraws only those that change');
}

async function measure(mode, host) {
  const count = 4096, scatter = floats(...Array.from({length:count},(_,i) => [.03,0,0,0, 0,.05,0,0, 0,0,.03,0,
    (i%64)*.12-3.8,.05,Math.floor(i/64)*.12-3.8,1]).flat());
  const nodes = Array.from({length:2048},(_,i) => [mesh(100+i,10,21),
    transform(100+i,[(i%64)*.12-3.8,.05,Math.floor(i/64)*.24-3.8],[.03,.05,.03])]).flat();
  for (const [name,extra] of [['study',[]],['4096 balls',[ball(14,16,24),record(5,35,words(0,14,21,count),scatter)]],['2048 meshes',nodes]]) {
    await host.evaluate((h,b) => { h.reset(); h.commit(b); },scene.toString('base64'));
    if (extra.length) await host.evaluate((h,b) => h.commit(b),frame(...extra).toString('base64'));
    const choices = {off:{},1024:{shadow:{light:52,size:1024}},2048:{shadow:{light:52}},4096:{shadow:{light:52,size:4096}},
      'pbr off':{shading:'pbr'},'pbr toned':{shading:'pbr',toneMapping:'neutral'},'pbr 2048':{shading:'pbr',shadow:{light:52}},
      'pbr 2048 softest':{shading:'pbr',shadow:{light:52,softness:99}},
      // Moving bounds force a depth pass in every frame.
      '2048 redrawn':[0,.5].map(y => ({shadow:{light:52,bounds:{center:[0,y,0],radius:6}}}))};
    const times = await host.evaluate((h,[o,n]) => h.time(o,n,31),[Object.values(choices),extra.length ? 20 : 80]);
    const row = Object.keys(choices).map((label,i) => label+' '+times[i][0].toFixed(3)+' ('+times[i][1].toFixed(3)+')');
    console.log(mode+' '+name+', ms per frame (CPU part): '+row.join(', '));
  }
}

async function check(browser, args) {
  const {build} = createRequire(new URL('package.json',base))('esbuild'), measuring = args.includes('--measure');
  const parts = ['pictures','reuse','acne','soft','several','kept'], named = args.filter(a => a !== '--measure');
  for (const name of named) assert.ok(parts.includes(name),'Unknown part '+name+'. Choose from '+parts.join(', '));
  const wants = name => !named.length || named.includes(name), both = body => Promise.all(['webgl2','webgpu'].map(mode => run(mode,body)));
  const bundle = await build({stdin:{contents:entry,resolveDir:fileURLToPath(base)},
    bundle:true,write:false,metafile:true,target:'es2022',format:'iife',globalName:'fixture'});
  assert.ok(!Object.keys(bundle.metafile.inputs).some(path => path.includes('node_modules')));
  const dir = mkdtempSync(join(tmpdir(),'kern-direct-shadow-')), errors = [];
  async function run(mode, body, width = WIDTH, height = HEIGHT) {
    const page = await browser.newPage({offline:true});
    page.on('pageerror',e => errors.push(e.message));
    page.on('console',m => { if (['error','warning'].includes(m.type())) errors.push(m.text()); });
    try {
      await page.goto(pathToFileURL(join(dir,'index.html')).href);
      await page.addScriptTag({content:bundle.outputFiles[0].text});
      if (mode === 'webgpu' && !await page.evaluate(() => fixture.supported())) return;
      const host = await page.evaluateHandle(([m,w,h]) => fixture.open(m,w,h),[mode,width,height]);
      const result = await body(mode,host);
      await host.evaluate(h => { h.dispose(); h.dispose(); });
      assert.equal(await host.evaluate(h => h.live()),'','Disposal leaves resources');
      return result ?? true;
    } finally { await page.close(); }
  }
  try {
    writeFileSync(join(dir,'index.html'),'<!doctype html><meta charset="utf-8"><title>Direct shadows</title>');
    console.log(browser.browserType().name(),browser.version());
    if (measuring) {
      for (const mode of ['webgl2','webgpu']) await run(mode,measure,1280,720);
      return;
    }
    const available = await run('webgpu',() => true);
    if (process.env.REQUIRE_WEBGPU) assert.ok(available,'This browser has no WebGPU adapter');
    if (!available) console.log('No WebGPU adapter. Only WebGL 2 is checked.');
    if (wants('pictures')) {
      const gl = await run('webgl2',checkPictures), gpu = await run('webgpu',checkPictures);
      for (const name in gpu) {
        const most = worst(decode(gpu[name]),decode(gl[name]),inner(references.get(name).lit.ids));
        console.log('  '+name+' on WebGPU and WebGL 2, penumbras included: worst '+most+' of 255');
        assert.ok(most <= 3,name+' differs between backends by '+most);
      }
    }
    if (wants('reuse')) await both(checkReuse);
    if (wants('acne')) await both(checkAcne);
    if (wants('soft')) await both(checkSoft);
    if (wants('several')) {
      const [gl,gpu] = [await run('webgl2',checkSeveral),await run('webgpu',checkSeveral)];
      for (const name in gpu) {
        const most = worst(decode(gpu[name]),decode(gl[name]),inner(masked.get(gl[name].frame.shading+0).ids));
        console.log('  '+name+' on WebGPU and WebGL 2, penumbras included: worst '+most+' of 255');
        assert.ok(most <= 3,name+' differs between backends by '+most);
      }
    }
    if (wants('kept')) await both(checkSeveralKept);
    assert.deepEqual(errors,[]);
  } finally {
    rmSync(dir,{recursive:true,force:true});
  }
}
await withBrowser(check);
