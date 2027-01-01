// Scene opcode 17, from wire bytes to the Three.js texture, without a GPU.
// environment.browser.mjs checks the rendered light.
import test from 'node:test';
import assert from 'node:assert/strict';
import {createRequire} from 'node:module';
import {pathToFileURL} from 'node:url';
import {camera, material, transform, record, frame, words, floats, mapped, texture} from './protocol-fixtures.mjs';
import {SceneRegistry} from '../../examples/web-graphics/scene-protocol.mjs';
import {createSceneView} from '../../examples/web-graphics/scene-view.mjs';

const require = createRequire(new URL('../../examples/web-graphics/package.json', import.meta.url));
const T = await import(pathToFileURL(require.resolve('three/webgpu')));

// Each texel names its wire row, its column and a constant.
const named = (row, column) => [row, column, 0.5];
function environment(id, height, texel = named) {
  const width = 2*height;
  return record(17, id, words(width, height, 1),
    floats(...Array.from({length: width*height}, (_, i) => texel(Math.floor(i/width), i%width)).flat()));
}
const remove = id => record(11, id);

function setup(...records) {
  const r = new SceneRegistry();
  r.stage(frame(camera, ...records)).commit();
  return r;
}
function changed(bytes, offset, value, float = false) {
  const copy = Buffer.from(bytes);
  if (float) copy.writeFloatLE(value, offset);
  else copy.writeUInt32LE(value, offset);
  return copy;
}
function reject(r, bytes, expected) {
  const {objects, camera, environment, retainedBytes} = r;
  assert.throws(() => r.stage(bytes), error => {
    assert.equal(error.code, 'FRAME');
    if (expected instanceof RegExp) assert.match(error.message, expected);
    else for (const key in expected) assert.equal(error[key], expected[key]);
    return true;
  });
  assert.equal(r.objects, objects);
  assert.equal(r.camera, camera);
  assert.equal(r.environment, environment);
  assert.equal(r.retainedBytes, retainedBytes);
}

test('radiance is owned, stored south row first and counted as 12 bytes a texel', () => {
  const r = setup();
  const bytes = frame(environment(20, 3));
  assert.equal(bytes.length, 16 + 28 + 12*6*3);
  const tx = r.stage(bytes);
  bytes.fill(0);
  assert.equal(r.environment, null);
  tx.commit();
  const e = r.objects.get(20);
  assert.equal(r.environment, e);
  assert.deepEqual([e.width, e.height, e.radiance.length], [6, 3, 54]);
  for (let i = 0; i < 18; i++) {
    assert.deepEqual([...e.radiance.subarray(3*i, 3*i+3)], [2 - Math.floor(i/6), i%6, 0.5]);
  }
  assert.equal(r.retainedBytes, 12*6*3);
  r.stage(frame(environment(20, 3))).commit();
  assert.equal(r.retainedBytes, 12*6*3);
  r.stage(frame(remove(20))).commit();
  assert.equal(r.retainedBytes, 0);
  assert.equal(r.environment, null);
  for (const height of [1, 128]) {
    const r = setup(environment(20, height, () => [0, 65504, 1]));
    assert.equal(r.retainedBytes, 24*height*height);
  }
});

test('malformed environments are rejected', () => {
  const r = setup();
  const good = environment(20, 2);
  for (const [at, value, error] of [
    [16,0,/dimensions/], [20,0,/dimensions/], [16,2,/dimensions/], [16,5,/dimensions/], [20,4,/dimensions/],
    [20,0xffffffff,/dimensions/], [24,0,/format/], [24,2,/format/], [8,0,/header/], [12,1,/header/],
  ]) reject(r, frame(changed(good, at, value)), error);
  reject(r, frame(changed(changed(good, 16, 256), 20, 128)), /record size/);
  reject(r, frame(changed(changed(good, 16, 258), 20, 129)), /dimensions/);
  reject(r, frame(changed(changed(good, 16, 0), 20, 0)), /dimensions/);
  const texels = good.subarray(28);
  for (const payload of [Buffer.alloc(0), texels.subarray(0,-4), texels.subarray(0,-12), Buffer.concat([texels, words(0)])]) {
    reject(r, frame(record(17, 20, words(4,2,1), payload)), /record size/);
  }
  reject(r, frame(record(17, 20, words(4,2))), /Missing environment header/);
  // First, middle and last component. Offsets count from the start of the frame.
  for (const at of [28, 28 + 4*13, good.length - 4]) {
    for (const value of [NaN, Infinity, -Infinity]) {
      reject(r, frame(changed(good, at, value, true)), {offset: 16 + at, id: 20});
    }
    for (const value of [-1e-6, 65504.01, 65536]) {
      reject(r, frame(changed(good, at, value, true)), /Invalid radiance/);
      reject(r, frame(changed(good, at, value, true)), {offset: 16 + at, id: 20});
    }
  }
});

