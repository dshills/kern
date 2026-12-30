// Run from the repository root. Build, test the actual Wasm, then embed it.
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';

const src = 'tools/kern-wasm/webgl';
const dest = 'dist/wasm/webgl';
mkdirSync(dest, { recursive: true });
const compiler = process.env.KERN ? [process.env.KERN] : ['go', 'run', './cmd/kern'];
for (const target of ['wasm64', 'wasm32']) {
  const path = dest + (target === 'wasm64' ? '/knot.wasm' : '/knot32.wasm');
  execFileSync(compiler[0], [...compiler.slice(1), 'build', '--target='+target, '--opt=release',
    '-o', path, src + '/knot.kern'], { stdio: 'inherit' });
  verify(target, readFileSync(path));
}

function verify(target, bytes) {
  const word = target === 'wasm64' ? BigInt : Number;
  const mod = new WebAssembly.Module(bytes);
  for (const entry of WebAssembly.Module.imports(mod)) {
    assert.deepEqual(entry, { module: 'env', name: 'kern_trap', kind: 'function' });
  }
  const { memory, mesh_bytes, knot_mesh } = new WebAssembly.Instance(mod, {
    env: { kern_trap(kind) { throw Error('Kern trap ' + kind); } },
  }).exports;

  const size = mesh_bytes();
  assert.equal(size, word(384 * 32 * 24));
  const base = word(Number(memory.grow(word(5))) * 65536 + 16);
  const scratch = new Uint8Array(memory.buffer, Number(base) - 16);
  scratch.fill(0xa5);
  assert.equal(knot_mesh(base, size - word(1), 3, 0.2), 0);
  assert.equal(knot_mesh(base, size, 4, 0.2), 0);
  assert.equal(knot_mesh(base, size, 3, NaN), 0);
  assert.ok(scratch.every(b => b === 0xa5));
  const data = new Float32Array(memory.buffer, Number(base), Number(size) / 4);
  for (const q of [3, 5, 7]) {
    for (const width of [0.04, 0.24]) {
      data.fill(NaN);
      assert.equal(knot_mesh(base, size, q, width), 384 * 32);
      // Compare against direct trig, independently of Kern's incremental rotations.
      for (let i = 0; i < 384; i++) {
        const t = 2 * Math.PI * i / 384;
        const r = 1 + 0.5 * Math.cos(q * t);
        const x = r * Math.cos(2*t), y = r * Math.sin(2*t), z = 0.5 * Math.sin(q*t);
        for (let j = 0; j < 32; j++) {
          const k = (32 * i + j) * 6;
          const [px, py, pz, nx, ny, nz] = data.subarray(k, k + 6);
          assert.ok(Math.abs(Math.hypot(nx, ny, nz) - 1) < 0.00005);
          assert.ok(Math.hypot(px-x-width*nx, py-y-width*ny, pz-z-width*nz) < 0.00005);
          const radial = nx * Math.cos(2*t) + ny * Math.sin(2*t);
          const tangent = ny * Math.cos(2*t) - nx * Math.sin(2*t);
          assert.ok(Math.abs(radial * Math.cos(q*t) + nz * Math.sin(q*t) - Math.cos(j*Math.PI/16)) < 0.00005);
          assert.ok(Math.abs(2*r*tangent + 0.5*q*(nz*Math.cos(q*t) - radial*Math.sin(q*t))) < 0.0002);
        }
      }
      assert.ok(scratch.subarray(0, 16).every(b => b === 0xa5));
      assert.ok(scratch.subarray(16 + Number(size)).every(b => b === 0xa5));
    }
  }
  console.log(bytes.length + ' bytes of ' + target + '. Mesh and buffer checks passed.');
  if (target !== 'wasm64') return;
  // Inline the same shader and draw path exercised by the knot benchmark.
  const renderer = readFileSync(src + '/raw-renderer.mjs', 'utf8').replace(/^export /gm, '');
  const page = readFileSync(src + '/index.html.in', 'utf8').replace('/*RAW_RENDERER*/', () => renderer);
  writeFileSync(dest + '/index.html', page.replace('WASM_BASE64', bytes.toString('base64')));
  console.log(dest + '/index.html');
}
