import assert from 'node:assert/strict';
import {createHash} from 'node:crypto';
import {readFileSync, writeFileSync} from 'node:fs';
import {createRequire} from 'node:module';
import {parseArgs} from 'node:util';

const {chromium} = createRequire(new URL('../../../examples/web-graphics/package.json', import.meta.url))('playwright');
const demo = new URL('../../../dist/web-graphics/direct/wildlife.html', import.meta.url);
const {values:{smoke,out}} = parseArgs({options:{smoke:{type:'boolean'},out:{type:'string'}}});
const plan = {warm:smoke ? 10 : 60, intervals:smoke ? 30 : 300, pairs:smoke ? 1 : 4};
const viewport = {width:1200,height:780};

async function trial(browser, backend, profile) {
  const page = await browser.newPage({viewport,deviceScaleFactor:1,reducedMotion:'no-preference'});
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  page.on('console', m => { if (m.type() === 'error') errors.push(m.text()); });
  try {
    await page.addInitScript(() => {
      // Keep differing profile explanations out of the canvas sizing calculation.
      addEventListener('DOMContentLoaded', () => {
        document.querySelector('main').style.gridTemplateRows = '100svh auto';
      });
      if (navigator.gpu) {
        const request = navigator.gpu.requestAdapter.bind(navigator.gpu);
        navigator.gpu.requestAdapter = async (...args) => {
          const adapter = await request(...args);
          if (adapter) {
            const {vendor,architecture,description,isFallbackAdapter} = adapter.info;
            window.adapterInfo = {vendor,architecture,description,isFallbackAdapter};
          }
          return adapter;
        };
      }
    });
    const url = new URL(demo);
    url.searchParams.set('renderer',backend);
    if (profile === 'PAL1') url.searchParams.set('profile',profile);
    await page.goto(url.href);
    await page.waitForSelector('html[data-state="playing"] canvas');
    const result = await page.evaluate(({warm,intervals,viewport}) => {
      const root = document.documentElement, data = root.dataset;
      const canvas = document.querySelector('#stage canvas');
      let device = window.adapterInfo;
      if (data.backend === 'webgl2') {
        const gl = canvas.getContext('webgl2');
        const ext = gl.getExtension('WEBGL_debug_renderer_info');
        device = {renderer:gl.getParameter(ext.UNMASKED_RENDERER_WEBGL)};
      }
      const raf = [], submitted = [];
      return new Promise((resolve,reject) => {
        const fail = () => reject(Error('Interrupted trial '+JSON.stringify(data)));
        setTimeout(fail,30000);
        document.addEventListener('visibilitychange',fail);
        let previous, walking = false;
        const observer = new MutationObserver(() => {
          if (+data.frames !== ++previous) return fail();
          submitted.push(performance.now());
        });
        function tick(now) {
          if (document.hidden || data.state !== 'playing' || data.recoveries || !canvas.isConnected ||
              canvas.width !== viewport.width || canvas.height !== viewport.height ||
              canvas.clientWidth !== canvas.width || canvas.clientHeight !== canvas.height ||
              devicePixelRatio !== 1 || scrollY !== 0) return fail();
          if (warm-- > 0) return requestAnimationFrame(tick);
          if (!raf.length) {
            previous = +data.frames;
            observer.observe(root,{attributeFilter:['data-frames']});
          }
          walking ||= data.motion === 'walking';
          raf.push([now,performance.now(),+data.frames]);
          if (raf.length <= intervals) return requestAnimationFrame(tick);
          observer.disconnect();
          resolve({device,walking,backend:data.backend,profile:data.profile,raf,submitted});
        }
        requestAnimationFrame(tick);
      });
    },{...plan,viewport});
    assert.deepEqual(errors,[]);
    assert.equal(result.backend,backend);
    assert.equal(result.profile,profile);
    assert(result.walking && result.submitted.length >= 2);
    assert.equal(result.raf.at(-1)[2]-result.raf[0][2],result.submitted.length);
    if (backend === 'webgpu') assert.equal(result.device.isFallbackAdapter,false);
    else assert(result.device.renderer && !/swiftshader|llvmpipe|software|softpipe|warp/i.test(result.device.renderer));
    return result;
  } finally {
    await page.close();
  }
}

function stats(times) {
  const gaps = times.slice(1).map((t,i) => t-times[i]).sort((a,b) => a-b);
  const rank = p => gaps[Math.ceil(gaps.length*p)-1];
  return {p50:rank(.5),p95:rank(.95),max:rank(1)};
}

const browser = await chromium.launch({channel:'chrome',chromiumSandbox:true});
try {
  const runs = [], devices = {};
  const report = {chrome:browser.version(),pageSHA256:createHash('sha256').update(readFileSync(demo)).digest('hex'),
    viewport,plan,devices,runs};
  for (let pair=1;pair<=plan.pairs;pair++) {
    for (const backend of ['webgpu','webgl2']) {
      for (const profile of pair%2 ? ['CPU','PAL1'] : ['PAL1','CPU']) {
        const {device,raf,submitted} = await trial(browser,backend,profile);
        devices[backend] ??= device;
        assert.deepEqual(device,devices[backend]);
        const seconds = (raf.at(-1)[1]-raf[0][1])/1000;
        // Equal totals can hide a skipped callback followed by a catch-up.
        const increments = raf.slice(1).map((row,i) => row[2]-raf[i][2]);
        const summary = {pair,backend,profile,rafHz:plan.intervals/seconds,submittedHz:submitted.length/seconds,
          emptyIntervals:increments.filter(n => n === 0).length,
          multipleIntervals:increments.filter(n => n > 1).length,
          count:submitted.length,rafMs:stats(raf.map(row => row[0])),submittedMs:stats(submitted)};
        console.log(JSON.stringify(summary,(_,v) => typeof v === 'number' ? +v.toFixed(2) : v));
        runs.push({...summary,raf,submitted});
      }
    }
  }
  console.log(report.chrome,report.pageSHA256,devices);
  if (out) writeFileSync(out,JSON.stringify(report)+'\n');
} finally {
  await browser.close();
}
