import {test} from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {encodeInput, SceneRegistry} from '../../examples/web-graphics/scene-protocol.mjs';
import {openScene} from '../../examples/web-graphics/scene-session.mjs';
import {camera, triangle, material, transform, record, frame, words, floats,
  matrices, vectors, writerFrame, texture, mapped} from './protocol-fixtures.mjs';

function setup(bytes = writerFrame(0)) {
  const r = new SceneRegistry({assets: [1]});
  r.stage(bytes).commit();
  return r;
}

function changed(bytes, offset, value, float = false) {
  const copy = Buffer.from(bytes);
  if (float) copy.writeFloatLE(value, offset);
  else copy.writeUInt32LE(value, offset);
  return copy;
}

function reject(r, bytes, description) {
  const {objects, camera, retainedBytes} = r;
  assert.throws(() => r.stage(bytes), {code:'FRAME'}, description);
  assert.equal(r.objects, objects);
  assert.equal(r.camera, camera);
  assert.equal(r.retainedBytes, retainedBytes);
}

// The op 13 record of a frame that replaces geometry 2, without its header.
const uvGeometry = [writerFrame(6).subarray(16)];

test('independent checked-in byte vectors', () => {
  const saved = JSON.parse(readFileSync(new URL('protocol-vectors.json', import.meta.url)));
  const fixture = vectors();
  const r = new SceneRegistry();
  for (const group of ['valid', 'rejected']) {
    assert.deepEqual(Object.keys(fixture[group]), Object.keys(saved[group]));
    for (const [name, hex] of Object.entries(saved[group])) {
      const bytes = Buffer.from(hex, 'hex');
      assert.deepEqual(bytes, fixture[group][name]);
      if (group === 'valid') r.stage(bytes).commit();
      else reject(r, bytes, name);
    }
  }
});

test('80-byte input, flags, defaults, unsigned sentinels and f32 limits', () => {
  const b = Buffer.alloc(80, 0xff);
  const size = {width: 1024, height: 512};
  encodeInput(b, {...size, setup: true, delta: 1, resize: true, eye: [2,3,4]});
  assert.deepEqual(b, Buffer.concat([words(1,0,9,0,1024,512,0,0,0,0xffffffff),
    floats(0,0,5,0,0,0), words(0,0,0,0)]));
  encodeInput(b, {...size, tick: 0xffffffff, pick:{id:42,instance:7}, pointer:[-1,1],
    delta: 0.5, eye:[1,2,3], target:[4,5,6]});
  assert.deepEqual(b, Buffer.concat([words(1,0xffffffff,6), floats(0.1), words(1024,512),
    floats(-1,1), words(42,7), floats(1,2,3,4,5,6), words(0,0,0,0)]));
  encodeInput(b, {...size, pick:{id:0}, delta:-1});
  assert.equal(b.readUInt32LE(8), 4);
  assert.equal(b.readFloatLE(12), 0);
  assert.equal(b.readUInt32LE(36), 0xffffffff);
  for (const bad of [{width:0}, {height:2**32}, {tick:-1}, {tick:0.5}, {pointer:[0,1e100]},
      {delta:NaN}, {target:[0,0,Infinity]}, {setup:true, pick:{id:1}},
      {pick:{id:0, instance:0}}, {pick:{id:1, instance:65535}}]) {
    assert.throws(() => encodeInput(b, {...size,...bad}), {code:'FRAME'});
  }
});

test('range, header, lengths and reserved fields', () => {
  const r = setup();
  const b = frame(transform, material);
  for (let i = 0; i < b.length; i++) reject(r, b.subarray(0, i));
  for (const [offset, value] of [[0,0], [4,2], [8,0xffffffff], [12,65536], [12,1],
      [16,0], [16,13], [20,0], [20,4], [20,55], [20,0xfffffffc], [24,0], [28,1]]) {
    reject(r, changed(b, offset, value));
  }
  reject(r, Buffer.concat([Buffer.alloc(1), b]).subarray(1));
  reject(r, Buffer.concat([changed(b, 8, b.length + 4), words(0)]));
  reject(r, new Uint8Array(16*1024*1024 + 4));
  reject(new SceneRegistry(), frame());
  for (let op = 1; op <= 15; op++) reject(r, frame(record(op, 1, words(42,42))));
});