test('one live environment, updated in place, with the usual ID rules', () => {
  const r = setup(material, environment(20, 2));
  reject(r, frame(environment(21, 2)), /Another environment/);
  for (const height of [1, 3]) reject(r, frame(environment(20, height)), /size changed/);
  reject(r, frame(environment(3, 2)), /Duplicate ID/);
  reject(r, frame(changed(material, 8, 20)), /Duplicate ID/);
  reject(r, frame(texture(20, 1, 1)), /Duplicate ID/);
  reject(r, frame(mapped(3, 20)), /Invalid normal map/);
  reject(r, frame(changed(transform, 8, 20)), /requires a node/);
  reject(r, frame(record(1, 30, words(20))), /Invalid parent/);
  // A later failure undoes an update or a removal.
  reject(r, frame(environment(20, 2, () => [9,9,9]), remove(99)));
  reject(r, frame(remove(20), environment(21, 4), remove(99)));
  assert.equal(r.environment.radiance[0], 1);

  r.stage(frame(environment(20, 2, () => [1,2,3]), environment(20, 2, () => [4,5,6]))).commit();
  assert.deepEqual([...r.environment.radiance.subarray(0, 3)], [4,5,6]);
  // The old one must go first, and its ID is spent.
  reject(r, frame(environment(21, 4), remove(20)), /Another environment/);
  r.stage(frame(remove(20), environment(21, 4))).commit();
  assert.equal(r.environment.id, 21);
  assert.equal(r.retainedBytes, 12*8*4);
  reject(r, frame(remove(21), environment(20, 2)), /Duplicate ID/);
  r.stage(frame(remove(21))).commit();
  reject(r, frame(environment(21, 4)), /Duplicate ID/);
  reject(r, frame(remove(21)), /Invalid removal/);
});

test('the view updates one half-float texture and disposes it once', () => {
  const view = createSceneView(), r = new SceneRegistry(), {scene} = view;
  const step = (...records) => {
    const bytes = frame(...records);
    const tx = r.stage(bytes);
    const moved = view.apply(tx.records);
    tx.commit();
    bytes.fill(0);
    return moved;
  };
  const background = scene.background = new T.Color(0x123456);
  const drops = [];
  const watch = (name, item) => item.addEventListener('dispose', () => {
    // Detach first, so nothing can filter a disposed texture again.
    assert.notEqual(scene.environment, item);
    drops.push(name);
  });
  step(camera, material);
  assert.equal(scene.environment, null);

  assert.equal(step(environment(20, 2, (row, column) => [row, column, 65504])), false);
  const a = view.get(20), {data} = a.image;
  watch('a', a);
  assert.equal(scene.environment, a);
  assert.deepEqual([a.image.width, a.image.height, a.format, a.type], [4, 2, T.RGBAFormat, T.HalfFloatType]);
  assert.deepEqual([a.mapping, a.colorSpace, a.flipY, a.generateMipmaps, a.mipmaps.length],
    [T.EquirectangularReflectionMapping, T.LinearSRGBColorSpace, false, false, 0]);
  assert.deepEqual([a.wrapS, a.wrapT, a.magFilter, a.minFilter],
    [T.RepeatWrapping, T.ClampToEdgeWrapping, T.LinearFilter, T.LinearFilter]);
  const texel = i => [...data.subarray(4*i, 4*i+4)].map(T.DataUtils.fromHalfFloat);
  assert.deepEqual(texel(0), [1, 0, 65504, 1]);
  assert.deepEqual(texel(7), [0, 3, 65504, 1]);

  const {version, pmremVersion} = a;
  step(environment(20, 2, () => [0.25, 1000, 0]));
  assert.equal(view.get(20), a);
  assert.equal(a.image.data, data);
  assert.deepEqual([a.version, a.pmremVersion], [version + 1, pmremVersion + 1]);
  assert.deepEqual(texel(5), [0.25, 1000, 0, 1]);
  step(material);
  assert.deepEqual([a.version, a.pmremVersion], [version + 1, pmremVersion + 1], 'an unrelated frame filters nothing');

  step(remove(20), environment(21, 1));
  assert.deepEqual(drops, ['a']);
  const b = view.get(21);
  watch('b', b);
  assert.equal(scene.environment, b);
  step(remove(21));
  assert.equal(scene.environment, null);
  assert.deepEqual(drops, ['a', 'b']);

  step(environment(22, 1));
  watch('c', view.get(22));
  assert.equal(scene.background, background);
  view.dispose();
  view.dispose();
  assert.equal(scene.environment, null);
  assert.equal(scene.background, background);
  assert.deepEqual(drops, ['a', 'b', 'c']);
  assert.equal(view.stats.liveObjects, 0);
});

test('a scene without the opcode keeps the environment its application chose', () => {
  const view = createSceneView(), r = new SceneRegistry();
  const own = view.scene.environment = new T.Texture();
  view.scene.environmentIntensity = 0.7;
  let drops = 0;
  own.addEventListener('dispose', () => drops++);
  for (const bytes of [frame(camera, material, texture(20,1,1)), frame(remove(20), remove(3))]) {
    const tx = r.stage(bytes);
    view.apply(tx.records);
    tx.commit();
  }
  view.dispose();
  assert.equal(view.scene.environment, own);
  assert.equal(view.scene.environmentIntensity, 0.7);
  assert.equal(drops, 0);
});
