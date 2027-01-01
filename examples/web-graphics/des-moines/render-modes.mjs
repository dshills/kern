// Des Moines presets. Libraries are instantiated only for enabled effects.
import {renderLibrary} from '../render/runtime.mjs';
import {applyAtmosphere} from '../render/atmosphere/index.mjs';
import atmosphere from '../render/atmosphere/kern.mod';

const modes = ['classic', 'atmosphere', 'all'];

export function configureRender(view, renderer, sky, mode) {
  if (!modes.includes(mode)) throw Error('Unknown render mode: ' + mode);
  if (mode === 'all' || mode === 'atmosphere') {
    applyAtmosphere(view, sky, renderLibrary(atmosphere, {
      atmosphere_sun: ['f64', 'f64', 'f64', 'f64', 'u32'],
      atmosphere_scatter: ['f64', 'f64', 'f64', 'f64', 'f64', 'f64', 'u32', 'u32'],
      atmosphere_haze: ['f64', 'f64', 'u32'],
    }));
  }
}
