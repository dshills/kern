// Puts the page of ../browser into the City Block Study's own test page, so
// that one main thread draws the city and measures.
//
//     node weave.mjs SCENE-TEST.HTML PAGE.HTML OUTPUT.HTML RENDERER
//
// SCENE-TEST.HTML is what examples/web-graphics/build-scenes.mjs makes of the
// demo and PAGE.HTML what ../browser/bundle.mjs makes. Neither is changed but
// for what is added here. RENDERER is webgpu or webgl2. The demo reads it from
// its URL; the page sets it there itself, as chrome.mjs opens a plain file.
import {readFileSync, writeFileSync} from 'node:fs';
import {createRequire} from 'node:module';
import {fileURLToPath} from 'node:url';

const {build} = createRequire(new URL('../../../examples/web-graphics/package.json', import.meta.url))('esbuild');
const [scene, page, output, renderer] = process.argv.slice(2);
if (!['webgpu', 'webgl2'].includes(renderer)) throw Error('usage: weave.mjs SCENE-TEST.HTML PAGE.HTML OUTPUT.HTML webgpu|webgl2');

// Splits text before the first or the last place of mark.
function split(text, mark, last = false) {
  const at = last ? text.lastIndexOf(mark) : text.indexOf(mark);
  if (at < 0) throw Error('no ' + mark);
  return [text.slice(0, at), text.slice(at)];
}
const [city, cityEnd] = split(readFileSync(scene, 'utf8'), '</html>', true);
const [cityHead, cityBody] = split(city, '<title>');
const [measuring] = split(split(readFileSync(page, 'utf8'), '<input type="file" id="module">')[1], '</html>', true);

const {outputFiles} = await build({entryPoints: [fileURLToPath(new URL('city.mjs', import.meta.url))], bundle: true,
  format: 'iife', platform: 'browser', target: 'es2022', write: false});
const wrapper = outputFiles[0].text;
if (/<\/script|<!--/i.test(wrapper)) throw Error('city.mjs cannot stand in a page');

// The measuring page's elements are hidden: only the city is there to present.
writeFileSync(output, `${cityHead}<script>history.replaceState(null, '', '?renderer=${renderer}')</script>
${cityBody}<div hidden>
${measuring}</div>
<script>${wrapper}</script>
${cityEnd}`);
