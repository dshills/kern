// Real normal map frames from end to end: std/texture makes the chains,
// std/scene writes them from wasm, and the scene host turns them into the
// Three.js materials it draws. The expected bytes never come from Kern.
import test from 'node:test';
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {createRequire} from 'node:module';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {fileURLToPath, pathToFileURL} from 'node:url';
import {encodeInput} from '../../examples/web-graphics/scene-protocol.mjs';
import {openScene} from '../../examples/web-graphics/scene-session.mjs';
import {createSceneView} from '../../examples/web-graphics/scene-view.mjs';
import {record, frame, words, floats} from './protocol-fixtures.mjs';

const cwd = fileURLToPath(new URL('../../', import.meta.url));
const require = createRequire(new URL('../../examples/web-graphics/package.json', import.meta.url));
const T = await import(pathToFileURL(require.resolve('three/webgpu')));
const shape = {width: 960, height: 540};
const PANEL = 1, FINISH = 2, MESH = 3, CAMERA = 4, FIRST = 10, SECOND = 11, THIRD = 12;

// ---- Exact oracle. Every product here is an integer below 2^53. ----

// 127.5 + 127.5*s/sqrt(n) rounded half up, without the square root.
function code(s, n) {
  for (let v = 255; v > 0; v--) {
    const a = 2*v - 256, b = 255*s;
    if (a <= 0 ? b >= 0 || a*a*n >= b*b : b >= 0 && a*a*n <= b*b) return v;
  }
  return 0;
}

// Strength is num / den, and a slope is measured over one or two texels.
function slope(at, i, n, tile) {
  if (tile) return at((i + 1) % n) - at((i + n - 1) % n);
  const lo = Math.max(i - 1, 0), hi = Math.min(i + 1, n - 1);
  return lo === hi ? 0 : (at(hi) - at(lo)) * 2 / (hi - lo);
}
function base(w, h, [num, den], tile) {
  const height = (x, y) => (x*x*23 + y*y*5 + y*41 + x*y*17) & 255;
  const out = [];
  for (let y = 0; y < h; y++) {
    for (let x = 0; x < w; x++) {
      const nx = -num * slope(i => height(i, y), x, w, tile);
      const ny = num * slope(i => height(x, i), y, h, tile); // +Y is up, against the rows
      const nz = 510 * den, n = nx*nx + ny*ny + nz*nz;
      out.push(code(nx, n), code(ny, n), code(nz, n), (250 - x*13 - y*9) & 255);
    }
  }
  return out;
}

// Area weights of the source texels under one target texel.
function taps(n, i) {
  const d = Math.max(1, n >> 1);
  if (n === 1) return [[0, 1]];
  return n % 2 ? [[2*i, d - i], [2*i + 1, d], [2*i + 2, i + 1]] : [[2*i, 1], [2*i + 1, 1]];
}
function halve({width, height, data}) {
  const w = Math.max(1, width >> 1), h = Math.max(1, height >> 1), out = [];
  for (let y = 0; y < h; y++) {
    for (let x = 0; x < w; x++) {
      const sum = [0, 0, 0, 0], seen = new Set();
      let total = 0;
      for (const [sy, wy] of taps(height, y)) {
        for (const [sx, wx] of taps(width, x)) {
          const texel = data.slice(4*(sy*width + sx), 4*(sy*width + sx) + 4);
          for (let c = 0; c < 4; c++) sum[c] += wx * wy * (c < 3 ? 2*texel[c] - 255 : texel[c]);
          total += wx * wy;
          seen.add(texel.slice(0, 3).join());
        }
      }
      const n = sum[0]**2 + sum[1]**2 + sum[2]**2;
      // std/texture has special rules for equal and for canceling normals. The
      // maps here avoid both, so plain renormalization is the whole story.
      assert.ok(seen.size > 1 && n > 3*total*total, 'Oracle case needs a special rule');
      out.push(code(sum[0], n), code(sum[1], n), code(sum[2], n), Math.floor((2*sum[3] + total) / (2*total)));
    }
  }
  return {width: w, height: h, data: out};
}
function chain(w, h, strength, tile) {
  const levels = [{width: w, height: h, data: base(w, h, strength, tile)}];
  while (levels.at(-1).width > 1 || levels.at(-1).height > 1) levels.push(halve(levels.at(-1)));
  return levels;
}

const maps = {
  [FIRST]: chain(7, 5, [3, 1], true),
  [SECOND]: chain(13, 3, [-3, 2], false),
  [THIRD]: chain(1, 7, [3, 4], false),
};
const sizes = levels => levels.map(l => [l.width, l.height]);

