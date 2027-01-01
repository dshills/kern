import test from 'node:test';
import assert from 'node:assert/strict';
import {createRequire} from 'node:module';
import {pathToFileURL} from 'node:url';
import {writerFrame, frame, record, material as plain, texture, mapped} from './protocol-fixtures.mjs';
import {SceneRegistry} from '../../examples/web-graphics/scene-protocol.mjs';
import {createSceneView, disposeAssets} from '../../examples/web-graphics/scene-view.mjs';

// Exercise the exact Three.js copy installed for the host, without a DOM or GPU.
const require = createRequire(new URL('../../examples/web-graphics/package.json', import.meta.url));
const T = await import(pathToFileURL(require.resolve('three/webgpu')));

const camera = {op:9, id:1, eye:[0,0,5], target:[0,0,0], fov:Math.PI / 2, near:.1, far:100};
const group = {op:1, id:2, parent:0};
function triangle(x = 0) {
  return {op:2, id:3, vertices:new Float32Array([
    x-.5, -.5, 0, 0,0,1,
    x+.5, -.5, 0, 0,0,1,
    x,     .5, 0, 0,0,1,
  ]), indices:new Uint32Array([0,1,2])};
}
const finish = {op:3, id:4, color:[.7,.5,.3], roughness:.2, metalness:.1};
const mesh = {op:4, id:5, parent:2, geometry:3, material:4};
const transform = (id, x, y = 0, z = 0) => ({
  op:6, id, translation:[x,y,z], rotation:[0,0,0,1], scale:[1,1,1],
});
const remove = id => ({op:11, id});
const matrices = (...xs) => new Float32Array(xs.flatMap(x => [
  1,0,0,0, 0,1,0,0, 0,0,1,0, x,0,0,1,
]));
const batch = {...mesh, op:5, id:6, matrices:matrices(0, 2)};
const miss = {id:0, instance:0xffffffff};
const hit = (id, instance = 0xffffffff) => ({id, instance});

test('local hierarchy, camera, lights, material edits and picking', () => {
  const view = createSceneView();
  const ambient = {op:7, id:7, color:[.25,.5,1], intensity:1};
  const sun = {...ambient, op:8, id:8, direction:[0,0,-1]};
  const nested = {op:1, id:9, parent:2};
  assert.equal(view.apply([camera, group, nested, triangle(), finish, {...mesh,parent:9}, ambient, sun]), true);
  assert.equal(view.camera.fov, 90);
  assert.deepEqual(view.target.toArray(), camera.target);
  assert.deepEqual(view.camera.position.toArray(), camera.eye);
  assert.equal(view.get(7).intensity, 1);
  assert.equal(view.get(8).position.z, 1);
  assert.deepEqual(view.get(8).color.toArray(), sun.color);
  const g = view.get(3), m = view.get(4);
  assert.equal(g.attributes.position.data, g.attributes.normal.data);
  assert.equal(g.attributes.position.data.stride, 6);
  assert.equal(g.attributes.normal.offset, 3);
  assert.deepEqual(view.pick(0,0), hit(5));
  assert.equal(view.apply([transform(2,1), transform(9,1), {...finish, roughness:.85},
    {...ambient, intensity:2}, {...sun, intensity:3}]), false);
  assert.equal(view.get(7).intensity, 2);
  assert.equal(view.get(8).intensity, 3);
  assert.equal(view.get(5).geometry, g);
  assert.equal(view.get(5).material, m);
  assert.equal(m.roughness, .85);
  assert.equal(g.attributes.position.data.version, 0);
  assert.equal(g.index.version, 0);
  assert.deepEqual(view.pick(0,0), miss);
  assert.deepEqual(view.pick(.4,0), hit(5));
  view.get(2).visible = false;
  assert.deepEqual(view.pick(.4,0), miss);
  view.get(2).visible = true;
  m.visible = false;
  assert.deepEqual(view.pick(.4,0), miss);
  m.visible = true;
  // Off-axis hits must respect camera depth, not Euclidean distance.
  assert.equal(view.apply([{...camera, far:5.1}]), true);
  assert.deepEqual(view.pick(.4,0), hit(5));
  view.apply([{...camera, near:5.1}]);
  assert.deepEqual(view.pick(.4,0), miss);
  view.dispose();
  view.dispose();
  assert.equal(view.stats.liveObjects, 0);
  assert.equal(view.scene.children.length, 0);
  assert.throws(() => view.apply([]), /Disposed/);
  assert.throws(() => view.pick(0,0), /Disposed/);
});

