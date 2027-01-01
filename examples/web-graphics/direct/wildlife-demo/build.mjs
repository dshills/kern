// Build both Wildlife modules into one offline HTML file without packages.
// Set KERN to the absolute path of a compiler to skip building one.
import {execFileSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import {readFileSync, writeFileSync} from 'node:fs';
import {resolve} from 'node:path';
import {parseArgs} from 'node:util';
import {build} from 'esbuild';
import {openScene} from '../../scene-session.mjs';

const here = import.meta.dirname, web = resolve(here,'../..');
const {values} = parseArgs({options:{out:{type:'string'}}});
const dest = values.out ? resolve(values.out) : resolve(here,'../../../../dist/web-graphics/direct');
const modules = resolve(dest,'wildlife');
// Compiles the two modules from one source snapshot and checks that they agree.
execFileSync(process.execPath,[resolve(web,'build-scenes.mjs'),'--project',resolve(web,'wildlife'),'--wildlife-pair','--out',modules],
  {stdio:'inherit'});
const {cpu,palette,...pair} = JSON.parse(readFileSync(resolve(modules,'wildlife-pair.json'),'utf8'));
function load({path,sha256}) {
  const wasm = readFileSync(resolve(modules,path));
  if (createHash('sha256').update(wasm).digest('hex') !== sha256) throw Error(path+' does not match wildlife-pair.json');
  return wasm;
}
const bytes = {cpu:load(cpu),palette:load(palette)};

// The page orbits around the first camera of the scene.
const session = openScene(bytes.cpu);
session.step({width:1200,height:780}).commit();
const {eye,target,fov,near,far} = session.registry.camera;
session.dispose();

const result = await build({
  absWorkingDir:here,entryPoints:['app.mjs'],bundle:true,write:false,metafile:true,
  minify:true,target:'es2022',format:'iife',
  define:{
    PAIR:JSON.stringify({target:pair.target,rigLow:pair.rigLow,rigHigh:pair.rigHigh}),
    HOME:JSON.stringify({eye:[...eye],target:[...target],fov,near,far}),
    CPU_BYTES:JSON.stringify(bytes.cpu.toString('base64')),
    PALETTE_BYTES:JSON.stringify(bytes.palette.toString('base64')),
    TESTING:'false',
  },
});
const packaged = Object.keys(result.metafile.inputs).filter(path => path.includes('node_modules'));
if (packaged.length) throw Error('The direct demo must not bundle packages: '+packaged.join(', '));
const page = resolve(dest,'wildlife.html');
writeFileSync(page,readFileSync(resolve(here,'page.html'),'utf8').replace('/*BUNDLE*/',() => result.outputFiles[0].text));
console.log(page);
