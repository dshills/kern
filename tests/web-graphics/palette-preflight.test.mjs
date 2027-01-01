import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import test from 'node:test';
import {SceneRegistry} from '../../examples/web-graphics/scene-protocol.mjs';
import {project} from '../../examples/web-graphics/direct/frame.mjs';
import {identity} from '../../examples/web-graphics/direct/scene.mjs';
import {directionalShadow} from '../../examples/web-graphics/direct/shadow.mjs';
import {paletteDraws, checkPaletteViews} from '../../examples/web-graphics/direct/palette-preflight.mjs';
import {floats, frame, record, words} from './protocol-fixtures.mjs';

const golden = name => readFileSync(new URL('../../specs/skeletal-animation/palette/golden/'+name+'.bin',import.meta.url));
function scene(...names) {
  const registry = new SceneRegistry({profile:'PAL1'});
  for (const name of names) registry.stage(golden(name)).commit();
  return registry;
}
function place(id, x, scale, rotation = [0,0,0,1]) {
  return record(6,id,floats(x,0,0,...rotation,...scale));
}
function candidate(registry,...records) {
  const bytes = frame(...records);
  bytes.writeUInt32LE(4,4);
  return registry.stage(bytes).candidate.objects;
}
function encloses({min,max},lo,hi) {
  for (let i = 0; i < 3; i++) {
    assert.ok(min[i] <= lo[i] && lo[i]-min[i] < .001);
    assert.ok(max[i] >= hi[i] && max[i]-hi[i] < .001);
  }
}

test('lit pose and ancestor-only edits recheck every view while sharing the model box', () => {
  const registry = scene();
  let posed;
  for (const [name,lo,hi] of [
    ['lit',[0,0,0],[2,1,0]],
    ['lit-pose',[3,0,-1.6],[4.2,1,0]],
    ['lit-parent',[0,0,-1.6],[1.2,1,0]],
  ]) {
    const stage = registry.stage(golden(name)), {objects,camera} = stage.candidate;
    const draws = paletteDraws(objects), [draw] = draws;
    assert.deepEqual(draws.map(d => d.node.id),[12]);
    encloses(draw.worldBox,lo,hi);
    if (name === 'lit-pose') posed = draw;
    if (name === 'lit-parent') {
      assert.equal(draw.modelBox,posed.modelBox);
      assert.equal(draw.node,posed.node);
      encloses(posed.worldBox,[3,0,-1.6],[4.2,1,0]);
    }
    const light = directionalShadow(objects,draws,true,() => [[2,0,-1],[8,8,4]]);
    assert.ok(light);
    for (const backend of ['webgpu','webgl2']) checkPaletteViews(draws,project(camera,1,backend),light);
    stage.commit();
  }
});

test('bad-world leaves the committed pose intact and safe model data can still overflow placement', () => {
  const registry = scene('setup'), before = registry.objects.get(11);
  const stage = registry.stage(golden('bad-world'));
  assert.throws(() => paletteDraws(stage.candidate.objects),RangeError);
  assert.equal(registry.objects.get(11),before);
  assert.deepEqual(paletteDraws(registry.objects).map(d => d.node.id),[12,22]);
  const lit = scene('lit','lit-pose');
  const pose = lit.objects.get(11);
  const rows = [...pose.rows];
  rows[3] = rows[15] = 2e38;
  const edit = record(21,11,words(pose.jointCount),floats(...rows));
  const objects = candidate(lit,edit);
  assert.ok(paletteDraws(objects)[0].modelBox.max[0] > 1e38);
  const cancelled = candidate(lit,place(8,-2e38,[2,1,1]),place(10,2e38,[1,1,1]));
  assert.throws(() => paletteDraws(cancelled),/ancestor composition/);
  assert.throws(() => paletteDraws(candidate(lit,edit,place(8,-2e38,[2,1,1]))),RangeError);
});

test('nested rotation, translation and nonuniform scale compose once and preserve normal orientation', () => {
  const registry = scene('lit');
  const objects = candidate(registry,place(8,5,[2,3,4],[0,0,.70710678,.70710678]),place(10,1,[1,2,1]));
  const [draw] = paletteDraws(objects);
  encloses(draw.worldBox,[-1,2,0],[5,6,0]);
  const expected = [0,1,0,-1/3,0,0,0,0,.5];
  draw.worldNormal.forEach((x,i) => assert.ok(Math.abs(x-expected[i]) < 1e-12));
  for (const s of [1e-25,1e20,1e-10]) {
    assert.throws(() => paletteDraws(candidate(registry,place(8,0,[s,s,s === 1e-10 ? 1 : s]))),RangeError);
  }
});

test('unchanged draws reject overflowing clip x, w, light projection and GL depth conversion', () => {
  const draws = paletteDraws(scene('lit','lit-pose').objects);
  const light = {matrix:identity,depth:[.5,.25]};
  checkPaletteViews(draws,identity,[light,light]);
  for (const i of [0,3]) {
    const matrix = [...identity];
    matrix[i] = 1e38;
    matrix[12+i] = -3e38;
    assert.throws(() => checkPaletteViews(draws,matrix),RangeError);
    if (!i) assert.throws(() => checkPaletteViews(draws,identity,[light,{...light,matrix}]),RangeError);
  }
  for (const depth of [[0,1.2e38],[0,1e-40],[Infinity,1]]) {
    assert.throws(() => checkPaletteViews(draws,identity,{...light,depth}),/light depth/);
  }
});
