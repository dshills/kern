// Automatic drawing-buffer sizing. The policy lives in std/render.
import bytes from './kern.mod';
import {renderLibrary} from '../runtime.mjs';

const profiles = {balanced: 0, cinematic: 1, performance: 2, capture: 3};
const backends = {webgpu: 0, webgl2: 1};

function code(table, name, what) {
  if (!Object.hasOwn(table, name)) throw TypeError(`Unknown ${what}: ${name}`);
  return table[name];
}

export function createQuality() {
  const api = renderLibrary(bytes, {
    quality_size: ['u32', 'f64', 'f64', 'f64', 'u32', 'u32', 'u32'],
  });
  return {
    size(width, height, dpr, profile, backend) {
      const p = code(profiles, profile, 'profile'), b = code(backends, backend, 'backend');
      return {
        width: api.quality_size(width, height, dpr, p, b, 0),
        height: api.quality_size(width, height, dpr, p, b, 1),
      };
    },
  };
}
