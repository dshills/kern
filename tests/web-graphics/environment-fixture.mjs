// Browser-only check of scene opcode 17, from protocol bytes to HDR pixels. A
// white mirror is turned so that its center reflects one chosen direction. The
// expected light comes from the same function of direction that fills the map.
import * as T from 'three/webgpu';
import {SceneRegistry} from '../../examples/web-graphics/scene-protocol.mjs';
import {createSceneView} from '../../examples/web-graphics/scene-view.mjs';
import {selectRenderer} from '../../examples/web-graphics/renderer.mjs';

const size = 64, clear = [0.25, 0.5, 0.75];
const words = (...x) => new Uint8Array(new Uint32Array(x).buffer);
const floats = (...x) => new Uint8Array(new Float32Array(x).buffer);
function join(parts) {
  const bytes = new Uint8Array(parts.reduce((n,p) => n+p.length, 0));
  let at = 0;
  for (const p of parts) { bytes.set(p,at); at += p.length; }
  return bytes;
}
function record(op, id, ...parts) {
  const payload = join(parts);
  return join([words(op,16+payload.length,id,0), payload]);
}
function frame(...records) {
  const payload = join(records);
  return join([words(0x4e43534b,1,16+payload.length,records.length), payload]);
}

const GEOMETRY = 2, MATERIAL = 3, MESH = 4, CAMERA = 5, SUN = 6;
const remove = id => record(11,id);
const finish = (color, roughness, metalness) => record(3,MATERIAL,floats(color,color,color,roughness,metalness));
const mirror = finish(1,0,1);
function environment(id, height, texel) {
  const data = [];
  for (let row = 0; row < height; row++) {
    for (let column = 0; column < 2*height; column++) data.push(...texel(row,column,height));
  }
  return record(17,id,words(2*height,height,1),floats(...data));
}
const constant = (id, x) => environment(id,4,() => [x,x,x]);

// Written out from the wire contract. Row 0 is +Y, u = 1/2 is +X, u = 3/4 is +Z.
function directed(id, height, light) {
  return environment(id,height,(row,column) => {
    const latitude = Math.PI*(1/2-(row+.5)/height), longitude = 2*Math.PI*((column+.5)/(2*height)-1/2);
    return light([Math.cos(latitude)*Math.cos(longitude), Math.sin(latitude), Math.cos(latitude)*Math.sin(longitude)]);
  });
}
// Different along every half axis and well above 1.
const sky = ([x,y,z]) => [20+12*x, 20+12*y, 20+12*z];
const turned = ([x,y,z]) => [200-90*z, 200+90*x, 200-90*y];

const normalize = v => v.map(x => x/Math.hypot(...v));
const cross = (a,b) => [a[1]*b[2]-a[2]*b[1], a[2]*b[0]-a[0]*b[2], a[0]*b[1]-a[1]*b[0]];
// A half-unit square through the origin, and a camera that sees `direction` in it.
function reflect(direction) {
  const r = normalize(direction);
  // The protocol's camera cannot look straight up or down.
  const level = Math.hypot(r[0],r[2]), v = level > .5 ? normalize([r[0],0,r[2]]) : [0,0,1];
  const n = normalize(r.map((x,i) => x+v[i]));
  const a = normalize(cross(Math.abs(n[1]) < .9 ? [0,1,0] : [1,0,0], n)), b = cross(n,a);
  const corners = [[-1,-1],[1,-1],[1,1],[-1,1]].flatMap(([s,t]) => [
    ...a.map((x,i) => .25*(s*x+t*b[i])), ...n]);
  return [record(2,GEOMETRY,words(4,6),floats(...corners),words(0,1,2,0,2,3)),
    record(9,CAMERA,floats(...v.map(x => 2*x), 0,0,0, .5,.1,10))];
}

const axes = [[1,0,0],[-1,0,0],[0,1,0],[0,-1,0],[0,0,1],[0,0,-1]];
const corners = [[1,1,1],[-1,1,1],[1,-1,1],[1,1,-1],[-1,-1,1],[-1,-1,-1]];

