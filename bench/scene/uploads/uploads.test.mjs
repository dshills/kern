// node --test bench/scene/uploads/uploads.test.mjs
import {before, test} from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {directFrame} from '../../../examples/web-graphics/direct/frame.mjs';
import {BACKENDS, FRAMES, WORKLOADS, frames, measure} from './run.mjs';
import {compile, measureInNode, serialize, table} from './bench.mjs';
import {createMeter} from './meter.mjs';
import {stubCanvas} from './stub.mjs';

let wasm, results;
before(async () => {
  wasm = compile();
  results = await measureInNode(wasm);
});
const text = name => readFileSync(new URL(name,import.meta.url),'utf8');

test('results.json and the table in README.md are current', () => {
  assert.equal(serialize(results),text('results.json'));
  assert(text('README.md').includes(table(results)));
});

// Worked out from the sizes of the meshes, not from a run.
const VERTICES = 65*65*24, INDICES = 64*64*6*4, PATCH_VERTICES = 9*9*24, PATCH_INDICES = 8*8*6*4, MATRICES = 256*64;
// The bump covers vertices within 2.5 cells. Count patches with such a vertex,
// before or after the move, by visiting every vertex of every patch.
function dirty(tick) {
  const bumps = [tick-1,tick].map(t => [2+t,17+Math.floor(t/2)]);
  let n = 0;
  for (let patch = 0; patch < 64; patch++) {
    let hit = false;
    for (let i = 0; i < 81; i++) {
      const x = 8*(patch%8)+i%9, y = 8*Math.floor(patch/8)+Math.floor(i/9);
      hit ||= bumps.some(([a,b]) => (x-a)**2+(y-b)**2 < 6.25);
    }
    n += hit;
  }
  return n;
}

test('both backends send what the meshes add up to', () => {
  const sent = (count, size) => ({calls:count,bytes:count*size});
  const sizes = ({calls,bytes}) => ({calls,bytes}), ticks = Array.from({length:FRAMES},(_,i) => dirty(i+1));
  const patches = ticks.reduce((a,b) => a+b);
  for (const backend of BACKENDS) for (const {name} of WORKLOADS) {
    const {startup,first,rest,peak} = results[backend][name], label = backend+' '+name;
    const batch = name.startsWith('batch'), split = name === 'bump-patches';
    const mesh = ['resend','rebake','bump-whole','hole'].includes(name) ? FRAMES : 0;
    const check = (part, v, i, m) => assert.deepEqual(['vertices','indices','instances'].map(r => sizes(part[r])),[v,i,m],label);
    check(startup,sent(0,0),sent(0,0),sent(1,64)); // the identity of single meshes
    if (batch) check(first,sent(1,PATCH_VERTICES),sent(1,PATCH_INDICES),sent(1,MATRICES));
    else if (split) check(first,sent(64,PATCH_VERTICES),sent(64,PATCH_INDICES),sent(0,0));
    else check(first,sent(1,VERTICES),sent(1,INDICES),sent(0,0));
    if (split) check(rest,sent(patches,PATCH_VERTICES),sent(0,0),sent(0,0));
    else check(rest,sent(mesh,VERTICES),sent(name === 'hole' ? FRAMES : 0,INDICES),sent(['batch-all','batch-one'].includes(name) ? FRAMES : 0,MATRICES));
    assert.equal(peak,split ? Math.max(...ticks)*PATCH_VERTICES : mesh && VERTICES+(name === 'hole' ? INDICES : 0),label);
    // WebGL 2 allocates storage for each changed buffer, and WebGPU never does.
    assert.equal(rest.storage,backend === 'webgl2' ? split ? patches : mesh + (name === 'hole' ? FRAMES : 0) : 0,label);
  }
});

test('only the workloads that change geometry upload changed words', () => {
  for (const backend of BACKENDS) {
    const changed = name => ['vertices','indices','instances'].map(r => results[backend][name].rest[r].changed);
    for (const name of ['still','camera','resend','transform','batch-node']) assert.deepEqual(changed(name),[0,0,0],name);
    // Two more cells of six indices each frame. Vertex 0 is the 0 of the hole.
    const [a,b,c] = changed('hole');
    assert(!a && !c && b > 0 && b <= FRAMES*2*6*4);
    for (const name of ['rebake','bump-whole','bump-patches']) {
      const [v,i,m] = changed(name);
      assert(v > 0 && !i && !m,name);
    }
    for (const name of ['batch-all','batch-one']) assert(changed(name)[2] > 0 && !changed(name)[0]);
  }
});

