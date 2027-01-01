// node --test bench/scene/vertex-reuse/vertex-reuse.test.mjs
import {before, test} from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {BASE, METERED, bundle, compareTable, compile, liveTable, load, measureInNode, summarize, summaryTable, trafficTable} from './bench.mjs';
import {WORKLOADS} from './run.mjs';
import {sameWords} from './words.mjs';
import {BACKENDS, FRAMES} from '../uploads/run.mjs';

let wasms, scripts = {}, results;
before(async () => {
  wasms = compile();
  for (const name of METERED) scripts[name] = await bundle(name);
  results = await measureInNode(wasms,scripts);
});

test('results.json and the tables in README.md are current', () => {
  const text = name => readFileSync(new URL(name,import.meta.url),'utf8');
  const saved = JSON.parse(text('results.json')), readme = text('README.md');
  assert.equal(saved.reference,BASE);
  assert.deepEqual(saved.traffic,summarize({traffic:results}).traffic);
  for (const table of [trafficTable(saved.traffic),compareTable(saved.times),liveTable(saved.times),
    summaryTable(saved.times,'draw'),summaryTable(saved.times,'done')]) assert(readme.includes(table),table);
});

// Worked out from the workloads, not from a run.
test('each variant sends what has to change, and only saves vertices', () => {
  const V = 65*65*24, I = 64*64*24, half = 33*33*24, clipped = tick => 64*(32+tick%32)*24;
  const ticks = Array.from({length:FRAMES},(_,i) => i+1), total = f => ticks.reduce((n,t) => n+f(t),0);
  const same = ['hole','clip','sort','resend']; // workloads that send equal vertices
  for (const variant of METERED) for (const backend of BACKENDS) for (const name of WORKLOADS) {
    const {first,rest} = results[variant][backend].scene[name], base = results.base[backend].scene[name], label = [variant,backend,name].join();
    const kept = same.includes(name) && (variant === 'always' || variant === 'gated' && name !== 'resend');
    const vertices = kept ? 0 : name === 'remesh' ? total(t => t%2 ? half : V) : FRAMES*V;
    const indices = ['bend','tail','resend'].includes(name) ? 0 : name === 'clip' ? total(clipped) :
      name === 'remesh' ? total(t => t%2 ? I/4 : I) : FRAMES*I;
    assert.deepEqual([rest.vertices.bytes,rest.vertices.calls],[vertices,kept ? 0 : FRAMES],label);
    assert.deepEqual([rest.indices.bytes,rest.indices.calls],[indices,indices && FRAMES],label);
    // A reused buffer must not hide a change, and nothing else may differ.
    assert.equal(rest.vertices.changed,base.rest.vertices.changed,label);
    assert.deepEqual(first,base.first,label);
    for (const key of ['indices','instances','uniforms']) assert.deepEqual(rest[key],base.rest[key],label);
  }
});

test('a comparison that misses changes is caught', async () => {
  for (const name of ['always','gated']) {
    const {measure,stubCanvas} = load(name,await bundle(name,{stale:true}));
    // ../uploads names workload 5, which changes vertices and indices.
    for (const backend of BACKENDS) await assert.rejects(measure(wasms[1],'batch-node',backend,{canvas:stubCanvas}),/draws stale data/);
  }
});

test('kept vertices get a new layout, and a mesh that returns gets new buffers', async () => {
  for (const name of ['always','gated']) for (const backend of BACKENDS) {
    const {measure,stubCanvas} = load(name,scripts[name]), strides = [];
    const canvas = meter => {
      const canvas = stubCanvas(meter);
      if (backend === 'webgl2') {
        const gl = canvas.getContext('webgl2'), original = gl.vertexAttribPointer;
        gl.vertexAttribPointer = (...args) => { if (args[0] === 0) strides.push(args[4]); return original.apply(gl,args); };
      }
      return canvas;
    };
    // The same 24 numbers are four short vertices or three longer ones.
    const words = Float32Array.from({length:24},(_,i) => i);
    const layout = await measure(wasms[1],'still',backend,{canvas,tamper({objects}, tick) {
      objects.set(1,{...objects.get(1),vertices:words.slice(),stride:tick%2 ? 8 : 6,indices:new Uint32Array(tick%2 ? [0,2,1] : [0,1,2])});
    }});
    assert.deepEqual([layout.rest.vertices.bytes,layout.rest.indices.bytes],[0,FRAMES*12]);
    if (backend === 'webgl2') assert.deepEqual(strides,Array.from({length:FRAMES+1},(_,i) => i%2 ? 32 : 24));

    let node;
    const back = await measure(wasms[1],'still',backend,{canvas:stubCanvas,tamper({objects}, tick) {
      if (tick === 7) { node = objects.get(3); objects.delete(3); }
      if (tick === 9) objects.set(3,node);
    }});
    assert.deepEqual([back.rest.vertices.calls,back.rest.vertices.bytes],[1,65*65*24]);
  }
});

test('the reference keeps its BigUint64Array comparison, whatever the checkout has', () => {
  for (const name of METERED) assert.match(scripts[name],/function sameIndices\([^}]*new BigUint64Array/,name);
});

test('sameWords and the original sameIndices see every bit at every position', () => {
  const {sameIndices} = load('base',scripts.base);
  for (const n of [0,1,3,4,5,8,11]) for (const from of [0,1]) for (const to of [0,1]) {
    const make = at => new Float32Array(n+3).fill(1.5).subarray(at,at+n), a = make(from), b = make(to);
    const words = new Uint32Array(b.buffer,b.byteOffset,n);
    const c = new Uint32Array(a.buffer,a.byteOffset,n);
    assert(sameWords(a,b) && sameIndices(c,words));
    for (let i = 0; i < n; i++) for (const bit of [0,15,31]) {
      words[i] ^= 1<<bit;
      assert(!sameWords(a,b) && !sameIndices(c,words),[n,from,to,i,bit].join());
      words[i] ^= 1<<bit;
    }
  }
  assert(!sameWords(new Float32Array([0]),new Float32Array([-0])));
  assert(sameWords(new Float32Array([NaN]),new Float32Array([NaN])));
  assert(!sameWords(undefined,new Float32Array(2)) && !sameWords(new Float32Array(4),new Float32Array(2)));
});
