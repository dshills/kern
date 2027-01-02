// Drop-in replacement for cameraResponse, metered by std/render. Needs a
// bundler with kernModules from ../build.mjs to load ./kern.mod.
import bytes from './kern.mod';
import {renderLibrary} from '../runtime.mjs';
import {meteredResponse, signatures} from './metered.mjs';

const api = renderLibrary(bytes, signatures);

export function automaticResponse(color, camera, sunDirection) {
  return meteredResponse(api, color, camera, sunDirection);
}
