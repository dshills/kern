// Builds the scene, checks its meshes and motion in Node, then draws it with
// the direct renderer in offline desktop Chrome. From the repository root:
//
//   node examples/web-graphics/porcelain/test.mjs [mesh] [motion] [webgpu] [webgl2]
//
// Names select parts, which may run side by side. Without any, all run. Set
// KERN to the absolute path of a compiler to skip building one. Captures go
// to dist/web-graphics/porcelain.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdirSync, readFileSync, writeFileSync} from 'node:fs';
import {join, resolve} from 'node:path';
import {pathToFileURL} from 'node:url';
import {openLibrary} from '../../wasm64/host.mjs';
import {openScene} from '../scene-session.mjs';
import {directFrame} from '../direct/frame.mjs';
import {pick} from '../direct/pick.mjs';

const here = import.meta.dirname, root = resolve(here,'../../..');
const dest = join(root,'dist/web-graphics/porcelain');
mkdirSync(dest,{recursive:true});
const kern = process.env.KERN || join(root,'dist/kern-porcelain');
if (!process.env.KERN) execFileSync('go',['build','-o',kern,'./cmd/kern'],{cwd:root,stdio:'inherit'});
const parts = process.argv.slice(2), known = ['mesh','motion','webgpu','webgl2'];
for (const part of parts) assert.ok(known.includes(part),'Unknown part '+part);
const wants = part => !parts.length || parts.includes(part);
const file = join(dest,['scene',...parts].join('-')+'.wasm');
execFileSync(kern,['build','--target=wasm32','--opt=release','-o',file],{cwd:here,stdio:'inherit'});
const wasm = readFileSync(file);

const size = {width:1440,height:900};
const FORMS = 4, PIECES = 6, NONE = 0xffffffff;
const names = ['Meridian','Oculus','Corolla','Sway'];

function start() {
  const session = openScene(wasm);
  const step = (frame = {}) => {
    const {camera} = session.registry;
    const result = session.step({...size,eye:camera?.eye,target:camera?.target,...frame});
    result.commit();
    return result;
  };
  return {session,step,get registry() { return session.registry; },get objects() { return session.registry.objects; }};
}
const standing = (scene, i) => scene.objects.get(100+i).transform.translation;
const ids = result => result.records.map(r => r.id);

// The quality of a mesh, measured twice: by std/mesh in a module of its own,
// quality/, and here from the lengths of the sides. Both must agree on every
// triangle. Angles are in radians.
const DEGREE = Math.PI/180;
const limits = {height:.01,smallest:3*DEGREE,largest:175*DEGREE,lean:90*DEGREE};
const counted = ['triangles','degenerate','slivers','sharp','blunt','leaning','unchecked'];
const worst = ['height','smallest','largest','lean'];

function openProbe() {
  const file = join(dest,['quality',...parts].join('-')+'.wasm');
  execFileSync(kern,['build','--target=wasm32','--opt=release','-o',file],{cwd:join(here,'quality'),stdio:'inherit'});
  const library = openLibrary(readFileSync(file),{quality_inspect:['usize','u32','usize','u32','usize','usize']},'wasm32',{quality_inspect:'i32'});
  let start, room = 0;
  return (vertices, indices, limits) => {
    const inputs = [new Float64Array(worst.map(k => limits[k])),vertices,indices], at = [];
    let size = 0;
    for (const {byteLength} of [...inputs,{byteLength:8*(11+4*indices.length/3)}]) { at.push(size); size += Math.ceil(byteLength/16)*16; }
    if (size > room) { start = library.reserve(size); room = size; }
    inputs.forEach((a,i) => library.view(start+at[i],a.byteLength,16).set(new Uint8Array(a.buffer,a.byteOffset,a.byteLength)));
    const [l,v,x,out] = at.map(n => start+n);
    assert.equal(library.call('quality_inspect',v,vertices.length/6,x,indices.length,l,out),0,'std/mesh accepts the mesh');
    const values = new Float64Array(library.view(out,size-at[3],16).slice().buffer);
    return {...Object.fromEntries([...counted,...worst].map((k,i) => [k,values[i]])),shapes:values.subarray(11)};
  };
}

