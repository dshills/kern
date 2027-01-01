import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import test from 'node:test';
import {SceneRegistry} from '../../examples/web-graphics/scene-protocol.mjs';
import {camera, floats, frame, mapped, matrices, record, texture, triangle, words} from './protocol-fixtures.mjs';

const golden = name => readFileSync(new URL('../../specs/skeletal-animation/palette/golden/' + name + '.bin', import.meta.url));
function pal(...records) {
  const bytes = frame(...records);
  bytes.writeUInt32LE(4, 4);
  return bytes;
}
const remove = id => record(11, id);
function scene(...frames) {
  const registry = new SceneRegistry({profile: 'PAL1'});
  for (const name of frames) registry.stage(golden(name)).commit();
  return registry;
}

test('PAL1 must be selected explicitly, even for empty frames', () => {
  assert.throws(() => new SceneRegistry({profile: 'PAL1+ORB1'}), /profile/);
  const v1 = new SceneRegistry();
  assert.throws(() => v1.stage(pal()), /version/);
  assert.throws(() => v1.stage(frame(golden('single').subarray(16))), /opcode/);
  assert.throws(() => scene().stage(frame(camera)), /version/);
  scene('setup').stage(pal()).commit();
});

test('owned snapshots, shared parts and ordered teardown', () => {
  const registry = scene();
  const bytes = golden('setup'), setup = registry.stage(bytes);
  bytes.fill(0);
  assert.equal(registry.objects.size, 0);
  assert.equal(setup.candidate.camera.id, 1);
  setup.commit();
  assert.equal(registry.retainedBytes, 6300);
  const rest = registry.objects.get(11), skin = registry.objects.get(4);
  assert.deepEqual([...skin.joints.slice(8)], [0,1,0,0]);
  assert.deepEqual([...skin.weights.slice(8)], [.5,.5,0,0]);
  const other = registry.objects.get(21);
  for (const [name, charge] of [['share',6372], ['single',6372], ['unshare',6300],
    ['swap',6300], ['retire',3228], ['release',0]]) {
    const input = golden(name), stage = registry.stage(input);
    input.fill(0);
    const {objects, retainedBytes} = stage.candidate;
    assert.equal(retainedBytes, charge);
    if (name === 'single') {
      for (const id of [12,31]) {
        assert.equal(objects.get(id), registry.objects.get(id));
        assert.equal(objects.get(objects.get(id).palette).rows[15], 1);
      }
      assert.equal(objects.get(21), other);
      assert.equal(registry.objects.get(11), rest);
    }
    if (name === 'swap') assert.deepEqual(objects.get(11).rows, rest.rows);
    if (name === 'swap' || name === 'retire') assert.equal(objects.get(21).rows[15], 1);
    stage.commit();
    assert.equal(registry.objects, objects);
    assert.equal(registry.retainedBytes, charge);
  }
  assert.equal(rest.rows[15], 0);
  assert.deepEqual([...registry.objects.keys()], [1]);
  assert.throws(() => registry.stage(pal(triangle)), /Duplicate ID/);
});

for (const name of ['setup-padding','setup-weight','setup-rig','lit-tie','owner','palette','geometry',
  'length','short','count','reflection','nan','duplicate','remove','share-release','group','second','map']) {
  test('atomic rejection of bad-' + name, () => {
    const registry = name.startsWith('setup-') || name === 'lit-tie' ? scene() :
      name === 'share-release' ? scene('setup','share') : scene('setup');
    const {objects, camera, retainedBytes} = registry;
    const before = structuredClone(objects);
    assert.throws(() => registry.stage(golden('bad-' + name)), error =>
      error.code === 'FRAME' && error.offset >= 16 && error.id > 0);
    assert.equal(registry.objects, objects);
    assert.deepEqual(objects, before);
    assert.equal(registry.camera, camera);
    assert.equal(registry.retainedBytes, retainedBytes);
    // Probe private ID history and edges after rejection, independently of session policy.
    if (!camera) registry.stage(golden('setup')).commit();
    if (name === 'share-release') registry.stage(golden('unshare')).commit();
    if (name === 'map') registry.stage(pal(texture(40,1,1), mapped(41,40))).commit();
    registry.stage(golden('retire')).commit();
    registry.stage(golden('release')).commit();
  });
}

test('equal replacements get independent revisions, including competing candidates', () => {
  const registry = scene('setup','single'), old = registry.objects.get(11);
  const a = registry.stage(golden('single')), b = registry.stage(golden('single'));
  const next = a.candidate.objects.get(11);
  assert.notEqual(next.rows, old.rows);
  assert.deepEqual(next.rows, old.rows);
  assert.notEqual(next.revision, old.revision);
  assert.notEqual(next.revision, b.candidate.objects.get(11).revision);
  assert.equal(a.records[0].revision, next.revision);
  a.commit();
  assert.throws(b.commit, /Stale/);
  assert.throws(a.commit, /Stale/);
  assert.equal(registry.objects.get(11), next);
});

