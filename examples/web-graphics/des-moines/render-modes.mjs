// Des Moines presets. Libraries are instantiated only for enabled effects.
import {renderLibrary} from '../render/runtime.mjs';
import {applyAtmosphere} from '../render/atmosphere/index.mjs';
import atmosphere from '../render/atmosphere/kern.mod';

import {applyMaterials, signatures} from '../render/materials/index.mjs';
import materials from '../render/materials/kern.mod';

const modes = ['classic', 'materials', 'atmosphere', 'all'];

export function configureRender(view, renderer, sky, mode, surfaces) {
  if (!modes.includes(mode)) throw Error('Unknown render mode: ' + mode);
  if (mode === 'all' || mode === 'materials') applyMaterials(surfaces, renderLibrary(materials, signatures));
  if (mode === 'all' || mode === 'atmosphere') {
    applyAtmosphere(view, sky, renderLibrary(atmosphere, {
      atmosphere_sun: ['f64', 'f64', 'f64', 'f64', 'u32'],
      atmosphere_scatter: ['f64', 'f64', 'f64', 'f64', 'f64', 'f64', 'u32', 'u32'],
      atmosphere_haze: ['f64', 'f64', 'u32'],
    }));
  }
}