test('owned data, staged resource replacement, reference counts, ID lifetime and atomicity', () => {
  const source = writerFrame(0);
  const r = setup(source);
  source.fill(0);
  assert.equal(r.objects.get(2).vertices[6], 1);
  assert.equal(r.objects.get(5).matrices[1023*16+12], 1023);
  for (const id of [1,2,3,8,99]) reject(r, frame(record(11,id)));
  for (const bad of [
    record(1, 1, words(0)), record(1, 40, words(4)), record(4, 40, words(1,3,2)),
    record(4, 40, words(1,2,0)), record(10, 40, words(1,0)),
    changed(camera,8,40), changed(camera,8,1), changed(transform,8,2),
    record(12, 5, words(1), matrices(1,0)),
  ]) reject(r, frame(bad));

  const original = structuredClone(r.objects);
  const next = changed(material,16,0.25,true);
  reject(r, frame(next, transform, record(11,4), record(11,2)));
  assert.deepEqual(r.objects, original);
  const stale = r.stage(frame(next));
  const tx = r.stage(frame(next, triangle, transform, camera,
    record(7,6,floats(0,1,1,1)), record(8,7,floats(0,1,1,2, 1,0,0))));
  assert.deepEqual(r.objects, original);
  tx.commit();
  assert.throws(stale.commit, /Stale/);
  assert.throws(tx.commit, /Stale/);
  assert.equal(r.objects.get(3).color[0], .25);
  assert.equal(r.retainedBytes, 65620);
  r.stage(frame(...[9,5,4,2,3,1].map(id => record(11,id)))).commit();
  assert.equal(r.retainedBytes, 0);
  reject(r, frame(material));
  reject(r, frame(record(1,20,words(0)),record(11,20),record(1,20,words(0))));
  r.stage(frame(record(1,20,words(0)))).commit();
});

test('geometry snapshots own both arrays across frame reuse and replacement', () => {
  const r = setup();
  for (const bytes of [frame(triangle), writerFrame(6), writerFrame(7)]) {
    const source = Buffer.alloc(bytes.length + 32).subarray(16, -16);
    bytes.copy(source);
    const prior = r.objects.get(2);
    const staged = r.stage(source);
    source.fill(0);
    staged.commit();
    const g = r.objects.get(2);
    assert.notEqual(g.indices.buffer, prior.indices.buffer);
    assert.equal(g.vertices[g.stride], 1);
    assert.deepEqual(g.indices, new Uint32Array([0,1,2]));
  }
});

test('plain geometry agrees with hypot on both sides of each normal length limit', () => {
  const r = setup();
  for (const limit of [0.999, 1.001]) {
    const x = Math.fround(limit - 1e-7);
    const y = Math.sqrt(limit*limit - x*x);
    for (const scale of [1 - 2e-7, 1, 1 + 2e-7]) {
      const z = Math.fround(y * scale);
      const bytes = frame(triangle);
      floats(x, 0, z).copy(bytes, 52);
      if (Math.abs(Math.hypot(x, 0, z) - 1) <= 0.001) r.stage(bytes).commit();
      else assert.throws(() => r.stage(bytes), {message:/Invalid normal/, offset:52, id:2});
    }
  }
});

test('geometry errors preserve wire order, frame offsets and committed state', () => {
  const r = setup(), original = structuredClone(r.objects);
  const bytes = frame(material, triangle);
  const last = 16 + material.length + 24 + 2*24;
  const badIndex = changed(bytes, bytes.length-4, 0xffffffff);
  const badNormal = changed(badIndex, last+20, 2, true);
  function check(data, offset, message) {
    assert.throws(() => r.stage(data), {code:'FRAME', id:2, offset, message});
    assert.deepEqual(r.objects, original);
  }
  check(badIndex, bytes.length-4, /Invalid index/);
  check(badNormal, last+12, /Invalid normal/);
  for (let i = 0; i < 6; i++) {
    const offset = last + 4*i;
    check(changed(i < 3 ? bytes : badNormal, offset, i%2 ? Infinity : NaN, true), offset, /Nonfinite value/);
  }
});

