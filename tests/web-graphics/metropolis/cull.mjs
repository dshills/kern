// Run after building Metropolis for the requested target:
// node tests/web-graphics/metropolis/cull.mjs [--target wasm64]
// Check the planting culler against real vertices and an independent scan,
// then its hand-off between main, reflection, shadow and picking passes.
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {parseArgs} from 'node:util';
import {openScene} from '../../../examples/web-graphics/scene-session.mjs';
import {createSceneView} from '../../../examples/web-graphics/scene-view.mjs';
import {createCulling,plantingBatches} from '../../../examples/web-graphics/metropolis/culling.mjs';

const {values:{target}} = parseArgs({options:{target:{type:'string',default:'wasm32'}}});
assert.ok(['wasm32','wasm64'].includes(target));
const suffix = target==='wasm64' ? '64' : '';
const dir = new URL('../../../dist/web-graphics/metropolis/',import.meta.url);
const scene = readFileSync(new URL('metropolis'+suffix+'.wasm',dir));
const library = new WebAssembly.Module(readFileSync(new URL('metropolis-cull'+suffix+'.wasm',dir)));
const ids = plantingBatches.flat();

function open(seed) {
  const session = openScene(scene,{target,profile:'MET1',seed}), view = createSceneView();
  const step = session.step({width:1440,height:900});
  view.apply(step.records);
  step.commit();
  session.dispose();
  view.camera.aspect = 1.6;
  view.camera.updateProjectionMatrix();
  return view;
}
function look(camera, eye, aim) {
  camera.position.fromArray(eye);
  camera.lookAt(...aim);
  camera.updateMatrixWorld();
}
// Original index of each instance that the scene would draw now, per layer.
function drawn(view, id) {
  const original = view.get(id), list = [];
  view.scene.traverseVisible(mesh=>{
    if (mesh.geometry!==original.geometry || mesh.material!==original.material || !mesh.isInstancedMesh) return;
    const first = mesh.userData.first ?? 0;
    // The crown meshes of both banks share geometry and material.
    const a = mesh.instanceMatrix.array, b = original.instanceMatrix.array;
    if (mesh.count+first>original.count || a.some((x,i)=>x!==b[first*16+i])) return;
    for (let i=0;i<mesh.count;i++) list.push(first+i);
  });
  return list.sort((a,b)=>a-b);
}

// The library's documented result: 0.1 m of padding, four side planes and
// clip w between 0.01 and 20,000. Written without any Kern geometry code.
function expected(view, batch, clip) {
  const layers = batch.map(id=>view.get(id));
  const box = layers[0].geometry.boundingBox.clone();
  for (const mesh of layers) box.union(mesh.geometry.boundingBox);
  const row = r=>[0,1,2,3].map(c=>clip[4*c+r]);
  const w = row(3), planes = [0,1].flatMap(r=>[1,-1].map(s=>row(r).map((x,c)=>w[c]+s*x)));
  planes.push([w[0],w[1],w[2],w[3]-.01],[-w[0],-w[1],-w[2],20000-w[3]]);
  const m = layers[0].instanceMatrix.array, visible = [];
  const min = box.min.toArray(), max = box.max.toArray();
  for (let i=0;i<layers[0].count;i++) {
    const center = [], half = [];
    for (let r=0;r<3;r++) {
      center[r] = m[16*i+12+r];
      half[r] = .1;
      for (let c=0;c<3;c++) {
        center[r] += m[16*i+4*c+r]*(min[c]+max[c])/2;
        half[r] += Math.abs(m[16*i+4*c+r])*(max[c]-min[c])/2;
      }
    }
    if (planes.every(p=>p[3]+[0,1,2].reduce((s,k)=>s+p[k]*center[k]+Math.abs(p[k])*half[k],0)>=0)) visible.push(i);
  }
  return visible;
}

// No vertex of a skipped plant may land inside the real clip volume. This
// visits millions of vertices, so keep it free of allocation.
function checkSkipped(view, id, kept, e) {
  const mesh = view.get(id), m = mesh.instanceMatrix.array;
  const {array,stride} = mesh.geometry.attributes.position.data;
  const {near,far} = view.camera;
  for (let i=0;i<mesh.count;i++) {
    if (kept.has(i)) continue;
    const o = 16*i;
    for (let k=0;k<array.length;k+=stride) {
      const a = array[k], b = array[k+1], c = array[k+2];
      const x = m[o]*a+m[o+4]*b+m[o+8]*c+m[o+12];
      const y = m[o+1]*a+m[o+5]*b+m[o+9]*c+m[o+13];
      const z = m[o+2]*a+m[o+6]*b+m[o+10]*c+m[o+14];
      const w = e[3]*x+e[7]*y+e[11]*z+e[15];
      if (w>=near && w<=far && Math.abs(e[0]*x+e[4]*y+e[8]*z+e[12])<=w &&
          Math.abs(e[1]*x+e[5]*y+e[9]*z+e[13])<=w) assert.fail('culled a visible vertex of '+id+' #'+i);
    }
  }
}

