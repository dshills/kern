// Runs the mirrored-UV and normal-map handedness browser fixture offline in
// desktop Chrome:
//
//   npm --prefix examples/web-graphics ci
//   node bench/mesh/mirror-render/run.mjs [webgpu] [webgl2]
//
// KERN names a prebuilt compiler. CHROME_BIN or CHROME_CHANNEL chooses Chrome.
// REQUIRE_WEBGPU fails instead of skipping WebGPU when no adapter is present.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createRequire} from 'node:module';
import {mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {fileURLToPath, pathToFileURL} from 'node:url';
import {withBrowser} from '../../../examples/web-graphics/test/launch.mjs';

const cwd = fileURLToPath(new URL('../../../', import.meta.url));
const web = new URL('../../../examples/web-graphics/', import.meta.url);
const {build} = createRequire(new URL('package.json', web))('esbuild');

function maxPixelDiff(aBase64, bBase64) {
  const a = Buffer.from(aBase64, 'base64'), b = Buffer.from(bBase64, 'base64');
  assert.equal(a.length, b.length);
  let worst = 0;
  for (let i = 0; i < a.length; i += 4) {
    for (let c = 0; c < 3; c++) worst = Math.max(worst, Math.abs(a[i + c] - b[i + c]));
  }
  return worst;
}

const dir = mkdtempSync(join(tmpdir(), 'kern-mirror-render-'));
try {
  const kern = process.env.KERN || join(dir, 'kern');
  const wasm = join(dir, 'mirror-render.wasm');
  if (!process.env.KERN) execFileSync('go', ['build', '-o', kern, './cmd/kern'], {cwd, stdio: 'inherit'});
  execFileSync(kern, ['build', '--target=wasm32', '--opt=release', '-o', wasm,
    'bench/mesh/mirror-render/main.kern'], {cwd, stdio: 'inherit'});
  const scene = readFileSync(wasm).toString('base64');

  const bundle = await build({
    absWorkingDir: fileURLToPath(web),
    nodePaths: [fileURLToPath(new URL('node_modules/', web))],
    entryPoints: [fileURLToPath(new URL('fixture.mjs', import.meta.url))],
    bundle: true, write: false, target: 'es2022', format: 'iife', globalName: 'fixture',
  });
  const html = join(dir, 'mirror-render.html');
  writeFileSync(html, '<!doctype html><meta charset="utf-8"><script>' +
    bundle.outputFiles[0].text.replaceAll('</script', '<\\/script') + '</script>');

  await withBrowser(async (browser, cliModes) => {
    const page = await browser.newPage({viewport: {width: 256, height: 256}, deviceScaleFactor: 1, offline: true});
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));
    page.on('console', m => { if (m.type() === 'error') errors.push(m.text()); });
    await page.goto(pathToFileURL(html).href);

    const hasWebGPU = await page.evaluate(() => fixture.directSupported());
    if (process.env.REQUIRE_WEBGPU && !hasWebGPU) {
      throw Error('REQUIRE_WEBGPU is set, but this browser has no WebGPU adapter');
    }
    const modes = cliModes.length ? cliModes : hasWebGPU ? ['webgpu', 'webgl2'] : ['webgl2'];

    // 1. Direct renderers (examples/web-graphics/direct): rejection of normal
    //    maps and clean stride-12 mirrored-UV / negative-w drawing on both backends.
    const directReport = await page.evaluate(([scene, modes]) => fixture.checkDirect(scene, modes), [scene, modes]);
    assert.deepEqual(errors, []);
    console.log(browser.version(), 'direct:', JSON.stringify(directReport));
    await page.close();

    // 2. Normal-mapped mirrored UVs & handedness on real pixels (Three.js host).
    const captures = {};
    for (const mode of modes) {
      const tab = await browser.newPage({viewport: {width: 256, height: 256}, deviceScaleFactor: 1, offline: true});
      const tabErrors = [];
      tab.on('pageerror', e => tabErrors.push(e.message));
      tab.on('console', m => { if (m.type() === 'error') tabErrors.push(m.text()); });
      await tab.goto(pathToFileURL(html).href);
      const report = await tab.evaluate(([mode, scene]) => fixture.checkNormalPixels(mode, scene), [mode, scene]);
      assert.deepEqual(tabErrors, []);
      assert.equal(report.backend, mode);
      captures[mode] = report.pixels;
      const {pixels: _omitted, ...summary} = report;
      console.log(browser.version(), 'normal-pixels:', JSON.stringify(summary));
      await tab.close();
    }

    if (captures.webgpu && captures.webgl2) {
      const flatDiff = maxPixelDiff(captures.webgpu.flat, captures.webgl2.flat);
      const arcDiff = maxPixelDiff(captures.webgpu.arc, captures.webgl2.arc);
      assert.ok(flatDiff <= 4, `Three.js WebGPU vs WebGL 2 flat diff ${flatDiff}/255`);
      assert.ok(arcDiff <= 4, `Three.js WebGPU vs WebGL 2 arc diff ${arcDiff}/255`);
      console.log(browser.version(), 'webgpu-vs-webgl2:', JSON.stringify({flatDiff, arcDiff}));
    }
  });
} finally {
  rmSync(dir, {recursive: true, force: true});
}
