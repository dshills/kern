import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {createRequire} from 'node:module';
import {join, resolve} from 'node:path';
import {parseArgs} from 'node:util';

const root = resolve(import.meta.dirname, '../../../..');
const graphics = join(root, 'examples/web-graphics');
const {chromium} = createRequire(join(graphics, 'package.json'))('playwright');
const {values} = parseArgs({options:{renderer:{type:'string',default:'webgpu'}, full:{type:'boolean'}, out:{type:'string'}}});
if (!['webgpu','webgl2'].includes(values.renderer)) throw Error('Expected --renderer webgpu or webgl2');
const plan = {backend:values.renderer, width:1280, height:720, shadow:{size:2048,bounds:{center:[0,0,0],radius:4}}, delta:1/60, warm:values.full ? 60 : 8, count:values.full ? 240 : 20};

function build() {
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

const modules = build();
const browser = await chromium.launch({channel:'chrome', chromiumSandbox:true, args:['--disable-updater-scheduler']});
try {
  const page = await browser.newPage();
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  page.on('console', m => { if (m.type() === 'error') errors.push(m.text()); });
  await page.route('https://palette.test/**', route => {
    const path = new URL(route.request().url()).pathname;
    if (path === '/') return route.fulfill({contentType:'text/html', body:'<!doctype html>',
      headers:{'Cross-Origin-Opener-Policy':'same-origin','Cross-Origin-Embedder-Policy':'require-corp'}});
    if (modules.has(path)) return route.fulfill({contentType:'application/wasm',body:modules.get(path)});
    if (path === '/probe.mjs') return route.fulfill({path:join(import.meta.dirname,'probe.mjs'),contentType:'text/javascript'});
    if (!/^\/(web-graphics\/(direct\/)?[a-z0-9-]+|wasm64\/host)\.mjs$/.test(path)) return route.abort();
    return route.fulfill({path:join(root,'examples',path), contentType:'text/javascript'});
  });
  await page.goto('https://palette.test/');
  const runs = [];
  for (const actors of [1,4]) {
    const timer = setTimeout(() => browser.close(), values.full ? 180000 : 60000).unref();
    const result = await page.evaluate(async plan => (await import('/probe.mjs')).run(plan), {...plan,actors});
    clearTimeout(timer);
    assert.deepEqual(errors, []);
    const {pairs,...metadata} = result;
    assert.equal(pairs.length, plan.count);
    for (const {v1,pal1} of pairs) {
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
    runs.push({actors,...metadata,summary,pairs});
    console.error(plan.backend, actors, 'actors', summary.totalMs);
  }
  const report = {chrome:browser.version(), plan, runs};
  console.log(JSON.stringify({...report,runs:runs.map(({pairs,...run}) => run)}, null, 2));
  if (values.out) writeFileSync(values.out, JSON.stringify(report, null, 2)+'\n');
} finally {
  await browser.close();
}