const shots = {
  home:[[188,454,729],[0,8,66]], central:[[68,99,85],[0,1.5,-60]], north:[[68,99,-275],[0,1.5,-420]],
  park:[[101,3,39],[84,2,10]], river:[[10,18,70],[5,-6,-21]], away:[[900,40,800],[2000,40,1800]],
};
let seed = 1;
const random = ()=>(seed = Math.imul(seed,48271)>>>0)/2**32;
const poses = Object.values(shots);
for (let i=0;i<60;i++) {
  const eye = [random()*2000-1000,2+random()*random()*700,random()*1500-750];
  poses.push([eye,[eye[0]+random()*200-100,eye[1]-random()*90,eye[2]+random()*200-100]]);
}
const renderer = {};
let partial = 0;
for (const citySeed of [42,0,4294967295]) {
  const view = open(citySeed), culling = createCulling(view,library,target);
  const {scene:root,camera,pick} = view, {stats} = culling;
  const total = plantingBatches.reduce((n,[id])=>n+view.get(id).count,0);
  const all = new Map(ids.map(id=>[id,Array.from({length:view.get(id).count},(_,i)=>i)]));
  const canonical = ()=>{ for (const id of ids) {
    assert.ok(view.get(id).visible);
    assert.equal(drawn(view,id).length,view.get(id).count,'chunk left behind');
  } };
  canonical();
  // The first frame on a device uploads every chunk.
  look(camera,...shots.away);
  root.onBeforeRender(renderer,root,camera,null);
  for (const id of ids) {
    assert.equal(view.get(id).visible,false);
    assert.deepEqual(drawn(view,id),all.get(id));
  }
  root.onAfterRender(renderer,root,camera,null);
  canonical();

  for (const pose of poses) {
    look(camera,...pose);
    const clip = camera.projectionMatrix.clone().multiply(camera.matrixWorldInverse).elements;
    root.onBeforeRender(renderer,root,camera,null);
    const main = {...stats.main};
    let visible = 0, submitted = 0, draws = 0, triangles = 0;
    for (const batch of plantingBatches) {
      const exact = expected(view,batch,clip), chunks = new Set(exact.map(i=>i>>5));
      const count = view.get(batch[0]).count;
      const chunked = all.get(batch[0]).filter(i=>chunks.has(i>>5));
      const whole = chunked.length>.75*count, want = whole ? all.get(batch[0]) : chunked;
      if (!whole) partial++;
      visible += exact.length;
      submitted += want.length;
      draws += batch.length*(whole ? 1 : chunks.size);
      for (const id of batch) {
        const got = drawn(view,id);
        assert.deepEqual(got,want,'wrong instances of '+id);
        triangles += got.length*view.get(id).geometry.index.count/3;
        if (got.length<count) checkSkipped(view,id,new Set(got),clip);
      }
    }
    assert.deepEqual([main.instances,main.visible,main.submitted,main.draws,main.triangles],[total,visible,submitted,draws,triangles]);
    assert.equal(main.baselineDraws,ids.length);
    assert.ok(main.triangles<=main.baselineTriangles);

    // Three renders shadows and the mirror after collecting the main pass.
    const shadow = view.get(1201).shadow.camera;
    root.onBeforeRender(renderer,root,shadow,null);
    canonical();
    root.onAfterRender(renderer,root,shadow,null);
    const mirror = camera.clone();
    const flip = p=>[p[0],-.5-p[1],p[2]];
    look(mirror,flip(pose[0]),flip(pose[1]));
    const side = mirror.projectionMatrix.clone().multiply(mirror.matrixWorldInverse).elements;
    // Any oblique near plane only changes the third row.
    for (const k of [2,6,10,14]) mirror.projectionMatrix.elements[k] = random()-.5;
    root.onBeforeRender(renderer,root,mirror,null);
    assert.equal(stats.reflection.visible,plantingBatches.reduce((n,b)=>n+expected(view,b,side).length,0));
    root.onAfterRender(renderer,root,mirror,null);
    root.onAfterRender(renderer,root,camera,null);
    canonical();
    assert.deepEqual({...stats.main},main,'nested pass changed the main result');
  }

  // Picks return the original batch and instance, as they do without culling.
  const plain = open(citySeed);
  let plants = 0;
  for (const pose of [shots.park,shots.river,shots.central]) {
    look(camera,...pose);
    look(plain.camera,...pose);
    for (let i=0;i<12;i++) {
      const at = [random()*2-1,random()*1.6-.9], hit = pick(...at);
      assert.deepEqual(hit,plain.pick(...at));
      if (ids.includes(hit.id)) plants++;
    }
  }
  assert.ok(plants,'no pick reached the planting');

  // A paused focus redraws once. A new device uploads the chunks again.
  // Meshes hidden by the application, as distant grass is, stay hidden.
  const frame = device=>{
    root.onBeforeRender(device,root,camera,null);
    const shown = drawn(view,2554).length;
    root.onAfterRender(device,root,camera,null);
    return [stats.main.submitted,shown];
  };
  look(camera,...shots.north);
  const [north] = frame(renderer);
  look(camera,...shots.park);
  assert.notEqual(frame(renderer)[0],north);
  const other = {};
  assert.equal(frame(other)[0],total);
  assert.ok(frame(other)[0]<total);
  view.get(2554).visible = view.get(2654).visible = false;
  assert.equal(frame(other)[1],0);
  assert.equal(stats.main.instances,total-view.get(2554).count-view.get(2654).count);
  assert.equal(view.get(2554).visible,false);
  view.get(2554).visible = true;
  assert.ok(frame(other)[1]>0);
  // A camera without a usable projection draws everything.
  camera.projectionMatrix.elements.fill(0);
  assert.ok(frame(other)[1]===view.get(2554).count && stats.fallbacks>0);

  const live = new Set();
  root.traverse(mesh=>{
    if (mesh.userData.first===undefined) return;
    live.add(mesh);
    mesh.addEventListener('dispose',()=>live.delete(mesh));
  });
  assert.ok(live.size>ids.length);
  view.dispose();
  plain.dispose();
  assert.equal(live.size,0);
  assert.equal(root.children.length,0);
}
assert.ok(partial>100,'too few partially culled batches');
console.log(target,'planting culling passed,',3*poses.length,'cameras,',partial,'chunked batches');
