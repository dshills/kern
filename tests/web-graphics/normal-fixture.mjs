// Browser-only check of normal maps, from protocol bytes to lit pixels. Each
// light grazes the quad from one side, so a texel is bright only when its
// normal leans toward that side. Flipped rows, axes or levels turn it dark.
import * as T from 'three/webgpu';
import {SceneRegistry} from '../../examples/web-graphics/scene-protocol.mjs';
import {createSceneView} from '../../examples/web-graphics/scene-view.mjs';
import {selectRenderer} from '../../examples/web-graphics/renderer.mjs';

const size = 256;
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

const GEOMETRY = 2, MATERIAL = 3, MESH = 4, LIGHT = 5, CAMERA = 6, BATCH = 7;
const UP = [128,218,218,255], RIGHT = [218,128,218,255], LEFT = [38,128,218,255], FLAT = [128,128,255,255];
// The top half leans up and the bottom half leans right.
const pattern = (row, height) => row < height/2 ? UP : RIGHT;
function map(id, width, height, texel) {
  const parts = [words(width,height,1)];
  for (let level = 0, w = width, h = height;; level++, w = Math.max(1,w>>1), h = Math.max(1,h>>1)) {
    const data = new Uint8Array(w*h*4);
    for (let i = 0; i < w*h; i++) data.set(texel(level,Math.floor(i/w),h), 4*i);
    parts.push(data);
    if (w === 1 && h === 1) return record(15,id,...parts);
  }
}
// A quad covering the view. The texture repeats `tiles` times along each axis.
function quad({tiles = 1, mirror = false, tangents = false} = {}) {
  const sign = mirror ? -1 : 1;
  const vertices = [[-1,-1],[1,-1],[1,1],[-1,1]].flatMap(([x,y]) => [
    x,y,0, 0,0,1, (sign*x+1)/2*tiles,(y+1)/2*tiles, ...tangents ? [sign,0,0,sign] : []]);
  return record(tangents ? 14 : 13, GEOMETRY, words(4,6), floats(...vertices), words(0,1,2,0,2,3));
}
const plain = record(3,MATERIAL,floats(1,1,1,1,0));
const mapped = id => record(16,MATERIAL,floats(1,1,1,1,0),words(id));
const light = (...from) => record(8,LIGHT,floats(1,1,1,Math.PI,...from.map(x => -x)));
const from = {up:light(0,1,0), down:light(0,-1,0), right:light(1,0,0), left:light(-1,0,0)};

export async function normalMaps(mode) {
  const registry = new SceneRegistry(), view = createSceneView();
  const target = new T.RenderTarget(size,size,{samples:0});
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
    renderer.setClearColor(0x000000,1);
    renderer.toneMapping = T.NoToneMapping;
    renderer.setRenderTarget(target);
  }
  // Red at each CSS pixel position.
  async function read(points) {
    renderer.render(view.scene,view.camera);
    const pixels = await renderer.readRenderTargetPixelsAsync(target,0,0,size,size);
    return points.map(([x,y]) => pixels[((backend === 'webgl2' ? size-1-y : y)*size+x)*4]);
  }
  // `lit` lists, for each light, which of the points should be bright.
  async function expect(name, points, lit) {
    for (const side of Object.keys(from)) {
      step(from[side]);
      const values = await read(points);
      for (const [i,value] of values.entries()) {
        const bright = lit[side]?.[i] ?? false;
        if (bright ? value < 140 : value > 20) {
          throw Error(`${name}: light from ${side} gives ${value} at ${points[i]}, expected ${bright ? 'bright' : 'dark'}`);
        }
        probes++;
      }
    }
  }
  const halves = [[100,64],[100,192]];
  const upright = {up:[true,false], right:[false,true]};

  try {
    await open();
    step(record(9,CAMERA,floats(0,0,1, 0,0,0, Math.PI/2,.1,10)), from.up, plain, quad(),
      record(4,MESH,words(0,GEOMETRY,MATERIAL)));
    await expect('no map', halves, {});
    step(map(20,4,4,(level,row,h) => pattern(row,h)), mapped(20));
    await expect('gained map', halves, upright);
    step(quad({tangents:true}));
    await expect('tangents', halves, upright);
    for (const tangents of [false,true]) {
      step(quad({mirror:true,tangents}));
      await expect(`mirrored, tangents ${tangents}`, halves, {up:[true,false], left:[false,true]});
    }

    // One texel per pixel at level 1, 2 or 3. Only that level has the pattern.
    for (const level of [1,2,3]) {
      const tiles = 2**(level-1), id = 20+level, tile = size/tiles;
      step(quad({tiles}), map(id,512,512,(l,row,h) => l === level ? pattern(row,h) : LEFT), mapped(id));
      // The last tile is outside [0,1], so it also needs repeat wrapping.
      await expect(`level ${level}`, [[tile/4,tile/4],[tile/4,tile*3/4],[size-tile/4,tile/4],[size-tile/4,tile*3/4]],
        {up:[true,false,true,false], right:[false,true,false,true]});
    }

    // A flat map decoded as sRGB would lean far to one side.
    step(quad(), map(30,2,2,() => FLAT), light(.6,0,.8), plain);
    const [unmapped] = await read([[128,128]]);
    step(mapped(30));
    const [flat] = await read([[128,128]]);
    if (unmapped < 150 || Math.abs(flat-unmapped) > 3) throw Error(`Flat map changed ${unmapped} to ${flat}`);
    step(plain);
    await expect('lost map', halves, {});

    // A quarter turn puts the top half on the left, and up becomes left.
    const turned = floats(0,1,0,0, -1,0,0,0, 0,0,1,0, 0,0,0,1);
    step(mapped(20), record(11,MESH), record(5,BATCH,words(0,GEOMETRY,MATERIAL,1),turned));
    const sides = [[64,100],[192,100]];
    const rotated = {left:[true,false], up:[false,true]};
    for (const tangents of [false,true]) {
      step(quad({tangents}));
      await expect(`turned instance, tangents ${tangents}`, sides, rotated);
    }

    // A replacement device must upload the same retained levels again.
    renderer.setRenderTarget(null);
    await renderer.dispose();
    await open();
    await expect('new renderer', sides, rotated);

    const before = renderer.info.memory.textures;
    step(plain, ...[20,21,22,23,30].map(id => record(11,id)));
    await expect('removed maps', sides, {});
    const freed = before - renderer.info.memory.textures;
    if (freed !== 1) throw Error(`Removing the one uploaded map freed ${freed} textures`);
    return {backend, probes};
  } finally {
    renderer?.setRenderTarget(null);
    target.dispose();
    view.dispose();
    await renderer?.dispose();
  }
}