const texture = id => record(15, id, words(maps[id][0].width, maps[id][0].height, 1),
  ...maps[id].map(l => Buffer.from(l.data)));
const finish = (roughness, map) => map
  ? record(16, FINISH, floats(1,.5,.25, roughness,.5), words(map))
  : record(3, FINISH, floats(1,.5,.25, roughness,.5));
const remove = id => record(11, id);
const frames = [
  frame(
    record(13, PANEL, words(4, 6), floats(
      -1,-1,0, 0,0,1, 0,0,  1,-1,0, 0,0,1, 1,0,  1,1,0, 0,0,1, 1,1,  -1,1,0, 0,0,1, 0,1), words(0,1,2, 0,2,3)),
    texture(FIRST), finish(.25, FIRST), record(4, MESH, words(0, PANEL, FINISH)),
    record(9, CAMERA, floats(0,0,5, 0,0,0, 1,.125,256))),
  frame(texture(SECOND), finish(.75, SECOND)),
  frame(remove(FIRST)),
  frame(finish(.75), remove(SECOND)),
  frame(texture(THIRD), finish(.75, THIRD)),
];

test('the oracle covers odd chains that reach one texel on either axis first', () => {
  assert.deepEqual(sizes(maps[FIRST]), [[7,5],[3,2],[1,1]]);
  assert.deepEqual(sizes(maps[SECOND]), [[13,3],[6,1],[3,1],[1,1]]);
  assert.deepEqual(sizes(maps[THIRD]), [[1,7],[1,3],[1,1]]);
  // A slope of one texel per texel leans 45 degrees.
  assert.deepEqual([code(-1,2), code(0,2), code(1,2)], [37,128,218]);
});

// Call the exports directly, so a host bug cannot hide a writer bug.
function verifyWire(module, target) {
  const {exports: e} = new WebAssembly.Instance(module, {env: {kern_trap(...args) {
    throw Error('Unexpected Kern trap ' + args);
  }}});
  const word = target === 'wasm32' ? Number : BigInt;
  const capacity = e.scene_output_bytes();
  const ptr = Number(e.memory.grow(word(1))) * 65536;
  const input = new Uint8Array(e.memory.buffer, ptr + 16, 80);
  const output = new Uint8Array(e.memory.buffer, ptr + 96, capacity);
  for (const [tick, expected] of frames.entries()) {
    encodeInput(input, {...shape, tick, setup: !tick});
    output.fill(0xa5);
    const n = e.scene_step(word(ptr), word(ptr + 16), word(ptr + 96), capacity);
    assert.equal(n, expected.length, `frame ${tick} length`);
    assert.deepEqual(Buffer.from(output.subarray(0, n)), expected, `frame ${tick} bytes`);
    assert.ok(output.subarray(n).every(b => b === 0xa5), `frame ${tick} wrote past its end`);
  }
}

// The uploaded rows start at v = 0, which is the bottom of the wire image.
function uploaded({width, height, data}) {
  const rows = Array.from({length: height}, (_, y) => data.slice(4*width*y, 4*width*(y + 1)));
  return {width, height, data: rows.reverse().flat()};
}
const plain = levels => levels.map(({width, height, data}) => ({width, height, data: [...data]}));

