// Runs in Node with the stubs of ../uploads, and in Chrome. bench.mjs bundles
// it once for each variant of the direct renderers.
import {openScene} from '../../../examples/web-graphics/scene-session.mjs';
import {directFrame} from '../../../examples/web-graphics/direct/frame.mjs';
import {createRenderer} from '../../../examples/web-graphics/direct/renderer.mjs';
import {BACKENDS, HEIGHT, WIDTH, WORKLOADS as UPLOADS, measure} from '../uploads/run.mjs';
import {stubCanvas} from '../uploads/stub.mjs';

// The order is that of main.kern.
export const WORKLOADS = ['hole','clip','sort','bend','tail','both','tail-hole','remesh','resend'];
export const SIZES = {16:1,64:0,128:2}; // cells along a side, and the y that chooses them

let watching;
function browserCanvas(meter) {
  watching = meter;
  const canvas = Object.assign(document.createElement('canvas'),{width:WIDTH,height:HEIGHT}), get = canvas.getContext.bind(canvas);
  let gl;
  canvas.getContext = (type,...args) => type === 'webgl2' ? gl ??= meter.gl(get(type,...args)) : get(type,...args);
  return canvas;
}

// What each workload uploads: those of ../uploads, then those of main.kern with
// 64 cells. ../uploads checks that every draw reads what the scene holds now.
export async function traffic(uploads, scene, tamper) {
  const browser = !!globalThis.document, request = globalThis.GPUAdapter?.prototype.requestDevice;
  if (browser) GPUAdapter.prototype.requestDevice = async function(...args) {
    return watching.device(await request.apply(this,args));
  };
  const options = {canvas:browser ? browserCanvas : stubCanvas,tamper}, results = {};
  try {
    for (const backend of BACKENDS) {
      results[backend] = {uploads:{},scene:{}};
      for (const {name} of UPLOADS) results[backend].uploads[name] = await measure(uploads,name,backend,options);
      // Its names only stand for numbers here.
      for (const [i,name] of WORKLOADS.entries()) results[backend].scene[name] = await measure(scene,UPLOADS[i].name,backend,options);
    }
  } finally { if (browser) GPUAdapter.prototype.requestDevice = request; }
  return results;
}
export {measure, stubCanvas};
export {sameIndices} from '../../../examples/web-graphics/direct/scene.mjs'; // the original, for a test

// A scene that is not metered.
export function open(wasm, workload, size, backend) {
  const session = openScene(wasm);
  let tick = 0;
  return {
    next() {
      const pointer = [WORKLOADS.indexOf(workload),SIZES[size]];
      const step = session.step({width:WIDTH,height:HEIGHT,delta:tick && 1/64,...!tick && {pointer}});
      step.commit();
      tick++;
      return directFrame(session.registry,WIDTH,HEIGHT,backend);
    },
    dispose() { session.dispose(); },
  };
}

// A renderer, and a way to wait until the GPU has done all its work.
export async function start(backend) {
  const request = GPUAdapter.prototype.requestDevice;
  let device;
  GPUAdapter.prototype.requestDevice = async function(...args) { return device = await request.apply(this,args); };
  try {
    const {canvas,renderer} = await createRenderer(backend,() =>
      Object.assign(document.createElement('canvas'),{width:WIDTH,height:HEIGHT}));
    const gl = backend === 'webgl2' && canvas.getContext('webgl2'), pixel = new Uint8Array(4);
    return {
      canvas, draw:renderer.draw, dispose:renderer.dispose,
      drain:() => gl ? gl.readPixels(0,0,1,1,gl.RGBA,gl.UNSIGNED_BYTE,pixel) : device.queue.onSubmittedWorkDone(),
    };
  } finally { GPUAdapter.prototype.requestDevice = request; }
}
