// Run after node tools/kern-wasm/webgl/build.mjs. One JSON line per workload.
// Times are CPU wall time and RAF intervals. No synchronous GPU readback.
import assert from 'node:assert/strict';
import {createHash} from 'node:crypto';
import {readFileSync} from 'node:fs';
import {platform,release,arch} from 'node:os';
import {fileURLToPath} from 'node:url';
import {build} from 'esbuild';
import {chromium,firefox} from 'playwright';

const quick = process.argv.includes('--quick');
const modes = process.argv.slice(2).filter(arg => arg !== '--quick');
if (!modes.length) modes.push('raw','webgl2','webgpu');
for (const mode of modes) assert.ok(['raw','webgl2','webgpu'].includes(mode), 'Unknown renderer '+mode);
const wasm = readFileSync(new URL('../../../dist/wasm/webgl/knot32.wasm', import.meta.url));
const {outputFiles} = await build({entryPoints:[fileURLToPath(new URL('knot-bench-page.mjs',import.meta.url))],
  bundle:true,format:'iife',target:'es2022',minify:true,write:false});
const browser = process.env.FIREFOX ? await firefox.launch({executablePath:process.env.FIREFOX})
  : await chromium.launch(process.env.CHROME_BIN ? {executablePath:process.env.CHROME_BIN}
    : {channel:process.env.CHROME_CHANNEL || 'chrome'});
const env = {browser:browser.browserType().name(),version:browser.version(),os:[platform(),release(),arch()].join(' '),
  target:'wasm32',sha256:createHash('sha256').update(wasm).digest('hex')};
const warmup = quick ? 6 : 120, frames = quick ? 20 : 600;
try {
  for (const mode of modes) for (const workload of ['orbit','edits']) {
    console.error('Knot benchmark', mode, workload);
    const page = await browser.newPage({viewport:{width:1200,height:780},deviceScaleFactor:1});
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));
    page.on('console', msg => { if (msg.type() === 'error') errors.push(msg.text()); });
    // Local, intercepted page enables high-resolution timing where supported.
    await page.route('**/*', route => route.fulfill({contentType:'text/html',body:'<!doctype html><body>',
      headers:{'Cross-Origin-Opener-Policy':'same-origin','Cross-Origin-Embedder-Policy':'require-corp'}}));
    await page.goto('http://localhost/');
    await page.addScriptTag({content:outputFiles[0].text});
    const result = await page.evaluate(args => Promise.race([
      window.benchmarkKnot(args),
      new Promise((_,reject) => setTimeout(() => reject(Error('Knot benchmark stalled')), 90000)),
    ]), {bytes:wasm.toString('base64'), mode, workload, warmup, frames});
    await page.close();
    console.log(JSON.stringify({...env,...result}));
    assert.deepEqual(errors,[]);
    assert.equal(result.backend, mode === 'raw' ? 'webgl2' : mode);
    assert.deepEqual([result.width,result.height,result.dpr],[1200,780,1]);
    const edits = workload === 'edits' ? frames : 0;
    assert.equal(result.meshCalls,edits);
    assert.equal(result.copiedBytes,mode === 'raw' ? 0 : edits*294912);
    assert.ok(result.drawsPerFrame >= 1);
    assert.deepEqual(result.replay,{vertexBytes:edits*294912,indexBytes:0,vertexUploads:edits,indexUploads:0});
  }
} finally { await browser.close(); }