const draws = registry => directFrame(registry,640,480,'webgl2').draws;
// The triangles of every drawn mesh, in world space.
function corners(registry) {
  return draws(registry).flatMap(({geometry:{vertices,indices,stride},world:m}) => Array.from(indices,i => {
    const [x,y,z] = vertices.subarray(i*stride);
    return [0,1,2].map(r => m[r]*x+m[r+4]*y+m[r+8]*z+m[r+12]);
  }));
}
function* together(a, b) {
  const other = frames(wasm,b);
  for (const frame of frames(wasm,a)) yield [frame,other.next().value];
}

test('patches show the same surface as one mesh, and none is sent needlessly', () => {
  let old = new Map();
  for (const [{registry:one},{registry:split,tick}] of together('bump-whole','bump-patches')) {
    const sorted = registry => draws(registry).flatMap(({geometry:{vertices,indices}}) => {
      const corner = i => vertices.subarray(6*i,6*i+6).join();
      return Array.from({length:indices.length/3},(_,i) => [0,1,2].map(j => corner(indices[3*i+j])).join());
    }).sort();
    assert.deepEqual(sorted(split),sorted(one),'Frame '+tick);
    const now = new Map(draws(split).map(({geometry}) => [geometry.id,geometry]));
    for (const [id,geometry] of now) if (tick && old.get(id) !== geometry) assert.notDeepEqual(geometry.vertices,old.get(id).vertices);
    old = now;
  }
});

test('a node transform and moved vertices put the mesh in the same place', () => {
  let start;
  for (const [{registry:node,tick},{registry:baked}] of together('transform','rebake')) {
    const a = corners(node), b = corners(baked);
    start ??= a;
    let apart = 0, moved = 0;
    a.forEach((p,i) => p.forEach((x,j) => {
      apart = Math.max(apart,Math.abs(x-b[i][j]));
      moved = Math.max(moved,Math.abs(x-start[i][j]));
    }));
    assert(apart < 1e-6,'Frame '+tick+': '+apart);
    if (tick) assert(moved > tick/256);
  }
});

test('the meter reports data that should have been sent again', async () => {
  for (const backend of BACKENDS) {
    for (const change of [
      registry => { registry.objects.get(1).vertices[100] += 1; },
      registry => { registry.objects.get(1).indices[100] ^= 1; },
      registry => { registry.objects.get(3).matrices[20] += 1; },
    ]) {
      const tamper = (registry, tick) => { if (tick === 7) change(registry); };
      await assert.rejects(measure(wasm,'batch-node',backend,{canvas:stubCanvas,tamper}),/draws stale data/);
    }
  }
});

test('the meter counts partial writes and only words that differ', () => {
  const meter = createMeter(() => {}), gl = stubCanvas(meter).getContext('webgl2'), buffer = gl.createBuffer();
  const sent = () => meter.take().instances;
  gl.bindBuffer(gl.ARRAY_BUFFER,buffer);
  gl.bufferData(gl.ARRAY_BUFFER,new Float32Array([0,1,2,3]),gl.STATIC_DRAW);
  assert.deepEqual(sent(),{calls:1,bytes:16,changed:16});
  gl.bufferSubData(gl.ARRAY_BUFFER,4,new Float32Array([1,5]));
  assert.deepEqual(sent(),{calls:1,bytes:8,changed:4});
  gl.bufferData(gl.ARRAY_BUFFER,new Float32Array([0,1,5,4]),gl.STATIC_DRAW);
  assert.deepEqual(sent(),{calls:1,bytes:16,changed:4});
  gl.bufferData(gl.ARRAY_BUFFER,new Float32Array([0]),gl.STATIC_DRAW);
  assert.deepEqual(sent(),{calls:1,bytes:4,changed:4});
  assert.throws(() => gl.bufferData(gl.ARRAY_BUFFER,64,gl.STATIC_DRAW),/does not know/);
});
