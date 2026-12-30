// Bundle the same checked scene and renderer selector as the interactive
// examples, with a dedicated film pass for the wet expressway.
import {execFileSync} from 'node:child_process';
import {mkdirSync, readFileSync, writeFileSync} from 'node:fs';
import {resolve} from 'node:path';
import {build} from 'esbuild';
import {openScene} from '../scene-session.mjs';

const here = import.meta.dirname;
const root = resolve(here, '../../..');
const dir = resolve(root, 'dist/nightline');
mkdirSync(dir, {recursive: true});
const kern = process.env.KERN || resolve(dir, 'kern');
const run = (cmd, args, cwd) => execFileSync(cmd, args, {cwd, stdio: 'inherit'});
if (!process.env.KERN) run('go', ['build', '-o', kern, './cmd/kern'], root);
run(kern, ['build', '--opt=release', '--target=wasm32', '-o', resolve(dir, 'scene.wasm')], here);
const bytes = readFileSync(resolve(dir, 'scene.wasm'));
const session = openScene(bytes);
const step = session.step({width: 1920, height: 800});
step.commit();
console.log(bytes.length, 'bytes of wasm32,', step.records.length, 'setup records');
session.dispose();
const result = await build({
  absWorkingDir: here,
  entryPoints: ['film.mjs'],
  bundle: true,
  write: false,
  minify: true,
  target: 'es2022',
  format: 'iife',
  define: {
    SCENE_BYTES: JSON.stringify(bytes.toString('base64')),
    TESTING: 'false',
    LOGO: JSON.stringify(
        'data:image/svg+xml;base64,' +
        readFileSync(resolve(root, 'docs/brand/kern-logo-dark.svg')).toString('base64'))
  },
});
const template = readFileSync(resolve(here, 'page.html'), 'utf8');
const license = readFileSync(resolve(here, '../node_modules/three/LICENSE'), 'utf8');
writeFileSync(
    resolve(dir, 'index.html'),
    template.replace('/*APP*/', () => result.outputFiles[0].text) + '\n<!-- Three.js\n' + license +
        '-->\n');
console.log(resolve(dir, 'index.html'));