test('nearest visible triangle, tie order, sharing, replacement and removal', () => {
  const view = createSceneView();
  view.apply([group, triangle(), finish, batch, mesh, camera]);
  const old = view.get(3), m = view.get(4), instances = view.get(6);
  let geometryDrops = 0, materialDrops = 0, instanceDrops = 0;
  old.addEventListener('dispose', () => geometryDrops++);
  m.addEventListener('dispose', () => materialDrops++);
  instances.addEventListener('dispose', () => instanceDrops++);
  assert.deepEqual(view.pick(0,0), hit(5)); // smaller ID despite insertion order
  assert.deepEqual(view.pick(.4,0), hit(6,1));
  view.apply([transform(5,0,0,-1)]);
  assert.deepEqual(view.pick(0,0), hit(6,0));
  view.apply([remove(5), {...mesh,id:10}, transform(10,0,0,1)]);
  assert.deepEqual(view.pick(0,0), hit(10));
  const worldBox = new T.Box3();
  assert.equal(worldBox.setFromObject(instances).min.x, -.5);
  view.apply([triangle(-2), {...finish, metalness:.9}]);
  assert.equal(geometryDrops, 1);
  assert.equal(view.get(10).geometry, view.get(3));
  assert.equal(instances.geometry, view.get(3));
  assert.equal(view.get(10).material, instances.material);
  assert.equal(instances.material.metalness, .9);
  assert.equal(instances.boundingBox, null);
  assert.equal(worldBox.setFromObject(instances).min.x, -2.5);
  assert.deepEqual(view.pick(-.4,0), hit(6,0));
  view.apply([remove(10), {op:12, id:6, matrices:matrices(2,2)}]);
  assert.deepEqual(view.pick(0,0), hit(6,0)); // tied instances
  assert.equal(instances.boundingBox, null);
  assert.equal(worldBox.setFromObject(instances).min.x, -.5);
  assert.equal(materialDrops, 0);
  view.apply([remove(6), remove(3), remove(4), remove(2)]);
  assert.equal(instanceDrops, 1);
  assert.equal(materialDrops, 1);
  assert.equal(view.stats.liveObjects, 1);
  assert.deepEqual(view.pick(0,0), miss);
  view.dispose();
  assert.equal(materialDrops, 1);
});

test('one 1024-instance batch, zero updates during orbit, one per edited frame', () => {
  const view = createSceneView();
  const xs = Array.from({length:1024}, (_, i) => i - 512);
  view.apply([camera, group, triangle(), finish, {...batch, matrices:matrices(...xs)}]);
  const instances = view.get(6);
  assert.equal(instances.count, 1024);
  assert.equal(view.get(2).children.length, 1);
  const initial = view.stats;
  const version = instances.instanceMatrix.version;
  for (let i = 0; i < 120; ++i) {
    view.camera.position.x = i / 120;
    view.camera.lookAt(view.target);
    view.apply([transform(2,i / 120)]);
  }
  assert.deepEqual(view.stats, initial);
  assert.equal(instances.instanceMatrix.version, version);
  const edit = {op:12, id:6, matrices:matrices(...xs.map(x => x+10))};
  view.apply([edit, edit]);
  assert.equal(instances.boundingBox, null);
  instances.computeBoundingBox();
  assert.equal(instances.boundingBox.min.x, -502.5);
  assert.equal(instances.instanceMatrix.version, version + 1);
  assert.equal(view.stats.instanceBytes - initial.instanceBytes, 65536);
  assert.equal(view.stats.geometryBytes, initial.geometryBytes);
  view.dispose();
});

