// Opens the built page from disk, offline, in desktop Chrome. Run build.mjs
// first. Every check looks at the published file: its controls, its text and
// the colors in its picture. Captures go beside the page.
import assert from 'node:assert/strict';
import {mkdirSync, readFileSync} from 'node:fs';
import {join, resolve} from 'node:path';
import {pathToFileURL} from 'node:url';
import {openScene} from '../../scene-session.mjs';
import {withBrowser} from '../../test/launch.mjs';
import {project} from '../frame.mjs';
import {cameraFor, eyeFor} from './view.mjs';

const dest = resolve(import.meta.dirname,'../../../../dist/web-graphics/direct');
const captures = join(dest,'captures');
mkdirSync(captures,{recursive:true});
const wide = {width:1440,height:900};
const names = {webgpu:'WebGPU',webgl2:'WebGL 2'};
// The contours and sheet of each style, in the order Kern cycles through them.
// Contours come from technical/styles.kern, encoded as sRGB.
const srgb = c => c.map(x => Math.round(255*(x <= .0031308 ? 12.92*x : 1.055*x**(1/2.4)-.055)));
const styles = [
  {name:'Engraving',contour:srgb([.93,.94,.88]),sheet:[33,43,59]},
  {name:'Hidden lines',contour:srgb([.90,.96,1]),sheet:[9,38,69]},
  {name:'Ink',contour:srgb([.74,.065,.018]),sheet:[209,200,179]},
  {name:'Contours',contour:srgb([.31,.86,.64]),sheet:[10,18,17]},
];
const axis = srgb([.95,.42,.10]); // of engraving

async function open(browser, mode, {setup, ...options} = {}) {
  const page = await browser.newPage({viewport:wide,offline:true,...options});
  page.setDefaultTimeout(8000);
  const errors = [], requests = [];
  page.on('pageerror',e => errors.push(e.message));
  page.on('console',m => { if (['error','warning'].includes(m.type())) errors.push(m.text()); });
  page.on('request',r => { if (!/^(file|data):/.test(r.url())) requests.push(r.url()); });
  if (setup) await page.addInitScript(setup);
  await page.goto(pathToFileURL(join(dest,'flange-assembly.html')).href+(mode ? '?renderer='+mode : ''));
  await page.waitForFunction(() => document.querySelector('#status').textContent !== 'Starting…');
  return {page,errors,requests};
}
const settle = page => page.evaluate(() => new Promise(done => {
  let n = 4;
  requestAnimationFrame(function next() { --n ? requestAnimationFrame(next) : done(); });
}));

// Counts pixels near each color, finds the box of everything that is not the
// sheet and reads a corner.
async function look(page, colors, name) {
  await settle(page);
  const png = await page.locator('canvas').screenshot(name ? {path:join(captures,name+'.png')} : {});
  const seen = await page.evaluate(async ({data,colors}) => {
    const image = new Image();
    image.src = 'data:image/png;base64,'+data;
    await image.decode();
    const {width,height} = image, ctx = new OffscreenCanvas(width,height).getContext('2d');
    ctx.drawImage(image,0,0);
    const p = ctx.getImageData(0,0,width,height).data, corner = [...p.slice(0,3)];
    const near = (i,c,d) => Math.abs(p[i]-c[0]) <= d && Math.abs(p[i+1]-c[1]) <= d && Math.abs(p[i+2]-c[2]) <= d;
    const counts = colors.map(() => 0), box = [width,height,0,0];
    for (let i = 0, n = 0; i < p.length; i += 4, n++) {
      colors.forEach((c,k) => { if (near(i,c,5)) counts[k]++; });
      if (near(i,corner,8)) continue;
      const x = n%width, y = Math.floor(n/width);
      box[0] = Math.min(box[0],x); box[1] = Math.min(box[1],y);
      box[2] = Math.max(box[2],x); box[3] = Math.max(box[3],y);
    }
    return {width,height,corner,counts,box};
  },{data:png.toString('base64'),colors});
  return {...seen,png};
}
const contours = styles.map(s => s.contour);
function drawnAs(seen, i, where) {
  const text = where+' '+JSON.stringify({...seen,png:undefined});
  styles[i].sheet.forEach((x,k) => assert.ok(Math.abs(x-seen.corner[k]) <= 1,'sheet '+text));
  assert.ok(seen.counts[i] > 300,'contours '+text);
}
function whole({box:[a,b,c,d],width,height}, where) {
  assert.ok(a > 0 && b > 0 && c < width-1 && d < height-1,where+' cuts the assembly at '+[a,b,c,d]+' of '+[width,height]);
}
async function backend(page, expected) {
  assert.equal(await page.locator('#status').textContent(),names[expected]);
  // A canvas gives only the kind of context it already has.
  assert.ok(await page.locator('canvas').evaluate((c,kind) => !!c.getContext(kind),expected));
}

