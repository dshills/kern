// Renders the normal maps of normal-scene/main.kern in desktop Chrome, offline
// and without a server, and compares the lighting pixel by pixel with a
// reference that has no maps. normal-scene.test.mjs checks the bytes.
//
//   npm --prefix examples/web-graphics ci
//   node tests/web-graphics/normal-pixels.browser.mjs [webgpu] [webgl2]
//
// KERN names a built compiler. CHROME_BIN or CHROME_CHANNEL chooses a browser.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createRequire} from 'node:module';
import {mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {fileURLToPath, pathToFileURL} from 'node:url';
import {withBrowser} from '../../examples/web-graphics/test/launch.mjs';

const cwd = fileURLToPath(new URL('../../', import.meta.url));
const base = new URL('../../examples/web-graphics/', import.meta.url);
const {build} = createRequire(new URL('package.json', base))('esbuild');

const dir = mkdtempSync(join(tmpdir(), 'kern-normal-pixels-'));
try {
  const kern = process.env.KERN || join(dir, 'kern'), wasm = join(dir, 'scene.wasm');
  if (!process.env.KERN) execFileSync('go', ['build', '-o', kern, './cmd/kern'], {cwd, stdio: 'inherit'});
  execFileSync(kern, ['build', '--target=wasm32', '--opt=release', '-o', wasm,
    'tests/web-graphics/normal-scene/main.kern'], {cwd, stdio: 'inherit'});
  const scene = readFileSync(wasm).toString('base64');
  const bundle = await build({
    absWorkingDir: fileURLToPath(base),
    nodePaths: [fileURLToPath(new URL('node_modules/', base))],
    entryPoints: [fileURLToPath(new URL('normal-pixels-fixture.mjs', import.meta.url))],
    bundle: true, write: false, target: 'es2022', format: 'iife', globalName: 'fixture',
  });
  const html = join(dir, 'normals.html');
  writeFileSync(html, '<!doctype html><meta charset="utf-8"><script>' + bundle.outputFiles[0].text + '</script>');

  await withBrowser(async (browser, modes) => {
    for (const mode of modes.length ? modes : ['webgpu', 'webgl2']) {
      const page = await browser.newPage({viewport: {width: 256, height: 256}, deviceScaleFactor: 1, offline: true});
      const errors = [];
      page.on('pageerror', e => errors.push(e.message));
      page.on('console', m => { if (m.type() === 'error') errors.push(m.text()); });
      await page.goto(pathToFileURL(html).href);
      const report = await page.evaluate(([mode, scene]) => fixture.kernNormals(mode, scene), [mode, scene]);
      assert.deepEqual(errors, []);
      assert.equal(report.backend, mode);
      console.log(browser.version(), report);
      await page.close();
    }
  });
} finally {
  rmSync(dir, {recursive: true, force: true});
}