// Kahan's formulas for a triangle with sides a >= b >= c, which stay accurate
// for needles. std/mesh uses cross products instead. The brackets matter.
const area = (a, b, c) => Math.sqrt((a+(b+c))*(c-(a-b))*(c+(a-b))*(a+(b-c)))/4;
const angle = (a, b, c) => {  // between sides a and b, opposite c
  if (a < b) [a,b] = [b,a];
  const m = b >= c ? c-(a-b) : b-(a-c);
  return 2*Math.atan(Math.sqrt(((a-b)+c)*m/((a+(b+c))*((a-c)+b))));
};
const unit = n => { const l = Math.hypot(...n); return n.map(x => x/l); };
const between = (u, v) => 2*Math.atan2(Math.hypot(...u.map((x,r) => x-v[r])),Math.hypot(...u.map((x,r) => x+v[r])));

function measure(vertices, indices, limits) {
  const q = {triangles:indices.length/3,degenerate:0,slivers:0,sharp:0,blunt:0,leaning:0,unchecked:0,
    height:1,smallest:Math.PI,largest:0,lean:0,shapes:new Float64Array(4*indices.length/3).fill(-1)};
  for (let t = 0; t < q.triangles; t++) {
    const c = [...indices.subarray(3*t,3*t+3)], at = c.map(n => [...vertices.subarray(6*n,6*n+3)]);
    const [x,y,z] = at.map((p,k) => Math.hypot(...p.map((v,r) => v-at[(k+1)%3][r]))).sort((a,b) => b-a);
    const height = 2*area(x,y,z)/x**2;
    if (!(height > 2**-20)) { q.degenerate++; continue; }
    const smallest = angle(x,y,z), largest = angle(y,z,x);
    const [e,f] = [1,2].map(k => at[k].map((v,r) => v-at[0][r]));
    const face = unit([e[1]*f[2]-e[2]*f[1],e[2]*f[0]-e[0]*f[2],e[0]*f[1]-e[1]*f[0]]);
    const normals = c.map(n => [...vertices.subarray(6*n+3,6*n+6)]);
    const lean = Math.max(...normals.map(n => between(face,unit(n))));
    q.shapes.set([height,smallest,largest,lean],4*t);
    if (height < limits.height) q.slivers++;
    if (smallest < limits.smallest) q.sharp++;
    if (largest > limits.largest) q.blunt++;
    if (lean > limits.lean) q.leaning++;
    q.height = Math.min(q.height,height);
    q.smallest = Math.min(q.smallest,smallest);
    q.largest = Math.max(q.largest,largest);
    q.lean = Math.max(q.lean,lean);
  }
  return q;
}

function compare(name, kern, js) {
  for (const k of counted) assert.equal(kern[k],js[k],`${name}: std/mesh and this test count ${k} alike`);
  for (const k of worst) assert.ok(Math.abs(kern[k]-js[k]) < 1e-7,`${name}: ${k} is ${kern[k]} in std/mesh and ${js[k]} here`);
  let apart = 0;
  for (const [i,x] of js.shapes.entries()) apart = Math.max(apart,Math.abs(x-kern.shapes[i]));
  assert.ok(apart < 1e-7,`${name}: a triangle differs by ${apart}`);
  return apart;
}

