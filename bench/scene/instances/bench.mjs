import assert from 'node:assert/strict';
import {readFileSync,writeFileSync,mkdtempSync,rmSync} from 'node:fs';
import {join} from 'node:path';
import {pathToFileURL} from 'node:url';
import {tmpdir} from 'node:os';
import {createRequire} from 'node:module';
import {parseArgs} from 'node:util';
import {compile} from '../uploads/bench.mjs';
import {FRAMES,BACKENDS} from '../uploads/run.mjs';

const here = import.meta.dirname;
const web = process.env.WEB_DEPS || join(here,'../../../examples/web-graphics');
const {build} = createRequire(join(web,'package.json'))('esbuild');

// Only substitute the same-size writes in the benchmark bundle.
const patch = {name:'instances',setup(builder) {
  builder.onLoad({filter:/direct\/(webgl2|webgpu)\.mjs$/},({path}) => {
    const source = readFileSync(path,'utf8');
    const [old,replacement] = path.endsWith('webgl2.mjs') ?
      ['gl.bufferSubData(gl.ARRAY_BUFFER,0,matrices);',
       'upload(item.matrices,matrices,(offset,part) => gl.bufferSubData(gl.ARRAY_BUFFER,offset,part));'] :
      ['device.queue.writeBuffer(item.buffer,0,data);',
       `if (cache === instances && item.data)
          upload(item.data,data,(offset,part) => device.queue.writeBuffer(item.buffer,offset,part));
        else device.queue.writeBuffer(item.buffer,0,data);`];
    assert.equal(source.split(old).length,2,path);
    return {contents:`import {upload} from ${JSON.stringify(join(here,'partial.mjs'))};\n`+source.replace(old,replacement)};
  });
}};

async function bundle(partial) {
  const result = await build({bundle:true,write:false,format:'iife',globalName:'experiment',
    entryPoints:[join(here,'run.mjs')],plugins:partial ? [patch] : []});
  return result.outputFiles[0].text;
}

export function check(full,partial) {
  const expected = {'batch-node':0,'batch-one':1,'batch-all':256,resend:0,spread:4};
  for (const backend of BACKENDS) {
    for (const [name,row] of Object.entries(full[backend])) {
      const next = partial[backend][name];
      const {instances} = row.rest;
      if (name === 'resize') {
        assert.equal(instances.bytes,FRAMES*192*64);
        assert.deepEqual(next,row);
        continue;
      }
      assert.equal(instances.bytes,name === 'batch-node' ? 0 : FRAMES*16384);
      const count = expected[name];
      assert.deepEqual(next,{...row,rest:{...row.rest,instances:{...instances,
        bytes:FRAMES*64*count,calls:FRAMES*(name === 'spread' ? 4 : Number(count > 0))}}},name);
    }
  }
}

export async function testParity(wasm) {
  const scripts = await Promise.all([bundle(false),bundle(true)]);
  const rows = [];
  for (const script of scripts) rows.push(await Function(script+';return experiment')().parity(wasm));
  check(...rows);
  return {scripts,rows};
}

async function chrome(wasm,{scripts,rows}) {
  const {openChrome} = await import(pathToFileURL(join(web,'test/launch.mjs')));
  const browser = await openChrome(), dir = mkdtempSync(join(tmpdir(),'instances-'));
  try {
    const index = join(dir,'index.html');
    writeFileSync(index,'<!doctype html><title>Instances</title>');
    const page = await browser.newPage({offline:true});
    await page.goto(pathToFileURL(index).href);
    for (const [i,content] of scripts.entries()) {
      await page.addScriptTag({content});
      const real = await page.evaluate(data => experiment.parity(Uint8Array.from(atob(data),c => c.charCodeAt(0))),wasm.toString('base64'));
      assert.deepEqual(real,rows[i]);
    }
    return {chrome:browser.version(),timings:await page.evaluate(() => experiment.timings())};
  } finally {
    await browser.close();
    rmSync(dir,{recursive:true,force:true});
  }
}

if (pathToFileURL(process.argv[1]).href === import.meta.url) {
  const {values} = parseArgs({options:{chrome:{type:'boolean'},output:{type:'string',short:'o'}}});
  const wasm = compile(), run = await testParity(wasm);
  const uploads = run.rows.map(row => Object.fromEntries(BACKENDS.map(b => [b,Object.fromEntries(
    Object.entries(row[b]).map(([name,r]) => [name,r.rest.instances]))])));
  const result = {frames:FRAMES,full:uploads[0],partial:uploads[1],...values.chrome && await chrome(wasm,run)};
  const json = JSON.stringify(result,null,2)+'\n';
  if (values.output) writeFileSync(values.output,json);
  else process.stdout.write(json);
  if (result.timings) for (const backend of BACKENDS) {
    console.error(backend,'median us/update   full   known   scan   uncapped   policy');
    for (const [name,row] of Object.entries(result.timings[backend])) {
      console.error(name.padEnd(12),...Object.values(row).map(samples =>
        samples.toSorted((a,b) => a-b)[Math.floor(samples.length/2)].toFixed(3)));
    }
  }
}
