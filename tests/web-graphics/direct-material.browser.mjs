// Physically based direct shading in real Chrome, on WebGPU and WebGL 2. Each
// picture is compared with the CPU reference and with the other backend.
//
//   npm --prefix examples/web-graphics ci
//   node tests/web-graphics/direct-material.browser.mjs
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
import {encode, picture, unit} from './direct-material-reference.mjs';
import {floats, frame, record, words} from './protocol-fixtures.mjs';

const base = new URL('../../examples/web-graphics/',import.meta.url), {CAPTURES} = process.env;
const WIDTH = 320, HEIGHT = 240, BACKGROUND = [.13,.17,.23].map(x => 255*x);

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
        frame:{...frame,sun:[...frame.sun],toSun:[...frame.toSun],draws:frame.draws.map(d => ({world:[...d.world],
          albedo:d.albedo,metalness:d.metalness,roughness:d.roughness,stride:d.geometry.stride,
          vertices:[...d.geometry.vertices],indices:[...d.geometry.indices],matrices:d.node.matrices && [...d.node.matrices]}))}};
    },
  };
}`;

// A ball with smooth normals. The coarse ones keep the ray caster quick.
function ball(id, op, rows, columns) {
  const vertices = [], indices = [];
  for (let i = 0; i <= rows; i++) for (let j = 0; j <= columns; j++) {
    const a = Math.PI*i/rows, b = 2*Math.PI*j/columns, p = [Math.sin(a)*Math.cos(b),Math.cos(a),-Math.sin(a)*Math.sin(b)];
    vertices.push(...p,...p,...op === 2 ? [] : [0,0],...op === 14 ? [-Math.sin(b),0,-Math.cos(b),1] : []);
    const k = i*(columns+1)+j;
    if (i < rows && j < columns) {
      if (i > 0) indices.push(k,k+columns+1,k+1);
      if (i < rows-1) indices.push(k+1,k+columns+1,k+columns+2);
    }
  }
  return record(op,id,words((rows+1)*(columns+1),indices.length),floats(...vertices),words(...indices));
}
const material = (id, rgb, roughness, metalness) => record(3,id,floats(...rgb,roughness,metalness));
const mesh = (id, geometry, material) => record(4,id,words(0,geometry,material));
const transform = (id, move, rotation, scale) => record(6,id,floats(...move,...rotation,...Array(3).fill(scale)));
const sky = (id, rgb, intensity) => record(7,id,floats(...rgb,intensity));
const sun = (id, rgb, intensity, direction) => record(8,id,floats(...rgb,intensity,...unit(direction)));
const camera = {eye:[1.2,.9,7.5],target:[0,0,0],fov:.75};
const view = record(9,90,floats(...camera.eye,...camera.target,camera.fov,.1,100));

const ROUGHNESS = [0,.2,.45,.7,1], METALNESS = [0,.35,1];
const grid = (rgb, geometry, each = () => rgb) => METALNESS.flatMap((metalness,y) => ROUGHNESS.flatMap((roughness,x) => {
  const id = 100+10*y+x;
  return [material(id+100,each(x,y),roughness,metalness),mesh(id,geometry[y],id+100),
    transform(id,[1.35*(x-2),1.5*(1-y),.2*x],[...unit([1,2,x]).map(v => v*Math.sin(.4+x)),Math.cos(.4+x)],.62)];
}));
const shapes = (rows, columns) => [ball(10,2,rows,columns),ball(11,13,rows,columns),ball(12,14,rows,columns)];
const lights = [sky(50,[.5,.7,1],.5),sun(51,[1,.92,.8],2.4,[-.6,-.7,-.8]),sun(52,[.3,.5,1],1.6,[1,-.1,.35])];
const gold = [1,.72,.3];

const scenes = {
  // Columns get rougher to the right. Rows get more metallic downward.
  materials:frame(...shapes(7,10),...grid(gold,[10,11,12]),...lights,view),
  // Instances must find their own way to the eye.
  instances:frame(ball(10,2,7,10),material(20,[.9,.3,.2],.3,.2),record(1,1,words(0)),
    transform(1,[.3,.2,-.5],[0,Math.sin(.3),0,Math.cos(.3)],1.3),
    record(5,30,words(1,10,20,6),floats(...Array.from({length:6},(_,i) =>
      [.5,0,0,0, 0,.5,0,0, 0,0,.5,0, 1.2*(i%3-1),1.2*Math.floor(i/3)-.6,.3*i-1,1]).flat())),...lights,view),
};
const furnace = frame(...shapes(7,10),...grid([1,1,1],[10,11,12]),sky(50,[1,1,1],.5*Math.PI),view);

const scaled = size => frame(ball(10,2,7,10),material(20,[.9,.3,.2],.3,.2),mesh(30,10,20),transform(30,[0,0,0],[0,0,0,1],size),
  ...lights,record(9,90,floats(0,0,4*size,0,0,0,.75,size,10*size)));

const decode = result => Buffer.from(result.pixels,'base64');
function capture(name, result) {
  if (!CAPTURES) return;
  mkdirSync(CAPTURES,{recursive:true});
  writeFileSync(join(CAPTURES,name+'.png'),Buffer.from(result.png.split(',')[1],'base64'));
}

// Antialiasing blends the pixels along edges, so those do not count.
function inner(ids) {
  const out = [];
  for (let y = 1; y < HEIGHT-1; y++) for (let x = 1; x < WIDTH-1; x++) {
    const at = y*WIDTH+x;
    if ([-1,0,1].every(dy => [-1,0,1].every(dx => ids[at+dy*WIDTH+dx] === ids[at]))) out.push(at);
  }
  return out;
}
function difference(name, a, b, places, step, limit) {
  let worst = 0, sum = 0;
  for (const at of places) for (let i = 0; i < 3; i++) {
    const error = Math.abs(a[4*at+i]-b[step*at+i]);
    worst = Math.max(worst,error);
    sum += error;
  }
  console.log('  '+name+': '+places.length+' pixels, mean '+(sum/places.length/3).toFixed(3)+', worst '+worst.toFixed(2)+' of 255');
  assert.ok(places.length > 2000 && worst <= limit,name+' differs by '+worst);
}

async function check(browser) {
  const {build} = createRequire(new URL('package.json',base))('esbuild');
  const bundle = await build({stdin:{contents:entry,resolveDir:fileURLToPath(base)},
    bundle:true,write:false,metafile:true,target:'es2022',format:'iife',globalName:'fixture'});
  assert.ok(!Object.keys(bundle.metafile.inputs).some(path => path.includes('node_modules')));
  const dir = mkdtempSync(join(tmpdir(),'kern-direct-material-')), page = await browser.newPage({offline:true}), errors = [];
  page.on('pageerror',e => errors.push(e.message));
  page.on('console',m => { if (['error','warning'].includes(m.type())) errors.push(m.text()); });
  try {
    writeFileSync(join(dir,'index.html'),'<!doctype html><meta charset="utf-8"><title>Direct materials</title>');
    await page.goto(pathToFileURL(join(dir,'index.html')).href);
    await page.addScriptTag({content:bundle.outputFiles[0].text});
    const available = await page.evaluate(() => fixture.supported());
    if (process.env.REQUIRE_WEBGPU) assert.ok(available,'This browser has no WebGPU adapter');
    if (!available) console.log('No WebGPU adapter. Only WebGL 2 is checked.');
    const drawn = {}, expected = {};

    for (const mode of available ? ['webgl2','webgpu'] : ['webgl2']) {
      console.log('Chrome '+browser.version()+' '+mode);
      const host = await page.evaluateHandle(([m,w,h]) => fixture.open(m,w,h),[mode,WIDTH,HEIGHT]);
      assert.equal(await host.evaluate(h => h.backend),mode);
      const draw = (bytes, options) => host.evaluate((h,[b,o]) => h.draw(b,o),[bytes.toString('base64'),options]);
      const take = async (name, bytes, options) => {
        const result = await draw(bytes,options);
        capture(name+'-'+mode,result);
        return drawn[name+mode] = {...result,pixels:decode(result)};
      };

      // The default must not notice that the other shading exists.
      const plain = await take('diffuse',scenes.materials);
      for (const [name,bytes] of Object.entries(scenes)) {
        const result = await take(name,bytes,{shading:'pbr'});
        expected[name] ??= picture(result.frame,camera,WIDTH,HEIGHT);
        difference(name+' and the CPU',result.pixels,expected[name].colors,inner(expected[name].ids),3,2);
      }
      const places = inner(expected.materials.ids);
      expected.diffuse ??= picture(plain.frame,camera,WIDTH,HEIGHT);
      difference('diffuse and the CPU',plain.pixels,expected.diffuse.colors,places,3,1.5);
      const again = await draw(scenes.materials,{shading:'diffuse'});
      assert.ok(plain.pixels.equals(decode(again)),'Material shading leaked into a diffuse frame');
      const {pixels:lit} = drawn['materials'+mode];
      const changed = places.filter(at => expected.materials.ids[at] >= 0 &&
        [0,1,2].some(i => Math.abs(lit[4*at+i]-plain.pixels[4*at+i]) > 8)).length;
      assert.ok(changed > 3000,'Material shading changed only '+changed+' pixels');

      // White balls that lose or make no light vanish in front of their sky.
      const oven = await take('furnace',furnace,{shading:'pbr'}), glow = encode(.5), {ids} = expected.materials;
      expected.furnace ??= picture(oven.frame,camera,WIDTH,HEIGHT);
      difference('furnace and the CPU',oven.pixels,expected.furnace.colors,places,3,2);
      const rows = METALNESS.map(() => [255,0]);
      for (const at of places) {
        if (ids[at] < 0) continue;
        const row = rows[Math.floor(3*at/WIDTH/HEIGHT)];
        for (let i = 0; i < 3; i++) {
          row[0] = Math.min(row[0],oven.pixels[4*at+i]);
          row[1] = Math.max(row[1],oven.pixels[4*at+i]);
        }
      }
      console.log('  furnace at '+glow.toFixed(1)+': '+rows.map(r => r.join(' to ')).join(', '));
      for (const value of [...rows[0],...rows[2]]) assert.ok(Math.abs(value-glow) <= 1,'The furnace shows a ball');
      // Blending a metal with a dielectric absorbs some light between bounces.
      assert.ok(rows[1][0] < glow-1 && rows[1][1] <= glow+1,'A half metal makes light');

      // The squared distance to these eyes does not fit in f32. Powers of two
      // scale without rounding, so even the edges must stay. (Somewhere past
      // 2^64 the smoothing of edges changes, with diffuse shading too.)
      const huge = await draw(scaled(2**64),{shading:'pbr'}), tiny = await draw(scaled(2**-66),{shading:'pbr'});
      const usual = await take('scale',scaled(1),{shading:'pbr'}), everywhere = Array.from({length:WIDTH*HEIGHT},(_,i) => i);
      difference('huge scene',decode(huge),usual.pixels,everywhere,4,2);
      difference('tiny scene',decode(tiny),usual.pixels,everywhere,4,2);

      await host.evaluate(h => h.dispose());
    }
    for (const name of available ? ['diffuse',...Object.keys(scenes),'furnace'] : []) {
      const {ids} = expected[name];
      difference(name+' on WebGPU and WebGL 2',drawn[name+'webgpu'].pixels,drawn[name+'webgl2'].pixels,inner(ids),4,2);
    }
    assert.deepEqual(errors,[]);
  } finally {
    await page.close();
    rmSync(dir,{recursive:true,force:true});
  }
}
await withBrowser(check);