test('geometry, lighting, camera and instance data', () => {
  const r = setup();
  const mesh = record(5,42, words(1,2,3,1), matrices(1,0));
  for (const bad of [
    changed(triangle,16,0xffffffff), changed(triangle,20,0xffffffff),
    changed(triangle,104,3), changed(triangle,16,2), changed(triangle,20,1),
    changed(triangle,44,0,true), changed(triangle,24,Infinity,true),
    changed(material,16,1.5,true), changed(material,28,-1,true), changed(material,32,NaN,true),
    record(7,6,floats(0,0,0,-0.1)), record(8,7,floats(0,0,0,1, 0,0,0)),
    changed(camera,24,0,true), changed(camera,36,5,true), changed(camera,40,Math.PI,true),
    changed(camera,44,0,true), changed(camera,48,0.01,true),
    changed(transform,40,2,true), changed(transform,44,0,true),
    changed(mesh,28,0), changed(mesh,28,65536), changed(mesh,28,0xffffffff),
    changed(mesh,32,-1,true), changed(mesh,32,0,true), changed(mesh,44,1,true),
    changed(mesh,48,0.02,true), changed(mesh,92,0,true), changed(mesh,80,Infinity,true),
    record(12, 5, words(0xffffffff)),
  ]) reject(r, frame(bad));
  // Finite f32 local data can overflow after composition, including inside a batch.
  const huge = changed(transform,44,3e38,true);
  reject(r, frame(huge));
  const child = record(1, 40, words(1));
  reject(setup(frame(record(1,1,words(0)), child, camera)), frame(huge, changed(huge,8,40)));
  const rotated = changed(changed(transform,36,Math.SQRT1_2,true),40,Math.SQRT1_2,true);
  r.stage(frame(rotated, mesh)).commit();
});

test('instance decoding preserves near-limit axes, byte offsets and owned data', () => {
  const r = setup(frame(camera, triangle, material, record(5,5,words(0,2,3,2),matrices(2,0))));
  const update = data => frame(record(12,5,words(2),data));
  const second = 16 + 16 + 4 + 64;
  // With the Y axis tilted toward X, the normalized dot is x / sqrt(1 + x*x).
  const good = update(changed(matrices(2,0),64+16,.0009999,true));
  const bytes = Buffer.concat([words(0),good]).subarray(4);
  const staged = r.stage(bytes);
  bytes.fill(0);
  staged.commit();
  assert.equal(r.objects.get(5).matrices[20], Math.fround(.0009999));
  assert.throws(() => r.stage(changed(good,second+16,.0010001,true)),
    {code:'FRAME', id:5, offset:second});
  for (let j = 0; j < 16; j++) {
    const offset = second + 4*j;
    for (const n of [NaN, Infinity, -Infinity]) {
      assert.throws(() => r.stage(changed(good,offset,n,true)),
        {code:'FRAME', id:5, offset, message:/Nonfinite value/});
    }
  }
  const reflected = changed(good,second-64,-1,true);
  assert.throws(() => r.stage(changed(reflected,second,NaN,true)),
    {code:'FRAME', id:5, offset:second-64, message:/Invalid instance matrix/});
});

test('seeded random scalar mutations and truncated records remain atomic', () => {
  let seed = 0x7cd18e32;
  const r = setup();
  const bytes = frame(transform, triangle, material, camera);
  const fields = [32,36,40,44,48,52,56,60,64,68,96,100,104,108,112,116,196,200,204,208,212,232,236,240,244,248,252,256,260,264];
  for (let i = 0; i < 512; i++) {
    seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0;
    const invalid = changed(bytes, fields[seed % fields.length], seed % 2 ? NaN : Infinity, true);
    reject(r, invalid, 'seed ' + seed);
    const end = 16 + 4 * (seed % ((bytes.length - 16) / 4));
    reject(r, changed(bytes.subarray(0, end),8,end), 'seed ' + seed);
  }
});

test('depth, issued IDs and record count limits', () => {
  const chain = Array.from({length: 64}, (_, i) => record(1, i+100, words(i ? i+99 : 0)));
  const r = setup(frame(camera, ...chain));
  reject(r, frame(record(1,164,words(163))));
  const ids = new SceneRegistry();
  const group = record(1, 1, words(0));
  const b = Buffer.alloc(16 + camera.length + 65534*group.length);
  frame(camera).copy(b);
  b.writeUInt32LE(b.length,8);
  b.writeUInt32LE(65535,12);
  for (let i = 0; i < 65534; i++) {
    group.writeUInt32LE(i+100,8);
    group.copy(b,16+camera.length+i*group.length);
  }
  ids.stage(b).commit();
  ids.stage(frame(record(11,100))).commit();
  reject(ids,frame(record(1,1,words(0))));
});

test('64 MiB aggregate limit across frames, and reclamation on removal', () => {
  const r = setup(frame(camera));
  const count = 1048557;
  const b = frame(record(2,1, words(3,count), triangle.subarray(24,96), Buffer.alloc(4*count)));
  for (let i = 0; i < 16; i++) {
    b.writeUInt32LE(i + 100,24);
    r.stage(b).commit();
  }
  assert.equal(r.retainedBytes, 64 * 1024 * 1024 - 64);
  reject(r, frame(triangle));
  r.stage(frame(record(11,100), triangle)).commit();
});

