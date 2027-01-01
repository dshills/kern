// Compares ways to keep vertex buffers in the direct renderers. See README.md.
//
//   node bench/scene/vertex-reuse/bench.mjs [--chrome] [-o results.json]
//   node bench/scene/vertex-reuse/bench.mjs --report results.json
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {createRequire} from 'node:module';
import {loadavg, tmpdir} from 'node:os';
import {basename, dirname, join, resolve} from 'node:path';
import {fileURLToPath, pathToFileURL} from 'node:url';
import {parseArgs} from 'node:util';
import {BACKENDS, FRAMES, WORKLOADS as UPLOADS} from '../uploads/run.mjs';
import {DATA, METHODS} from './compare.mjs';
import {SIZES, WORKLOADS} from './run.mjs';

// The others cost what these do: sort as hole, and remesh as both.
const TIMED = WORKLOADS.filter(w => w !== 'sort' && w !== 'remesh');

const here = import.meta.dirname, root = join(here,'../../..');
const web = process.env.WEB_DEPS || join(root,'examples/web-graphics');
// The frozen reference: every file of the direct renderers comes from this commit
// of main, whatever the checkout has. It compares indices with BigUint64Array.
export const BASE = '6148ad1eccee281175e642c2928665f6df091e25';
const DIRECT = 'examples/web-graphics/direct', NAME = BASE.slice(0,8);

const source = name => execFileSync('git',['show',BASE+':'+DIRECT+'/'+name],{cwd:root,encoding:'utf8'});

const INDICES = 'sync(indices,geometry.id,GPUBufferUsage.INDEX,geometry.indices)';
const glPatch = compare => [[
`      allocate(gl.ARRAY_BUFFER,item.vertices,record.vertices);
      if (!sameIndices(item.record?.indices,record.indices)) {
        allocate(gl.ELEMENT_ARRAY_BUFFER,item.indices,record.indices);
      }`,
`      const turned = !sameIndices(item.record?.indices,record.indices);
      if (!(${compare} && sameWords(item.record?.vertices,record.vertices))) {
        allocate(gl.ARRAY_BUFFER,item.vertices,record.vertices);
      }
      if (turned) allocate(gl.ELEMENT_ARRAY_BUFFER,item.indices,record.indices);`]];
// base uploads the vertices of each mesh that is sent again. always compares
// them first. gated compares them only if the indices have changed: otherwise a
// scene most likely sent the mesh for its vertices.
const VARIANTS = {
  base:{},
  again:{}, // the same, as a control for timing
  always:{
    'webgl2.mjs':glPatch('true'),
    'webgpu.mjs':[['if (usage === GPUBufferUsage.INDEX && sameIndices(item?.data,data)) {',
      'if (cache === indices && sameIndices(item?.data,data) || cache === vertices && sameWords(item?.data,data)) {']],
  },
  gated:{
    'webgl2.mjs':glPatch('turned'),
    // Sync the indices of a mesh first, and remember if they had to be sent.
    'webgpu.mjs':[
      ['const vertices = new Map(), indices = new Map(), instances = new Map();',
       'const vertices = new Map(), indices = new Map(), instances = new Map(); let turned = false;'],
      ['if (usage === GPUBufferUsage.INDEX && sameIndices(item?.data,data)) {',
       `if (cache === indices) turned = !sameIndices(item?.data,data);
      if (cache === indices && !turned || cache === vertices && turned && sameWords(item?.data,data)) {`],
      ['pass.setVertexBuffer(0,sync(vertices',`const elements = ${INDICES};\n        pass.setVertexBuffer(0,sync(vertices`],
      [`pass.setIndexBuffer(${INDICES},'uint32')`,"pass.setIndexBuffer(elements,'uint32')"],
    ],
  },
};

// stale breaks the comparison on purpose, for a test.
export async function bundle(name, {stale = false} = {}) {
  const {build} = createRequire(join(web,'package.json'))('esbuild');
  const words = stale ? 'const sameWords = a => !!a;\n' : `import {sameWords} from ${JSON.stringify(join(here,'words.mjs'))};\n`;
  const plugin = {name:'variant',setup(builder) {
    builder.onResolve({filter:/\.mjs$/},args => {
      const path = resolve(args.resolveDir,args.path);
      if (dirname(path) === join(root,DIRECT)) return {path,namespace:'frozen'};
    });
    builder.onLoad({filter:/.*/,namespace:'frozen'},({path}) => {
      const file = basename(path), patches = VARIANTS[name][file] ?? [];
      let contents = source(file);
      for (const [old,replacement] of patches) {
        assert.equal(contents.split(old).length,2,file+' no longer has\n'+old);
        contents = contents.replace(old,() => replacement);
      }
      return {contents:(patches.length ? words : '')+contents,resolveDir:dirname(path)};
    });
  }};
  const result = await build({bundle:true,write:false,format:'iife',globalName:'variant_'+name,entryPoints:[join(here,'run.mjs')],plugins:[plugin]});
  return result.outputFiles[0].text;
}
export const load = (name, script) => Function(script+';return variant_'+name)();

