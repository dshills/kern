// Build the Wasm library and draw the swatch sheet with a native program.
// No browser, server or npm package is involved.
import {execFile, execFileSync} from 'node:child_process';
import {mkdirSync} from 'node:fs';
import {resolve} from 'node:path';
import {promisify} from 'node:util';

const here = import.meta.dirname, root = resolve(here,'../../../..');
const dest = resolve(root,'dist/web-graphics/orbital/surfaces');
mkdirSync(dest,{recursive:true});
const kern = process.env.KERN || resolve(root,'dist/kern-surfaces');
if (!process.env.KERN) execFileSync('go',['build','-o',kern,'./cmd/kern'],{cwd:root,stdio:'inherit'});

const run = promisify(execFile), wasm = resolve(dest,'surfaces.wasm'), preview = resolve(dest,'preview');
const compile = (...args) => run(kern,['build','--opt=release',...args],{cwd:here});
try {
  await Promise.all([
    compile('--target=wasm32','-o',wasm,'main.kern'),
    compile('-o',preview,'preview/main.kern'),
  ]);
} catch (error) {
  console.error(error.stdout || error.message);
  process.exit(1);
}
const sheet = resolve(dest,'swatches.png');
execFileSync(preview,[sheet,...process.argv.slice(2)],{stdio:'inherit'});
console.log(wasm);
console.log(sheet);
