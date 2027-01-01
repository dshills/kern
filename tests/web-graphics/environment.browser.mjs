// Renders scene opcode 17 in desktop Chrome, offline and without a server.
// environment.test.mjs checks the bytes and the lifetime without a GPU.
//
//   npm --prefix examples/web-graphics ci
//   node tests/web-graphics/environment.browser.mjs [webgpu] [webgl2]
//
// CHROME_BIN or CHROME_CHANNEL chooses a browser.
import assert from 'node:assert/strict';
import {createRequire} from 'node:module';
import {mkdtempSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {fileURLToPath, pathToFileURL} from 'node:url';
import {withBrowser} from '../../examples/web-graphics/test/launch.mjs';

const base = new URL('../../examples/web-graphics/', import.meta.url);
const {build} = createRequire(new URL('package.json', base))('esbuild');

const dir = mkdtempSync(join(tmpdir(), 'kern-environment-'));
try {
  const bundle = await build({
    absWorkingDir: fileURLToPath(base),
    nodePaths: [fileURLToPath(new URL('node_modules/', base))],
    entryPoints: [fileURLToPath(new URL('environment-fixture.mjs', import.meta.url))],
    bundle: true, write: false, target: 'es2022', format: 'iife', globalName: 'fixture',
  });
  const html = join(dir, 'environment.html');
  writeFileSync(html, '<!doctype html><meta charset="utf-8"><script>' + bundle.outputFiles[0].text + '</script>');

  await withBrowser(async (browser, modes) => {
    for (const mode of modes.length ? modes : ['webgpu', 'webgl2']) {
      const page = await browser.newPage({viewport: {width: 256, height: 256}, deviceScaleFactor: 1, offline: true});
      const errors = [];
      page.on('pageerror', e => errors.push(e.message));
      page.on('console', m => { if (['error', 'warning'].includes(m.type())) errors.push(m.text()); });
      await page.goto(pathToFileURL(html).href);
      const report = await page.evaluate(mode => fixture.environments(mode), mode).catch(e => { errors.push(e.message); });
      assert.deepEqual(errors, []);
      assert.equal(report.backend, mode);
      console.log(browser.version(), report);
      await page.close();
    }
  });
} finally {
  rmSync(dir, {recursive: true, force: true});
}
