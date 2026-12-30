import test from 'node:test';
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {createRequire} from 'node:module';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {fileURLToPath, pathToFileURL} from 'node:url';
import {openScene} from '../../examples/web-graphics/scene-session.mjs';
import {createSceneView} from '../../examples/web-graphics/scene-view.mjs';

const require = createRequire(new URL('../../examples/web-graphics/package.json', import.meta.url));
const T = await import(pathToFileURL(require.resolve('three/webgpu')));

// Author the starter directly in Three.js. Consume only the Kern positions
// and indices, expand the triangles and derive flat normals from winding.
function standaloneBox({vertices, indices}) {
  const positions = [];
  for (const i of indices) positions.push(...vertices.subarray(6*i, 6*i+3));
  const geometry = new T.BufferGeometry();
  geometry.setAttribute('position', new T.Float32BufferAttribute(positions, 3));
  geometry.computeVertexNormals();
  const material = new T.MeshStandardMaterial({
    color: new T.Color(.04, .6, .4), roughness: .3, metalness: .1,
  });
  const box = new T.Mesh(geometry, material);
  const camera = new T.PerspectiveCamera(45, 1, .01, 1000);
  camera.position.set(2, 2, 4);
  camera.lookAt(0, 0, 0);
  const sun = new T.DirectionalLight(0xffffff, 2);
  sun.position.set(.48, .64, .6);
  const scene = new T.Scene();
  scene.add(box, camera, sun, new T.AmbientLight(0xffffff, .85));
  scene.updateMatrixWorld();
  return {scene, camera, box};
}

test('stock starter matches a standalone Three.js scene using the same Kern triangles', t => {
  const dir = mkdtempSync(join(tmpdir(), 'kern-box-'));
  t.after(() => rmSync(dir, {recursive: true, force: true}));
  const cwd = fileURLToPath(new URL('../../', import.meta.url));
  const kern = process.env.KERN || join(dir, 'kern');
  if (!process.env.KERN) execFileSync('go', ['build', '-o', kern, './cmd/kern'], {cwd});
  const out = join(dir, 'box.wasm');
  execFileSync(kern, ['build', '--target=wasm32', '--opt=release', '-o', out,
    'examples/web-graphics/box/main.kern'], {cwd, stdio: 'inherit'});
  const session = openScene(readFileSync(out));
  const view = createSceneView();
  t.after(() => { view.dispose(); session.dispose(); });
  const frame = session.step({width: 512, height: 512});
  const ref = standaloneBox(frame.records.find(r => r.op === 2));
  t.after(() => { ref.box.geometry.dispose(); ref.box.material.dispose(); });
  view.apply(frame.records);
  frame.commit();
  view.scene.updateMatrixWorld();

  const box = view.get(3);
  const near = (a, b) => assert.ok(Math.abs(a - b) < 1e-6, `${a} vs ${b}`);
  const sameColor = (a, b) => {
    for (const channel of ['r', 'g', 'b']) near(a.color[channel], b.color[channel]);
  };
  sameColor(box.material, ref.box.material);
  near(box.material.roughness, ref.box.material.roughness);
  near(box.material.metalness, ref.box.material.metalness);
  for (const light of ref.scene.children.filter(node => node.isLight)) {
    const stock = view.scene.getObjectByProperty('type', light.type);
    sameColor(stock, light);
    near(stock.intensity, light.intensity);
    if (light.isDirectionalLight) near(stock.position.distanceTo(light.position), 0);
  }
  const {position, normal} = ref.box.geometry.attributes;
  assert.equal(position.count, 36);
  assert.equal(box.geometry.index.count, position.count);
  const vector = (attr, i) => new T.Vector3().fromBufferAttribute(attr, i);
  for (let i = 0; i < position.count; i++) {
    const j = box.geometry.index.getX(i);
    const p = vector(position, i).applyMatrix4(ref.box.matrixWorld).project(ref.camera);
    const q = vector(box.geometry.attributes.position, j).applyMatrix4(box.matrixWorld).project(view.camera);
    assert.ok(p.distanceTo(q) < 1e-6, 'projected vertex ' + i);
    assert.ok(vector(normal, i).equals(vector(box.geometry.attributes.normal, j)), 'face normal ' + i);
  }
  const ray = new T.Raycaster();
  let hits = 0;
  for (let x = -10; x <= 10; x++) for (let y = -10; y <= 10; y++) {
    ray.setFromCamera({x: x/20, y: y/20}, ref.camera);
    const hit = ray.intersectObject(ref.scene)[0];
    if (hit) hits++;
    assert.equal(view.pick(x/20, y/20).id, hit ? 3 : 0, 'ray ' + [x, y]);
  }
  assert.ok(hits > 0 && hits < 441);
  const update = session.step({width: 512, height: 512, pick: view.pick(0, 0)});
  view.apply(update.records);
  update.commit();
  ref.box.material.color.setRGB(1, .4, .1);
  sameColor(box.material, ref.box.material);
  t.diagnostic(`12 triangles, ${hits} hits and ${441 - hits} misses`);
});
