// Des Moines presets. Libraries are instantiated only for enabled effects.
import {renderLibrary} from '../render/runtime.mjs';
import {applyAtmosphere} from '../render/atmosphere/index.mjs';
import atmosphere from '../render/atmosphere/kern.mod';

import {applyMaterials, signatures as materialTypes} from '../render/materials/index.mjs';
import materials from '../render/materials/kern.mod';

import {applyLighting, contactOcclusion, signatures as lightTypes} from '../render/lighting/index.mjs';
import lighting from '../render/lighting/kern.mod';

import {applyVolume, bakeVolume} from '../render/illumination/index.mjs';
import {roofField} from '../render/illumination/field.mjs';
import {signatures as probeTypes} from '../render/probes/index.mjs';
import {signatures as diffuseTypes} from '../render/irradiance/index.mjs';
import {signatures as reflectionTypes} from '../render/reflections/index.mjs';
import probes from '../render/probes/kern.mod';
import irradiance from '../render/irradiance/kern.mod';
import reflections from '../render/reflections/kern.mod';
import {cloudSky, signatures as cloudTypes} from '../render/clouds/index.mjs';
import clouds from '../render/clouds/kern.mod';
import {valleyLight} from '../render/volume/index.mjs';
import {signatures as volumeTypes} from '../render/volume/policy.mjs';
import volume from '../render/volume/kern.mod';
import {Color} from 'three/webgpu';

function illuminate(surfaces) {
  const start = performance.now();
  const grid = {nx: 160, nz: 96, step: 12, x0: -1536, z0: -624, ground: 10,
    sun: {x: -0.535, y: 0.176, z: 0.826}};
  // Roof triangles have separate vertices from their walls. Match the
  // survey's decimetre x/z coordinates to recover the facade material.
  const {geometry, colors} = surfaces;
  const {position, facade} = geometry.attributes;
  const palette = colors.map(rgb => new Color(rgb).toArray());
  const key = i => Math.round(position.getX(i) * 10) * 65536 + Math.round(position.getZ(i) * 10);
  const styles = new Map();
  for (let i = 0; i < position.count; i++) {
    const code = Math.round(facade.getZ(i));
    if (code > 0) styles.set(key(i), code > 20 ? code - 20 : code);
  }
  const field = roofField(grid, geometry, i => palette[styles.get(key(i))] ?? palette[0]);
  const {map, hits} = bakeVolume(grid, field, {
    probes: renderLibrary(probes, probeTypes),
    irradiance: renderLibrary(irradiance, diffuseTypes),
    reflections: renderLibrary(reflections, reflectionTypes),
  });
  applyVolume(surfaces, grid, map);
  surfaces.probes = {cells: grid.nx * grid.nz, hits, ms: performance.now() - start};
}

const modes = ['classic', 'illumination', 'lighting', 'materials', 'atmosphere', 'volumetric', 'all'];

export function configureRender(view, renderer, sky, mode, surfaces, time) {
  if (!modes.includes(mode)) throw Error('Unknown render mode: ' + mode);
  if (mode === 'all' || mode === 'materials') applyMaterials(surfaces, renderLibrary(materials, materialTypes));
  if (mode === 'all' || mode === 'illumination') illuminate(surfaces);
  const effects = {};
  if (mode === 'all' || mode === 'volumetric') {
    const api = renderLibrary(clouds, cloudTypes);
    effects.cloudLayer = (ray, sun, skyColor) => cloudSky(api, ray, sun, time, skyColor);
    effects.scatter = valleyLight(renderLibrary(volume, volumeTypes), surfaces.geometry,
      view.get(7).position.clone().normalize());
  }
  if (effects.cloudLayer || mode === 'atmosphere') {
    applyAtmosphere(view, sky, renderLibrary(atmosphere, {
      atmosphere_sun: ['f64', 'f64', 'f64', 'f64', 'u32'],
      atmosphere_scatter: ['f64', 'f64', 'f64', 'f64', 'f64', 'f64', 'u32', 'u32'],
      atmosphere_haze: ['f64', 'f64', 'u32'],
    }), {cloudLayer: effects.cloudLayer});
  }
  if (mode === 'all' || mode === 'lighting') {
    const api = renderLibrary(lighting, lightTypes);
    applyLighting(view, renderer, api);
    effects.contacts = (depth, camera) => contactOcclusion(depth, camera, api);
  }
  return effects;
}
