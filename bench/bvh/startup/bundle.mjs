// Puts startup.mjs into the City Block Study's own test page, right before the
// demo's script.
//
//     node bundle.mjs SCENE-TEST.HTML PAGE.HTML MODULE OUTPUT.HTML RENDERER ARRANGEMENT
//
// SCENE-TEST.HTML is what examples/web-graphics/build-scenes.mjs makes of the
// demo, and is only added to. PAGE.HTML is what ../browser/bundle.mjs makes;
// the worker's source comes from it. MODULE is ../wasm/pick.kern, which the
// page holds as text, as it holds the demo's. Pages of one renderer differ in
// nothing but the name of the arrangement.
import {readFileSync, writeFileSync} from 'node:fs';
import {createRequire} from 'node:module';
import {fileURLToPath} from 'node:url';

const {build} = createRequire(new URL('../../../examples/web-graphics/package.json', import.meta.url))('esbuild');
const [scene, page, module, output, renderer, arrangement] = process.argv.slice(2);
if (!['webgpu', 'webgl2'].includes(renderer) || !['baseline', 'at_once', 'after', 'next'].includes(arrangement))
  throw Error('usage: bundle.mjs SCENE-TEST.HTML PAGE.HTML MODULE OUTPUT.HTML webgpu|webgl2 baseline|at_once|after|next');

// The text from mark on goes to the second part.
function split(text, mark, last = false) {
  const at = last ? text.lastIndexOf(mark) : text.indexOf(mark);
  if (at < 0) throw Error('no ' + mark);
  return [text.slice(0, at), text.slice(at)];
}
// ../rendered/city.mjs exports nothing, as its page has no use for that.
const exported = {name: 'exported', setup(b) {
  b.onLoad({filter: /[\\/]rendered[\\/]city\.mjs$/}, ({path}) => ({loader: 'js',
    contents: readFileSync(path, 'utf8') + '\nexport {capture, countTriangles, device, leastTriangles, picks, seen};\n'}));
}};
const {outputFiles} = await build({entryPoints: [fileURLToPath(new URL('startup.mjs', import.meta.url))], bundle: true,
  format: 'iife', platform: 'browser', target: 'es2022', write: false, plugins: [exported]});
const script = outputFiles[0].text;
if (/<\/script|<!--/i.test(script)) throw Error('startup.mjs cannot stand in a page');

const workerTag = '<script type="text/plain" id="worker">';
const [worker] = split(split(readFileSync(page, 'utf8'), workerTag)[1], '</script>');
const [head, demo] = split(readFileSync(scene, 'utf8'), '<script>');
writeFileSync(output, `${head}<div hidden><input type="file" id="module"><input type="file" id="input"></div>
${worker}</script>
<script type="text/plain" id="pick-module">${readFileSync(module).toString('base64')}</script>
<script>history.replaceState(null, '', '?renderer=${renderer}')</script>
<script data-arrangement="${arrangement}">${script}</script>
${demo}`);
