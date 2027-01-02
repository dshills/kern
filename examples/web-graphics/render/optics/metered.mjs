// cameraResponse with its policy supplied by std/render: Kern computes the
// exposure from the live camera each render and owns the tuning. Load the
// library with renderLibrary(bytes, signatures). Bundled scenes can import
// automatic.mjs, which does that.
import {Vector3} from 'three/webgpu';
import {Fn, uniform} from 'three/tsl';
import {OPTICS_PARAMS, toneRecovery, validateCamera, validateSun} from './index.mjs';

export const signatures = {
  optics_param: ['f64', 'u32'],
  optics_gain: ['f64', 'f64', 'f64', 'f64', 'f64', 'f64', 'f64'],
  optics_scale: ['f64', 'f64'],
};

// std/render's tuning in the shape of OPTICS_PARAMS. optics_param numbers the
// values in that object's order, each luma weight separately.
export function tuning(api) {
  let index = 0;
  const next = () => api.optics_param(index++);
  return Object.fromEntries(Object.entries(OPTICS_PARAMS).map(([name, value]) =>
    [name, Array.isArray(value) ? value.map(next) : next()]));
}

// Linear exposure multiplier for the camera's current matrixWorld.
export function meter(api, camera, sun) {
  const e = camera.matrixWorld.elements;
  // The camera looks down local -Z, column 2 of matrixWorld negated.
  return api.optics_gain(-e[8], -e[9], -e[10], sun.x, sun.y, sun.z);
}

// Same arguments, checks and output node as cameraResponse. The camera and a
// Vector3 sun are read again at every render, so nothing needs rebuilding.
export function meteredResponse(api, color, camera, sun) {
  if (!color || color.isNode !== true) {
    throw new TypeError('cameraResponse requires a TSL vec3 node for color');
  }
  validateCamera(camera);
  validateSun(sun);

  const light = sun.isVector3 ? sun : new Vector3(sun.x, sun.y, sun.z);
  // The closure holds the scene camera: the camera of the pass being drawn
  // may be a mirror or a fullscreen quad.
  const gain = uniform(meter(api, camera, light)).setName('cameraGain')
    .onRenderUpdate(() => meter(api, camera, light));
  const params = tuning(api);

  return Fn(() => toneRecovery(color.max(0).mul(gain), params))();
}
