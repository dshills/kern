import {kernModules} from '../render/build.mjs';
import {execFileSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import {mkdirSync, readFileSync, writeFileSync} from 'node:fs';
import {createServer} from 'node:http';
import {resolve} from 'node:path';
import {parseArgs} from 'node:util';
import {build} from 'esbuild';
import {openScene} from '../scene-session.mjs';

const {values: {target, serve}} = parseArgs({options: {
  target: {type:'string', default:'wasm32'}, serve: {type:'boolean'},
}});
if (!['wasm32','wasm64'].includes(target)) throw Error('Choose wasm32 or wasm64');
const here = import.meta.dirname, root = resolve(here,'../../..');
const dest = resolve(root,'dist/web-graphics/metropolis');
mkdirSync(dest,{recursive:true});
const suffix = target === 'wasm32' ? '' : '64';
const kern = process.env.KERN || resolve(root,'dist/kern-metropolis');
if (!process.env.KERN) execFileSync('go',['build','-o',kern,'./cmd/kern'],{cwd:root,stdio:'inherit'});
const moduleName = 'metropolis'+suffix+'.wasm';
execFileSync(kern,['build','--target='+target,'--opt=release','-o',resolve(dest,moduleName)],
  {cwd:here,stdio:'inherit'});
const wasm = readFileSync(resolve(dest,moduleName));
// MET1 fixes the exports of a scene, so culling is a library of its own.
const cullName = 'metropolis-cull'+suffix+'.wasm';
execFileSync(kern,['build','--target='+target,'--opt=release','-o',resolve(dest,cullName)],
  {cwd:resolve(here,'culling'),stdio:'inherit'});
const cullWasm = readFileSync(resolve(dest,cullName));
const session = openScene(wasm,{target,profile:'MET1',seed:42});
session.step({width:1440,height:900}).commit();
session.dispose();
const template = readFileSync(resolve(here,'page.html'),'utf8');
const license = readFileSync(resolve(here,'../node_modules/three/LICENSE'),'utf8');
const pkg = JSON.parse(readFileSync(resolve(here,'../package.json')));
const artifacts = {};
function record(name,bytes) {
  artifacts[name] = {bytes:Buffer.byteLength(bytes),sha256:createHash('sha256').update(bytes).digest('hex')};
}
record(moduleName,wasm);
record(cullName,cullWasm);
for (const test of [false,true]) {
  const result = await build({
    plugins:[kernModules(kern, dest)],
    absWorkingDir:here,entryPoints:['app.mjs'],bundle:true,write:false,
    minify:true,target:'es2022',format:'iife',
    define:{SCENE_TARGET:JSON.stringify(target),SCENE_BYTES:JSON.stringify(wasm.toString('base64')),
      CULL_BYTES:JSON.stringify(cullWasm.toString('base64')),TESTING:String(test)},
  });
  const page = template.replace('/*BUNDLE*/',()=>result.outputFiles[0].text) + '\n<!-- Three.js\n'+license+'-->\n';
  const name = 'index'+suffix+(test?'-test':'')+'.html';
  if (!test && Buffer.byteLength(page)>5*1024*1024) throw Error('Metropolis exceeds 5 MiB');
  record(name,page);
  writeFileSync(resolve(dest,name),page);
  console.log(resolve(dest,name));
  if (serve && !test) {
    const server = createServer((req,res)=>{
      if (req.method!=='GET' || req.url.split('?')[0]!=='/') return res.writeHead(404).end();
      res.writeHead(200,{'Content-Type':'text/html','Cache-Control':'no-store'}).end(page);
    });
    server.listen(0,'127.0.0.1',()=>console.log('http://127.0.0.1:'+server.address().port+'/'));
  }
}
let revision = 'source archive';
try { revision = execFileSync('git',['rev-parse','HEAD'],{cwd:root,stdio:'pipe'}).toString().trim(); }
catch { /* Builds also run from git archive. */ }
const manifest = {revision,target,scenario:'river-v1',seed:42,artifacts,
  dependencies:pkg.dependencies,licenses:{three:'MIT (included in HTML)'},esbuild:pkg.devDependencies.esbuild};
writeFileSync(resolve(dest,'manifest'+suffix+'.json'),JSON.stringify(manifest,null,2)+'\n');
