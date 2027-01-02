import {execFileSync} from 'node:child_process';
import {mkdirSync,readFileSync,writeFileSync} from 'node:fs';
import {createRequire} from 'node:module';
import {fileURLToPath} from 'node:url';
import {resolve} from 'node:path';
import {openScene} from '../web-graphics/scene-session.mjs';

const here=fileURLToPath(new URL('.',import.meta.url));
const require=createRequire(new URL('../web-graphics/package.json',import.meta.url));
const {build}=require('esbuild');
const dest=resolve(here,'../../dist/physics-lab');
mkdirSync(dest,{recursive:true});
const kern=process.env.KERN || resolve(dest,'kern');
if(!process.env.KERN) execFileSync('go',['build','-o',kern,'./cmd/kern'],{cwd:resolve(here,'../..')});
const path=resolve(dest,'scene.wasm');
execFileSync(kern,['build','--target=wasm32','--opt=release','-o',path],{cwd:resolve(here,'src'),stdio:'inherit'});
const wasm=readFileSync(path);
const session=openScene(wasm);
session.step({width:1200,height:800}).commit();
session.dispose();
const bundle=await build({absWorkingDir:here,entryPoints:['app.mjs'],bundle:true,write:false,
  minify:true,target:'es2022',define:{TESTING:'false',SCENE_BYTES:JSON.stringify(wasm.toString('base64'))}});
const html=readFileSync(resolve(here,'index.html.in'),'utf8');
const license=readFileSync(resolve(here,'../web-graphics/node_modules/three/LICENSE'),'utf8');
writeFileSync(resolve(dest,'index.html'),html.replace('/*bundle*/',()=>bundle.outputFiles[0].text)+'\n<!-- Three.js\n'+license+'-->\n');
console.log(resolve(dest,'index.html'));