// Small wasm32 protocol probes for paths a well-formed Kern adapter won't
// exercise. All section sizes and literal operands fit a single LEB byte.
function probe({version = 1, size = 0, capacity = 32, maxPages = 2,
    control = false, name = 'scene_step', ptrType = 127, code = [0x41, 16]} = {}) {
  const block = data => [data.length, ...data];
  const text = name => block([...Buffer.from(name)]);
  const section = (id, ...data) => [id, ...block(data)];
  const fn = bytes => block([0, ...bytes, 0x0b]);
  const names = ['scene_version','scene_state_bytes','scene_output_bytes',name];
  if (control) names.push('set_value');
  return Uint8Array.of(
    0,97,115,109,1,0,0,0,
    ...section(0, ...text('kern.abi'), 2),
    ...section(1, 3, 96,0,1,127, 96,4,ptrType,ptrType,ptrType,127,1,127, 96,2,127,127,1,127),
    ...section(3, names.length,0,0,0,1, ...control ? [2] : []),
    ...section(5, 1,1,1,maxPages),
    ...section(7, names.length + 1, ...text('memory'),2,0, ...names.flatMap((name,i) => [...text(name),0,i])),
    ...section(10, names.length, ...[version,size,capacity].flatMap(n => fn([0x41,n])), ...fn(code),
      ...control ? fn([0x20,1]) : [])); // Setter returns the supplied value.
}

test('v1 control setter requires explicit opt-in and validates u32 before calling Wasm', () => {
  const bytes = probe({control:true, code:[0x00]}); // scene_step traps if reached
  const options = {controlExport:'set_value'};
  assert.throws(() => openScene(bytes), {code:'MODULE'});
  assert.throws(() => openScene(probe(), options), {code:'MODULE'});
  assert.throws(() => openScene(bytes, {controlExport:'other'}), {code:'MODULE'});
  const run = control => openScene(bytes, options).step({width:1, height:1, control});
  for (const invalid of [-1, 0.5, NaN, 2**32, null]) {
    assert.throws(() => run(invalid), {code:'FRAME', message:'Invalid scene control'});
  }
  assert.throws(() => run(0xffffffff), {code:'FRAME', message:'Rejected scene control'});
  assert.throws(() => run(0), {code:'TRAP'});
});

test('session checks exact interface, version, storage and growth before stepping', () => {
  for (const args of [{name:'other'}, {ptrType:126}, {version:2}]) {
    assert.throws(() => openScene(probe(args)), {code:'MODULE',target:'wasm32'});
  }
  for (const args of [{size:127}, {capacity:15}, {capacity:127}, {maxPages:1}]) {
    assert.throws(() => openScene(probe(args)), {code:'MEMORY',target:'wasm32'});
  }
});

test('session retires on trap, changed buffer, malformed frame or failed return', () => {
  for (const [code, stage, message] of [
    [[0x00], 'TRAP', /unreachable/],
    [[0x41,0,0x40,0,0x1a,0x41,16], 'MEMORY', /memory changed/],
    [[0x41,16], 'FRAME', /KSCN/],
    [[0x41,127], 'FRAME', /insufficient capacity/],
    [[0x41,126], 'FRAME', /invalid input/],
    [[0x41,125], 'FRAME', /application error/],
    [[0x41,124], 'FRAME', /returned -4/],
    [[0x41,0], 'FRAME', /returned 0/],
    [[0x41,15], 'FRAME', /returned 15/],
    [[0x41,33], 'FRAME', /returned 33/],
  ]) {
    const s = openScene(probe({code}));
    let original;
    assert.throws(() => s.step({width:1,height:1}), error => {
      original = error;
      assert.equal(error.code, stage);
      assert.match(error.message, message);
      return true;
    });
    assert.throws(() => s.step({width:1,height:1}), error => error === original);
    assert.equal(s.registry.objects.size, 0);
  }
});

test('UV geometry replaces plain geometry with the same ID and rejects nonfinite UVs', () => {
  const r = setup();
  const bytes = writerFrame(6);
  const initial = r.retainedBytes;
  reject(r, changed(bytes, 16+24+6*4, Infinity, true));
  reject(r, changed(bytes, 16, 2));
  r.stage(bytes).commit();
  assert.equal(r.retainedBytes, initial + 24);
  assert.equal(r.objects.get(2).stride, 8);
  r.stage(frame(triangle)).commit();
  assert.equal(r.retainedBytes, initial);
  assert.equal(r.objects.get(2).stride, 6);
});

