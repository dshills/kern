// Exercise production pages on localhost, HTTPS and file URLs. The ephemeral
// certificate is only trusted inside this isolated local browser context.
import assert from 'node:assert/strict';
import {execFileSync,spawn} from 'node:child_process';
import {once} from 'node:events';
import {cpSync,mkdtempSync,readFileSync,rmSync} from 'node:fs';
import {createServer} from 'node:https';
import {tmpdir} from 'node:os';
import {join,resolve} from 'node:path';
import {createInterface} from 'node:readline';
import {pathToFileURL} from 'node:url';
import {chromium} from 'playwright';

const dir = mkdtempSync(join(tmpdir(),'kern-pages-'));
const dest = resolve(import.meta.dirname,'../../../dist/web-graphics');
const browser = await chromium.launch({channel:process.env.CHROME_CHANNEL || 'chrome'});
let server,dev;
try {
  const project = join(dir,'starter');
  cpSync(resolve(import.meta.dirname,'../box'),project,{recursive:true});
  const command = resolve(import.meta.dirname,'../build-scenes.mjs');
  const options = ['--project',project,'--out',dir];
  dev = spawn(process.execPath,[command,...options,'--serve'],{stdio:['ignore','pipe','inherit']});
  let url;
  for await (const line of createInterface({input:dev.stdout})) {
    if (line.startsWith('http://')) { url=line; break; }
  }
  assert.ok(url);
  assert.deepEqual(readFileSync(join(dir,'scene.wasm')),readFileSync(join(dest,'box.wasm')));
  assert.equal((await fetch(url+'main.kern')).status,404);
  assert.throws(()=>execFileSync(process.execPath,[command,...options,'--module',join(dest,'sculpture.wasm')],
    {stdio:'pipe'}),/asset/i);
  execFileSync('openssl',['req','-x509','-newkey','rsa:2048','-nodes','-days','1','-subj','/CN=localhost',
    '-keyout','key.pem','-out','cert.pem'],{cwd:dir,stdio:'pipe'});
  server = createServer({key:readFileSync(join(dir,'key.pem')),cert:readFileSync(join(dir,'cert.pem'))},(req,res)=>{
    if (req.url!=='/') return res.writeHead(404).end();
    res.writeHead(200,{'Content-Type':'text/html'}).end(readFileSync(join(dest,'sculpture.html')));
  });
  server.listen(0,'127.0.0.1');
  await once(server,'listening');
  for (const source of [url,'https://127.0.0.1:'+server.address().port+'/',pathToFileURL(join(dest,'box.html')).href]) {
    const page = await browser.newPage({ignoreHTTPSErrors:true});
    await page.route('**/*',route=>route.request().url()===source ? route.continue() : route.abort());
    await page.goto(source);
    await page.waitForFunction(()=>document.querySelector('#status').textContent.includes('wasm32') ||
      document.querySelector('#error').textContent);
    assert.equal(await page.locator('#error').textContent(),'');
    assert.equal(await page.evaluate(()=>typeof window.host),'undefined');
    const bounds = await page.locator('canvas').boundingBox();
    for (const y of [.5,.34,.27,.6,.74,.8]) {
      await page.mouse.click(bounds.x+bounds.width/2, bounds.y+bounds.height*y);
      if ((await page.locator('#selection').textContent()).startsWith('Node ')) break;
    }
    await page.waitForFunction(()=>document.querySelector('#selection').textContent.startsWith('Node '));
    console.log(source,await page.locator('#status').textContent());
    await page.close();
  }
} finally {
  dev?.kill();
  server?.close();
  await browser.close();
  rmSync(dir,{recursive:true,force:true});
}