// Setup, and the meshes it makes.
if (wants('mesh')) {
  const inspect = openProbe();
  // Three slivers that Corolla once had, in line along a crease inside a
  // petal. They keep the comparison honest now that no mesh has any.
  const slivers = new Float32Array([
    [-0.257323414,0.471889228,0.0369525664],[-0.267287076,0.494888574,0.0357176252],
    [-0.268844545,0.498821378,0.0354800262],[-0.268901616,0.498794019,0.0352341272],
    [-0.266678095,0.493547082,0.0358147882],[-0.275288373,0.513237715,0.03468775],
  ].flatMap(p => [...p,0,-1,0]));
  const three = new Uint32Array([0,1,4,2,4,1,3,5,2]), degree = {...limits,smallest:DEGREE};
  const known = inspect(slivers,three,degree);
  compare('The old slivers',known,measure(slivers,three,degree));
  assert.equal(known.sharp,3);
  const angles = [0,1,2].map(t => known.shapes[4*t+1]/DEGREE);
  console.log(`The old slivers of Corolla: ${angles.map(a => a.toFixed(3)).join(', ')} degrees`);
  [.086,.739,.920].forEach((a,t) => assert.ok(Math.abs(angles[t]-a) < .001));
  const scene = start(), before = performance.now(), result = scene.step();
  const setup = performance.now()-before;
  const {stats} = directFrame(scene.registry,size.width,size.height,'webgl2');
  console.log(`wasm ${wasm.length} bytes, setup ${setup.toFixed(0)} ms, frame ${result.bytes} bytes, `
    +`${stats.triangles} triangles in ${stats.draws} draws`);
  assert.ok(result.bytes < 0.9*16777216,'the setup frame is close to the protocol limit');
  assert.ok(stats.triangles > 2e5);
  for (const [i,name] of names.entries()) {
    let triangles = 0, against = 0, flat = 0, thin = 0, folded = 0, apart = 0;
    const total = {...Object.fromEntries(counted.map(k => [k,0])),height:1,smallest:Math.PI,largest:0};
    for (let j = 0; j < PIECES; j++) {
      const {vertices:v, indices} = scene.objects.get(200+10*i+j);
      const q = inspect(v,indices,limits);
      apart = Math.max(apart,compare(`${name} piece ${j}`,q,measure(v,indices,limits)));
      for (const k of counted) total[k] += q[k];
      for (const k of ['height','smallest']) total[k] = Math.min(total[k],q[k]);
      total.largest = Math.max(total.largest,q.largest);
      // An edge used once may only lie on the cut between two pieces, which is
      // level. Any other is a hole.
      const uses = new Map(), facing = new Map();
      let low = Infinity, high = -Infinity;
      for (let k = 1; k < v.length; k += 6) { low = Math.min(low,v[k]); high = Math.max(high,v[k]); }
      for (let t = 0; t < indices.length; t += 3) {
        const c = [0,1,2].map(k => indices[t+k]), at = c.map(n => [...v.subarray(6*n,6*n+3)]);
        for (let k = 0; k < 3; k++) {
          const a = c[k], b = c[(k+1)%3], key = Math.min(a,b)*v.length+Math.max(a,b);
          uses.set(key,(uses.get(key) ?? 0)+(a < b ? 1 : -1));
        }
        const [e,f] = [1,2].map(k => at[k].map((x,r) => x-at[0][r]));
        const n = [e[1]*f[2]-e[2]*f[1],e[2]*f[0]-e[0]*f[2],e[0]*f[1]-e[1]*f[0]], area = Math.hypot(...n)/2;
        triangles++;
        if (area < 1e-8) { flat++; continue; }
        // The smallest angle lies between the two longest sides.
        const sides = at.map((p,k) => Math.hypot(...p.map((x,r) => x-at[(k+1)%3][r]))).sort((a,b) => b-a);
        if (2*area < Math.sin(Math.PI/180)*sides[0]*sides[1]) thin++;
        // Neighbours more than a right angle apart are folded over, level or not.
        for (let k = 0; k < 3; k++) {
          const a = c[k], b = c[(k+1)%3], key = Math.min(a,b)*v.length+Math.max(a,b), other = facing.get(key);
          if (!other) facing.set(key,n);
          else if (n[0]*other[0]+n[1]*other[1]+n[2]*other[2] < 0) folded++;
        }
        // Shading may lean a normal down, but never sideways: seen from above,
        // it points the way the clay faces.
        const mean = [0,2].map(k => c.reduce((sum,m) => sum+v[6*m+3+k],0));
        const level = Math.hypot(n[0],n[2])/(2*area);
        if (level > .5 && Math.hypot(...mean) > .5 && n[0]*mean[0]+n[2]*mean[1] < 0) against++;
      }
      let open = 0;
      for (const [key,sum] of uses) {
        if (!sum) continue;
        const y = v[6*Math.floor(key/v.length)+1];
        if (Math.min(y-low,high-y) > .07) open++;
      }
      assert.equal(open,0,`${name} piece ${j} has ${open} open edges away from its cuts`);
    }
    console.log(`${name}: ${triangles} triangles, ${against} turned against their normals, ${flat} below 1e-8 area, `
      +`${thin} with an angle below 1 degree, ${folded} edges folded over`);
    console.log(`  std/mesh: angles from ${(total.smallest/DEGREE).toFixed(3)} to ${(total.largest/DEGREE).toFixed(1)} degrees, least height ${total.height.toFixed(4)}, `
      +`${total.degenerate} degenerate, ${total.slivers} slivers, ${total.sharp} sharp, ${total.blunt} blunt, ${total.unchecked} unchecked, `
      +`${total.leaning} shaded from behind; within ${apart.toExponential(1)} of the check here`);
    assert.equal(total.triangles,triangles);
    // Dimmed normals turn to the ground on purpose, so leaning is only compared.
    for (const k of ['degenerate','slivers','sharp','blunt','unchecked']) assert.equal(total[k],0,`${name} has ${total[k]} triangles counted as ${k}`);
    assert.equal(against,0,`${name} has normals that disagree with its surface`);
    assert.equal(flat,0,`${name} has faces below 1e-8 area`);
    assert.ok(thin < triangles*.0001,`${name} has slivers`);
    assert.equal(folded,0,`${name} has faces folded over each other`);
  }
  // Looking down into the mouth finds the floor inside, not a lid.
  const down = {eye:[.05,8,0],target:[0,0,0]};
  for (let i = 0; i < FORMS; i++) {
    const [x,,z] = standing(scene,i), {translation:[,stand]} = scene.objects.get(130+i).transform;
    const camera = {...scene.registry.camera,eye:[x+.02,8,z],target:[x,0,z],fov:.01,near:.01};
    assert.equal(Math.floor((pick({objects:scene.objects,camera},100,100,0,0).id-300)/10),i,`${names[i]} is under the camera`);
    // The passage of Oculus crosses the middle below 1.4. Nothing is above it.
    const lid = pick({objects:scene.objects,camera:{...camera,far:8-stand-1.4}},100,100,0,0);
    assert.equal(lid.id,0,`${names[i]} is open at the top`);
  }
  // Oculus can be seen through: a ray along its eye meets no clay.
  const oculus = new Map([...scene.objects].filter(([id]) => id === 1 || id === 101 || id === 131 || id >= 210 && id < 216 || id >= 310 && id < 316 || id === 141));
  const [x,,z] = standing(scene,1), y = scene.objects.get(131).transform.translation[1]+.96;
  const through = {...scene.registry.camera,eye:[x,y,z+6],target:[x,y,z],fov:.01,near:.01};
  assert.equal(pick({objects:oculus,camera:through},100,100,0,0).id,0,'Oculus has a way through');
  assert.notEqual(pick({objects:oculus,camera:{...through,eye:[x,y-.5,z+6],target:[x,y-.5,z]}},100,100,0,0).id,0);
  scene.session.dispose();
}

