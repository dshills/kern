import {createRenderer as webgpu} from './webgpu.mjs';
import {createRenderer as webgl2} from './webgl2.mjs';

// A canvas stays bound to its context type even if pipeline setup fails.
// Qualify on a detached canvas before exposing the renderer to a session.
export async function createRenderer(mode = 'auto', makeCanvas = () => document.createElement('canvas'),
    {profile, qualify} = {}) {
  if (!['auto','webgpu','webgl2'].includes(mode)) throw Error('Unknown renderer '+mode);
  if (profile !== undefined && profile !== 'PAL1') throw Error('Unknown direct profile');
  async function open(create) {
    const canvas = makeCanvas();
    const renderer = await create(canvas,{profile});
    try {
      if (profile === 'PAL1' && create === webgl2) {
        const gl = canvas.getContext('webgl2');
        if (!(gl.getParameter(gl.MAX_VERTEX_TEXTURE_IMAGE_UNITS) >= 1 &&
              gl.getParameter(gl.MAX_COMBINED_TEXTURE_IMAGE_UNITS) >= 5 &&
              gl.getParameter(gl.MAX_VERTEX_ATTRIBS) >= 9)) {
          throw Error('Insufficient WebGL 2 limits for PAL1');
        }
      }
      await qualify?.(renderer);
      return {canvas,renderer};
    } catch (error) {
      renderer.dispose();
      throw error;
    }
  }
  if (mode === 'webgpu') return open(webgpu);
  if (mode === 'webgl2') return open(webgl2);
  try {
    return await open(webgpu);
  } catch (fallback) {
    try {
      return {...await open(webgl2),fallback};
    } catch (error) {
      if (profile !== 'PAL1') throw error;
      throw new AggregateError([fallback,error],
        'PAL1 qualification failed on WebGPU ('+fallback.message+') and WebGL 2 ('+error.message+')');
    }
  }
}
