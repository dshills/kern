// Ambient openness in real Chrome, offline, on WebGPU and WebGL 2. Pictures are
// compared with the CPU reference, and with scenes that reach the same picture
// without the option: no sky in place of openness 0, no option in place of 1.
//
//   npm --prefix examples/web-graphics ci
//   node tests/web-graphics/direct-openness.browser.mjs
//
// CAPTURES names a directory for the pictures. CHROME_BIN chooses a browser.
// Without a WebGPU adapter only WebGL 2 runs, unless REQUIRE_WEBGPU is set.
import assert from 'node:assert/strict';
import {createRequire} from 'node:module';
import {mkdirSync, mkdtempSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {fileURLToPath, pathToFileURL} from 'node:url';
import {withBrowser} from '../../examples/web-graphics/test/launch.mjs';
import {picture, tonePicture, unit} from './direct-material-reference.mjs';
import {floats, frame, record, words} from './protocol-fixtures.mjs';

const base = new URL('../../examples/web-graphics/',import.meta.url), {CAPTURES} = process.env;
const WIDTH = 320, HEIGHT = 240;

// Runs in the page.
const entry = `
import {createRenderer} from './direct/renderer.mjs';
import {directFrame} from './direct/frame.mjs';
import {SceneRegistry} from './scene-protocol.mjs';
export const supported = async () => !!await navigator.gpu?.requestAdapter();
export async function open(mode, width, height) {
  const {canvas,renderer} = await createRenderer(mode,() => Object.assign(document.createElement('canvas'),{width,height}));
  return {
    backend:renderer.backend,
    dispose() { renderer.dispose(); },
    draw(bytes, options) {
      const registry = new SceneRegistry();
      registry.stage(Uint8Array.from(atob(bytes),c => c.charCodeAt(0))).commit();
      const frame = directFrame(registry,width,height,renderer.backend,options);
      renderer.draw(frame);
      // Read in the same task, while the canvas still holds the picture.
      const copy = new OffscreenCanvas(width,height).getContext('2d');
      copy.drawImage(canvas,0,0);
      const pixels = Array.from(copy.getImageData(0,0,width,height).data,x => String.fromCharCode(x)).join('');
      return {pixels:btoa(pixels),png:canvas.toDataURL(),
        frame:{...frame,shadow:undefined,sun:[...frame.sun],toSun:[...frame.toSun],draws:frame.draws.map(d => ({world:[...d.world],
          albedo:d.albedo,metalness:d.metalness,roughness:d.roughness,stride:d.geometry.stride,
          vertices:[...d.geometry.vertices],indices:[...d.geometry.indices],matrices:d.node.matrices && [...d.node.matrices]}))}};
    },
  };
}`;

// A ball with smooth normals, whose openness depends on the vertex. Without
// openness it has no texture coordinates.
function ball(id, openness, tangents = false, rows = 7, columns = 10) {
  const vertices = [], indices = [];
  for (let i = 0; i <= rows; i++) for (let j = 0; j <= columns; j++) {
    const a = Math.PI*i/rows, b = 2*Math.PI*j/columns, p = [Math.sin(a)*Math.cos(b),Math.cos(a),-Math.sin(a)*Math.sin(b)];
    vertices.push(...p,...p,...openness ? [openness(i/rows,j/columns),.37] : [],
      ...openness && tangents ? [-Math.sin(b),0,-Math.cos(b),1] : []);
    const k = i*(columns+1)+j;
    if (i < rows && j < columns) {
      if (i > 0) indices.push(k,k+columns+1,k+1);
      if (i < rows-1) indices.push(k+1,k+columns+1,k+columns+2);
    }
  }
  return record(openness ? tangents ? 14 : 13 : 2,id,words((rows+1)*(columns+1),indices.length),floats(...vertices),words(...indices));
}
const camera = {eye:[1.2,.9,7.5],target:[0,0,0],fov:.75};
const view = record(9,90,floats(...camera.eye,...camera.target,camera.fov,.1,100));
const sky = record(7,50,floats(.5,.7,1,1.6));
const suns = [record(8,51,floats(1,.92,.8,2.4,...unit([-.6,-.7,-.8]))),record(8,52,floats(.3,.5,1,1.6,...unit([1,-.1,.35])))];

// Balls of several materials in three vertex layouts that take turns, so a
// frame changes shaders between draws, and a batch of instances.
function scene(openness, {lights = [sky,...suns], bare = false, all = false} = {}) {
  const records = [ball(10,bare ? undefined : openness),ball(11,all ? openness : undefined),ball(12,bare ? undefined : openness,true)];
  for (let y = 0; y < 3; y++) for (let x = 0; x < 4; x++) {
    const id = 100+10*y+x;
    records.push(record(3,id+100,floats(.9,.5+.1*y,.3+.2*y,[.1,.35,.6,1][x],y/2)),record(4,id,words(0,10+(x+y)%3,id+100)),
      record(6,id,floats(1.35*(x-2),1.5*(1-y),.2*x,...unit([1,2,x]).map(v => v*Math.sin(.4+x)),Math.cos(.4+x),.62,.62,.62)));
  }
  records.push(record(5,40,words(0,12,210,3),floats(...[0,1,2].flatMap(i => [.5,0,0,0, 0,.5,0,0, 0,0,.5,0, 2.6,1.4*(i-1),.5*i,1]))));
  return frame(...records,...lights,view);
}
const gradient = (i, j) => .5+.5*Math.sin(5*i+4*Math.PI*j);
const wild = (i, j) => 3*gradient(i,j)-1; // from -1 to 2

const styles = ['diffuse','pbr'].flatMap(shading => ['none','neutral'].flatMap(toneMapping =>
  [undefined,{light:52,size:1024},{light:52,size:1024,softness:.1}].map(shadow => ({shading,toneMapping,shadow}))));
const named = ({shading,toneMapping,shadow}) => shading+(toneMapping === 'none' ? '' : ' toned')+(shadow ? shadow.softness ? ' soft shadow' : ' shadow' : '');

// Antialiasing blends the pixels along edges, so those do not count.
function inner(ids) {
  const out = [];
  for (let y = 1; y < HEIGHT-1; y++) for (let x = 1; x < WIDTH-1; x++) {
    const at = y*WIDTH+x;
    if ([-1,0,1].every(dy => [-1,0,1].every(dx => ids[at+dy*WIDTH+dx] === ids[at]))) out.push(at);
  }
  return out;
}
const everywhere = Array.from({length:WIDTH*HEIGHT},(_,at) => at);
function worst(a, b, places, step = 4) {
  let most = 0;
  for (const at of places) for (let i = 0; i < 3; i++) most = Math.max(most,Math.abs(a[4*at+i]-b[step*at+i]));
  return most;
}

async function check(browser) {
  const {build} = createRequire(new URL('package.json',base))('esbuild');
  const bundle = await build({stdin:{contents:entry,resolveDir:fileURLToPath(base)},
    bundle:true,write:false,metafile:true,target:'es2022',format:'iife',globalName:'fixture'});
  assert.ok(!Object.keys(bundle.metafile.inputs).some(path => path.includes('node_modules')));
  const dir = mkdtempSync(join(tmpdir(),'kern-direct-openness-')), page = await browser.newPage({offline:true}), errors = [];
  page.on('pageerror',e => errors.push(e.message));
  page.on('console',m => { if (['error','warning'].includes(m.type())) errors.push(m.text()); });
  try {
    writeFileSync(join(dir,'index.html'),'<!doctype html><meta charset="utf-8"><title>Ambient openness</title>');
    await page.goto(pathToFileURL(join(dir,'index.html')).href);
    await page.addScriptTag({content:bundle.outputFiles[0].text});
    const available = await page.evaluate(() => fixture.supported());
    if (process.env.REQUIRE_WEBGPU) assert.ok(available,'This browser has no WebGPU adapter');
    if (!available) console.log('No WebGPU adapter. Only WebGL 2 is checked.');
    const expected = {}, drawn = {};

    for (const mode of available ? ['webgl2','webgpu'] : ['webgl2']) {
      console.log('Chrome '+browser.version()+' '+mode);
      const host = await page.evaluateHandle(([m,w,h]) => fixture.open(m,w,h),[mode,WIDTH,HEIGHT]);
      assert.equal(await host.evaluate(h => h.backend),mode);
      const take = async (bytes, options, name) => {
        const result = await host.evaluate((h,[b,o]) => h.draw(b,o),[bytes.toString('base64'),options]);
        if (CAPTURES && name) {
          mkdirSync(CAPTURES,{recursive:true});
          writeFileSync(join(CAPTURES,name.replaceAll(' ','-')+'-'+mode+'.png'),Buffer.from(result.png.split(',')[1],'base64'));
        }
        return {...result,pixels:Buffer.from(result.pixels,'base64')};
      };
      for (const style of styles) {
        const name = named(style), open = {...style,openness:true};
        const same = (a, b, limit, what) => {
          const most = worst(a.pixels,b.pixels,everywhere);
          assert.ok(most <= limit,mode+' '+name+': '+what+' differs by '+most);
          return most;
        };
        const plain = await take(scene(gradient),style,name+' plain'), lit = await take(scene(gradient),open,name);
        drawn[name+mode] = lit.pixels;

        // Without the option, coordinates mean nothing. With it, meshes that
        // have none keep every bit, as does the next default frame.
        const bare = await take(scene(gradient,{bare:true}),style);
        assert.ok(bare.pixels.equals(plain.pixels),name+': coordinates show by default');
        assert.ok((await take(scene(gradient,{bare:true}),open)).pixels.equals(bare.pixels),name+': a mesh without coordinates changed');
        assert.ok((await take(scene(gradient),style)).pixels.equals(plain.pixels),name+': openness leaked into a default frame');

        // Fully open is the default picture, and fully closed is a scene without
        // a sky. In such a scene the option does nothing. So it touches neither
        // suns nor their highlights and shadows.
        const full = same(await take(scene(() => 1),open),plain,1,'openness 1');
        const closed = same(await take(scene(() => 0,{all:true}),open),await take(scene(() => 0,{all:true,lights:suns}),style),1,'openness 0');
        const dark = same(await take(scene(gradient,{lights:suns}),open),await take(scene(gradient,{lights:suns}),style),1,'a scene without a sky');
        if (!style.shadow) {
          const linear = expected[style.shading] ??= picture(lit.frame,camera,WIDTH,HEIGHT), places = inner(linear.ids);
          const reference = style.toneMapping === 'none' ? linear : tonePicture(linear);
          const error = worst(lit.pixels,reference.colors,places,3);
          const changed = places.filter(at => [0,1,2].some(i => plain.pixels[4*at+i]-lit.pixels[4*at+i] > 8)).length;
          console.log('  '+name+': worst '+error.toFixed(2)+' of 255 from the CPU, '+changed+' of '+places.length+' pixels darker, openness 1 within '+full+', 0 within '+closed+', no sky within '+dark);
          assert.ok(places.length > 2000 && error <= 2,name+' differs from the CPU by '+error);
          assert.ok(changed > 3000,'Openness changed only '+changed+' pixels');
        } else console.log('  '+name+': openness 1 within '+full+', 0 within '+closed+', no sky within '+dark);
      }
      const beyond = await take(scene(wild),{openness:true}), limited = expected.beyond ??= picture(beyond.frame,camera,WIDTH,HEIGHT);
      const error = worst(beyond.pixels,limited.colors,inner(limited.ids),3);
      console.log('  openness from -1 to 2: worst '+error.toFixed(2)+' of 255 from the CPU');
      assert.ok(error <= 2,'Openness outside of 0 to 1 differs by '+error);
      await host.evaluate(h => h.dispose());
    }
    for (const style of available ? styles : []) {
      const name = named(style), most = worst(drawn[name+'webgpu'],drawn[name+'webgl2'],inner(expected[style.shading].ids));
      // Shadow edges fall between texels, where the two may filter apart.
      console.log('  '+name+' on WebGPU and WebGL 2: worst '+most);
      assert.ok(most <= (style.shadow ? 8 : 2),name+' differs between the backends by '+most);
    }
    assert.deepEqual(errors,[]);
  } finally {
    await page.close();
    rmSync(dir,{recursive:true,force:true});
  }
}
await withBrowser(check);