// Paused by reduced motion, so each pick takes effect at once.
async function controls(browser, mode, expected) {
  const {page,errors,requests} = await open(browser,mode,{reducedMotion:'reduce'});
  await backend(page,expected);
  assert.equal(await page.locator('nav [aria-current]').textContent(),{webgpu:'WebGPU',webgl2:'WebGL 2'}[mode] ?? 'Auto');
  const label = mode || 'default', first = await look(page,contours,label+'-engraving');
  drawnAs(first,0,label);
  whole(first,label);
  assert.ok((await look(page,contours)).png.equals(first.png),'a paused picture stays still');

  const cut = page.getByRole('checkbox',{name:'Cutaway'});
  const angle = page.getByRole('slider',{name:'Cut angle'});
  assert.ok(await angle.isDisabled());
  await cut.focus();
  await page.keyboard.press('Space');
  assert.ok(await angle.isEnabled());
  assert.equal(await angle.getAttribute('aria-valuetext'),'135 degrees');
  await angle.press('Home');
  await angle.press('ArrowRight');
  assert.equal(await angle.getAttribute('aria-valuetext'),'1 degree');
  await angle.press('End');
  await settle(page);
  assert.equal(await angle.getAttribute('aria-valuetext'),'359 degrees');
  assert.match(await page.getByRole('img').getAttribute('aria-label'),/cutaway at 359°/);
  assert.equal(await page.locator('#play').textContent(),'Play');
  await cut.uncheck();
  assert.ok(await angle.isDisabled());
  assert.ok((await look(page,contours)).png.equals(first.png),'turning off the cut restores the assembly');

  // Keyboard only. The arrow keys move through the styles in Kern's order.
  await page.locator('input[value=engraving]').focus();
  const pictures = [first];
  for (const i of [1,2,3]) {
    await page.keyboard.press('ArrowRight');
    assert.ok(await page.getByRole('radio',{name:styles[i].name}).isChecked());
    pictures.push(await look(page,contours,label+'-'+styles[i].name.toLowerCase().replace(' ','-')));
    drawnAs(pictures[i],i,label);
  }
  // Backward takes three picks in one frame, and a click two.
  await page.keyboard.press('ArrowLeft');
  drawnAs(await look(page,contours),2,label+' backward');
  await page.getByRole('radio',{name:'Engraving'}).click();
  const again = await look(page,contours);
  assert.ok(again.png.equals(first.png),'the first style comes back exactly');

  const before = (await look(page,[axis])).counts[0];
  await page.getByRole('button',{name:'Take apart'}).focus();
  await page.keyboard.press('Enter');
  assert.equal(await page.locator('#explode').textContent(),'Put together');
  const apart = await look(page,[axis],label+'-apart');
  whole(apart,label+' apart');
  assert.ok(apart.counts[0] > before+150,'bolts get center lines: '+before+' to '+apart.counts[0]);
  assert.match(await page.getByRole('img').getAttribute('aria-label'),/taken apart, drawn as engraving/);
  await page.getByRole('button',{name:'Put together'}).click();
  assert.ok((await look(page,contours)).png.equals(first.png),'the assembly goes back together');

  // Offsets from the center of the paused 900px-high drawing.
  const canvas = page.locator('canvas');
  const bounds = await canvas.boundingBox();
  const tap = (dx,dy) => canvas.click({position:{x:bounds.width/2+dx,y:bounds.height/2+dy}});
  await tap(40,-270); // flange
  drawnAs(await look(page,contours),1,label+' flange');
  await tap(100,-230); // bolt through hidden lines
  assert.equal(await page.locator('#explode').textContent(),'Put together');
  await page.locator('#explode').click();
  await settle(page);
  await tap(-100,-80); // washer
  assert.equal(await page.locator('#explode').textContent(),'Put together');
  await page.locator('#explode').click();
  await page.getByRole('radio',{name:'Engraving'}).click();
  assert.ok((await look(page,contours)).png.equals(first.png),'pointer and controls agree');

  // Dragging over a selectable part must change only the camera.
  await page.mouse.move(bounds.x+bounds.width/2+40,bounds.y+bounds.height/2-270);
  await page.mouse.down();
  await page.mouse.move(bounds.x+bounds.width/2+135,bounds.y+bounds.height/2-190,{steps:4});
  await page.mouse.up();
  const rotated = await look(page,contours);
  drawnAs(rotated,0,label+' rotated');
  assert.ok(!rotated.png.equals(first.png),'orbit changes the view');
  await page.mouse.wheel(0,-120);
  assert.ok(!(await look(page,contours)).png.equals(rotated.png),'wheel zooms');
  await page.locator('#reset').click();
  assert.ok((await look(page,contours)).png.equals(first.png),'reset restores the scene camera');
  await page.locator('#pbr').check();
  const shaded = await look(page,contours,label+'-pbr');
  assert.ok(!shaded.png.equals(first.png),'PBR changes shading');
  await page.locator('#shadow').check();
  const shadowed = await look(page,contours,label+'-shadow');
  assert.ok(!shadowed.png.equals(shaded.png),'solid parts cast shadows');
  assert.ok(shadowed.counts[0] > shaded.counts[0]*.9,'contours stay visible');
  await page.locator('#shadow').uncheck();
  await page.locator('#pbr').uncheck();
  assert.ok((await look(page,contours)).png.equals(first.png),'diffuse restored');

  // Resize while paused. Tall pictures must still show all of the parts.
  await page.getByRole('button',{name:'Take apart'}).click();
  for (const [width,height] of [[1024,768],[844,390],[768,1024],[390,844],[320,568]]) {
    await page.setViewportSize({width,height});
    const where = label+' '+width+'x'+height;
    whole(await look(page,contours,label+'-'+width+'x'+height),where);
    const size = await page.evaluate(() => {
      const c = document.querySelector('canvas'), root = document.documentElement;
      return {buffer:[c.width,c.height],box:[c.clientWidth,c.clientHeight],over:root.scrollWidth-root.clientWidth};
    });
    assert.deepEqual(size.buffer,size.box,where);
    assert.ok(size.over <= 0,where+' scrolls sideways');
    if (height > width) assert.ok(size.box[0] === width,where+' gives the drawing the full width');
    await page.screenshot({path:join(captures,label+'-page-'+width+'x'+height+'.png'),fullPage:true});
  }
  await page.setViewportSize(wide);
  await page.getByRole('button',{name:'Put together'}).click();
  assert.ok((await look(page,contours)).png.equals(first.png),'the first size comes back exactly');
  assert.deepEqual(errors,[]);
  assert.deepEqual(requests,[]);
  await page.close();
  return first;
}