// Picks and motion.
if (wants('motion')) {
  const scene = start();
  scene.step();
  const front = standing(scene,0);
  // An idle frame sends four transforms and nothing else.
  assert.deepEqual(ids(scene.step({delta:1/60})),[130,131,132,133]);
  // A miss and the floor change nothing.
  assert.deepEqual(ids(scene.step({delta:0,pick:{id:0,instance:NONE}})),[]);
  assert.deepEqual(ids(scene.step({delta:0,pick:{id:12,instance:NONE}})),[]);
  for (const [i,id] of [[2,322],[1,121],[3,333],[0,300]]) {
    scene.step({delta:1/60,pick:{id,instance:NONE}});
    const times = [];
    let last = standing(scene,i), longest = 0;
    for (let k = 0; k < 180; k++) {
      const before = performance.now();
      scene.step({delta:1/60});
      times.push(performance.now()-before);
      const at = standing(scene,i);
      longest = Math.max(longest,Math.hypot(...at.map((x,r) => x-last[r])));
      last = at;
      // No two plinths may meet on the way.
      for (let a = 0; a < FORMS; a++) for (let b = 0; b < a; b++) {
        const gap = Math.hypot(...standing(scene,a).map((x,r) => x-standing(scene,b)[r]));
        assert.ok(gap > 1.9,`${names[a]} and ${names[b]} come within ${gap.toFixed(2)}`);
      }
    }
    last.forEach((x,r) => assert.ok(Math.abs(x-front[r]) < 1e-5,`${names[i]} arrives at the front`));
    times.sort((a,b) => a-b);
    console.log(`${names[i]} to the front: step ${times[90].toFixed(2)} ms median, ${times.at(-1).toFixed(2)} ms longest, moves ${longest.toFixed(3)} a frame at most`);
    assert.ok(longest < .2);
  }
  // The front vessel changes glaze instead, gradually or at once.
  const tint = () => scene.objects.get(140).color.join();
  const first = tint();
  scene.step({delta:1/60,pick:{id:301,instance:NONE}});
  for (let k = 0; k < 60; k++) scene.step({delta:1/60});
  const second = tint();
  assert.notEqual(second,first);
  for (let k = 0; k < 4; k++) scene.step({delta:0,pick:{id:301,instance:NONE}});
  assert.equal(tint(),first,'five glazes, then the first again');
  scene.step({delta:0,pick:{id:330,instance:NONE}});
  standing(scene,3).forEach((x,r) => assert.ok(Math.abs(x-front[r]) < 1e-5,'a paused pick arrives at once'));
  scene.session.dispose();
}
const modes = ['webgpu','webgl2'].filter(wants);
if (!modes.length) process.exit();

