import {kernModules} from './render/build.mjs';
import {execFileSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import {mkdirSync,readFileSync,readdirSync,rmSync,writeFileSync} from 'node:fs';
import {createServer} from 'node:http';
import {resolve} from 'node:path';
import {parseArgs} from 'node:util';
import {build} from 'esbuild';
import {readAssets} from './assets.mjs';
import {openScene} from './scene-session.mjs';

const {values:args} = parseArgs({options:{
  engine:{type:'string',default:'three'}, photographic:{type:'boolean'}, title:{type:'string'}, guide:{type:'string'}, cutaway:{type:'boolean'}, 'wildlife-inspect':{type:'boolean'}, 'wildlife-pair':{type:'boolean'},
  serve:{type:'boolean'}, project:{type:'string'}, module:{type:'string'},
  target:{type:'string',default:'wasm32'}, out:{type:'string'},
}});
const {target} = args;
const kernEngine = args.engine==='kern';
if (!kernEngine && args.engine!=='three') throw Error('Expected --engine kern or three');
if (kernEngine && (!args.project || target!=='wasm32' || args.cutaway || args['wildlife-inspect'] || args['wildlife-pair']))
  throw Error('Kern Render requires --project and a wasm32 scene without extensions');
const inspect = args['wildlife-inspect'];
if (inspect && (!args.project || args.cutaway)) throw Error('Use --wildlife-inspect with the wildlife project only');
if (!['wasm32','wasm64'].includes(target)) throw Error('Expected wasm32 or wasm64');
const here = import.meta.dirname;
const root = resolve(here,'../..');
if (args['wildlife-pair']) {
  // The pair is two bare modules. It has no page, so page options are mistakes.
  const extra = ['photographic','title','guide','cutaway','wildlife-inspect','serve','module'].find(name => args[name] !== undefined);
  if (extra) throw Error('--wildlife-pair cannot be combined with --'+extra);
  if (target !== 'wasm32') throw Error('--wildlife-pair requires wasm32');
  if (!args.project || resolve(args.project) !== resolve(here,'wildlife')) throw Error('Use --wildlife-pair with the wildlife project of this checkout only');
}
const dest = resolve(args.out ?? resolve(root,'dist/web-graphics'));
mkdirSync(dest,{recursive:true});
const template = readFileSync(resolve(here,'stage.html.in'),'utf8');
const license = kernEngine ? null : readFileSync(resolve(here,'node_modules/three/LICENSE'),'utf8');
let kern = process.env.KERN;
if (!kern && (!args.module || args.photographic || kernEngine)) {
  kern = resolve(root,'dist/kern-scenes');
  execFileSync('go',['build','-o',kern,'./cmd/kern'],{cwd:root,stdio:'inherit'});
}

function escapeText(value) {
  return value.replaceAll('&','&amp;').replaceAll('<','&lt;').replaceAll('>','&gt;');
}

async function pack(name,title,guide) {
  const cwd = resolve(args.project ?? resolve(here,name));
  const assets = await readAssets(cwd);
  if (kernEngine && assets.length) throw Error('Kern Render does not support external models');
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
      absWorkingDir:here,entryPoints:[kernEngine?'../../render/stage.mjs':'stage.mjs'],metafile:kernEngine,bundle:true,write:false,
      minify:true,target:'es2022',format:'iife',
      plugins:args.photographic || kernEngine ? [kernModules(kern, dest)] : [],
      define:{PHOTOGRAPHIC:String(!!args.photographic), WILDLIFE_INSPECT:String(!!inspect), CUTAWAY:String(!!args.cutaway), SCENE_TARGET:JSON.stringify(target), SCENE_BYTES:JSON.stringify(wasm.toString('base64')),
        SCENE_MODELS:kernEngine?"null":JSON.stringify(assets.map(({id,data})=>({id,data}))), TESTING:String(test)},
    });
    if (kernEngine) {
      const inputs=Object.keys(result.metafile.inputs);
      for (const file of inputs) {
        if (!/^(?:\.\.\/\.\.\/render\/|direct\/|render\/|scene-protocol\.mjs$|\.\.\/wasm64\/host\.mjs$)/.test(file) ||
            /three|node_modules|tsl/i.test(file)) throw Error('Unexpected Kern Render dependency '+file);
      }
      if (!test) writeFileSync(base+'.inputs.json',JSON.stringify(inputs,null,2)+'\n');
    }
    const page = template.replace('<button id="play"',name==='box'||inspect?'<button hidden id="play"':'<button id="play"')
      .replace(/SCENE_TITLE|SCENE_GUIDE|\/\*BUNDLE\*\//g, key =>
        key === 'SCENE_TITLE' ? escapeText(title) : key === 'SCENE_GUIDE' ? escapeText(guide) : result.outputFiles[0].text) + (kernEngine?'':'\n<!-- Three.js\n'+license+'-->\n');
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