// In motion: time passes, pausing holds the picture, and a change blends from
// the style on show without passing through the ones between.
async function motion(browser, mode, expected) {
  const {page,errors} = await open(browser,mode,{deviceScaleFactor:2});
  await backend(page,expected);
  const first = await look(page,contours);
  assert.ok(!(await look(page,contours)).png.equals(first.png),'it moves');
  await page.evaluate(() => {
    window.sheets = [];
    new MutationObserver(() => sheets.push(document.documentElement.style.getPropertyValue('--sheet')))
      .observe(document.documentElement,{attributes:true,attributeFilter:['style']});
  });
  await page.getByRole('radio',{name:'Ink'}).click();
  await page.waitForFunction(() => sheets.at(-1) === 'rgb(209 200 179)');
  const reds = (await page.evaluate(() => sheets)).map(s => +/\d+/.exec(s)[0]);
  assert.ok(reds.length > 5 && reds.every((x,i) => !i || x >= reds[i-1]),'one blend: '+reds);
  await page.getByRole('button',{name:'Take apart'}).click();
  await page.waitForTimeout(700);
  await page.getByRole('button',{name:'Pause'}).click();
  const held = await look(page,contours,(mode || 'default')+'-halfway');
  drawnAs(held,2,mode+' in motion');
  await page.waitForTimeout(300);
  assert.ok((await look(page,contours)).png.equals(held.png),'pausing holds the picture');
  await page.getByRole('button',{name:'Play'}).click();
  await page.waitForTimeout(3000);
  const later = await look(page,contours);
  assert.ok(!later.png.equals(held.png),'it goes on');
  whole(later,mode+' in motion');
  assert.equal(await page.evaluate(() => document.querySelector('canvas').width/document.querySelector('canvas').clientWidth),2);
  assert.deepEqual(errors,[]);
  await page.close();
}