// Pictures. The page is this test's own: one canvas and no controls.
const {build} = await import('esbuild');
const {withBrowser} = await import('../test/launch.mjs');
const source = `
import {openScene} from '../scene-session.mjs';
import {directFrame} from '../direct/frame.mjs';
import {pick} from '../direct/pick.mjs';
import {createRenderer} from '../direct/renderer.mjs';
globalThis.pixels = async data => {
  const image = new Image();
  image.src = 'data:image/png;base64,'+data;
  await image.decode();
  const c = new OffscreenCanvas(image.width,image.height).getContext('2d');
  c.drawImage(image,0,0);
  return c.getImageData(0,0,image.width,image.height);
};
globalThis.begin = async mode => {
  const {canvas, renderer} = await createRenderer(mode);
  const before = performance.now();
  const session = openScene(Uint8Array.from(atob(SCENE),c => c.charCodeAt(0)));
  const times = {};
  const fit = () => { canvas.width = innerWidth*devicePixelRatio; canvas.height = innerHeight*devicePixelRatio; };
  fit();
  document.body.append(canvas);
  const shape = () => ({width:canvas.width,height:canvas.height});
  globalThis.step = (delta, pick, view) => {
    const {camera} = session.registry;
    session.step({...shape(),delta,pick,eye:camera?.eye,target:camera?.target}).commit();
    draw(view);
  };
  globalThis.draw = view => {
    fit();
    const {objects, environment, camera} = session.registry;
    renderer.draw(directFrame({objects,environment,camera:{...camera,...view}},canvas.width,canvas.height,renderer.backend));
  };
  globalThis.hit = (x, y) => pick(session.registry,canvas.width,canvas.height,x,y);
  step(0);
  times.start = performance.now()-before;
  // Steps and draws submitted back to back, without waiting for the display.
  globalThis.measure = (count, first) => {
    const all = [];
    for (let i = 0; i < count; i++) { const t = performance.now(); step(1/60,i ? undefined : first); all.push(performance.now()-t); }
    return all.sort((a,b) => a-b);
  };
  globalThis.play = count => new Promise(done => {
    const gaps = [];
    let last;
    requestAnimationFrame(function tick(now) {
      if (last !== undefined) gaps.push(now-last);
      last = now;
      step(1/60);
      gaps.length < count ? requestAnimationFrame(tick) : done(gaps.sort((a,b) => a-b));
    });
  });
  return {backend:renderer.backend,...times};
};`;
const bundle = await build({stdin:{contents:source,resolveDir:here},bundle:true,write:false,format:'iife',target:'es2022',
  define:{SCENE:JSON.stringify(wasm.toString('base64')),TESTING:'false'}});
const page = join(dest,['smoke',...parts].join('-')+'.html');
writeFileSync(page,`<!doctype html><meta charset="utf-8"><title>Porcelain smoke test</title>
<style>body{margin:0;background:rgb(33 43 59)}canvas{display:block;width:100vw;height:100vh}</style>
<script>${bundle.outputFiles[0].text.replaceAll('</script','<\\/script')}</script><body></body>`);

