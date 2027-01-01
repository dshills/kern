// Des Moines presets. Libraries are instantiated only for enabled effects.
import {renderLibrary} from '../render/runtime.mjs';
import {applyAtmosphere} from '../render/atmosphere/index.mjs';
import atmosphere from '../render/atmosphere/kern.mod';

import {applyMaterials, signatures as materialTypes} from '../render/materials/index.mjs';
import materials from '../render/materials/kern.mod';

import {applyLighting, contactOcclusion, signatures as lightTypes} from '../render/lighting/index.mjs';
import lighting from '../render/lighting/kern.mod';

const modes = ['classic', 'lighting', 'materials', 'atmosphere', 'all'];

export function configureRender(view, renderer, sky, mode, surfaces) {
  if (!modes.includes(mode)) throw Error('Unknown render mode: ' + mode);
  if (mode === 'all' || mode === 'materials') applyMaterials(surfaces, renderLibrary(materials, materialTypes));
  if (mode === 'all' || mode === 'atmosphere') {
    applyAtmosphere(view, sky, renderLibrary(atmosphere, {
      atmosphere_sun: ['f64', 'f64', 'f64', 'f64', 'u32'],
      atmosphere_scatter: ['f64', 'f64', 'f64', 'f64', 'f64', 'f64', 'u32', 'u32'],
      atmosphere_haze: ['f64', 'f64', 'u32'],
    }));
  }
  if (mode === 'all' || mode === 'lighting') {
    const api = renderLibrary(lighting, lightTypes);
    applyLighting(view, renderer, api);
    return (depth, camera) => contactOcclusion(depth, camera, api);
  }
}
