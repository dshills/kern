// Writes the page as one file that Chrome can open from disk.
//
//     node bundle.mjs PAGE.HTML
//
// A page from a file: URL may start no worker from another file, so the
// worker's source travels in the page, which starts it from a Blob. That
// source is ../worker/worker.mjs itself, with the two things that it takes
// from Node replaced.
import {writeFileSync} from 'node:fs';
import {createRequire} from 'node:module';
import {fileURLToPath} from 'node:url';

const {build} = createRequire(new URL('../../../examples/web-graphics/package.json', import.meta.url))('esbuild');
const here = name => fileURLToPath(new URL(name, import.meta.url));
const [output] = process.argv.slice(2);
if (!output) throw Error('usage: bundle.mjs PAGE.HTML');

const browser = {name: 'browser', setup(b) {
  b.onResolve({filter: /^node:worker_threads$/}, () => ({path: here('port.mjs')}));
  b.onResolve({filter: /^\.\/clock\.mjs$/}, () => ({path: here('clock.mjs')}));
}};
async function bundle(name) {
  const {outputFiles} = await build({entryPoints: [here(name)], bundle: true, format: 'iife', platform: 'browser',
    target: 'es2022', write: false, plugins: [browser]});
  const {text} = outputFiles[0];
  if (/<\/script|<!--/i.test(text)) throw Error(name + ' cannot stand in a page');
  return text;
}

writeFileSync(output, `<!doctype html>
<html lang="en">
<meta charset="utf-8">
<title>Building the picking tree in a Web Worker</title>
<style>#mark { width: 40px; height: 40px; background: #36c }</style>
<input type="file" id="module"><input type="file" id="input">
<div id="mark"></div>
<script type="text/plain" id="worker">${await bundle('../worker/worker.mjs')}</script>
<script>${await bundle('page.mjs')}</script>
</html>
`);
