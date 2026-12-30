// Run after npm --prefix examples/web-graphics ci. No server or CDN required.
import assert from 'node:assert/strict';
import {createRequire} from 'node:module';
import {mkdtempSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {fileURLToPath, pathToFileURL} from 'node:url';

const base = new URL('../../examples/web-graphics/',import.meta.url);
const require = createRequire(new URL('package.json',base));
const {build} = require('esbuild');
const {chromium,firefox} = require('playwright');
const bundle = await build({
  absWorkingDir:fileURLToPath(base),
  nodePaths:[fileURLToPath(new URL('node_modules/',base))],
  entryPoints:[fileURLToPath(new URL('view-fixture.mjs',import.meta.url))],
  bundle:true, write:false, target:'es2022', format:'iife', globalName:'fixture',
});
const browser = process.env.FIREFOX ? await firefox.launch({executablePath:process.env.FIREFOX})
  : await chromium.launch({channel:process.env.CHROME_CHANNEL || 'chrome'});
const dir = mkdtempSync(join(tmpdir(),'kern-view-'));
try {
  const path = join(dir,'diagnostic.html');
  writeFileSync(path,'<!doctype html><meta charset="utf-8"><script>' +
    bundle.outputFiles[0].text + '</script>');
  for (const mode of process.argv.length > 2 ? process.argv.slice(2) : ['webgpu','webgl2']) {
    const page = await browser.newPage({viewport:{width:256,height:256},deviceScaleFactor:1});
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));
    page.on('console', msg => { if (msg.type() === 'error') errors.push(msg.text()); });
    await page.goto(pathToFileURL(path).href);
    assert.deepEqual(errors,[]);
    await page.waitForFunction(() => !!window.fixture,null,{timeout:5000});
    const result = await page.evaluate(mode => window.fixture.diagnostic(mode),mode);
    assert.deepEqual(errors,[]);
    assert.equal(result.backend,mode);
    console.log(browser.version(),result);
    await page.close();
  }
} finally {
  await browser.close();
  rmSync(dir,{recursive:true,force:true});
}