function verifyMaterials(module, target) {
  const session = openScene(module, {target}), view = createSceneView();
  const objects = () => session.registry.objects;
  const disposed = [];
  const watch = (name, item) => { item.addEventListener('dispose', () => disposed.push(name)); return item; };
  const next = () => {
    const tx = session.step(shape);
    view.apply(tx.records);
    tx.commit();
  };
  // The decoded levels, the texture and the material drawn by the mesh.
  const check = id => {
    const want = maps[id].map(uploaded), decoded = objects().get(id), map = view.get(id);
    assert.deepEqual(plain(decoded.levels), want);
    assert.equal(objects().get(FINISH).normalMap, id);
    assert.equal(view.get(MESH).material.normalMap, map);
    assert.ok(map.isDataTexture);
    assert.deepEqual(plain(map.mipmaps), want);
    assert.deepEqual([map.image.width, map.image.height], [want[0].width, want[0].height]);
    assert.deepEqual([...map.image.data], want[0].data);
    assert.deepEqual([map.format, map.type, map.colorSpace], [T.RGBAFormat, T.UnsignedByteType, T.NoColorSpace]);
    assert.deepEqual([map.flipY, map.generateMipmaps, map.premultiplyAlpha], [false, false, false]);
    assert.deepEqual([map.wrapS, map.wrapT, map.magFilter, map.minFilter],
      [T.RepeatWrapping, T.RepeatWrapping, T.LinearFilter, T.LinearMipmapLinearFilter]);
    assert.equal(map.version, 1, 'one upload');
  };

  next();
  const material = watch('material', view.get(FINISH)), geometry = watch('geometry', view.get(PANEL));
  const first = watch('first', view.get(FIRST)), version = material.version;
  check(FIRST);
  assert.equal(view.get(MESH).material, material);
  assert.ok(material.isMeshStandardMaterial);
  assert.deepEqual([material.color.toArray(), material.roughness, material.metalness], [[1,.5,.25], .25, .5]);
  assert.deepEqual([material.normalMapType, ...material.normalScale.toArray()], [T.TangentSpaceNormalMap, 1, 1]);
  assert.deepEqual([...Array(4).keys()].map(i => [geometry.attributes.uv.getX(i), geometry.attributes.uv.getY(i)]),
    [[0,0],[1,0],[1,1],[0,1]]);
  const geometryBytes = session.registry.retainedBytes - 4*(35+6+1);
  assert.equal(geometryBytes, 4*32 + 6*4);

  next(); // swap
  const second = watch('second', view.get(SECOND));
  check(SECOND);
  assert.equal(material.version, version, 'swapping maps keeps the shader');
  assert.equal(material.roughness, .75);
  // The output buffer now holds another frame, and the first map is intact.
  assert.deepEqual(plain(first.mipmaps), maps[FIRST].map(uploaded));
  assert.equal(session.registry.retainedBytes, geometryBytes + 4*(35+6+1) + 4*(39+6+3+1));
  assert.deepEqual(disposed, []);

  next(); // remove the unused map
  check(SECOND);
  assert.deepEqual(disposed, ['first']);
  assert.ok(!objects().has(FIRST) && !view.get(FIRST));

  next(); // clear, then remove what was the active map
  assert.equal(objects().get(FINISH).normalMap, 0);
  assert.equal(view.get(MESH).material, material);
  assert.equal(material.normalMap, null);
  assert.equal(material.version, version + 1, 'losing a map recompiles');
  assert.deepEqual(disposed, ['first', 'second']);
  assert.ok(!objects().has(SECOND) && !view.get(SECOND));
  assert.equal(session.registry.retainedBytes, geometryBytes);

  next(); // map again
  watch('third', view.get(THIRD));
  check(THIRD);
  assert.equal(material.version, version + 2, 'gaining a map recompiles');
  assert.equal(session.registry.retainedBytes, geometryBytes + 4*(7+3+1));

  view.dispose();
  view.dispose();
  session.dispose();
  assert.deepEqual(disposed.slice(0, 2), ['first', 'second']);
  assert.deepEqual(disposed.slice(2).sort(), ['geometry', 'material', 'third'], 'everything is disposed once');
  assert.equal(view.stats.liveObjects, 0);
}

// A table and a memory with 64-bit addresses. Node 22 accepts the memory alone
// but has an older version of the proposal, which cannot run Kern modules.
const memory64 = WebAssembly.validate(Uint8Array.of(0,97,115,109, 1,0,0,0, 4,4,1,0x70,4,1, 5,3,1,4,1));

test('Kern normal maps reach Three.js materials unchanged', async t => {
  const dir = mkdtempSync(join(tmpdir(), 'kern-normal-scene-'));
  t.after(() => rmSync(dir, {recursive: true, force: true}));
  const kern = process.env.KERN || join(dir, 'kern');
  if (!process.env.KERN) execFileSync('go', ['build', '-o', kern, './cmd/kern'], {cwd, stdio: 'inherit'});
  for (const target of ['wasm32', 'wasm64']) {
    const skip = target === 'wasm64' && !memory64 && !process.env.KERN_REQUIRE_WASM64 && 'This Node lacks the finished memory64 proposal';
    for (const level of ['debug', 'release']) {
      await t.test(`${target} ${level}`, {skip}, () => {
        const out = join(dir, 'scene.wasm');
        execFileSync(kern, ['build', '--target=' + target, '--opt=' + level,
          '-o', out, 'tests/web-graphics/normal-scene/main.kern'], {cwd, stdio: 'inherit'});
        const module = new WebAssembly.Module(readFileSync(out));
        verifyWire(module, target);
        verifyMaterials(module, target);
      });
    }
  }
});
