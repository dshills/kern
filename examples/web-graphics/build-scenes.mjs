import {execFileSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import {mkdirSync,readFileSync,writeFileSync} from 'node:fs';
import {createServer} from 'node:http';
import {resolve} from 'node:path';
import {parseArgs} from 'node:util';
import {build} from 'esbuild';
import {readAssets} from './assets.mjs';
import {openScene} from './scene-session.mjs';

const {values:args} = parseArgs({options:{
  title:{type:'string'}, guide:{type:'string'}, cutaway:{type:'boolean'}, 'wildlife-inspect':{type:'boolean'},
  serve:{type:'boolean'}, project:{type:'string'}, module:{type:'string'},
  target:{type:'string',default:'wasm32'}, out:{type:'string'},
}});
const {target} = args;
const inspect = args['wildlife-inspect'];
if (inspect && (!args.project || args.cutaway)) throw Error('Use --wildlife-inspect with the wildlife project only');
if (!['wasm32','wasm64'].includes(target)) throw Error('Expected wasm32 or wasm64');
const here = import.meta.dirname;
const root = resolve(here,'../..');
const dest = resolve(args.out ?? resolve(root,'dist/web-graphics'));
mkdirSync(dest,{recursive:true});
const template = readFileSync(resolve(here,'stage.html.in'),'utf8');
const license = readFileSync(resolve(here,'node_modules/three/LICENSE'),'utf8');
let kern = process.env.KERN;
if (!kern && !args.module) {
  kern = resolve(root,'dist/kern-scenes');
  execFileSync('go',['build','-o',kern,'./cmd/kern'],{cwd:root,stdio:'inherit'});
}

function escapeText(value) {
  return value.replaceAll('&','&amp;').replaceAll('<','&lt;').replaceAll('>','&gt;');
}

async function pack(name,title,guide) {
  const cwd = resolve(args.project ?? resolve(here,name));
  const assets = await readAssets(cwd);
  const base = resolve(dest,name+(target==='wasm64'?'64':''));
  const path = args.module ?? base+'.wasm';
  if (!args.module) execFileSync(kern,['build','--target='+target,'--opt=release','-o',path,...(inspect ? ['inspect/main.kern'] : [])],{cwd,stdio:'inherit'});
  const wasm = readFileSync(path);
  // Check the ABI, storage and initial asset references before publishing.
  const session = openScene(wasm,{target,controlExport:inspect ? 'wildlife_pose' : args.cutaway ? 'flange_cutaway' : undefined,assets:assets.map(a=>a.id)});
  session.step({width:1200,height:780}).commit();
  session.dispose();
  const inventory = {target,bytes:wasm.length,sha256:createHash('sha256').update(wasm).digest('hex'),
    models:assets.map(({data,...info})=>info)};
  writeFileSync(base+'.json', JSON.stringify(inventory,null,2)+'\n');
  for (const test of [false,true]) {
    const result = await build({
      absWorkingDir:here,entryPoints:['stage.mjs'],bundle:true,write:false,
      minify:true,target:'es2022',format:'iife',
      define:{WILDLIFE_INSPECT:String(!!inspect), CUTAWAY:String(!!args.cutaway), SCENE_TARGET:JSON.stringify(target), SCENE_BYTES:JSON.stringify(wasm.toString('base64')),
        SCENE_MODELS:JSON.stringify(assets.map(({id,data})=>({id,data}))), TESTING:String(test)},
    });
    const page = template.replace('<button id="play"',name==='box'||inspect?'<button hidden id="play"':'<button id="play"')
      .replace(/SCENE_TITLE|SCENE_GUIDE|\/\*BUNDLE\*\//g, key =>
        key === 'SCENE_TITLE' ? escapeText(title) : key === 'SCENE_GUIDE' ? escapeText(guide) : result.outputFiles[0].text) + '\n<!-- Three.js\n'+license+'-->\n';
    const path = base+(test?'-test':'')+'.html';
    writeFileSync(path,page);
    console.log(path);
    if (args.serve && !test) {
      const server = createServer((req,res)=>{
        if (req.method!=='GET' || req.url.split('?')[0]!=='/') return res.writeHead(404).end();
        res.writeHead(200,{'Content-Type':'text/html','Cache-Control':'no-store'}).end(page);
      });
      server.listen(0,'127.0.0.1',()=>console.log('http://127.0.0.1:'+server.address().port+'/'));
      break;
    }
  }
}

if (args.project || args.module) {
  if (!args.project) args.project = process.cwd();
  await pack('scene',args.title ?? 'Kern scene',args.guide ?? 'Drag to orbit. Tap an object to select it.');
} else {
  await pack('sculpture','Kinetic knot','Tap the knot to change its finish. Lift a gold pin or tap the base to reshape the dial.');
  if (!args.serve) await pack('box','First light','Tap the box to change its finish. Drag to see how the light falls across each face.');
}