// Median frame interval. Runs alone, for the report only.
async function pace(browser, mode) {
  const {page} = await open(browser,mode);
  const ms = await page.evaluate(() => new Promise(done => {
    const at = [];
    requestAnimationFrame(function next(now) {
      at.push(now);
      if (at.length < 121) return requestAnimationFrame(next);
      done(at.slice(1).map((x,i) => x-at[i]).sort((a,b) => a-b)[60]);
    });
  }));
  await page.close();
  return ms;
}

const keepDevice = () => {
  const make = GPUAdapter.prototype.requestDevice;
  GPUAdapter.prototype.requestDevice = async function(...args) { return window.device = await make.apply(this,args); };
};
async function loss(browser, mode) {
  const {page,errors} = await open(browser,mode,{reducedMotion:'reduce',setup:mode === 'webgpu' ? keepDevice : undefined});
  await page.getByRole('radio',{name:'Ink'}).click();
  const before = await look(page,contours);
  await page.evaluate(async mode => {
    window.old = document.querySelector('canvas');
    if (mode === 'webgl2') return old.getContext('webgl2').getExtension('WEBGL_lose_context').loseContext();
    const {lost} = device;
    device.destroy();
    await lost;
    dispatchEvent(new Event('resize')); // Anything that asks for a frame.
  },mode);
  await page.waitForFunction(() => document.querySelector('canvas') && document.querySelector('canvas') !== old);
  const after = await look(page,contours);
  assert.ok(after.png.equals(before.png),mode+' comes back the same after a loss');
  await backend(page,mode);
  await page.getByRole('radio',{name:'Contours'}).click();
  drawnAs(await look(page,contours),3,mode+' after a loss');
  assert.deepEqual(errors,[]);
  await page.close();
}

// Follows the parts through the whole sway and while they come apart, without
// a browser, and checks that the camera keeps every vertex in the picture.
function reach(aspect) {
  const session = openScene(readFileSync(join(dest,'flange-assembly.wasm')),{controlExport:'flange_cutaway'}), {registry} = session;
  const width = Math.round(800*aspect), height = 800;
  let opened = 0, most = 0;
  const step = (delta,pick) => session.step({width,height,delta,pick,target:registry.camera?.target,
    eye:registry.camera && eyeFor(registry.camera,aspect,opened)}).commit();
  const measure = () => {
    const m = project(cameraFor(registry.camera,aspect,opened),aspect,'webgl2');
    for (const {matrices:a,geometry,id} of registry.objects.values()) {
      if (!a || id < 30 || id > 35) continue;
      const {vertices,stride} = registry.objects.get(geometry);
      for (let i = 0; i < a.length; i += 16) for (let v = 0; v < vertices.length; v += 3*stride) {
        const p = [0,1,2].map(r => a[i+r]*vertices[v]+a[i+4+r]*vertices[v+1]+a[i+8+r]*vertices[v+2]+a[i+12+r]);
        const [x,y,,w] = [0,1,2,3].map(r => m[r]*p[0]+m[4+r]*p[1]+m[8+r]*p[2]+m[12+r]);
        most = Math.max(most,Math.abs(x/w),Math.abs(y/w));
      }
    }
  };
  step(0);
  const sway = () => { for (let i = 0; i < 260; i++) { step(.1); if (i%10 === 0) measure(); } };
  sway();
  // Start to take it apart at four places in the sway.
  for (let turn = 0; turn < 4; turn++) {
    step(1e-6,{id:34,instance:0});
    for (let i = 1; i <= 32; i++) { opened = i/32; step(.1); if (i%2 === 0) measure(); }
    if (turn === 3) break;
    step(1e-6,{id:34,instance:0});
    for (let i = 31; i >= 0; i--) { opened = i/32; step(.1); }
  }
  sway();
  session.dispose();
  return most;
}

