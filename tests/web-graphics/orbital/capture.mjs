// Step the browser clock, never the simulator. Capture the standalone
// release with its ordinary keyboard controls and no network access.
import {withBrowser} from '../../../examples/web-graphics/test/launch.mjs';
import {fileURLToPath} from 'node:url';
import {mkdirSync,mkdtempSync,rmSync} from 'node:fs';
import {execFileSync} from 'node:child_process';
import {join} from 'node:path';
import {tmpdir} from 'node:os';

const base=new URL('../../../dist/web-graphics/orbital/',import.meta.url);
const dir=fileURLToPath(new URL('capture/',base));
mkdirSync(dir,{recursive:true});
await withBrowser(async browser=>{
  const page=await browser.newPage({viewport:{width:1440,height:900},offline:true});
  const snap=name=>page.screenshot({path:dir+name+'.jpg',quality:94});
  const stills=mkdtempSync(join(tmpdir(),'kern-orbital-'));
  const press=key=>page.keyboard.press(key);
  let frame=0;
  async function advance(count){
    for(let i=0;i<count;i++){
      await page.clock.fastForward(40);
      const file=String(frame++).padStart(4,'0')+'.jpg';
      await page.screenshot({path:join(stills,file),quality:94});
    }
  }
  try{
    const time=new Date('2026-01-01T00:00:00Z');
    await page.clock.install({time});
    await page.goto(new URL('index.html',base).href);
    await page.waitForFunction(()=>document.documentElement.dataset.ready);
    await page.clock.pauseAt(new Date(time.getTime()+60000));
    await snap('orbital');
    await advance(32);
    await press('g');
    await advance(104);
    await press('t');
    await advance(28);
    await press('3');
    await advance(38);
    await press('2');
    await advance(26);
    await press('t');
    await advance(12);
    await snap('orbital-scope');
    await advance(66);
    await press('1');
    await advance(70);
    await snap('orbital-contact');
    await advance(98);
    if(!await page.isVisible('#notice')||!(await page.textContent('#notice')).includes('Soft capture')) throw Error('Docking failed');
    console.log(frame,'frames at 25 fps',await page.textContent('#backend'),await page.textContent('#notice p'));
    execFileSync('ffmpeg',['-v','error','-framerate','25','-i',join(stills,'%04d.jpg'),'-an',
      '-pix_fmt','yuv420p','-movflags','+faststart','-c:v','libx264','-threads','3',
      '-preset','fast','-crf','18','-y',fileURLToPath(new URL('orbital.mp4',base))]);
  } finally {
    rmSync(stills,{recursive:true,force:true});
    await page.close();
  }
});