test('model placements share original assets, preserve transforms and return placement IDs', () => {
  const root = new T.Group(), geometry = new T.BoxGeometry(.5,.5,.5);
  const a = new T.Texture(), b = new T.Texture();
  const material = new T.MeshStandardMaterial({map:a, normalMap:b});
  let closes = 0, disposals = 0;
  a.image = b.image = {close() {closes++;}};
  for (const item of [geometry,material,a,b]) item.addEventListener('dispose', () => disposals++);
  root.add(new T.Mesh(geometry,material));
  root.position.set(1,0,0);
  const assets = new Map([[1,root], [2,root.clone()]]);
  const view = createSceneView(assets);
  const model = {op:10,id:10,parent:2,asset:1};
  assert.throws(() => view.apply([group, {...model,asset:3}]), /ASSET/);
  assert.equal(view.stats.liveObjects, 0);
  view.apply([camera, group, model, {...model,id:11}, transform(11,1)]);
  const placed = view.get(10).children[0];
  assert.notEqual(placed, root);
  assert.equal(placed.children[0].geometry, geometry);
  assert.equal(placed.children[0].material, material);
  assert.deepEqual(view.pick(.2,0), hit(10));
  assert.deepEqual(view.pick(.4,0), hit(11));
  view.apply([remove(10)]);
  assert.deepEqual(view.pick(.2,0), miss);
  assert.deepEqual(view.pick(.4,0), hit(11));
  view.dispose();
  assert.equal(disposals, 0);
  disposeAssets(assets);
  disposeAssets(assets);
  assert.equal(disposals, 4);
  assert.equal(closes, 1);
  assert.equal(assets.size, 0);
});

test('validated binary frames update the live view and never retain reused output bytes', () => {
  const registry = new SceneRegistry({assets:[1]});
  const view = createSceneView(new Map([[1,new T.Group()]]));
  function step(tick) {
    const bytes = writerFrame(tick,4);
    const staged = registry.stage(bytes);
    view.apply(staged.records);
    staged.commit();
    bytes.fill(0);
    assert.equal(view.stats.liveObjects, registry.objects.size);
  }
  step(0);
  const geometry = view.get(2), batch = view.get(5);
  assert.equal(geometry.attributes.position.getX(1), 1);
  assert.equal(batch.count, 1024);
  assert.deepEqual(view.pick(.1,.1),hit(4));
  step(1);
  assert.deepEqual(view.get(1).position.toArray(), [1,2,3]);
  assert.deepEqual(view.pick(.1,.1),miss);
  step(2);
  // The first triangle rotates 180 degrees about Z before moving up two units.
  batch.computeBoundingBox();
  assert.equal(batch.boundingBox.min.y, 1);
  assert.equal(batch.boundingBox.max.y, 3);
  step(3);
  assert.equal(view.get(9),undefined);
  step(4);
  assert.deepEqual(view.get(4).material.color.toArray(),[0,.5,1]);
  assert.equal(view.stats.geometryUpdates, 1);
  assert.equal(view.stats.instanceUpdates, 2);
  view.dispose();
});

test('UVs share the geometry buffer and preserve tiling coordinates', () => {
  const view = createSceneView(new Map());
  try {
    const r = new SceneRegistry({assets:[1]});
    r.stage(writerFrame(0)).commit();
    view.apply(r.stage(writerFrame(6)).records);
    const {position, normal, uv} = view.get(2).attributes;
    assert.equal(uv.data, position.data);
    assert.equal(uv.data, normal.data);
    assert.equal(uv.count, 3);
    assert.deepEqual([uv.getX(0), uv.getX(1), uv.getY(2)], [-1, 2, 1]);
  } finally { view.dispose(); }
});

