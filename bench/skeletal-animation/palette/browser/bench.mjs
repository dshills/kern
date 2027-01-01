import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {createRequire} from 'node:module';
import {join, resolve} from 'node:path';
import {fileURLToPath} from 'node:url';
import {parseArgs} from 'node:util';

const root = resolve(import.meta.dirname, '../../../..');
const graphics = join(root, 'examples/web-graphics');
const {chromium} = createRequire(join(graphics, 'package.json'))('playwright');

export const SCENE = {
  width:1280, height:720,
  shadow:{size:2048,bounds:{center:[0,0,0],radius:4}}, delta:1/60,
};

// Reduce each percentile independently, keeping the within-pair differences.
function medianSummary(runs) {
  const summary = structuredClone(runs[0].summary);
  for (const [key, modes] of Object.entries(summary)) {
    for (const [mode, stats] of Object.entries(modes)) {
      for (const p of Object.keys(stats)) {
        const samples = runs.map(run => run.summary[key][mode][p]);
        stats[p] = samples.sort((a,b) => a-b)[Math.floor(samples.length/2)];
      }
    }
  }
  return summary;
}

export function build() {
  const dir = mkdtempSync(join(import.meta.dirname, '.build-'));
  try {
    const kern = process.env.KERN ? resolve(process.env.KERN) : join(dir, 'kern');
    if (!process.env.KERN) execFileSync('go', ['build','-o',kern,'./cmd/kern'], {cwd:root, stdio:['ignore',2,2]});
    const modules = new Map();
    for (const mode of ['v1','pal1']) {
      const out = join(dir, mode+'.wasm');
      execFileSync(kern, ['build','--target=wasm32','--opt=release','--stack-bytes=524288','-o',out,'workload.kern',mode+'.kern'],
        {cwd:resolve(import.meta.dirname,'..'), env:{...process.env,KERN_ROOT:root}, stdio:['ignore',2,2]});
      modules.set('/'+mode+'.wasm', readFileSync(out));
    }
    return modules;
  } finally {
    rmSync(dir, {recursive:true, force:true});
  }
}

export function launchChrome() {
  const binary = process.env.CHROME_BIN ? {executablePath:process.env.CHROME_BIN} : {channel:'chrome'};
  return chromium.launch({...binary, chromiumSandbox:true, args:['--disable-updater-scheduler']});
}

export function routeBenchmark(page, modules, extra = new Map()) {
  return page.route('https://palette.test/**', route => {
    const path = new URL(route.request().url()).pathname;
    if (path === '/') return route.fulfill({contentType:'text/html', body:'<!doctype html>',
      headers:{'Cross-Origin-Opener-Policy':'same-origin','Cross-Origin-Embedder-Policy':'require-corp'}});
    if (modules.has(path)) return route.fulfill({contentType:'application/wasm',body:modules.get(path)});
    if (path === '/probe.mjs') return route.fulfill({path:join(import.meta.dirname,'probe.mjs'),contentType:'text/javascript'});
    if (extra.has(path)) return route.fulfill({path:extra.get(path),contentType:'text/javascript'});
    if (!/^\/(web-graphics\/(direct\/)?[a-z0-9-]+|wasm64\/host)\.mjs$/.test(path)) return route.abort();
    return route.fulfill({path:join(root,'examples',path), contentType:'text/javascript'});
  });
}

async function main() {
  const {values} = parseArgs({options:{
    renderer:{type:'string',default:'webgpu'}, full:{type:'boolean'},
    qualification:{type:'boolean'}, out:{type:'string'},
  }});
  if (!['webgpu','webgl2'].includes(values.renderer)) throw Error('Expected --renderer webgpu or webgl2');
  if (values.full && values.qualification) throw Error('Choose either --full or --qualification');
  const sampling = values.qualification ? {warm:120,count:1000,repetitions:5}
    : values.full ? {warm:60,count:240} : {warm:8,count:20};
  const plan = {backend:values.renderer, ...SCENE, ...sampling};

  const modules = build();
  const browser = await launchChrome();
  try {
    const page = await browser.newPage();
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));
    page.on('console', m => { if (m.type() === 'error') errors.push(m.text()); });
    await routeBenchmark(page, modules);

    const runs = [], medians = [];
    async function measure(actors, runIndex) {
      if (values.qualification || !runs.length) await page.goto('https://palette.test/');
      const timer = setTimeout(() => browser.close(), values.qualification ? 600000 : values.full ? 180000 : 60000).unref();
      const result = await page.evaluate(async plan => (await import('/probe.mjs')).run(plan), {...plan,actors,runIndex});
      clearTimeout(timer);
      assert.deepEqual(errors, []);
      const {pairs,...metadata} = result;
      assert.equal(pairs.length, plan.count);
      for (const [i,{tick,first,v1,pal1}] of pairs.entries()) {
        assert.equal(tick, plan.warm+1+i);
        assert.equal(first, (i+runIndex)%2 ? 'pal1' : 'v1');
        for (const t of [v1,pal1]) {
          assert(Object.values(t).every(x => Number.isFinite(x) && x >= 0));
          assert(t.apiSubmitMs <= t.submitMs && t.apiTotalMs <= t.totalMs);
          if (plan.backend === 'webgl2') {
            assert(Math.abs(t.totalMs - t.apiTotalMs - t.submitFenceMs) < 1e-6);
          } else {
            assert(t.prepareFenceMs <= t.prepareMs && t.submitFenceMs <= t.submitMs);
          }
        }
      }
      const summary = {};
      for (const key of Object.keys(pairs[0].v1)) {
        const stats = values => {
          values.sort((a,b) => a-b);
          const percentile = p => +values[Math.ceil(p*values.length)-1].toFixed(3);
          return {p50:percentile(.5), p95:percentile(.95)};
        };
        summary[key] = {v1:stats(pairs.map(p => p.v1[key])), pal1:stats(pairs.map(p => p.pal1[key])),
          pal1MinusV1:stats(pairs.map(p => p.pal1[key]-p.v1[key]))};
      }
      console.error(plan.backend, actors, 'actors', 'run', runIndex+1, summary.totalMs);
      return {actors,...metadata,summary,pairs};
    }

    for (const actors of [1,4]) {
      const group = [];
      for (let i=0; i<(plan.repetitions ?? 1); i++) {
        const run = await measure(actors,i);
        if (values.qualification) {
          if (runs.length) assert.deepEqual(run.adapter, runs[0].adapter);
          if (group.length) assert.deepEqual(run.sizes, group[0].sizes);
          run.runNumber = i+1;
          run.firstMeasured = run.pairs[0].first;
        }
        group.push(run);
        runs.push(run);
      }
      if (values.qualification) medians.push({actors,summary:medianSummary(group)});
    }
    const report = {chrome:browser.version(), plan, runs};
    if (values.qualification) report.medians = medians;
    console.log(JSON.stringify({...report,runs:runs.map(({pairs,...run}) => run)}, null, 2));
    if (values.out) writeFileSync(values.out, JSON.stringify(report, null, 2)+'\n');
  } finally {
    await browser.close();
  }
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) await main();
