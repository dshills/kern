import {gunzipSync, gzipSync} from 'node:zlib';
import {createServer} from 'node:http';
import {execFileSync} from 'node:child_process';
import {mkdirSync, readFileSync, writeFileSync, copyFileSync} from 'node:fs';
import {resolve} from 'node:path';
import {build} from 'esbuild';
import {openScene} from '../scene-session.mjs';
import {gradeTerrain} from './terrain.mjs';

const here = import.meta.dirname;
const root = resolve(here, '../../..');
const dir = resolve(root, 'dist/des-moines');
const staging = resolve(dir, 'source');
mkdirSync(staging, {recursive: true});
const kern = process.env.KERN || resolve(dir, 'kern');
const run = (cmd, args, cwd) => execFileSync(cmd, args, {cwd, stdio: 'inherit'});
if (!process.env.KERN) run('go', ['build', '-o', kern, './cmd/kern'], root);
const file = (name) => readFileSync(resolve(here, name));
copyFileSync(resolve(here, 'kern.mod'), resolve(staging, 'kern.mod'));
const forestStaging = resolve(dir, 'forest');
mkdirSync(forestStaging, {recursive: true});
for (const name of ['kern.mod', 'main.kern']) {
  copyFileSync(resolve(here, 'forest', name), resolve(forestStaging, name));
}
run(kern, ['build', '--target=wasm32', '--opt=release', '-o', resolve(dir, 'forest.wasm')], forestStaging);
function compile(source) {
  writeFileSync(resolve(staging, 'main.kern'), source);
  run(kern, ['build', '--target=wasm32', '--opt=release', '-o', resolve(dir, 'scene.wasm')], staging);
  return readFileSync(resolve(dir, 'scene.wasm'));
}
// Run the first frame of a scene and return its setup records.
function setup(bytes) {
  const session = openScene(bytes, {assets: [1]});
  const step = session.step({width: 1920, height: 1080});
  step.commit();
  session.dispose();
  return step.records;
}
const source = file('main.kern').toString();
// Without its survey tables the scene still emits the promenade. Grade the
// terrain to that coping, then compile again with plants on the new ground.
const draft = setup(compile(source));
const copings = [502, 508].map((id) => draft.find((r) => r.op === 2 && r.id === id));
// Retain the Capitol and riverwalk patches of the terrain mesh for Kern's grade
// queries. Each decimetre height uses the same base-80 alphabet as trees.
const raw = gunzipSync(file('survey.gz'));
if (raw.readUInt32LE(0) !== 768 * 512) throw Error('Unexpected terrain grid');
const survey = gradeTerrain(raw, copings);
const terrain = gzipSync(survey, {level: 9});
// The tests compare this copy with the raw survey and the page.
writeFileSync(resolve(dir, 'survey.gz'), terrain);
// Base 80 with a replacement for the backslash in a Kern string literal.
const digit = (n) => (n === 52 ? 'x' : String.fromCharCode(40 + n));
function pair(n) {
  if (n < 0 || n >= 6400) throw Error('Invalid terrain elevation');
  return digit(Math.floor(n / 80)) + digit(n % 80);
}
function crop(x, z, width, depth) {
  let result = '';
  for (let j = z; j < z + depth; j++)
    for (let i = x; i < x + width; i++) {
      result += pair(100 + survey.readInt16LE(10 + (j * 768 + i) * 6));
    }
  return result;
}
const heights = crop(500, 178, 84, 58);
const banks = crop(383, 178, 40, 48);
const roofs = file('rooftops.txt').toString();
if (roofs.length % 7 || /[^(-\[\]-x]/.test(roofs)) throw Error('Invalid roof survey');
const trees = file('canopy.txt').toString();
if (!trees.length || trees.length % 6 || /[^(-\[\]-x]/.test(trees)) throw Error('Invalid canopy survey');
// Upgrade the old whole-metre bases to exact triangle samples. One unit
// is 1/80 m (8 m cells, decimetre vertices) of the graded terrain.
const code = (c) => (c === 'x' ? 52 : c.charCodeAt(0) - 40);
const peaks = [];
for (let i = 0; i < trees.length; i += 6) {
  const point = trees.slice(i, i + 6);
  const [a, b, c, d] = Array.from(point, code);
  const x = (80 * a + b) * 2 - 1,
    z = (80 * c + d) * 2 - 1;
  const u = x % 8,
    v = z % 8;
  const offset = 10 + 6 * (Math.floor(x / 8) + 768 * Math.floor(z / 8));
  const at = (dx, dz) => survey.readInt16LE(offset + 6 * (dx + 768 * dz));
  const base =
    u + v <= 8
      ? at(0, 0) * (8 - u - v) + at(1, 0) * u + at(0, 1) * v
      : at(1, 1) * (u + v - 8) + at(0, 1) * (8 - u) + at(1, 0) * (8 - v);
  peaks.push(point.slice(0, 4) + pair(base + 800) + point[5]);
}
// Stable height order lets Kern resolve overlapping returns tallest first.
peaks.sort((a, b) => code(b[6]) - code(a[6]));
if (peaks.length > 32768) throw Error('Too many canopy peaks for the spatial index');
const forest = peaks.join('');
const bytes = compile(
  source
    .replace(/mechanical\(s,\s*b,\s*""\)/, () => 'mechanical(s,b,"' + roofs + '")')
    .replace(/spillway\(s,\s*""\)/, () => 'spillway(s,"' + banks + '")')
    .replace(/grounds\(s,\s*b,\s*""\)/, () => 'grounds(s,b,"' + heights + '")')
    .replace(/trees\(s,\s*"",\s*data\)/, () => 'trees(s,"' + forest + '",data)'),
);
console.log(bytes.length, 'wasm32 bytes,', setup(bytes).length, 'setup records');
const result = await build({
  absWorkingDir: here,
  entryPoints: ['film.mjs'],
  write: false,
  bundle: true,
  minify: true,
  format: 'iife',
  target: 'es2022',
  define: {
    TESTING: 'false',
    FACADES: JSON.stringify(
      ['018A', '019A', '021A', '023A'].map((name) =>
        ['', '-rough'].map(
          (suffix) => 'data:image/jpeg;base64,' + file(name + suffix + '.jpg').toString('base64'),
        ),
      ),
    ),
    FOREST_BYTES: JSON.stringify(readFileSync(resolve(dir, 'forest.wasm')).toString('base64')),
    SCENE_BYTES: JSON.stringify(bytes.toString('base64')),
    MAP_BYTES: JSON.stringify(terrain.toString('base64')),
    SCORE: JSON.stringify('data:audio/mpeg;base64,' + file('freefall.mp3').toString('base64')),
    SKY_BYTES: JSON.stringify(file('sky.hdr').toString('base64')),
    IR: JSON.stringify('data:image/jpeg;base64,' + file('infrared.jpg').toString('base64')),
    CORE: JSON.stringify('data:image/jpeg;base64,' + file('core.jpg').toString('base64')),
    EAST: JSON.stringify('data:image/jpeg;base64,' + file('webster.jpg').toString('base64')),
    GROUNDS: JSON.stringify('data:image/svg+xml;base64,' + file('grounds.svg').toString('base64')),
    PHOTO: JSON.stringify('data:image/jpeg;base64,' + file('iowa.jpg').toString('base64')),
  },
});
const html = file('page.html')
  .toString()
  .replace(
    'KERN_MARK',
    'data:image/svg+xml;base64,' + file('../../../docs/brand/kern-mark-dark.svg').toString('base64'),
  )
  .replace('/*APP*/', () => result.outputFiles[0].text);
writeFileSync(
  resolve(dir, 'index.html'),
  html + '\n<!-- Three.js\n' + file('../node_modules/three/LICENSE') + '-->\n',
);
console.log(resolve(dir, 'index.html'));
if (process.argv.includes('--serve')) {
  const page = readFileSync(resolve(dir, 'index.html'));
  const server = createServer((req, res) => {
    if (req.method !== 'GET' || req.url.split('?')[0] !== '/') return res.writeHead(404).end();
    res
      .writeHead(200, {'Content-Type': 'text/html; charset=utf-8', 'Cache-Control': 'no-store'})
      .end(page);
  });
  server.listen(0, '127.0.0.1', () => console.log('http://127.0.0.1:' + server.address().port + '/'));
}
