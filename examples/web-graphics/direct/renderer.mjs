import {createRenderer as webgpu} from './webgpu.mjs';
import {createRenderer as webgl2} from './webgl2.mjs';

// A canvas stays bound to its context type even if pipeline setup fails.
export async function createRenderer(mode = 'auto', makeCanvas = () => document.createElement('canvas')) {
  if (!['auto','webgpu','webgl2'].includes(mode)) throw Error('Unknown renderer '+mode);
  let fallback;
  if (mode !== 'webgl2') {
    const canvas = makeCanvas();
    try {
      return {canvas, renderer:await webgpu(canvas)};
    } catch (error) {
      if (mode === 'webgpu') throw error;
      fallback = error;
    }
  }
  const canvas = makeCanvas();
  return {canvas, renderer:await webgl2(canvas), fallback};
}