// Both scenes. KERN names a compiler. Otherwise this builds that of this checkout.
export function compile() {
  const scratch = mkdtempSync(join(tmpdir(),'kern-vertex-reuse-'));
  try {
    const kern = process.env.KERN || join(scratch,'kern');
    if (!process.env.KERN) execFileSync('go',['build','-o',kern,'./cmd/kern'],{cwd:root,stdio:'inherit'});
    return [join(here,'../uploads'),here].map((cwd,i) => {
      const wasm = join(scratch,i+'.wasm');
      execFileSync(kern,['build','--target=wasm32','--opt=release','-o',wasm],{cwd,stdio:'inherit'});
      return readFileSync(wasm);
    });
  } finally { rmSync(scratch,{recursive:true,force:true}); }
}

export const METERED = ['base','always','gated'];
export async function measureInNode(wasms, scripts) {
  const results = {};
  for (const name of METERED) results[name] = await load(name,scripts[name]).traffic(...wasms);
  return results;
}

// Answers every request here, so nothing reaches a network. The headers make
// Chrome's clock precise to 5 us instead of 100.
async function serve(page) {
  await page.route('**/*',route => route.fulfill(new URL(route.request().url()).pathname === '/' ? {contentType:'text/html',
    headers:{'Cross-Origin-Opener-Policy':'same-origin','Cross-Origin-Embedder-Policy':'require-corp'},
    body:'<!doctype html><title>Vertex reuse</title>'} : {status:404,body:''}));
  await page.goto('http://localhost/');
  assert(await page.evaluate(() => crossOriginIsolated),'Chrome does not isolate the page');
}

// Safari's engine without Safari, on macOS.
const JSC = '/System/Library/Frameworks/JavaScriptCore.framework/Versions/A/Helpers/jsc';
function compareInJsc(script) {
  const rows = {};
  for (const data of Object.keys(DATA)) for (const method of Object.keys(METHODS)) {
    const code = script+';print(JSON.stringify(compare.measure('+JSON.stringify(method)+','+JSON.stringify(data)+',() => 1000*preciseTime())))';
    (rows[method] ??= {})[data] = JSON.parse(execFileSync(JSC,['-e',code],{encoding:'utf8'}));
  }
  return rows;
}

async function measureInChrome(wasms, scripts, expected, rounds) {
  const {openChrome} = await import(pathToFileURL(join(web,'test/launch.mjs')));
  const {build} = createRequire(join(web,'package.json'))('esbuild');
  const [timing,comparing] = await Promise.all(['timing','compare'].map(async name => (await build({bundle:true,write:false,
    format:'iife',globalName:name,entryPoints:[join(here,name+'.mjs')]})).outputFiles[0].text));
  const browser = await openChrome();
  try {
    const page = await browser.newPage();
    await serve(page);
    for (const content of [...Object.values(scripts),timing]) await page.addScriptTag({content});
    await page.evaluate(wasms => {
      globalThis.wasms = wasms.map(text => Uint8Array.from(atob(text),c => c.charCodeAt(0)));
      globalThis.variants = {base:variant_base,again:variant_again,always:variant_always,gated:variant_gated};
    },wasms.map(w => w.toString('base64')));
    for (const name of METERED) {
      assert.deepEqual(await page.evaluate(name => variants[name].traffic(...wasms),name),expected[name],name);
    }
    const compare = {chrome:{}};
    for (const data of Object.keys(DATA)) for (const method of Object.keys(METHODS)) {
      const fresh = await browser.newPage();
      await serve(fresh);
      await fresh.addScriptTag({content:comparing});
      (compare.chrome[method] ??= {})[data] = await fresh.evaluate(([m,d]) => compare.measure(m,d,() => performance.now()),[method,data]);
      await fresh.close();
    }
    if (existsSync(JSC)) compare.jsc = compareInJsc(comparing);
    const result = {chrome:browser.version(),load:[loadavg().map(x => +x.toFixed(1))],pictures:{},compare,live:{},batch:{}};
    for (const backend of BACKENDS) for (const workload of WORKLOADS) {
      (result.pictures[backend] ??= {})[workload] = await page.evaluate(([b,w]) => timing.pixels(variants,wasms[1],b,w,16),[backend,workload]);
      // Equal pictures prove little if the frames all look the same.
      assert.equal(result.pictures[backend][workload] > 1,workload !== 'resend' && workload !== 'sort',backend+' '+workload);
    }
    for (const backend of BACKENDS) {
      for (const workload of TIMED) {
        (result.live[backend] ??= {})[workload] = await page.evaluate(([b,w]) => timing.live(variants,wasms[1],b,w,64),[backend,workload]);
      }
      for (const size of Object.keys(SIZES)) for (const workload of TIMED) {
        ((result.batch[backend] ??= {})[size] ??= {})[workload] =
          await page.evaluate(([b,w,s,r]) => timing.batch(variants,wasms[1],b,w,s,r),[backend,workload,size,rounds]);
      }
    }
    result.load.push(loadavg().map(x => +x.toFixed(1)));
    return result;
  } finally { await browser.close(); }
}

