// River mist and altitude policy from main.kern. Load the library with
// renderLibrary(bytes, signatures) and pass it to these functions.
import * as T from 'three/webgpu';

export const signatures = {
  volume_river_density: ['f64', 'f64', 'f64'],
  volume_falloff: ['f64'],
  volume_extinction: ['f64'],
  volume_river_gain: ['f64'],
};

// World rectangle of the texture. Sample it with
// uv = (world.xz - (minX, minZ)) / (maxX - minX, maxZ - minZ).
export const bounds = {minX: -1536, maxX: 512, minZ: -640, maxZ: 640};
const WIDTH = 256, HEIGHT = 160; // 8 m texels

// Half floats filter linearly on both backends without optional features.
export function densityLUT(api) {
  const data = new Uint16Array(WIDTH * HEIGHT);
  const {minX, maxX, minZ, maxZ} = bounds;
  for (let j = 0; j < HEIGHT; j++) {
    const z = minZ + (j + 0.5) * (maxZ - minZ) / HEIGHT;
    for (let i = 0; i < WIDTH; i++) {
      const x = minX + (i + 0.5) * (maxX - minX) / WIDTH;
      data[j * WIDTH + i] = T.DataUtils.toHalfFloat(api.volume_river_density(x, z));
    }
  }
  const map = new T.DataTexture(data, WIDTH, HEIGHT, T.RedFormat, T.HalfFloatType);
  map.minFilter = map.magFilter = T.LinearFilter;
  map.needsUpdate = true;
  return map;
}

export function volumePolicy(api) {
  return {
    falloff: api.volume_falloff(),
    extinction: api.volume_extinction(),
    riverGain: api.volume_river_gain(),
  };
}