await withBrowser(async browser => {
  const pictures = {};
  for (const mode of modes) {
    const tab = await browser.newPage({viewport:size,offline:true});
    const errors = [], requests = [];
    tab.on('pageerror',e => errors.push(e.message));
    tab.on('console',m => { if (m.type() === 'error') errors.push(m.text()); });
    tab.on('request',r => { if (!/^(file|data):/.test(r.url())) requests.push(r.url()); });
    await tab.goto(pathToFileURL(page).href);
    const begun = await tab.evaluate(mode => begin(mode),mode);
    assert.equal(begun.backend,mode);
    const gpu = await tab.evaluate(async mode => {
      if (mode === 'webgpu') {
        const {vendor,architecture,description} = (await navigator.gpu.requestAdapter()).info;
        return [vendor,architecture,description].filter(Boolean).join(' ');
      }
      const gl = new OffscreenCanvas(1,1).getContext('webgl2');
      return gl.getParameter(gl.getExtension('WEBGL_debug_renderer_info')?.UNMASKED_RENDERER_WEBGL ?? gl.RENDERER);
    },mode);
    console.log(`${mode} on ${gpu}`);
    const shot = async name => {
      await tab.evaluate(() => new Promise(done => requestAnimationFrame(() => { draw(); requestAnimationFrame(done); })));
      const image = await tab.screenshot({path:join(dest,`${mode}-${name}.png`)});
      return image.toString('base64');
    };
    const first = pictures[mode] = await shot('0-meridian');
    // The floor meets the background without an edge.
    const {corners,bright} = await tab.evaluate(async data => {
      const p = await pixels(data);
      let bright = 0;
      for (let i = 0; i < p.data.length; i += 4) if (p.data[i] > 170) bright++;
      return {bright,corners:[[4,4],[720,4],[1435,4],[4,380],[1435,380]].map(([x,y]) => [...p.data.subarray(4*(y*p.width+x),4*(y*p.width+x)+3)])};
    },first);
    for (const corner of corners) {
      corner.forEach((c,i) => assert.ok(Math.abs(c-[33,43,59][i]) <= 2,`${mode} has ${corner} at the edge`));
    }
    assert.ok(bright > 8000,`${mode} draws ${bright} bright pixels`);
    await tab.evaluate(() => { for (let i = 0; i < 90; i++) step(.1); });
    await shot('0-meridian-turned');
    // A real click position, through the picker and into Kern.
    const hit = await tab.evaluate(() => {
      for (let x = .1; x < 1; x += .02) { const h = hit(x,.1); if (h.id >= 310 && h.id < 316) return h; }
    });
    assert.ok(hit,'Oculus can be tapped');
    await tab.evaluate(h => step(0,h),hit);
    await shot('1-oculus');
    await tab.evaluate(() => step(0,{id:322}));
    await shot('2-corolla');
    await tab.evaluate(() => step(0,{id:332}));
    await shot('3-sway');
    await tab.evaluate(() => step(0,{id:332}));
    await shot('4-glaze');
    await tab.evaluate(() => { step(1/60,{id:300}); for (let i = 0; i < 45; i++) step(1/60); });
    await shot('5-glide');
    const glide = await tab.evaluate(() => measure(60,{id:322})), idle = await tab.evaluate(() => measure(60));
    const gaps = await tab.evaluate(() => play(60));
    const mid = a => a[a.length>>1].toFixed(2), most = a => a.at(-1).toFixed(2);
    console.log(`${mode}: first picture ${begun.start.toFixed(0)} ms; CPU per frame gliding ${mid(glide)} ms median, `
      +`${most(glide)} longest; idle ${mid(idle)}, ${most(idle)}; ${mid(gaps)} ms between frames, ${most(gaps)} longest`);
    assert.deepEqual(errors,[]);
    assert.deepEqual(requests,[]);
    if (pictures.webgpu && pictures.webgl2) {
      const mean = await tab.evaluate(async pair => {
        const [a,b] = await Promise.all(pair.map(async data => (await pixels(data)).data));
        return a.reduce((sum,x,i) => sum+Math.abs(x-b[i]),0)/a.length;
      },[pictures.webgpu,pictures.webgl2]);
      console.log(`The backends differ by ${mean.toFixed(3)} of 255 on average`);
      assert.ok(mean < 1);
    }
    await tab.close();
  }
},[]);
console.log('Captures: '+dest);