const quantile = (xs, q) => { const s = xs.toSorted((a,b) => a-b); return s[Math.floor(q*(s.length-1)+.5)]; };
export const median = xs => quantile(xs,.5);
const number = x => (Number.isInteger(x) ? x : x.toFixed(1)).toString().replace(/\B(?=(\d{3})+(?!\d))/,',');

// What results.json keeps of a run: what the tables need, not each sample.
// Traffic is [calls, bytes] over all frames after the first.
function summarizeTraffic(results) {
  const summary = {};
  for (const [group,names] of [['scene',WORKLOADS],['uploads',UPLOADS.map(w => w.name)]]) for (const name of names) {
    const row = (summary[group] ??= {})[name] = {};
    for (const variant of METERED) {
      const [gl,gpu] = BACKENDS.map(b => results[variant][b][group][name].rest);
      for (const role of ['vertices','indices','instances']) assert.deepEqual(gl[role],gpu[role],name);
      row[variant] = {vertices:[gl.vertices.calls,gl.vertices.bytes],indices:[gl.indices.calls,gl.indices.bytes]};
    }
  }
  return summary;
}
// Microseconds a frame: the median of base, and the quartiles of the differences
// from base within a round. Samples have steps of 0.1 us, so this is exact.
function summarizeRows(rows, key) {
  const us = x => +(1000*x).toFixed(1), summary = {base:us(median(rows.base[key]))};
  for (const name of ['again','always','gated']) {
    const d = rows[name][key].map((x,i) => us(x-rows.base[key][i]));
    summary[name] = [.25,.5,.75].map(q => quantile(d,q));
  }
  return summary;
}
const mapValues = (object, f) => Object.fromEntries(Object.entries(object).map(([k,v]) => [k,f(v)]));
export function summarize({traffic, times}) {
  const summary = {reference:BASE,traffic:summarizeTraffic(traffic)};
  if (times) summary.times = {...times,
    live:mapValues(times.live,b => mapValues(b,rows => ({scene:+(1000*median(rows.base.scene)).toFixed(1),draw:summarizeRows(rows,'draw')}))),
    batch:mapValues(times.batch,b => mapValues(b,s => mapValues(s,rows => ({draw:summarizeRows(rows,'draw'),done:summarizeRows(rows,'done')})))),
  };
  return summary;
}

// The tables take summaries.
export function trafficTable(traffic) {
  const lines = ['| Workload | '+NAME+' | Always compare | Compare if indices changed |','| --- | ---: | ---: | ---: |'];
  const row = (group, name) => lines.push('| '+[name+(group === 'uploads' ? ' (uploads)' : ''),
    ...METERED.map(v => { const {vertices,indices} = traffic[group][name][v]; return number((vertices[1]+indices[1])/FRAMES); })].join(' | ')+' |');
  for (const name of WORKLOADS) row('scene',name);
  for (const name of ['resend','rebake','bump-whole','bump-patches','hole']) row('uploads',name);
  return lines.join('\n');
}

