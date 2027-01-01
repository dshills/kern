// Draw the trees and grass through fixed chunks that std/cull selects for
// each camera. Chunks are uploaded once, so moving the camera writes no
// vertex data, and a nested reflection cannot disturb the main pass.
// The original batches still serve picking and the cached shadow map.
import {InstancedBufferAttribute,InstancedMesh} from 'three/webgpu';
import {openLibrary} from '../../wasm64/host.mjs';

// Layers of one species share their matrices: sprigs, trunk, inner crown.
export const plantingBatches = [
  [2525,2548,2551], [2526,2549,2552], [2527,2550,2553],
  [2625,2648,2651], [2626,2649,2652], [2627,2650,2653],
  [2554], [2654],
];
const chunkSize = 32;
// Above this share of a batch, its single original draw costs less than
// many chunks that skip almost nothing.
const worthwhile = 0.75;
const signatures = {cull_state_bytes:[], cull_prepare:['usize','usize','u32','usize'],
  cull_query:['usize','usize','usize']};
const results = {cull_state_bytes:'u32', cull_prepare:'u32', cull_query:'u32'};

export function createCulling(view, module, target, batches = plantingBatches) {
  const started = performance.now();
  const {scene} = view;
  const library = openLibrary(module,signatures,target,results);
  const offset = n=>target==='wasm64' ? BigInt(n) : n;
  const items = batches.filter(ids=>view.get(ids[0])).map(ids=>{
    const layers = ids.map(id=>view.get(id));
    return {layers,wanted:layers.map(()=>true),count:layers[0].count,chunks:[],
      perInstance:layers.map(m=>m.geometry.index.count/3).reduce((a,b)=>a+b)};
  });
  const stateBytes = Math.ceil(library.call('cull_state_bytes')/16)*16;
  const largest = Math.max(...items.map(b=>b.count));
  // 128 bytes hold the clip matrix, or a local box during setup. A 32-byte
  // report, staging space for matrices and the batch states follow.
  const clip = library.reserve(160+64*largest+stateBytes*items.length);
  const report = clip+offset(128), matrices = clip+offset(160), states = matrices+offset(64*largest);
  const buffer = library.view(clip,128,16).buffer;
  const clipValues = new Float64Array(buffer,Number(clip),16);
  const words = new Uint32Array(buffer,Number(report),8);

  items.forEach((batch,i)=>{
    batch.state = states+offset(stateBytes*i);
    const source = batch.layers[0].instanceMatrix.array;
    const box = batch.layers[0].geometry.boundingBox.clone();
    for (const mesh of batch.layers.slice(1)) {
      if (mesh.count!==batch.count || mesh.instanceMatrix.array.some((x,j)=>x!==source[j])) {
        throw Error('Planting layers have different instances');
      }
      box.union(mesh.geometry.boundingBox);
    }
    new Float32Array(buffer,Number(matrices),source.length).set(source);
    clipValues.set([...box.min.toArray(),...box.max.toArray()]);
    if (library.call('cull_prepare',batch.state,matrices,batch.count,clip)) throw Error('Invalid planting bounds');
    for (let first=0; first<batch.count; first+=chunkSize) {
      const count = Math.min(chunkSize,batch.count-first);
      const poses = new InstancedBufferAttribute(source.slice(first*16,(first+count)*16),16);
      batch.chunks.push(batch.layers.map(layer=>{
        const mesh = new InstancedMesh(layer.geometry,layer.material,count);
        mesh.instanceMatrix = poses;
        mesh.userData.first = first;
        mesh.receiveShadow = layer.receiveShadow;
        mesh.frustumCulled = mesh.matrixAutoUpdate = mesh.visible = false;
        scene.add(mesh);
        return mesh;
      }));
    }
  });
  const stats = {enabled:true,buildMs:performance.now()-started,fallbacks:0,main:null,reflection:null};

  // Outside a render, and in any pass without a perspective camera, only
  // the originals are visible. Never leave chunks showing between passes.
  let replaced = false;
  function restore() {
    if (!replaced) return;
    replaced = false;
    for (const {layers,wanted,chunks} of items) {
      layers.forEach((mesh,i)=>{ mesh.visible = wanted[i]; });
      for (const chunk of chunks) for (const mesh of chunk) mesh.visible = false;
    }
  }
  function select(camera, all) {
    const pass = {instances:0,visible:0,submitted:0,draws:0,baselineDraws:0,
      triangles:0,baselineTriangles:0,groups:0,objects:0,queryMs:0};
    const p = camera.projectionMatrix.elements, v = camera.matrixWorldInverse.elements;
    for (let c=0;c<4;c++) for (let r=0;r<4;r++) {
      let x = 0;
      for (let k=0;k<4;k++) x += p[4*k+r]*v[4*c+k];
      clipValues[4*c+r] = x;
    }
    for (const batch of items) {
      const {layers,wanted,chunks,count,perInstance} = batch;
      if (!wanted.some(Boolean)) continue;
      pass.instances += count;
      pass.baselineDraws += layers.length;
      pass.baselineTriangles += count*perInstance;
      const begin = performance.now();
      const failed = library.call('cull_query',batch.state,clip,report);
      pass.queryMs += performance.now()-begin;
      // A camera that cannot be culled draws the whole batch.
      if (failed) stats.fallbacks++;
      const [visible,submitted,draws,,groups,objects] = failed ? [count,count,0,0,0,0] : words;
      pass.visible += visible;
      pass.groups += groups;
      pass.objects += objects;
      if (!all && (failed || submitted>count*worthwhile)) {
        pass.submitted += count;
        pass.draws += layers.length;
        pass.triangles += count*perInstance;
        continue;
      }
      const shown = all ? chunks.length : draws;
      pass.submitted += all ? count : submitted;
      pass.draws += shown*layers.length;
      pass.triangles += (all ? count : submitted)*perInstance;
      replaced = true;
      for (const mesh of layers) mesh.visible = false;
      chunks.forEach((chunk,k)=>{
        if (all || words[6+(k>>5)]>>>(k&31)&1) chunk.forEach((mesh,i)=>{ mesh.visible = wanted[i]; });
      });
    }
    return pass;
  }

  const before = scene.onBeforeRender, after = scene.onAfterRender;
  let active;
  scene.onBeforeRender = (...args)=>{
    const [renderer,,camera] = args;
    restore();
    before.apply(scene,args);
    for (const {layers,wanted} of items) layers.forEach((mesh,i)=>{ wanted[i] = mesh.visible; });
    if (!camera.isPerspectiveCamera) return;
    const main = camera===view.camera;
    // Show every chunk once per device. Later frames then create no buffers.
    const first = main && active!==renderer;
    if (main) { active = renderer; stats.reflection = null; }
    stats[main ? 'main' : 'reflection'] = select(camera,first);
  };
  // A nested pass runs after the outer one has collected its draws.
  scene.onAfterRender = (...args)=>{
    restore();
    after.apply(scene,args);
  };
  for (const {layers,chunks} of items) layers[0].addEventListener('dispose',()=>{
    for (const chunk of chunks) for (const mesh of chunk) {
      mesh.removeFromParent();
      mesh.dispose();
    }
    chunks.length = 0;
  });
  return {stats};
}
