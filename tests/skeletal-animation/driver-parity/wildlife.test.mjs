// KERN=/path/to/self-hosted/kern node --test tests/skeletal-animation/driver-parity/wildlife.test.mjs
// wildlife-palette checks shared vs PAL1 within a driver. Here each profile
// must emit the same scene records across drivers, including setup and replay.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import test from 'node:test';
import {isDeepStrictEqual} from 'node:util';
import {openScene} from '../../../examples/web-graphics/scene-session.mjs';

const root = resolve(import.meta.dirname, '../../..');
const installed = process.env.KERN || 'kern';

test('Wildlife wasm32 release matches the Go seed', async t => {
  const dir = mkdtempSync(join(tmpdir(), 'wildlife-parity-'));
  t.after(() => rmSync(dir, {recursive: true, force: true}));
  const seed = join(dir, 'seed');
  execFileSync('go', ['build', '-o', seed, './cmd/kern'], {cwd: root});

  for (const profile of ['shared', 'PAL1']) await t.test(profile, t => {
    const palette = profile === 'PAL1';
    const packets = [];
    const sessions = [seed, installed].map((driver, i) => {
      const out = join(dir, profile + i + '.wasm');
      execFileSync(driver, ['build', '--target=wasm32', '--opt=release', '-o', out,
        ...(palette ? ['palette/main.kern'] : [])], {
        cwd: join(root, 'examples/web-graphics/wildlife'), env: {...process.env, KERN_ROOT: root},
      });
      const session = openScene(readFileSync(out), palette ? {profile, preflight: () => true} : {});
      t.after(() => session.dispose());
      // Capture the wire image before decoding can discard padding or flags.
      const registry = session.registry;
      const stage = registry.stage.bind(registry);
      registry.stage = bytes => {
        packets[i] = Buffer.from(bytes);
        return stage(bytes);
      };
      return session;
    });

    function step(tick, delta, pick) {
      const camera = sessions[0].registry.camera;
      const input = {width: 1200, height: 780, eye: camera?.eye, target: camera?.target, delta, pick};
      packets.length = 0;
      const [a, b] = sessions.map(session => session.step(input));
      assert.equal(b.bytes, a.bytes, 'frame size at tick ' + tick);
      assert.equal(b.records.length, a.records.length, 'record count at tick ' + tick);
      for (const [i, record] of a.records.entries()) {
        assert.ok(isDeepStrictEqual(record, b.records[i]),
          `tick ${tick}, record ${i}, op ${record.op}, id ${record.id}`);
      }
      assert.equal(packets[0].length, a.bytes);
      assert.ok(packets[0].equals(packets[1]), 'wire bytes at tick ' + tick);
      a.commit();
      b.commit();
      return sessions[0].registry.objects.get(1).transform.translation[2];
    }

    const origin = step(0, 0);
    const z = [origin];
    // Include the late idle gestures after the second walking bout.
    const end = 20 * 60;
    for (let tick = 1; tick <= end; tick++) z.push(step(tick, 1/60));
    assert.ok(z[360] < origin);
    assert.equal(z[420], z[360]); // listening
    assert.ok(z[780] < z[420]);
    assert.equal(z[end], z[end - 60]);
    assert.equal(step(end + 1, 0, {id: 30}), origin);
    for (let tick = 1; tick <= 60; tick++) assert.equal(step(end + 1 + tick, 1/60), z[tick]);
  });
});