// Builds the CPU and PAL1 entries of wildlife for hosts that choose between them
// (direct/palette-player.mjs). wildlife-pair.json names both files and hashes.
// It is removed first and written last, so it never describes a failed or
// half-finished build. A host should load modules only through it.
async function packPair() {
  const {directFrame} = await import('./direct/frame.mjs');
  const cwd = resolve(here,'wildlife'), manifest = resolve(dest,'wildlife-pair.json');
  const sha256 = data => createHash('sha256').update(data).digest('hex');
  const digest = () => {
    const files = readdirSync(cwd,{recursive:true}).filter(name => /(\.kern|kern\.mod)$/.test(name)).sort();
    return sha256(JSON.stringify(files.map(name => [name,sha256(readFileSync(resolve(cwd,name)))])));
  };
  rmSync(manifest,{force:true});
  const sourceSha256 = digest(), size = {width:1200,height:780};
  function variant(path, entry, sceneVersion, options) {
    const file = resolve(dest,path);
    execFileSync(kern,['build','--target='+target,'--opt=release','-o',file,...entry],
      {cwd,env:{...process.env,KERN_ROOT:root},stdio:'inherit'});
    const wasm = readFileSync(file);
    // openScene rejects any other scene version.
    const session = openScene(wasm,{target,...options});
    session.step(size).commit();
    session.step({...size,delta:.1}).commit();
    const {objects,camera} = session.registry;
    session.dispose();
    return {objects,camera,info:{path,profile:options.profile ?? null,sceneVersion,bytes:wasm.length,sha256:sha256(wasm)}};
  }
  const cpu = variant('wildlife-cpu.wasm',[],1,{});
  const palette = variant('wildlife-pal1.wasm',['palette/main.kern'],4,{profile:'PAL1',preflight(candidate) {
    directFrame(candidate,size.width,size.height,'webgpu',{profile:'PAL1',shadow:true});
    return true;
  }});
  if (digest() !== sourceSha256) throw Error('Wildlife sources changed while the pair was building');

  // Both must show the same scene after one step. The frame-by-frame proof is
  // tests/skeletal-animation/wildlife-palette.
  const nodes = ({objects}) => JSON.stringify([...objects.values()].filter(r => [4,20].includes(r.op))
    .map(({id,parent,material}) => [id,parent,material]).sort((a,b) => a[0]-b[0]));
  if (nodes(cpu) !== nodes(palette) || JSON.stringify(cpu.camera) !== JSON.stringify(palette.camera)) {
    throw Error('Wildlife CPU and PAL1 builds describe different scenes');
  }
  const rigs = new Set([...palette.objects.values()].filter(r => r.op === 19).map(r => r.rigLow+':'+r.rigHigh));
  if (rigs.size !== 1) throw Error('Expected one Wildlife rig');
  const [rigLow,rigHigh] = [...rigs][0].split(':').map(Number);
  writeFileSync(manifest,JSON.stringify({
    kind:'wildlife-pair', version:1, pair:sha256(cpu.info.sha256+palette.info.sha256), target, rigLow, rigHigh,
    // Kern embeds its standard library. KERN may come from another checkout.
    compiler:process.env.KERN ? 'KERN' : 'checkout', sourceSha256, cpu:cpu.info, palette:palette.info,
  },null,2)+'\n');
  console.log(manifest);
}

if (args['wildlife-pair']) {
  await packPair();
} else if (args.project || args.module) {
  if (!args.project) args.project = process.cwd();
  await pack('scene',args.title ?? 'Kern scene',args.guide ?? 'Drag to orbit. Tap an object to select it.');
} else {
  await pack('sculpture','Kinetic knot','Tap the knot to change its finish. Lift a gold pin or tap the base to reshape the dial.');
  if (!args.serve) await pack('box','First light','Tap the box to change its finish. Drag to see how the light falls across each face.');
}
