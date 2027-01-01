// node tests/web-graphics/technical/picking.mjs dist/web-graphics/technical/scene.wasm
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {openScene} from '../../../examples/web-graphics/scene-session.mjs';
import {pick} from '../../../examples/web-graphics/direct/pick.mjs';

const file = process.argv[2];
assert(file, 'usage: node picking.mjs path/to/scene.wasm');
const wasm = new WebAssembly.Module(readFileSync(file));
const width = 1200, height = 780;
const flange = {id: 30, instance: 0}, washer = {id: 35, instance: 3};

const solidsOnly = objects => new Map([...objects].filter(([id]) => id < 100));

function hiddenSection() {
  const scene = openScene(wasm, {controlExport: 'flange_cutaway'});
  // Paused picks complete both style and assembly transitions in one step.
  const step = input => scene.step({width, height, delta: 0, ...input}).commit();
  step();
  const whole = solidsOnly(scene.registry.objects);
  const m = whole.get(flange.id).matrices;
  const target = Array.from(m.slice(12, 15));
  const view = {target, eye: target.map((v, i) => v + 12*m[i+4])};
  step({...view, control: 90});
  step({...view, pick: flange}); // engraving to hidden lines
  const {objects, camera} = scene.registry;
  return {
    objects, whole, camera: {...camera, ...view},
    tap: (pick, pointer) => step({...view, pick, pointer}),
    style: () => Array.from(scene.registry.objects.get(6).color),
    placement: () => Array.from(scene.registry.objects.get(washer.id).matrices),
  };
}

// Give the section face a separate ID only in the independent solid ray test.
// The real tap always uses the original line hit from the full registry.
const cap = {id: 91, instance: 0};
function splitFlange(objects) {
  const solids = solidsOnly(objects);
  const g = solids.get(10), body = [], face = [];
  for (let i = 0; i < g.indices.length; i += 3) {
    const tri = g.indices.subarray(i, i+3);
    const onPlane = tri.every(j => Math.abs(g.vertices[j*g.stride+1]) < 1e-6);
    (onPlane ? face : body).push(...tri);
  }
  assert(face.length && body.length, 'expected a flange section at y = 0');
  solids.set(10, {...g, indices: body});
  solids.set(90, {...g, id: 90, indices: face});
  solids.set(cap.id, {...solids.get(flange.id), id: cap.id, geometry: 90});
  return solids;
}

// Compare with direct taps so the test follows palette and spacing changes.
const reference = hiddenSection();
const hidden = reference.style(), closed = reference.placement();
reference.tap(flange);
const ink = reference.style();
assert.deepEqual(reference.placement(), closed);
reference.tap(washer);
assert.deepEqual(reference.style(), ink);
const exploded = reference.placement();
assert.notDeepEqual(ink, hidden);
assert.notDeepEqual(exploded, closed);

for (const [name, x, y, expected] of [
  ['cap', 598, 522, cap], ['body', 598, 312, flange], ['washer', 658, 606, washer],
]) {
  const scene = hiddenSection();
  const pointer = [2*(x+.5)/width-1, 1-2*(y+.5)/height];
  const ray = objects => pick({objects, camera: scene.camera}, width, height, ...pointer);
  const hit = ray(scene.objects);
  assert(hit && hit.id >= 100 && hit.id < 300, name + ' missed line');
  assert.deepEqual(ray(splitFlange(scene.objects)), expected, name + ' geometry');
  const fastener = expected === washer;
  if (fastener) {
    assert.deepEqual(ray(scene.whole), flange, 'whole flange should obscure washer');
  }
  scene.tap(hit, pointer);
  assert.deepEqual(scene.style(), fastener ? hidden : ink, name + ' style');
  assert.deepEqual(scene.placement(), fastener ? exploded : closed, name + ' assembly');
  console.log(name, 'line', hit.id, fastener ? 'exploded' : 'restyled');
}
