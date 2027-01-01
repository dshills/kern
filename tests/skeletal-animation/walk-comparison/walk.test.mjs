import assert from 'node:assert/strict';
import {readFileSync, writeFileSync} from 'node:fs';
import {join} from 'node:path';
import test from 'node:test';
import {compile, decode, dir, request, root, size, sub, wasm, world} from '../gait/harness.mjs';

// Compile the live film math and shoe transform without building the city.
// Select one walker and leg per call, skipping the head, pack and shadows.
async function walker() {
  const film = readFileSync(join(root, 'examples/web-graphics/des-moines/main.kern'), 'utf8');
  const ik = readFileSync(join(root, 'tests/skeletal-animation/ik/driver.kern'), 'utf8');
  function section(src, start, end) {
    const a = src.indexOf(start), b = src.indexOf(end, a);
    assert.ok(a >= 0 && b > a, `update probe boundaries: ${start} … ${end}`);
    return src.slice(a, b);
  }
  writeFileSync(join(dir, 'walker.kern'), [
    section(ik, 'module legs', 'func v('), 'import "std/scene"',
    section(ik, 'func v(', 'func close('),
    section(film, 'func wave(', '\n}\n') + '\n}',
    section(film, 'struct Walker {', 'func pedestrians('),
    'extern "C" func sample(t: f32, k: usize, field: usize) -> f64 {',
    '    chain := leg()',
    '    i := 0usize',
    '    var parts: [5][72]scene.Matrix = zero()',
    section(film, 'seated := i >=', 'parts[0][i] = walker.pose'),
    section(film, 'j := 2usize * i + k\n            dir :=', '// A soft contact patch'),
    readFileSync(new URL('probe.kern', import.meta.url), 'utf8'),
  ].join('\n'));
  compile('build', '--target=wasm32', '--stack-bytes=65536', '-o', 'walker.wasm', 'walker.kern');
  const {instance} = await WebAssembly.instantiate(readFileSync(join(dir, 'walker.wasm')),
    {env: {kern_trap(...args) { throw Error(String(args)); }}});
  return instance.exports.sample;
}

// Skip a plant already underway at the start. Compare each foot to its own
// touchdown, including vertical motion, while the actor advances.
function check(name, frames, support, duty, ground, tolerance) {
  const anchors = [], counts = frames[0].feet.map(() => 0);
  let drift = 0, lift = 0, planted = 0;
  for (const {feet} of frames) {
    const down = feet.filter(f => f.down).length;
    assert.ok(down >= support && down <= support + 1);
    planted += down;
    feet.forEach(({down, at}, i) => {
      if (!down) {
        anchors[i] = null;
        lift = Math.max(lift, at[1] - ground);
      } else {
        assert.ok(Math.abs(at[1] - ground) < tolerance);
        if (anchors[i] === null) {
          anchors[i] = at;
          counts[i]++;
        }
        if (anchors[i]) drift = Math.max(drift, size(sub(at, anchors[i])));
      }
    });
  }
  const fraction = planted / (frames.length * counts.length);
  console.log({name, counts, fraction, drift, lift});
  assert.ok(counts.every(n => n >= 3));
  assert.ok(Math.abs(fraction - duty) < 0.01);
  assert.ok(drift < tolerance && lift > 0.03);
  assert.ok(Math.abs(frames.at(-1).root - frames[0].root) > 2.5);
}

test('flat straight walking at 120 Hz', async () => {
  const sample = await walker();
  let knee = 0, ankle = 0;
  const film = Array.from({length: 480}, (_, frame) => {
    const t = 17 + frame / 120;
    const phase = sample(t, 0, 0);
    const feet = [0, 1].map(k => {
      const [p, x, y, z, mid, tip] = Array.from({length: 6}, (_, field) => sample(t, k, field));
      assert.ok(p >= 0 && p < 1);
      if (k) assert.ok(Math.abs(Math.abs(p - phase) - 0.5) < 1e-5);
      knee = Math.max(knee, mid);
      ankle = Math.max(ankle, tip);
      return {down: p <= 0.5, at: [x, y, z]};
    });
    assert.equal(sample(t, 0, 7), 0);
    return {root: sample(t, 0, 6), feet};
  });
  console.log({knee, ankle});
  assert.ok(knee < 1e-6 && ankle < 1e-9);
  check('walker', film, 1, 0.5, 0.32, 1e-4);

  // Three full strides between acceleration and braking.
  const requests = Array.from({length: 396}, (_, i) => request({first: 6}, 1.1 + i / 120));
  const leads = [0.2, 0.7, 0, 0.5]; // fore L/R, hind L/R
  const doe = wasm('debug')(requests).map((raw, i) => {
    const pose = decode(raw);
    assert.equal(pose.code, 0);
    const fk = world(pose);
    return {root: pose.actor[2], feet: pose.hooves.map((h, foot) => {
      const phase = (1 + i / 132 - leads[foot]) % 1;
      // Allow either classification on a boundary sampled exactly.
      if (Math.min(phase, 1 - phase, Math.abs(phase - 0.38)) > 1e-9) {
        assert.equal(h.planted, phase > 0.38);
      }
      assert.ok(h.reached);
      return {down: h.planted, at: fk[h.joint].at};
    })};
  });
  check('doe', doe, 2, 0.62, 0, 1e-9);
});