test('numeric world admission can discard a structurally valid candidate before publication', () => {
  const registry = scene('setup'), prior = registry.objects;
  const {candidate} = registry.stage(golden('bad-world'));
  assert.equal(candidate.objects.get(10).transform.scale[0], 2);
  assert.ok(candidate.objects.get(11).rows[15] > 3e38);
  assert.equal(registry.objects, prior);
  assert.equal(prior.get(11).rows[15], 0);
  assert.equal(prior.get(10).transform, undefined);
});

test('lit pose and ancestor changes preserve leaf identity, mapped leaves resolve skin geometry', () => {
  const registry = scene('lit'), leaf = registry.objects.get(12);
  registry.stage(golden('lit-pose')).commit();
  const pose = registry.objects.get(11);
  registry.stage(golden('lit-parent')).commit();
  assert.equal(registry.objects.get(12), leaf);
  assert.equal(registry.objects.get(11), pose);
  assert.equal(registry.objects.get(8).transform.translation[0], -3);
  const mappedScene = scene('lit','lit-map');
  assert.equal(mappedScene.objects.get(13).material, 41);
  assert.throws(() => mappedScene.stage(pal(remove(41))), /removal/);
  assert.throws(() => scene('setup').stage(pal(texture(40,1,1), mapped(3,40))), /UVs/);
});

test('leaf commands, one write including creation, and immediate release of ownership', () => {
  const registry = scene('setup','share');
  assert.throws(() => registry.stage(pal(record(6,12,floats(0,0,0,0,0,0,1,1,1,1)))), /node/);
  assert.throws(() => registry.stage(pal(record(12,12,words(1),matrices(1,0)))), /Batch/);
  const setup = golden('setup'), both = pal(setup.subarray(16), golden('single').subarray(16));
  both.writeUInt32LE(setup.readUInt32LE(12) + 1, 12);
  assert.throws(() => scene().stage(both), /Duplicate palette write/);
  const release = [remove(12),remove(22),remove(4)];
  assert.throws(() => registry.stage(pal(...release, triangle)), /held by skin/);
  registry.stage(pal(...release, remove(31), remove(30), triangle, remove(11),
    record(19,32,words(10,1,0,1),floats(1,0,0,0,0,1,0,0,0,0,1,0)))).commit();
  assert.equal(registry.objects.get(32).owner, 10);
});

test('skin weights normalize after packed order, distinctness and padding checks', () => {
  const registry = scene('setup');
  const share = golden('share'), first = 16 + 36;
  share.writeFloatLE(.999995, first + 8);
  assert.equal(registry.stage(share).candidate.objects.get(30).weights[0], 1);
  for (const [indices, weights] of [
    [[0,1,0,0],[.5,.3,.2,0]], [[1,0,0,0],[.2,.8,0,0]], [[1,0,2,0],[.8,0,.2,0]],
    [[1,2,0,0],[1,0,0,0]], [[1,0,0,0],[1,-1e-6,0,0]], [[1,0,0,0],[NaN,0,0,0]],
  ]) {
    indices.forEach((index,i) => share.writeUInt16LE(index, first + 2*i));
    floats(...weights).copy(share, first + 8);
    assert.throws(() => registry.stage(share), {code:'FRAME', id:30});
  }
});

test('a transient skin charge over 64 MiB fails before a later removal', () => {
  const registry = scene('setup');
  // Split the remaining bytes across four geometries, rounding down to whole triangles.
  const count = 3 * Math.floor(((2**26 - registry.retainedBytes) / 4 - 72) / 12);
  const large = pal(record(2,100,words(3,count),triangle.subarray(24,96),Buffer.alloc(4*count)));
  for (let id = 100; id < 104; id++) {
    large.writeUInt32LE(id, 24);
    registry.stage(large).commit();
  }
  const before = registry.retainedBytes;
  assert.ok(2**26 - before >= 0 && 2**26 - before < 72);
  const skin = golden('share').subarray(16,16+108);
  assert.throws(() => registry.stage(pal(skin,remove(100))), /Retained payload/);
  assert.equal(registry.retainedBytes, before);
  registry.stage(pal(remove(100),skin)).commit();
  assert.equal(registry.retainedBytes, before - (72 + 4*count) + 72);
});

test('both rig words and the joint count participate in binding, updates preserve count', () => {
  const registry = scene('setup');
  for (const [offset,value] of [[32,1],[28,0],[24,63],[24,257],[20,0xffffffff]]) {
    const bytes = golden('share');
    bytes.writeUInt32LE(value,16 + offset);
    assert.throws(() => registry.stage(bytes), {code:'FRAME'});
  }
  const identity = floats(1,0,0,0,0,1,0,0,0,0,1,0);
  assert.throws(() => registry.stage(pal(record(21,11,words(1),identity))), /Palette mismatch/);
  for (const [offset,value] of [[0,1.00001],[4,.00002]]) {
    const bytes = golden('single');
    bytes.writeFloatLE(value,36 + offset);
    assert.throws(() => registry.stage(bytes), /joint transform/);
  }
});