const noGPU = () => Object.defineProperty(Navigator.prototype,'gpu',{get:() => undefined});
async function unavailable(browser) {
  let {page,errors} = await open(browser,'auto',{setup:noGPU,reducedMotion:'reduce'});
  await backend(page,'webgl2');
  assert.match(await page.locator('#reason').textContent(),/fallback.*WebGPU is unavailable/);
  drawnAs(await look(page,contours),0,'fallback');
  assert.deepEqual(errors,[]);
  await page.close();
  for (const [mode,text] of [['webgpu',/WebGPU is unavailable/],['vulkan',/Unknown renderer vulkan/]]) {
    ({page} = await open(browser,mode,{setup:noGPU}));
    assert.match(await page.getByRole('alert').textContent(),text);
    assert.ok(await page.locator('#play').isDisabled());
    await page.getByRole('link',{name:'Auto'}).click();
    await page.waitForFunction(() => document.querySelector('#status').textContent === 'WebGL 2');
    await page.close();
  }
}

for (const aspect of [.5,1,1.08,1.17,1.22]) {
  const most = reach(aspect);
  assert.ok(most < .98,'the parts reach '+most+' of a picture of aspect '+aspect);
  console.log('ok   aspect '+aspect+': the parts reach '+most.toFixed(2)+' of the way to the edge');
}

await withBrowser(async browser => {
  const probe = await open(browser,'auto');
  const gpu = await probe.page.evaluate(async () => !!await navigator.gpu?.requestAdapter());
  await probe.page.close();
  console.log('Chrome '+browser.version()+', WebGPU adapter: '+(gpu ? 'yes' : 'no, so its checks are skipped'));
  const runs = [['',gpu ? 'webgpu' : 'webgl2'],['auto',gpu ? 'webgpu' : 'webgl2'],...gpu ? [['webgpu','webgpu']] : [],['webgl2','webgl2']];
  // Independent pages, side by side. Report every failure.
  const first = {}, checks = [];
  const check = (name,work) => checks.push(work().then(() => console.log('ok   '+name),error => {
    console.error('FAIL '+name+'\n',error);
    process.exitCode = 1;
  }));
  for (const [mode,expected] of runs) {
    const name = (mode || 'no query')+', drawn by '+names[expected]+': ';
    check(name+'controls and resizing',async () => { first[mode] = await controls(browser,mode,expected); });
    check(name+'motion',() => motion(browser,mode,expected));
  }
  if (gpu) check('WebGPU device loss',() => loss(browser,'webgpu'));
  check('WebGL 2 context loss',() => loss(browser,'webgl2'));
  check('fallback and errors',() => unavailable(browser));
  await Promise.all(checks);
  // Antialiasing may differ. The box of the picture may not.
  if (first.webgpu && first.webgl2) first.webgpu.box.forEach((x,i) =>
    assert.ok(Math.abs(x-first.webgl2.box[i]) <= 2,'both backends draw the same outline'));
  for (const mode of gpu ? ['webgpu','webgl2'] : ['webgl2']) {
    console.log(names[mode]+': '+(await pace(browser,mode)).toFixed(1)+' ms a frame');
  }
});
