// Build the flange assembly into one offline HTML file without packages.
// Set KERN to the absolute path of a compiler to skip building one.
import {execFileSync} from 'node:child_process';
import {mkdirSync, readFileSync, writeFileSync} from 'node:fs';
import {resolve} from 'node:path';
import {build} from 'esbuild';
import {openScene} from '../../scene-session.mjs';
import {directFrame} from '../frame.mjs';

const here = import.meta.dirname, root = resolve(here,'../../../..');
const dest = resolve(root,'dist/web-graphics/direct');
mkdirSync(dest,{recursive:true});
const kern = process.env.KERN || resolve(root,'dist/kern-direct-demo');
if (!process.env.KERN) execFileSync('go',['build','-o',kern,'./cmd/kern'],{cwd:root,stdio:'inherit'});
const module = resolve(dest,'flange-assembly.wasm');
execFileSync(kern,['build','--target=wasm32','--opt=release','-o',module],{cwd:resolve(here,'../../technical'),stdio:'inherit'});
const wasm = readFileSync(module);

// Reject a scene that the direct renderer cannot draw before publishing it.
const session = openScene(wasm,{controlExport:'flange_cutaway'});
session.step({width:1200,height:780}).commit();
directFrame(session.registry,1200,780,'webgl2');
session.dispose();

const result = await build({
  absWorkingDir:here,entryPoints:['app.mjs'],bundle:true,write:false,metafile:true,
  minify:true,target:'es2022',format:'iife',
  define:{SCENE_BYTES:JSON.stringify(wasm.toString('base64')),TESTING:'false'},
});
const packaged = Object.keys(result.metafile.inputs).filter(path => path.includes('node_modules'));
if (packaged.length) throw Error('The direct demo must not bundle packages: '+packaged.join(', '));
const page = resolve(dest,'flange-assembly.html');
writeFileSync(page,readFileSync(resolve(here,'page.html'),'utf8').replace('/*BUNDLE*/',() => result.outputFiles[0].text));
console.log(page);
