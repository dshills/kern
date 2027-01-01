// Build the opt-in diagnostic into one offline HTML file. The ordinary
// Orbital build neither runs this nor includes its output.
import {execFileSync} from 'node:child_process';
import {mkdirSync, readFileSync, writeFileSync} from 'node:fs';
import {resolve} from 'node:path';
import {build} from 'esbuild';

const here = import.meta.dirname, root = resolve(here,'../../../..');
const dest = resolve(root,'dist/web-graphics/orbital/diagnostic');
mkdirSync(dest,{recursive:true});
const kern = process.env.KERN || resolve(root,'dist/kern-orbital-diagnostic');
if (!process.env.KERN) execFileSync('go',['build','-o',kern,'./cmd/kern'],{cwd:root,stdio:'inherit'});
const compile = (name, project, ...source) => {
  const module = resolve(dest,name);
  execFileSync(kern,['build','--target=wasm32','--opt=release','-o',module,...source],{cwd:resolve(here,project),stdio:'inherit'});
  return JSON.stringify(readFileSync(module).toString('base64'));
};

const result = await build({
  absWorkingDir:here,entryPoints:['app.mjs'],bundle:true,write:false,metafile:true,
  minify:true,target:'es2022',format:'iife',
  define:{SCENE_BYTES:compile('orbital.wasm','..'),SURFACE_BYTES:compile('surfaces.wasm','../surfaces','main.kern'),TESTING:'false'},
});
const packaged = Object.keys(result.metafile.inputs).filter(path => path.includes('node_modules'));
if (packaged.length) throw Error('The diagnostic must not bundle packages: '+packaged.join(', '));
const page = resolve(dest,'index.html');
writeFileSync(page,readFileSync(resolve(here,'page.html'),'utf8').replace('/*BUNDLE*/',() => result.outputFiles[0].text));
console.log(page);
