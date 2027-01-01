import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {SceneRegistry} from '../../examples/web-graphics/scene-protocol.mjs';
import {identity, local, multiply} from '../../examples/web-graphics/direct/scene.mjs';
import {directionalShadow, mapContent, sameContent, sceneBox} from '../../examples/web-graphics/direct/shadow.mjs';

function step(registry, name) {
  const url = new URL('../../specs/skeletal-animation/palette/golden/'+name+'.bin',import.meta.url);
  registry.stage(readFileSync(url)).commit();
  const {objects} = registry;
  function worldOf(id) {
    if (!id) return identity;
    const {parent,transform} = objects.get(id), world = worldOf(parent);
    return transform ? multiply(world,local(transform)) : world;
  }
  return [...objects.values()].filter(r => r.op === 20).map(node => {
    const skin = objects.get(node.skin), palette = objects.get(node.palette);
    return {node,skin,palette,geometry:objects.get(skin.geometry),instances:1,world:worldOf(node.parent)};
  });
}

// Hold the projection fixed to isolate changes in the caster inputs.
const content = (draws, ...ids) => mapContent({draws,shadow:{
  matrix:identity,depth:[.5,.5],casters:ids.length ? new Set(ids) : undefined,
}});

test('automatic shadow fitting follows the pose and its ancestor', () => {
  const registry = new SceneRegistry({profile:'PAL1'});
  const rest = step(registry,'lit'), posed = step(registry,'lit-pose');
  const moved = step(registry,'lit-parent');
  const fit = draws => directionalShadow(registry.objects,draws,true);
  const [center,half] = sceneBox(posed);
  assert.ok(Math.abs(center[0]-3.6) < .0001 && half[0] >= .6 && half[0] < .6001);
  assert.ok(center[2]-half[2] < -1.6 && center[2]+half[2] > 0);
  assert.notDeepEqual(fit(rest).depth,fit(posed).depth);
  assert.equal(posed[0].palette,moved[0].palette);
  assert.ok(Math.abs(sceneBox(moved)[0][0]-.6) < .0001);
  assert.notDeepEqual(fit(posed).matrix,fit(moved).matrix);
  assert.ok(!sameContent(content(posed),content(moved)));
});

test('repeating a palette write invalidates even an identical shadow fit', () => {
  const registry = new SceneRegistry({profile:'PAL1'});
  step(registry,'lit');
  const a = step(registry,'lit-pose'), b = step(registry,'lit-pose');
  assert.deepEqual(directionalShadow(registry.objects,a,true),directionalShadow(registry.objects,b,true));
  assert.ok(!sameContent(content(a),content(b)));
  const [draw] = a;
  assert.ok(sameContent(content(a),content([{...draw,palette:{...draw.palette}}])));
  assert.ok(!sameContent(content(a),content([{...draw,skin:{...draw.skin}}])));
});

test('shared skin keeps separate actors while shared palette updates every part', () => {
  const registry = new SceneRegistry({profile:'PAL1'});
  step(registry,'setup');
  const before = step(registry,'share'), after = step(registry,'single');
  const [a,b,part] = before;
  assert.equal(a.skin,b.skin);
  assert.equal(a.palette,part.palette);
  assert.ok(Math.abs(sceneBox([b])[0][0]-sceneBox([a])[0][0]-3) < .0001);
  assert.deepEqual(sceneBox([b]),sceneBox([after[1]]));
  assert.ok(sameContent(content(before,22),content(after,22)));
  for (const id of [12,31]) assert.ok(!sameContent(content(before,id),content(after,id)));
});

test('world bounds include rotated, scaled poses and reject f32 overflow', () => {
  const registry = new SceneRegistry({profile:'PAL1'});
  step(registry,'lit');
  const [draw] = step(registry,'lit-pose');
  const world = [0,2,0,0, -3,0,0,0, 0,0,1,0, 5,-1,0,1];
  const [center,half] = sceneBox([{...draw,world}]);
  // x = 5 - 3y, y = 2x - 1.
  assert.ok(Math.abs(center[0]-3.5) < .0001 && half[0] > 1.5 && half[0] < 1.5001);
  assert.ok(Math.abs(center[1]-6.2) < .0001 && half[1] > 1.2 && half[1] < 1.2001);
  world[1] = 1e38;
  assert.throws(() => sceneBox([{...draw,world}]),/finite PAL1/);
});
