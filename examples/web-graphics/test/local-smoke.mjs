// Safari can run this local page without granting WebDriver remote control.
// Only the bundled test page and its own rendering results cross loopback.
import {createServer} from 'node:http';
import {execFileSync} from 'node:child_process';
import {readFileSync} from 'node:fs';
import {randomUUID} from 'node:crypto';
import assert from 'node:assert/strict';

const path = '/' + randomUUID();
const page = readFileSync(new URL('../../../dist/web-graphics/test.html',import.meta.url),'utf8');
async function check() {
  const mode = new URLSearchParams(location.search).get('renderer');
  const status = document.querySelector('#status');
  const info = {mode, userAgent:navigator.userAgent};
  try {
    const deadline = performance.now()+15000;
    while (!window.preview) {
      const failure = document.querySelector('#error').textContent;
      if (failure || performance.now()>deadline) throw Error(failure || 'Initialization timed out');
      await new Promise(resolve=>setTimeout(resolve,50));
    }
    info.backend = preview.backend;
    const canvas = document.querySelector('canvas');
    const c = document.createElement('canvas');
    c.width = c.height = 256;
    const ctx = c.getContext('2d');
    for (const q of [3,5,7]) {
      document.querySelector('[data-q="'+q+'"]').click();
      await new Promise(resolve=>requestAnimationFrame(()=>resolve()));
      preview.draw();
      ctx.drawImage(canvas,0,0,256,256);
      const pixels = ctx.getImageData(0,0,256,256).data;
      let visible=0, hit=false;
      for (let i=0;i<pixels.length;i+=4) {
        if (pixels[i+3] < 128 || pixels[i+1] < 60) continue;
        visible++;
        if (!hit && visible>50) hit=preview.pick((i/4%256)/128-1,1-Math.floor(i/1024)/128);
      }
      if (visible<500 || !hit || preview.pick(-.99,-.99)) throw Error('Pixel or pick failure, visible='+visible);
      info[q]=visible;
    }
    info.before=preview.stats();
    preview.orbit();
    info.after=preview.stats();
  } catch(e) { info.error=e.message; }
  const res=await fetch(location.pathname,{method:'POST',body:JSON.stringify(info)});
  const next=await res.text();
  if (next) location.replace(next);
  else status.textContent=info.error || 'Smoke test complete · You can close this tab';
}

const modes=['webgpu','webgl2'];
const results=[];
const server=createServer(async(req,res)=>{
  if (req.url.split('?')[0]!==path) return res.writeHead(404).end();
  if (req.method==='GET') {
    res.writeHead(200,{'Content-Type':'text/html','Cache-Control':'no-store'});
    return res.end(page+'<script>('+check.toString()+')()</script>');
  }
  let body='';
  for await (const chunk of req) {
    body+=chunk;
    if (body.length>16384) return res.writeHead(413).end();
  }
  results.push(JSON.parse(body));
  console.log(results.at(-1));
  const mode=modes[results.length];
  res.end(mode?'?renderer='+mode:'');
  if (!mode) server.close();
});
server.listen(0,'127.0.0.1',()=>{
  const url='http://127.0.0.1:'+server.address().port+path+'?renderer='+modes[0];
  execFileSync('open',['-a','Safari',url]);
});
const timer=setTimeout(()=>{server.closeAllConnections();server.close();},60000);
await new Promise(resolve=>server.once('close',resolve));
clearTimeout(timer);
assert.equal(results.length,modes.length);
for (const [i,r] of results.entries()) {
  assert.equal(r.error,undefined);
  assert.equal(r.backend,modes[i]);
  assert.equal(r.before.meshCalls,3);
  assert.deepEqual(r.after,{...r.before,frames:r.before.frames+120});
}
