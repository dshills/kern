// The same output contract as tests/wasm64/verify.sh, via a persistent
// Chrome session for systems where --dump-dom hangs on browser teardown.
import assert from 'node:assert/strict';
import {pathToFileURL} from 'node:url';
import {resolve} from 'node:path';
import {openChrome} from './launch.mjs';

const [executablePath,dir] = process.argv.slice(2);
const browser = await openChrome(executablePath);
try {
  for (const [name,expected] of [['index','PASS'],['packet','Payload sum = 42']]) {
    const page = await browser.newPage();
    const errors = [];
    page.on('pageerror',e=>errors.push(e.message));
    await page.goto(pathToFileURL(resolve(dir,name+'.html')).href);
    assert.equal(await page.locator('output#result').textContent(),expected);
    assert.deepEqual(errors,[]);
    console.log('Chrome',browser.version(),name,expected);
    await page.close();
  }
} finally { await browser.close(); }
