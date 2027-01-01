import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import test from 'node:test';
import {SceneRegistry} from '../../examples/web-graphics/scene-protocol.mjs';
import {directFrame} from '../../examples/web-graphics/direct/frame.mjs';

import {mapContent, sameContent} from '../../examples/web-graphics/direct/shadow.mjs';

const options = {profile:'PAL1'};
const golden = name=>readFileSync(new URL('../../specs/skeletal-animation/palette/golden/'+name+'.bin',import.meta.url));

for (const backend of ['webgpu','webgl2']) {
  const prepare = snapshot=>directFrame(snapshot,640,480,backend,options);
  test(backend+' stages independent posed parts without disturbing the displayed frame',()=>{
    const registry = new SceneRegistry(options);
    registry.stage(golden('setup')).commit();
    assert.throws(()=>directFrame(registry,640,480,backend),/PAL1/);
    const first = prepare(registry);
    registry.stage(golden('share')).commit();
    const next = registry.stage(golden('single'));
    const frame = prepare(next.candidate);
    assert.deepEqual(frame.stats,{draws:3,instances:3,triangles:3});
    const [a,b,c] = frame.draws;
    assert.equal(a.palette,c.palette);
    assert.notEqual(a.skin,c.skin);
    assert.equal(a.geometry,c.geometry);
    assert.notEqual(a.palette,first.draws[0].palette);
    assert.equal(b.palette,first.draws[1].palette);
    assert.equal(prepare(registry).draws[0].palette,first.draws[0].palette);
    next.commit();
    assert.equal(prepare(registry).draws[0].palette,a.palette);
  });
  test(backend+' prepares shadows from candidate poses without invalidating the current map',()=>{
    const registry = new SceneRegistry(options);
    const stage = name=>registry.stage(golden(name));
    const draw = snapshot=>directFrame(snapshot,640,480,backend,{...options,shadow:{casters:[12]}});
    stage('lit').commit();
    stage('lit-pose').commit();
    const current = draw(registry), content = mapContent(current);
    const repeat = stage('lit-pose');
    const next = draw(repeat.candidate);
    assert.deepEqual(current.shadow,next.shadow);
    assert.ok(!sameContent(content,mapContent(next)));
    assert.ok(sameContent(content,mapContent(draw(registry))));
    repeat.commit();
    assert.ok(sameContent(mapContent(next),mapContent(draw(registry))));
    assert.ok(!sameContent(mapContent(next),mapContent(draw(stage('lit-parent').candidate))));
  });
  test(backend+' mixes ordinary and posed geometry and rejects unsafe placement before commit',()=>{
    const registry = new SceneRegistry(options);
    registry.stage(golden('lit')).commit();
    const frame = prepare(registry);
    assert.deepEqual(frame.draws.map(d=>d.node.id),[7,12]);
    assert.equal(frame.draws[0].skin,undefined);
    assert.equal(frame.draws[1].skin.id,4);
    const bad = registry.stage(golden('bad-world'));
    assert.throws(()=>prepare(bad.candidate),/PAL1/);
    assert.equal(prepare(registry).draws[1].palette,frame.draws[1].palette);
  });
}
