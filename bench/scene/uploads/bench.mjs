// Counts bytes and upload calls of the direct renderers. See README.md.
//
//   node bench/scene/uploads/bench.mjs [--chrome] [-o results.json]
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {createRequire} from 'node:module';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {fileURLToPath, pathToFileURL} from 'node:url';
import {parseArgs} from 'node:util';
import {BACKENDS, FRAMES, WORKLOADS, geometryBytes, measureAll} from './run.mjs';
import {stubCanvas} from './stub.mjs';

const here = import.meta.dirname, root = join(here,'../../..');

// KERN names a compiler. Otherwise this builds the one of this checkout.
export function compile() {
  const scratch = mkdtempSync(join(tmpdir(),'kern-uploads-'));
  try {
    const kern = process.env.KERN || join(scratch,'kern'), wasm = join(scratch,'uploads.wasm');
    if (!process.env.KERN) execFileSync('go',['build','-o',kern,'./cmd/kern'],{cwd:root,stdio:'inherit'});
    execFileSync(kern,['build','--target=wasm32','--opt=release','-o',wasm],{cwd:here,stdio:'inherit'});
    return readFileSync(wasm);
  } finally { rmSync(scratch,{recursive:true,force:true}); }
}

export const measureInNode = wasm => measureAll(wasm,BACKENDS,{canvas:stubCanvas});

// The same code and meter, on the real APIs of installed Chrome.
async function measureInChrome(wasm) {
  const web = join(root,'examples/web-graphics');
  const {openChrome} = await import('../../../examples/web-graphics/test/launch.mjs');
  const {build} = createRequire(join(web,'package.json'))('esbuild');
  const bundle = await build({bundle:true,write:false,format:'iife',globalName:'uploads',
    stdin:{resolveDir:here,contents:`
      import {measureAll} from './run.mjs';
      let available, watching;
      if (globalThis.GPUAdapter) {
        const request = GPUAdapter.prototype.requestDevice;
        GPUAdapter.prototype.requestDevice = async function(...args) {
          return watching.device(await request.apply(this,args));
        };
      }
      function canvas(meter) {
        const canvas = Object.assign(document.createElement('canvas'),{width:640,height:480});
        const getContext = canvas.getContext;
        let gl;
        canvas.getContext = (type,...args) => type !== 'webgl2' ? getContext.call(canvas,type,...args) :
          gl ??= meter.gl(getContext.call(canvas,type,...args));
        watching = meter;
        return canvas;
      }
      export async function run(wasm, wanted) {
        const backends = wanted.filter(b => b === 'webgl2' || available);
        return measureAll(Uint8Array.from(atob(wasm),c => c.charCodeAt(0)),backends,{canvas});
      }
      export async function probe() { return available = !!await navigator.gpu?.requestAdapter(); }
    `}});
  const scratch = mkdtempSync(join(tmpdir(),'kern-uploads-')), browser = await openChrome();
  try {
    const page = await browser.newPage({offline:true}), index = join(scratch,'index.html');
    writeFileSync(index,'<!doctype html><title>Uploads</title>');
    await page.goto(pathToFileURL(index).href); // WebGPU needs a secure context.
    await page.addScriptTag({content:bundle.outputFiles[0].text});
    if (!await page.evaluate(() => uploads.probe())) console.error('Chrome has no WebGPU adapter here. Checking WebGL 2 only.');
    const results = await page.evaluate(([wasm,backends]) => uploads.run(wasm,backends),[wasm.toString('base64'),BACKENDS]);
    return {version:browser.version(),results};
  } finally {
    await browser.close();
    rmSync(scratch,{recursive:true,force:true});
  }
}

const number = x => (Number.isInteger(x) ? x : x.toFixed(1)).toString().replace(/\B(?=(\d{3})+(?!\d))/,',');
export function table(results) {
  const lines = ['| | Each frame | Geometry bytes | Instance bytes | Upload calls | Bytes that changed | Uniform bytes, WebGL 2 / WebGPU |',
    '| --- | --- | ---: | ---: | ---: | ---: | ---: |'];
  const [gl,gpu] = BACKENDS.map(b => results[b]), mean = x => number(x/FRAMES);
  let last;
  for (const {name,group,title} of WORKLOADS) {
    const {vertices,indices,instances} = gl[name].rest, all = [vertices,indices,instances];
    // One table serves both, because their buffer uploads are the same.
    for (const role of ['vertices','indices','instances']) assert.deepEqual(gpu[name].rest[role],gl[name].rest[role],name);
    const sum = key => mean(all.reduce((n,x) => n+x[key],0));
    lines.push('| '+[group === last ? '' : group,title,mean(geometryBytes(gl[name].rest)),mean(instances.bytes),sum('calls'),sum('changed'),
      mean(gl[name].rest.uniforms.bytes)+' / '+mean(gpu[name].rest.uniforms.bytes)].join(' | ')+' |');
    last = group;
  }
  return lines.join('\n');
}

// One line for each workload.
export const serialize = results => '{\n'+Object.entries(results).map(([backend,rows]) => JSON.stringify(backend)+': {\n'+
  Object.entries(rows).map(([name,row]) => '  '+JSON.stringify(name)+': '+JSON.stringify(row)).join(',\n')+'\n}').join(',\n')+'\n}\n';

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const {values:{chrome,output}} = parseArgs({options:{chrome:{type:'boolean'},output:{type:'string',short:'o'}}});
  const wasm = compile(), results = await measureInNode(wasm);
  console.log(table(results));
  if (output) writeFileSync(output,serialize(results));
  if (chrome) {
    const real = await measureInChrome(wasm);
    for (const backend of Object.keys(real.results)) assert.deepEqual(real.results[backend],results[backend],backend);
    console.log('\nChrome '+real.version+' counts the same on '+Object.keys(real.results).join(' and ')+'.');
  }
}