function difference([low,middle,high]) {
  const show = x => (x < 0 ? '−' : '+')+Math.abs(x).toFixed(1);
  return show(middle)+' ('+show(low)+' to '+show(high)+')';
}
export function timeTable({batch}, backend, size, key) {
  const lines = ['| Workload | '+NAME+', µs | Same again | Always compare | Compare if indices changed |','| --- | ---: | ---: | ---: | ---: |'];
  for (const name of TIMED) {
    const row = batch[backend][size][name][key];
    lines.push('| '+[name,row.base.toFixed(1),...['again','always','gated'].map(v => difference(row[v]))].join(' | ')+' |');
  }
  return lines.join('\n');
}
// Median differences of both variants, for every backend and size.
export function summaryTable({batch}, key) {
  const columns = BACKENDS.flatMap(b => Object.keys(SIZES).map(s => [b,s])),
    middle = ([b,s], w, v) => { const x = batch[b][s][w][key][v][1]; return Math.sign(x)*Math.round(Math.abs(x)); };
  const show = x => (x < 0 ? '−' : x ? '+' : '')+Math.abs(x);
  return ['| Workload | '+columns.map(([b,s]) => (b === 'webgl2' ? 'WebGL 2' : 'WebGPU')+', '+s).join(' | ')+' |','| --- |'+' ---: |'.repeat(columns.length),
    ...TIMED.map(w => '| '+[w,...columns.map(c => show(middle(c,w,'always'))+' / '+show(middle(c,w,'gated')))].join(' | ')+' |'),
    '| Same again, at most | '+columns.map(c => '±'+Math.max(...TIMED.map(w => Math.abs(middle(c,w,'again'))))).join(' | ')+' |'].join('\n');
}
export function liveTable({live}) {
  const lines = ['| Workload | Backend | Kern scene and checks, µs | Draw, µs | Same again | Always compare | Compare if indices changed |',
    '| --- | --- | ---: | ---: | ---: | ---: | ---: |'];
  for (const name of TIMED) for (const backend of BACKENDS) {
    const {scene,draw} = live[backend][name];
    lines.push('| '+[name,backend,scene.toFixed(0),draw.base.toFixed(0),...['again','always','gated'].map(v => difference(draw[v]))].join(' | ')+' |');
  }
  return lines.join('\n');
}

export function compareTable({compare}) {
  const engines = Object.keys(compare), name = {chrome:'Chrome',jsc:'JavaScriptCore'};
  const columns = engines.flatMap(e => Object.keys(DATA).map(d => [e,d]));
  return ['| Comparison, µs | '+columns.map(([e,d]) => name[e]+', '+d).join(' | ')+' |','| --- |'+' ---: |'.repeat(columns.length),
    ...Object.keys(METHODS).map(m => '| '+[m,...columns.map(([e,d]) => compare[e][m][d][1].toFixed(1))].join(' | ')+' |')].join('\n');
}

// A line for each value that fits in one.
export function serialize(value, indent = '') {
  const line = JSON.stringify(value);
  if (line.length <= 260 || typeof value !== 'object') return line;
  const inner = indent+' ', list = Array.isArray(value);
  const parts = Object.entries(value).map(([k,v]) => inner+(list ? '' : JSON.stringify(k)+':')+serialize(v,inner));
  return (list ? '[' : '{')+'\n'+parts.join(',\n')+'\n'+indent+(list ? ']' : '}');
}

function report({traffic,times}) {
  console.log(trafficTable(traffic));
  if (!times) return;
  console.log('\nChrome '+times.chrome+', load '+times.load.map(l => l[0]).join(' to '));
  console.log('\n'+compareTable(times));
  for (const key of ['draw','done']) console.log('\nAlways / gated, '+key+'\n\n'+summaryTable(times,key));
  console.log('\nWhole frames, 64 cells\n\n'+liveTable(times));
  for (const backend of BACKENDS) for (const size of Object.keys(SIZES)) for (const key of ['draw','done']) {
    console.log('\n'+backend+', '+size+' cells, '+(key === 'draw' ? 'in draw()' : 'until the GPU is done')+'\n\n'+timeTable(times,backend,size,key));
  }
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const {values} = parseArgs({options:{chrome:{type:'boolean'},output:{type:'string',short:'o'},rounds:{type:'string',default:'16'},report:{type:'string'}}});
  if (values.report) report(JSON.parse(readFileSync(values.report,'utf8')));
  else {
    const wasms = compile(), scripts = {};
    for (const name of Object.keys(VARIANTS)) scripts[name] = await bundle(name);
    const traffic = await measureInNode(wasms,scripts);
    const times = values.chrome ? await measureInChrome(wasms,scripts,traffic,+values.rounds) : undefined;
    const result = summarize({traffic,times});
    report(result);
    if (values.output) writeFileSync(values.output,serialize(result)+'\n');
  }
}
