// Browser-only diagnostic scene. Use unlit primaries and a single-sampled
// target so the pixel assertions are independent of lighting and MSAA.
import * as T from 'three/webgpu';
import {createSceneView} from '../../examples/web-graphics/scene-view.mjs';
import {selectRenderer} from '../../examples/web-graphics/renderer.mjs';
export {normalMaps} from './normal-fixture.mjs';

const size = 256;
function check(ok, message) {
  if (!ok) throw Error(message);
}
function geometry(id, positions, indices) {
  return {op:2, id, vertices:new Float32Array(positions.flatMap(([x,y]) => [x,y,0,0,0,1])),
    indices:new Uint32Array(indices)};
}
const material = (id, color) => ({op:3, id, color, roughness:1, metalness:0});
const local = (id, x, y, z) => ({op:6, id, translation:[x,y,z], rotation:[0,0,0,1], scale:[1,1,1]});
const markers = [48, 128, 208];
const markerY = 216;
const setup = [
  {op:9, id:1, eye:[0,0,1], target:[0,0,0], fov:Math.PI/2, near:.1, far:10},
  geometry(2, [[-.875,-.375],[.875,-.375],[0,.875]], [0,1,2]),
  geometry(3, [[-.375,-.1875],[.46875,-.1875],[.1875,.46875]], [0,1,2]),
  geometry(4, [[-1,-1],[1,-1],[1,1],[-1,1]], [0,1,2,0,2,3]),
  material(5,[1,0,0]), material(6,[0,1,0]), material(7,[0,0,1]),
  {op:4, id:8, parent:0, geometry:2, material:5},
  {op:4, id:9, parent:0, geometry:3, material:6}, local(9,0,0,.25),
  {op:1, id:10, parent:0}, local(10,.125,0,0),
  {op:5, id:11, parent:10, geometry:4, material:7, matrices:new Float32Array(
    [-.75,-.125,.5].flatMap(x => [.04,0,0,0, 0,.04,0,0, 0,0,1,0, x,-.6875,0,1]))},
];

function mount() {
  const view = createSceneView();
  view.apply(setup);
  const basic = [];
  // Share the color object so a real protocol material update drives the test.
  for (const id of [8,9,11]) {
    const mesh = view.get(id);
    const m = new T.MeshBasicMaterial({toneMapped:false});
    m.color = mesh.material.color;
    mesh.material = m;
    basic.push(m);
  }
  const owned = [2,3,4,5,6,7,11].map(id => view.get(id)).concat(basic);
  let drops = 0;
  for (const resource of owned) resource.addEventListener('dispose', () => drops++);
  return {view, dispose() {
    view.dispose();
    view.dispose();
    basic.forEach(m => m.dispose());
    check(drops === owned.length, 'Mismatched resource disposal count');
    check(view.stats.liveObjects === 0 && !view.scene.children.length, 'Live objects after teardown');
  }};
}

async function inspect(renderer, backend, view, edited) {
  renderer.render(view.scene, view.camera);
  const pixels = await renderer.readRenderTargetPixelsAsync(renderer.getRenderTarget(), 0, 0, size, size);
  // Texture readback in WebGL starts at the bottom. Coordinates below are CSS pixels.
  const offset = (x, y) => ((backend === 'webgl2' ? size-1-y : y)*size+x)*4;
  const matches = (x, y, color) => color.every((n,k) => Math.abs(pixels[offset(x,y)+k]-n) <= 3);
  function probe(x,y,color,id,instance = 0xffffffff) {
    check(matches(x,y,[...color,255]), `Unexpected color at ${x},${y}: ${pixels.slice(offset(x,y),offset(x,y)+4)}`);
    const pick = view.pick(x/128-1,1-y/128);
    check(pick.id === id && pick.instance === instance, `Wrong pick at ${x},${y}: ${JSON.stringify(pick)}`);
  }
  probe(8,8,[0,0,0],0);
  probe(76,128,[255,0,0],8);
  probe(128,128,edited ? [255,255,0] : [0,255,0],9);
  for (const [i,cx] of markers.entries()) {
    const blue = [0,0,255];
    probe(cx,markerY,blue,11,i);
    let count = 0, sx = 0, sy = 0;
    for (let y=markerY-12; y<markerY+12; y++) for (let x=cx-12; x<cx+12; x++) {
      if (matches(x,y,blue)) { sx += x+.5; sy += y+.5; count++; }
    }
    check(count > 50 && Math.hypot(sx/count-cx,sy/count-markerY) <= 2, `Misplaced marker ${i}`);
  }
}

export async function diagnostic(mode) {
  const {renderer, backend} = await selectRenderer(mode,
    forceWebGL => new T.WebGPURenderer({forceWebGL, antialias:false}));
  const target = new T.RenderTarget(size,size, {samples:0});
  renderer.setSize(size,size);
  renderer.setClearColor(0x000000,1);
  renderer.toneMapping = T.NoToneMapping;
  renderer.setRenderTarget(target);
  try {
    const fixture = mount();
    try {
      await inspect(renderer,backend,fixture.view,false);
      fixture.view.apply([material(6,[1,1,0])]);
      await inspect(renderer,backend,fixture.view,true);
    } finally { fixture.dispose(); }

    const samples = [];
    for (let i=0; i<25; ++i) {
      const {view,dispose} = mount();
      try { renderer.render(view.scene, view.camera); } finally { dispose(); }
      samples.push({...renderer.info.memory});
    }
    for (const [index, sample] of samples.entries()) {
      for (const key of ['geometries','attributes','indexAttributes','uniformBuffers']) {
        check(sample[key] === 0, `${key} retained after cycle ${index+1}: ${sample[key]}`);
      }
      for (const key of ['programs','textures','total']) {
        check(sample[key] <= samples[0][key], `${key} grew across cycles: ${samples[0][key]} -> ${sample[key]}`);
      }
    }
    return {backend, pixels:12, landmarks:3, cycles:samples.length, cached:samples.at(-1)};
  } finally {
    renderer.setRenderTarget(null);
    target.dispose();
    await renderer.dispose();
  }
}
