// Weathered concrete for bridge piers, arches and decks. Kern (main.kern)
// bakes the masks and chooses the sizes. TSL projects them in world space.
import * as T from 'three/webgpu';
import {float, fwidth, mix, smoothstep, texture, vec2, vec3} from 'three/tsl';

export const signatures = {
  weather_size: ['u32'],
  weather_texel: ['u32', 'u32', 'u32'],
  weather_length: ['f64', 'u32'],
};

const maps = new WeakMap();

/** The seamless RGBA mask of this library instance, baked on first use. */
export function weatherMap(api) {
  let map = maps.get(api);
  if (map) return map;
  const size = api.weather_size();
  const data = new Uint8Array(size * size * 4);
  const texels = new DataView(data.buffer);
  for (let y = 0; y < size; y++)
    for (let x = 0; x < size; x++)
      texels.setUint32((y * size + x) * 4, api.weather_texel(x, y), true);
  map = new T.DataTexture(data, size, size, T.RGBAFormat, T.UnsignedByteType);
  map.wrapS = map.wrapT = T.RepeatWrapping;
  map.magFilter = T.LinearFilter;
  map.minFilter = T.LinearMipmapLinearFilter;
  map.generateMipmaps = true;
  map.anisotropy = 8;
  map.userData.lengths = Object.fromEntries(['tile', 'joint', 'lift', 'seam', 'grime']
    .map((name, i) => [name, api.weather_length(i)]));
  map.needsUpdate = true;
  // A disposed map is baked again on the next request.
  map.addEventListener('dispose', () => maps.delete(api));
  maps.set(api, map);
  return map;
}

// Coverage of lines `period` apart. A line thinner than a pixel fades by its
// share of the pixel instead of shimmering.
function joint(coordinate, period, width) {
  const cells = coordinate.div(period);
  const distance = cells.sub(cells.add(0.5).floor()).abs().mul(period);
  const pixel = fwidth(coordinate).max(0.0001);
  const half = pixel.max(width).mul(0.5);
  return smoothstep(half.sub(pixel.mul(0.5)), half.add(pixel.mul(0.5)), distance).oneMinus()
    .mul(float(width).div(pixel).min(1));
}

/**
 * Weather a concrete colour.
 * @param map weatherMap(api)
 * @param baseColor TSL vec3, linear albedo of clean concrete
 * @param worldPosition TSL vec3, metres, y up
 * @param worldNormal TSL vec3, world space
 * @param waterY TSL float, height of the water below this surface
 * @returns TSL vec3, linear albedo
 */
export function weatheredConcrete(map, baseColor, worldPosition, worldNormal, waterY) {
  const {tile, joint: spacing, lift, seam, grime: reach} = map.userData.lengths;
  const n = worldNormal.normalize();
  // Triplanar weights, sharpened so that a wall shows mostly one projection.
  const raw = n.abs().pow(vec3(6));
  const weight = raw.div(raw.x.add(raw.y).add(raw.z));
  const wall = smoothstep(0.45, 0.8, n.y.abs()).oneMinus();
  const sample = (uv) => texture(map, uv.div(tile));
  const alongX = sample(vec2(worldPosition.z, worldPosition.y));
  const alongZ = sample(vec2(worldPosition.x.add(tile * 0.37), worldPosition.y));
  const level = sample(worldPosition.xz);
  const masks = alongX.mul(weight.x).add(level.mul(weight.y)).add(alongZ.mul(weight.z));
  // Flat faces hold no runoff or drips.
  const upright = alongX.mul(weight.x).add(alongZ.mul(weight.z))
    .div(weight.x.add(weight.z).max(0.001));
  const mottling = masks.b;
  const height = worldPosition.y.sub(waterY);

  const lifts = joint(height, lift, seam).mul(wall);
  const uprights = joint(worldPosition.z, spacing, seam).mul(weight.x)
    .add(joint(worldPosition.x, spacing, seam).mul(weight.z)).mul(wall);
  const seams = lifts.max(uprights);
  // Water leaks from each lift joint: strongest just below it, then drying.
  const below = height.div(lift).fract();
  const runoff = upright.r.mul(below.mul(below).mul(0.7).add(0.3)).mul(wall);
  // The grime edge wanders with the mottling. Below it the face stays wet.
  const edge = height.add(mottling.sub(0.5).mul(0.9)).add(upright.r.mul(-0.25));
  const grime = smoothstep(0.05, reach, edge).oneMinus();
  const wet = smoothstep(0.08, 0.32, height.add(mottling.sub(0.5).mul(0.25))).oneMinus();

  let color = baseColor.mul(mottling.mul(0.34).add(0.83));
  color = mix(color, color.mul(vec3(0.5, 0.48, 0.43)), runoff.mul(0.8));
  color = mix(color, vec3(0.19, 0.075, 0.025), upright.a.mul(wall).mul(0.55));
  color = color.mul(masks.g.mul(0.55).oneMinus()).mul(seams.mul(0.42).oneMinus());
  color = mix(color, mix(vec3(0.05, 0.052, 0.03), vec3(0.095, 0.08, 0.05), mottling), grime.mul(0.78));
  return color.mul(wet.mul(0.45).oneMinus()).max(0);
}
