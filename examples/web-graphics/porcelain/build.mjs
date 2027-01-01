// Build the porcelain gallery into one offline HTML file without packages.
// Set KERN to the absolute path of a compiler to skip building one. With
// --openness, build the variant in openness/ into a page of its own instead.
import {execFileSync} from 'node:child_process';
import {mkdirSync, readFileSync, writeFileSync} from 'node:fs';
import {resolve} from 'node:path';
import {build} from 'esbuild';
import {openScene} from '../scene-session.mjs';
import {directFrame} from '../direct/frame.mjs';

const here = import.meta.dirname, root = resolve(here,'../../..');
const dest = resolve(root,'dist/web-graphics/porcelain');
mkdirSync(dest,{recursive:true});
const kern = process.env.KERN || resolve(root,'dist/kern-porcelain');
if (!process.env.KERN) execFileSync('go',['build','-o',kern,'./cmd/kern'],{cwd:root,stdio:'inherit'});
const openness = process.argv.includes('--openness'), name = openness ? 'openness' : 'porcelain';
let wasm;
if (openness) {
  const {variant} = await import('./openness/variant.mjs');
  ({wasm} = variant(kern,resolve(dest,'openness')));
} else {
  const module = resolve(dest,'porcelain.wasm');
  execFileSync(kern,['build','--target=wasm32','--opt=release','-o',module],{cwd:here,stdio:'inherit'});
  wasm = readFileSync(module);
}

// Reject a scene that the direct renderer cannot draw before publishing it.
const session = openScene(wasm);
session.step({width:1200,height:780}).commit();
const frame = directFrame(session.registry,1200,780,'webgl2',{openness});
if (openness && !frame.openness) throw Error('This direct renderer has no openness option');
session.dispose();

const result = await build({
  absWorkingDir:here,entryPoints:['viewer.mjs'],bundle:true,write:false,metafile:true,
  minify:true,target:'es2022',format:'iife',
  define:{SCENE_BYTES:JSON.stringify(wasm.toString('base64')),TESTING:'false',OPENNESS:String(openness)},
});
const packaged = Object.keys(result.metafile.inputs).filter(path => path.includes('node_modules'));
if (packaged.length) throw Error('The direct demo must not bundle packages: '+packaged.join(', '));
const page = resolve(dest,name+'.html');
let html = readFileSync(resolve(here,'page.html'),'utf8');
if (openness) html = html.replace('</h1>','</h1><a href="porcelain.html">Original light</a>');
writeFileSync(page,html.replace('/*BUNDLE*/',() => result.outputFiles[0].text));
console.log(page);
