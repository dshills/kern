import {build} from 'esbuild';
import {readFileSync, writeFileSync, mkdirSync} from 'node:fs';
import {resolve} from 'node:path';
import {fileURLToPath} from 'node:url';

const here = fileURLToPath(new URL('.', import.meta.url));
const dest = resolve(here, '../../dist/web-graphics');
mkdirSync(dest, {recursive: true});
const wasm = readFileSync(process.argv[2] ?? resolve(here, '../../dist/wasm/webgl/knot.wasm'));
const license = readFileSync(resolve(here, 'node_modules/three/LICENSE'), 'utf8');
const template = readFileSync(resolve(here, 'index.html.in'), 'utf8');
for (const test of [false, true]) {
  const result = await build({
    absWorkingDir: here, entryPoints: ['main.mjs'], bundle: true, write: false,
    minify: true, target: 'es2022', format: 'iife',
    define: {KNOT_BYTES: JSON.stringify(wasm.toString('base64')), TESTING: String(test)},
  });
  const name = test ? 'test.html' : 'index.html';
  const js = result.outputFiles[0].text;
  writeFileSync(resolve(dest, name), template.replace('/*BUNDLE*/', () => js)
    + '\n<!-- Three.js\n' + license + '-->\n');
  console.log(resolve(dest, name));
}