test('tangent geometry has an exact size and rejects malformed frames', () => {
  const r = setup();
  const bytes = writerFrame(7);
  const vertex = i => 16 + 24 + 48*i;
  const at = (i, k) => vertex(i) + 4*k;
  // Keep each bad value in the last vertex, after two valid ones.
  for (const [k, value, error] of [
    [8, 0.1, /Invalid tangent at/], [9, 0, /Invalid tangent at/], [9, -1.002, /Invalid tangent at/],
    [10, 0.002, /Invalid tangent at/], [10, -0.002, /Invalid tangent at/],
    [8, NaN, /Nonfinite/], [9, -Infinity, /Nonfinite/], [11, NaN, /Nonfinite/],
    [11, 0, /handedness/], [11, -2, /handedness/], [11, 0.9999, /handedness/],
    [5, 2, /Invalid normal/], [6, Infinity, /Nonfinite/],
  ]) {
    const bad = changed(bytes, at(2, k), value, true);
    assert.throws(() => r.stage(bad), error, `${k}: ${value}`);
    reject(r, bad, `${k}: ${value}`);
  }
  assert.throws(() => r.stage(changed(bytes, at(1, 11), 0, true)), {offset: at(1, 11), id: 2});
  // A unit tangent parallel to the normal has no perpendicular part.
  const parallel = changed(changed(bytes, at(2, 9), 0, true), at(2, 10), 1, true);
  assert.throws(() => r.stage(parallel), /Invalid tangent at/);
  // Neither other opcode may read this payload, nor this one theirs.
  for (const op of [2, 13]) reject(r, changed(bytes, 16, op));
  reject(r, changed(writerFrame(6), 16, 14));
  reject(r, changed(frame(triangle), 16, 14));
  for (const count of [2, 4, 0xffffffff]) reject(r, changed(bytes, 32, count));
  reject(r, changed(bytes, bytes.length - 4, 3));
  // Both tolerances admit f32 rounding.
  const near = changed(changed(bytes, at(2, 9), -1.0009, true), at(2, 10), 0.0009, true);
  r.stage(near).commit();
});

test('plain, UV and tangent geometry replace one another and account for their bytes', () => {
  const r = setup();
  const initial = r.retainedBytes;
  const kinds = [[frame(triangle), 6, 0], [writerFrame(6), 8, 24], [writerFrame(7), 12, 72]];
  for (const i of [2, 1, 2, 0, 1, 0, 2, 2]) {
    const [bytes, stride, extra] = kinds[i];
    r.stage(bytes).commit();
    assert.equal(r.objects.get(2).stride, stride);
    assert.equal(r.objects.get(2).op, 2);
    assert.equal(r.retainedBytes, initial + extra);
  }
  // A material cannot become a geometry, and a later failure keeps the old one.
  const other = Buffer.from(writerFrame(7));
  other.writeUInt32LE(3, 24);
  reject(r, other);
  reject(r, frame(triangle, record(11, 2)));
  assert.equal(r.objects.get(2).stride, 12);
});

test('a changed ancestor or batch revalidates the composed instance even after a rejected frame', () => {
  const batch = record(5, 5, words(40,2,3,1), matrices(1,0));
  const scale = changed(transform,44,2,true);
  const huge = changed(matrices(1,0),48,3e38,true);
  const update = record(12,5,words(1),huge);
  const r = setup(frame(record(1,1,words(0)), record(1,40,words(1)), triangle, material, batch, camera));
  r.stage(frame(update)).commit();
  reject(r, frame(scale));
  r.stage(frame(record(12,5,words(1),matrices(1,0)), scale)).commit();
  reject(r, frame(update));
  reject(r, frame(changed(scale,8,40),update));
});