test('tangents share the geometry buffer and follow replacements', () => {
  const view = createSceneView(new Map([[1,new T.Group()]]));
  try {
    const r = new SceneRegistry({assets:[1]});
    const step = bytes => {
      const tx = r.stage(bytes);
      view.apply(tx.records);
      tx.commit();
      bytes.fill(0);
    };
    step(writerFrame(0));
    let drops = 0;
    for (const [tick, names] of [[7, ['normal','position','tangent','uv']],
      [6, ['normal','position','uv']], [7, ['normal','position','tangent','uv']]]) {
      view.get(2).addEventListener('dispose', () => drops++);
      step(writerFrame(tick));
      assert.deepEqual(Object.keys(view.get(2).attributes).sort(), names);
      assert.equal(view.get(4).geometry, view.get(2));
      assert.equal(view.get(5).geometry, view.get(2));
    }
    assert.equal(drops, 3);
    const {position, normal, uv, tangent} = view.get(2).attributes;
    for (const attribute of [normal, uv, tangent]) assert.equal(attribute.data, position.data);
    assert.equal(tangent.data.stride, 12);
    assert.deepEqual([tangent.itemSize, tangent.offset, tangent.count], [4, 8, 3]);
    const read = i => [tangent.getX(i), tangent.getY(i), tangent.getZ(i), tangent.getW(i)];
    assert.deepEqual(read(0), [1,0,0,1]);
    assert.deepEqual(read(1), [Math.fround(.6),Math.fround(.8),0,-1]);
    assert.deepEqual(read(2), [0,-1,0,1]);
    assert.deepEqual([uv.getX(1), normal.getZ(1), position.getX(1)], [2,1,1]);
    assert.deepEqual(view.pick(.1,.1), hit(4));
  } finally { view.dispose(); }
});

test('normal maps keep their supplied levels, and only a change of presence recompiles', () => {
  const view = createSceneView(new Map([[1,new T.Group()]]));
  const r = new SceneRegistry({assets:[1]});
  const step = bytes => {
    const tx = r.stage(bytes);
    view.apply(tx.records);
    tx.commit();
    bytes.fill(0);
  };
  const remove = id => record(11,id);
  step(writerFrame(0));
  step(writerFrame(6));
  const m = view.get(3);
  const versions = [m.version];
  const edit = (...records) => { step(frame(...records)); versions.push(m.version - versions[0]); };
  edit(texture(20,4,2), texture(21,1,1));
  const a = view.get(20), b = view.get(21);
  let drops = [];
  for (const [name, item] of Object.entries({a,b,m})) item.addEventListener('dispose', () => drops.push(name));
  assert.deepEqual([a.image.width, a.image.height, a.mipmaps.length, a.version], [4,2,3,1]);
  assert.equal(a.image.data, a.mipmaps[0].data);
  // The first uploaded row is the last wire row.
  assert.deepEqual(a.mipmaps.map(l => [...l.data.subarray(0,4)]), [[0,1,0,200],[1,0,0,200],[2,0,0,200]]);
  assert.deepEqual([a.flipY, a.generateMipmaps, a.colorSpace], [false, false, T.NoColorSpace]);
  assert.deepEqual([a.wrapS, a.wrapT, a.magFilter, a.minFilter],
    [T.RepeatWrapping, T.RepeatWrapping, T.LinearFilter, T.LinearMipmapLinearFilter]);
  assert.deepEqual([a.format, a.type], [T.RGBAFormat, T.UnsignedByteType]);

  edit(mapped(3,20));
  assert.equal(m.normalMap, a);
  assert.equal(view.get(4).material, m);
  assert.equal(view.get(5).material, m);
  edit(mapped(3,20));
  edit(mapped(3,21));
  assert.equal(m.normalMap, b);
  edit(remove(20));
  assert.deepEqual(drops, ['a']);
  edit(Buffer.from(plain));
  assert.equal(m.normalMap, null);
  edit(Buffer.from(plain));
  edit(mapped(3,21));
  assert.deepEqual(versions.slice(1), [0,1,1,1,1,2,2,3]);
  assert.equal(a.version, 1);
  assert.equal(view.get(3), m);
  view.dispose();
  assert.deepEqual(drops.sort(), ['a','b','m']);
  assert.equal(view.stats.liveObjects, 0);
});
