import * as T from 'three/webgpu';
import {
  atan, float, mix, normalWorldGeometry, positionWorld, reflectVector,
  smoothstep, texture3D, vec2, vec3,
} from 'three/tsl';
import {traceProbes} from '../probes/index.mjs';
import {bakeIrradiance} from '../irradiance/index.mjs';
import {bakeReflections} from '../reflections/index.mjs';
import {packProbes} from './field.mjs';

export function bakeVolume(grid, field, api) {
  const rays = traceProbes(api.probes, grid, field);
  const diffuse = bakeIrradiance(api.irradiance, grid, rays);
  const reflected = bakeReflections(api.reflections, grid, rays);
  const {bytes, hits} = packProbes(grid, rays, diffuse, reflected);
  const map = new T.Data3DTexture(bytes, grid.nx, grid.nz, 18);
  map.minFilter = map.magFilter = T.LinearFilter;
  map.needsUpdate = true;
  return {map, hits};
}

// Three interpolates between four adjacent cells and two azimuths. Keep the
// sky outside the grid and where a reflected ray clears the local roof.
export function applyVolume({buildings, glass}, grid, map) {
  const n = normalWorldGeometry;
  const coord = positionWorld.xz.sub(vec2(grid.x0, grid.z0)).div(grid.step);
  const extent = vec2(grid.nx, grid.nz);
  const uv = coord.add(0.5).div(extent);
  const edge = coord.min(extent.sub(1).sub(coord));
  const fade = smoothstep(0, 4, edge.x.min(edge.y)).mul(smoothstep(0.45, 0.9, n.xz.length()));
  const layer = (dir) => {
    const x = dir.xz.length().lessThan(0.0001).select(float(1), dir.x);
    return atan(dir.z, x).div(2 * Math.PI).fract().mul(8).add(0.5);
  };
  const sample = (k) => texture3D(map, vec3(uv, k.div(18)));
  const indirect = sample(layer(n)).rgb.mul(255 / 127);
  const street = smoothstep(grid.ground + 4, grid.ground + 55, positionWorld.y).oneMinus().mul(fade);
  // Occlude the neutral portion of ambient light, then restore the colored
  // component on opaque walls. Leave the directional sun untouched.
  const neutral = indirect.r.min(indirect.g).min(indirect.b).min(1);
  const opaque = street.mul(glass.oneMinus());
  buildings.aoNode = mix(float(1), neutral, opaque.mul(0.78));
  const bounce = buildings.colorNode.mul(indirect.sub(neutral)).mul(opaque).mul(0.42);

  const ray = reflectVector;
  const angle = layer(ray);
  const wall = sample(angle.add(9));
  const distance = sample(angle).a.mul(255);
  const y = positionWorld.y.add(distance.mul(ray.y).div(ray.xz.length().max(0.01)));
  const belowRoof = smoothstep(-3, 3, wall.a.mul(255).sub(y));
  const weight = belowRoof.mul(smoothstep(grid.ground - 3, grid.ground + 2, y))
    .mul(smoothstep(0, grid.step, distance)).mul(fade).mul(glass).mul(0.66);
  const local = wall.rgb.mul(glass).mul(n.dot(ray).abs().oneMinus().pow(3).mul(0.4).add(0.25));
  buildings.emissiveNode = mix(buildings.emissiveNode, local, weight).add(bounce);
  buildings.addEventListener('dispose', () => map.dispose());
  buildings.needsUpdate = true;
}
