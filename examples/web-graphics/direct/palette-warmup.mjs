// Compiles and runs the pipelines that Wildlife's PAL1 frames need, before any
// Wasm exists. Call it on a fresh renderer whose canvas is still detached:
//
//   const renderer = await createRenderer(canvas, {profile:'PAL1'});
//   await warmPalette(renderer);
//
// It draws one synthetic frame with a skinned mesh, an ordinary mesh, an
// instanced mesh and one shadow. The options match palettePlayer's with
// {shadow:true}: diffuse shading and the default shadow filter. Another shading,
// tone mapping, openness, softness or number of shadows still compiles later.
//
// Rejects unless the renderer can prepare and submit a frame as a transaction.
// It never falls back to draw. The caller owns the renderer, and must dispose
// of it after a rejection. The next frame frees what this one uploaded.
import {SceneRegistry} from '../scene-protocol.mjs';
import {directFrame} from './frame.mjs';

const JOINTS = 29; // as in wildlife/palette/main.kern
const u16 = (...x) => new Uint16Array(x);
const u32 = (...x) => new Uint32Array(x);
const f32 = (...x) => new Float32Array(x);

// Goes through the registry, so the frame is validated like one from Wasm.
function scene() {
  const records = [];
  let size = 16;
  function record(op, id, ...payload) {
    const length = payload.reduce((n,part) => n+part.byteLength,16);
    records.push(u32(op,length,id,0),...payload);
    size += length;
  }
  const row = (x,y,z) => [1,0,0,0, 0,1,0,0, 0,0,1,0, x,y,z,1];
  const up = [0,1,0], front = [0,0,1];
  // Six floats per vertex: position and normal. All of Wildlife uses this.
  const ground = f32(-2,0,2,...up, 2,0,2,...up, 2,0,-2,...up, -2,0,-2,...up);
  const triangle = f32(-.5,0,0,...front, .5,0,0,...front, 0,1,0,...front);
  record(1,1,u32(0)); // The actor, which owns the palette.
  record(7,2,f32(.83,.91,1, 1.6));
  record(8,3,f32(1,.86,.65, 3, .48,-.64,-.6));
  record(8,4,f32(1,.86,.7, 1.8, .8,-.6,0));
  record(9,5,f32(0,2,4, 0,.4,0, .8,.1,50));
  record(3,6,f32(.3,.19,.08, .94,0));
  record(2,10,u32(4,6),ground,u32(0,1,2, 2,3,0));
  record(4,11,u32(0,10,6));
  record(2,12,u32(3,3),triangle,u32(0,1,2));
  record(5,13,u32(0,12,6,2),f32(...row(-1.2,0,0),...row(1.2,0,0)));
  // The pose lifts the last joint. The vertices have one, two and four joints.
  record(2,14,u32(3,3),triangle,u32(0,1,2));
  record(18,15,u32(14,3,JOINTS,1,0),
    u16(JOINTS-1,0,0,0),f32(1,0,0,0),
    u16(0,JOINTS-1,0,0),f32(.5,.5,0,0),
    u16(0,1,2,JOINTS-1),f32(.25,.25,.25,.25));
  record(19,16,u32(1,JOINTS,1,0),f32(...Array.from({length:JOINTS},(_,j) =>
    [1,0,0,0, 0,1,0,j === JOINTS-1 ? .25 : 0, 0,0,1,0]).flat()));
  record(20,17,u32(1,15,16,6));
  const bytes = new Uint8Array(size);
  let at = 0;
  for (const part of [u32(0x4e43534b,4,size,14),...records]) {
    bytes.set(new Uint8Array(part.buffer),at);
    at += part.byteLength;
  }
  return new SceneRegistry({profile:'PAL1'}).stage(bytes).candidate;
}

export async function warmPalette(renderer) {
  if (typeof renderer?.prepare !== 'function') throw Error('PAL1 warmup requires a transactional renderer');
  // The size only sets the aspect, here that of a new canvas.
  const frame = directFrame(scene(),300,150,renderer.backend,{profile:'PAL1',shadow:true});
  const ticket = await renderer.prepare(frame);
  if (typeof ticket?.submit !== 'function' || typeof ticket.discard !== 'function') {
    throw Error('Invalid PAL1 preparation');
  }
  await ticket.submit();
}