export async function environments(mode) {
  const registry = new SceneRegistry(), view = createSceneView();
  const target = new T.RenderTarget(size,size,{samples:0,type:T.HalfFloatType});
  let renderer, backend, probes = 0;
  function step(...records) {
    const bytes = frame(...records);
    const tx = registry.stage(bytes);
    view.apply(tx.records);
    tx.commit();
    bytes.fill(0);
  }
  async function open() {
    ({renderer, backend} = await selectRenderer(mode, forceWebGL => new T.WebGPURenderer({forceWebGL,antialias:false})));
    renderer.setSize(size,size);
    renderer.setClearColor(new T.Color().setRGB(...clear),1);
    renderer.toneMapping = T.NoToneMapping;
    renderer.setRenderTarget(target);
  }
  async function draw() {
    // Three.js updates lights once per animation frame, so draw once in each,
    // as the host does.
    await new Promise(requestAnimationFrame);
    renderer.render(view.scene,view.camera);
    return renderer.readRenderTargetPixelsAsync(target,0,0,size,size);
  }
  const rgb = (pixels, x, y) => [...pixels.slice(4*(y*size+x), 4*(y*size+x)+3)].map(T.DataUtils.fromHalfFloat);
  function near(name, actual, expected, tolerance) {
    if (!actual.every((x,i) => Math.abs(x-expected[i]) <= tolerance*Math.max(...expected))) {
      throw Error(`${name}: got ${actual}, expected ${expected}`);
    }
    probes++;
  }
  // The corner must keep the clear color, whatever lights the mirror.
  async function expect(name, expected, tolerance = .02) {
    const pixels = await draw();
    near(name + ' background', rgb(pixels,1,1), clear, .002);
    near(name, rgb(pixels,size/2,size/2), expected, tolerance);
  }
  async function surround(name, light) {
    for (const direction of [...axes,...corners]) {
      step(...reflect(direction));
      await expect(`${name} toward ${direction}`, light(normalize(direction)));
    }
  }
  const memory = () => ({...renderer.info.memory});

  try {
    await open();
    // A scene with a light and no environment.
    const sun = record(8,SUN,floats(1,1,1,2, 0,0,-1));
    step(...reflect([0,0,1]), finish(.5,.6,.2), sun, record(4,MESH,words(0,GEOMETRY,MATERIAL)));
    const before = await draw();

    // Orientation, magnitude and an update of the same texture.
    step(mirror, record(8,SUN,floats(1,1,1,0, 0,0,-1)), directed(20,128,sky));
    await surround('sky', sky);
    const live = memory();
    step(directed(20,128,turned));
    await surround('updated sky', turned);
    const updated = memory();
    for (const key of ['textures','renderTargets']) {
      if (updated[key] !== live[key]) throw Error(`An update took ${key} from ${live[key]} to ${updated[key]}`);
    }

    // Interpolate across the seam at -X, between the last and first columns. A
    // nearest filter or a clamped edge would return one of the two columns.
    step(remove(20), environment(21,4,(row,column) => column === 7 ? [100,0,0] : column === 0 ? [0,100,0] : [0,0,0]));
    for (const [u,red] of [[-1/4,75],[0,50],[1/4,25]]) {
      const longitude = -Math.PI + 2*Math.PI*u/8;
      step(...reflect([Math.cos(longitude),0,Math.sin(longitude)]));
      await expect(`seam ${u}`, [red,100-red,0], .03);
    }

    // A uniform surround reflects as itself from white metal of any roughness,
    // over the whole range of a half float.
    step(remove(21), constant(22,1), ...reflect([0,0,1]));
    for (const x of [2**-10,1,1000,60000]) {
      step(constant(22,x));
      for (const roughness of [0,.3,.6,1]) {
        step(finish(1,roughness,1));
        await expect(`uniform ${x}, roughness ${roughness}`, [x,x,x], .03);
      }
    }
    // The maximum must stay finite through filtering. Scale it into the target's range.
    step(constant(22,65504), finish(.25,0,1));
    await expect('maximum', [16376,16376,16376]);

    // Roughness must blur: a hot hemisphere leaks past its edge.
    step(remove(22), environment(23,64,row => row < 32 ? [100,100,100] : [0,0,0]), ...reflect([1,-.35,0]), mirror);
    // Three.js renders roughness 0 as 0.0525, which leaves a faint tail.
    const [sharp] = rgb(await draw(),size/2,size/2);
    step(finish(1,1,1));
    const [rough] = rgb(await draw(),size/2,size/2);
    if (!(sharp < .5 && rough > 5 && rough < 60)) throw Error(`The edge reflects ${sharp}, and ${rough} when rough`);

    // A replacement device filters the retained texels again.
    step(mirror, remove(23), directed(24,64,sky));
    await expect('before loss', sky(normalize([1,-.35,0])));
    renderer.setRenderTarget(null);
    await renderer.dispose();
    await open();
    await surround('new renderer', sky);

    // Removal frees the source and its filtered copy, every time.
    const samples = [];
    for (let id = 30; id < 40; id++) {
      const lit = memory();
      step(remove(id === 30 ? 24 : id-1));
      const black = rgb(await draw(),size/2,size/2);
      if (black.some(x => x !== 0)) throw Error(`A removed environment leaves ${black}`);
      const dark = memory();
      const freed = [lit.textures-dark.textures, lit.renderTargets-dark.renderTargets];
      if (freed[0] !== 2 || freed[1] !== 1) throw Error(`Removal freed ${freed} textures and targets`);
      step(constant(id,id));
      await expect('added', [id,id,id]);
      samples.push(memory());
    }
    for (const key of ['textures','renderTargets','programs','total']) {
      if (samples.at(-1)[key] > samples[0][key]) throw Error(`${key} grew from ${samples[0][key]} to ${samples.at(-1)[key]}`);
    }

    // Without an environment the first picture comes back, bit for bit.
    step(remove(39), finish(.5,.6,.2), sun, ...reflect([0,0,1]));
    const after = await draw();
    if (after.length !== before.length || after.some((x,i) => x !== before[i])) throw Error('Removal changed the unlit scene');
    return {backend, probes, sharp, rough};
  } finally {
    renderer?.setRenderTarget(null);
    target.dispose();
    view.dispose();
    await renderer?.dispose();
  }
}