test('texture chains are complete, owned and stored bottom row first', () => {
  const r = setup();
  const initial = r.retainedBytes;
  // Level 0 is odd and not square, so both floor halving and the 1-texel
  // clamp of the shorter axis matter: 5x3, 2x1, 1x1.
  const bytes = frame(texture(20,5,3));
  assert.equal(bytes.length, 16 + 28 + 4*(15+2+1));
  const tx = r.stage(bytes);
  bytes.fill(0);
  tx.commit();
  const t = r.objects.get(20);
  assert.deepEqual(t.levels.map(l => [l.width,l.height,l.data.length]), [[5,3,60],[2,1,8],[1,1,4]]);
  for (const [level, {width,height,data}] of t.levels.entries()) {
    for (let i = 0; i < width*height; i++) {
      assert.deepEqual([...data.subarray(4*i,4*i+4)], [level, height-1-Math.floor(i/width), i%width, 200]);
    }
  }
  assert.equal(r.retainedBytes, initial + 72);
  r.stage(frame(record(11,20))).commit();
  assert.equal(r.retainedBytes, initial);
  reject(r, frame(texture(20,5,3)), 'retired ID');
  for (const [w,h,n] of [[1,1,1],[8192,1,14],[1,8192,14],[7,64,7]]) {
    assert.equal(r.stage(frame(texture(21,w,h))).records[0].levels.length, n);
  }
});

test('malformed textures are rejected before allocation', () => {
  const r = setup();
  const good = texture(20,4,2);
  for (const [at, value, error] of [
    [16,0,/dimensions/], [20,0,/dimensions/], [16,8193,/dimensions/], [20,0xffffffff,/dimensions/],
    [16,5,/record size/], [16,2,/record size/], [20,4,/record size/],
    [24,0,/format/], [24,2,/format/], [12,1,/header/], [8,0,/header/],
  ]) {
    const bad = frame(changed(good,at,value));
    assert.throws(() => r.stage(bad), error, `${at}: ${value}`);
    reject(r, bad);
  }
  const pixels = good.subarray(28);
  for (const payload of [Buffer.alloc(0), pixels.subarray(0,32), pixels.subarray(0,-4), Buffer.concat([pixels,words(0)])]) {
    reject(r, frame(record(15,20,words(4,2,1),payload)));
  }
  reject(r, frame(record(15,20,words(4,2))));
  reject(r, frame(good,good), 'immutable');
  reject(r, frame(changed(good,8,3)), 'a material ID');
});

test('normal-mapped materials count references through replacement and removal', () => {
  const r = setup(writerFrame(0));
  const a = texture(20,2,2), b = texture(21,2,2);
  r.stage(frame(a,b,...uvGeometry,mapped(3,20))).commit();
  assert.equal(r.objects.get(3).op, 3);
  assert.equal(r.objects.get(3).normalMap, 20);
  reject(r, frame(record(11,20)), 'in use');
  for (const map of [0,2,3,99]) reject(r, frame(mapped(3,map)), `map ${map}`);
  reject(r, frame(changed(mapped(3,20),0,3)), 'op 3 size');
  reject(r, frame(changed(material,0,16)), 'op 16 size');
  reject(r, frame(changed(mapped(3,20),28,2,true)), 'roughness');
  // Repeating a map must not leak a count, and the last user decides.
  r.stage(frame(mapped(3,20),mapped(3,20),mapped(30,20))).commit();
  r.stage(frame(mapped(3,21))).commit();
  reject(r, frame(record(11,20)), 'second user');
  r.stage(frame(record(11,30),record(11,20))).commit();
  reject(r, frame(record(11,21)));
  reject(r, frame(record(11,21),material), 'removed before it was released');
  r.stage(frame(material,record(11,21))).commit();
  assert.equal(r.objects.get(3).normalMap, 0);
  assert.ok(!r.objects.has(20) && !r.objects.has(21));
  reject(r, frame(mapped(3,20)));
});

test('mapped meshes and batches need UVs in the final state of a frame', () => {
  // ID 4 is a mesh and ID 5 a batch. Check either one on its own.
  for (const drop of [[], [4], [5]]) {
    const r = setup(writerFrame(0));
    r.stage(frame(texture(20,1,1), ...drop.map(id => record(11,id)))).commit();
    assert.throws(() => r.stage(frame(mapped(3,20))), {message:/requires UVs/, id:drop[0] === 4 ? 5 : 4});
    reject(r, frame(mapped(3,20)));
    // The order within the frame does not matter, only the result does.
    r.stage(frame(mapped(3,20),...uvGeometry)).commit();
    reject(r, frame(triangle));
    r.stage(writerFrame(7)).commit();
    r.stage(frame(triangle,material)).commit();
    r.stage(frame(mapped(3,20),material)).commit();
    // Unused, or used only by a plain mesh, neither needs the other.
    r.stage(frame(mapped(30,20))).commit();
    reject(r, frame(record(4,31,words(0,2,30))));
    reject(r, frame(record(5,31,words(0,2,30,1),matrices(1,0))));
  }
});
