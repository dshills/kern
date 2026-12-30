// Run against the standalone test pages, with no server or network.
import {openBrowser} from '../../../examples/web-graphics/test/launch.mjs';
import assert from 'node:assert/strict';
import {mkdirSync} from 'node:fs';
import {fileURLToPath} from 'node:url';

const browser=await openBrowser({useWebKit:!!process.env.WEBKIT});
console.log(browser.browserType().name(),browser.version());
const dir=fileURLToPath(new URL('../../../dist/web-graphics/orbital/',import.meta.url));
mkdirSync(dir+'captures',{recursive:true});
async function check(mode,target){
  const page=await browser.newPage({viewport:{width:1440,height:900}});
  const errors=[];
  page.on('pageerror',e=>errors.push(e.message));
  page.on('console',m=>{if(m.type()==='error')errors.push(m.text().slice(0,400))});
  page.on('request',req=>{if(/^https?:/.test(req.url()))errors.push(req.url())});
  const wait=fn=>page.waitForFunction(fn,null,{timeout:15000});
  const snapshot=()=>page.evaluate(()=>orb.host.stats.summary);
  const shot=async name=>{
    if(mode==='auto' && target==='wasm32' && !process.env.FIREFOX && !process.env.WEBKIT){
      await page.waitForTimeout(180);
      await page.screenshot({path:dir+'captures/'+name+'.jpg',quality:94});
    }
  };
  try{
    await page.goto('file://'+dir+'index'+(target==='wasm32'?'':'64')+'-test.html?renderer='+mode);
    await wait(()=>document.documentElement.dataset.ready||!document.querySelector('#failure').hidden);
    assert.equal(await page.textContent('#failure'),'');
    const backend=await page.evaluate(()=>orb.host.stats.backend);
    assert.ok(['webgpu','webgl2'].includes(backend));
    if(mode!=='auto')assert.equal(backend,mode);
    assert.equal(await page.textContent('#backend'),backend+' · '+target);
    await shot('chase');
    await page.click('#toggle');
    const btn=page.locator('[data-jet="1"]');
    await btn.hover();await page.mouse.down();
    await wait(()=>orb.host.stats.summary.ax>.4);
    await page.mouse.up();
    await wait(()=>orb.host.stats.summary.ax===0);
    await page.click('#toggle');
    await page.keyboard.press('b');
    await wait(()=>orb.host.stats.summary.pilot===2);
    await page.keyboard.press('Space');
    await wait(()=>orb.host.stats.summary.pause);
    const frozen=await snapshot();
    await page.keyboard.press('2');
    await wait(()=>orb.host.stats.summary.camera===1);
    assert.equal((await snapshot()).ticks,frozen.ticks);
    await page.selectOption('#mission',{index:3});
    await wait(()=>orb.host.stats.summary.mission===3);
    await shot('ellipse');
    await page.click('#play');
    await wait(()=>orb.host.stats.summary.ticks>3600);
    await page.keyboard.down('e');
    await wait(()=>orb.host.stats.summary.ay>.4);
    await page.keyboard.up('e');
    assert.equal((await snapshot()).speed,1);
    await page.selectOption('#mission',{index:0});
    await wait(()=>orb.host.stats.summary.mission===0);
    await page.click('#pilot');
    await wait(()=>orb.host.stats.summary.pilot===1 && orb.host.stats.summary.ticks>25);
    if(mode==='auto'){
      await page.click('#speed');
      await wait(()=>orb.host.stats.summary.z<9);
      await page.keyboard.press('2');
      await shot('scope');
      await page.keyboard.press('1');
      await wait(()=>orb.host.stats.summary.z<1);
      await shot('contact');
      await wait(()=>orb.host.stats.summary.status===1);
      assert.ok((await page.textContent('#notice')).includes('Soft capture'));
      await page.click('#notice button');
      await wait(()=>orb.host.stats.summary.ticks===0);
      await page.setViewportSize({width:390,height:844});
      await shot('portrait');
      assert.ok(await page.evaluate(()=>[...document.querySelectorAll('footer button')].every(b=>b.getBoundingClientRect().right<=innerWidth)));
    }
    assert.deepEqual(errors,[]);
    console.log(target,mode,backend,'passed');
  }catch(e){
    console.error(target,mode,errors,await page.textContent('#failure'),await page.textContent('#state'));
    throw e;
  }finally{await page.close()}
}
try{
  if(process.argv.length>2){
    for(const mode of process.argv.slice(2)) await check(mode,'wasm32');
  } else {
    for(const mode of ['auto','webgl2','webgpu']) await check(mode,'wasm32');
    await check('auto','wasm64');
  }
}finally{await browser.close()}
