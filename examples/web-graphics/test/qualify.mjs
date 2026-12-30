import assert from 'node:assert/strict';
import {withBrowser} from './launch.mjs';
import {check as geometry} from './browser.mjs';
import {check as scenes} from './scene-browser.mjs';
import {check as failures} from './failures.mjs';
import {check as diagnostic} from '../../../tests/web-graphics/view-browser.mjs';

await withBrowser(async browser=>{
  const page = await browser.newPage();
  await page.route('http://localhost/**',route=>route.fulfill({contentType:'text/html',body:'<!doctype html>'}));
  await page.goto('http://localhost/');
  const capabilities = await page.evaluate(async()=>({
    webgpu:!!(await navigator.gpu?.requestAdapter()),
    webgl2:!!document.createElement('canvas').getContext('webgl2'),
    memory64:WebAssembly.validate(new Uint8Array([0,97,115,109,1,0,0,0,5,3,1,4,0])),
  }));
  await page.close();
  console.log(browser.browserType().name(),browser.version(),capabilities);
  assert.ok(capabilities.webgl2,'WebGL 2 required');
  const modes = capabilities.webgpu ? ['webgl2','webgpu'] : ['webgl2'];
  if (!capabilities.webgpu) console.log('No adapter. Testing WebGL 2 and forced WebGPU rejection.');
  if (process.env.GPU_REQUIRED==='1') assert.ok(capabilities.webgpu,'WebGPU device required');
  await geometry(browser,['auto',...modes,'legacy','fallback'],false);
  await scenes(browser,['auto',...modes],false);
  await failures(browser);
  await diagnostic(browser,modes);
  if (capabilities.memory64) {
    await geometry(browser,modes,true);
    await scenes(browser,modes,true);
  } else {
    assert.notEqual(browser.browserType().name(),'chromium','Chrome qualification requires Memory64');
    console.log('Memory64 unsupported by this engine');
  }
});
