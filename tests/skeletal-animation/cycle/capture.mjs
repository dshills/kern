import assert from 'node:assert/strict';
import {createHash} from 'node:crypto';
import {mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {createRequire} from 'node:module';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {pathToFileURL} from 'node:url';
import {openChrome} from '../../../examples/web-graphics/test/launch.mjs';

const {build} = createRequire(new URL('../../../examples/web-graphics/package.json',import.meta.url))('esbuild');
const wasm = readFileSync(process.argv[2] ?? new URL('../../../dist/web-graphics/wildlife/scene.wasm',import.meta.url));
const mode = process.env.BACKEND ?? 'webgl2';
const out = process.env.CAPTURES ?? join(tmpdir(),'wildlife-cycle');
mkdirSync(out,{recursive:true});
const bundle = await build({
  entryPoints:[join(import.meta.dirname,'sheets.mjs')], bundle:true, write:false,
  format:'iife', globalName:'cycle', define:{WASM:JSON.stringify(wasm.toString('base64'))},
});
const scratch = mkdtempSync(join(tmpdir(),'wildlife-cycle-'));
const browser = await openChrome();
try {
  const file = join(scratch,'index.html');
  writeFileSync(file,'<!doctype html><title>Wildlife cycle</title><body><script>'+bundle.outputFiles[0].text+'</script>');
  const page = await browser.newPage({offline:true});
  const errors = [];
  page.on('pageerror',error => errors.push(error.message));
  page.on('console',message => { if (message.type()==='error') errors.push(message.text()); });
  await page.goto(pathToFileURL(file).href);
  assert.equal(await page.evaluate(mode => cycle.open(mode),mode),mode);
  console.log('Chrome',browser.version(),mode,'wasm sha256',createHash('sha256').update(wasm).digest('hex'));
  for (const phase of ['stride','stop','restart']) {
    const {images,z} = await page.evaluate(phase => cycle.capture(phase),phase);
    assert.ok(z.at(-1) < z[0],phase+' missing travel');
    if (phase==='stop') assert.equal(z[12],z[15]);
    if (phase==='restart') assert.equal(z[0],z[3]);
    for (const [view,png] of Object.entries(images)) {
      const path = join(out,`${mode}-${phase}-${view}.png`);
      writeFileSync(path,Buffer.from(png.split(',')[1],'base64'));
      console.log(path);
    }
  }
  await page.evaluate(() => cycle.dispose());
  assert.deepEqual(errors,[]);
} finally {
  await browser.close();
  rmSync(scratch,{recursive:true,force:true});
}
