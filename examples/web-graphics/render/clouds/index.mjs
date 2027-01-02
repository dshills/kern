// Sunlit layered clouds for an HDR sky. main.kern chooses the decks, the sun
// colour and the noise, which is baked once per library instance. The shader
// intersects each deck, marches a few steps toward the sun and composites.
import * as T from 'three/webgpu';
import {float, mix, smoothstep, texture, vec2, vec3} from 'three/tsl';

export const signatures = {
  cloud_noise_size: ['u32'],
  cloud_noise: ['f64', 'u32', 'u32', 'u32'],
  cloud_layer: ['f64', 'u32', 'u32'],
  cloud_sunlight: ['f64', 'f64', 'u32'],
};

const EARTH = 6360000;
const maps = new WeakMap();
const properties = ['altitude', 'thickness', 'tile', 'threshold', 'soft', 'extinction', 'opacity', 'windX', 'windZ'];

export function cloudLayers(api) {
  return [0, 1, 2].map((layer) =>
    Object.fromEntries(properties.map((name, i) => [name, api.cloud_layer(layer, i)])));
}

export function noiseTexture(api) {
  let map = maps.get(api);
  if (map) return map;
  const size = api.cloud_noise_size();
  const data = new Uint8Array(size * size * 4);
  for (let y = 0, at = 0; y < size; y++)
    for (let x = 0; x < size; x++)
      for (let c = 0; c < 4; c++) data[at++] = Math.round(api.cloud_noise(x, y, c) * 255);
  map = new T.DataTexture(data, size, size, T.RGBAFormat, T.UnsignedByteType);
  map.wrapS = map.wrapT = T.RepeatWrapping;
  map.magFilter = T.LinearFilter;
  map.minFilter = T.LinearMipmapLinearFilter;
  map.generateMipmaps = true;
  map.anisotropy = 4;
  map.needsUpdate = true;
  maps.set(api, map);
  return map;
}

/** Release the noise texture baked for this library instance. */
export function disposeClouds(api) {
  maps.get(api)?.dispose();
  maps.delete(api);
}

// The same curve as cloud_sunlight, sampled into a ramp so that it follows a
// sun direction that changes on the GPU. Heights run from -0.1 to 0.7.
function sunRamp(api, sunY) {
  const at = (height) => vec3(...[0, 1, 2].map((c) => api.cloud_sunlight(height, c)));
  const heights = [-0.06, 0.01, 0.08, 0.2, 0.36, 0.55];
  let color = at(heights[0]);
  for (let i = 1; i < heights.length; i++)
    color = mix(color, at(heights[i]), sunY.sub(heights[i - 1]).div(heights[i] - heights[i - 1]).clamp(0, 1));
  return color;
}

/**
 * Composite three cloud decks over a sky.
 * @param api WebAssembly exports of main.kern, through renderLibrary
 * @param ray TSL vec3, world direction toward the sky, y up
 * @param sunDir TSL vec3, world direction toward the sun
 * @param time TSL float, seconds
 * @param skyColor TSL vec3, linear HDR radiance behind the clouds
 * @returns TSL vec3, linear HDR radiance
 */
export function cloudSky(api, ray, sunDir, time, skyColor) {
  const map = noiseTexture(api);
  const view = ray.normalize(), sun = sunDir.normalize();
  const up = view.y.max(0);
  const nu = view.dot(sun).clamp(-1, 1);
  const sunlight = sunRamp(api, sun.y);
  const day = smoothstep(-0.1, 0.25, sun.y);
  const henyey = (g) => float(1 - g * g).div(float(1 + g * g).sub(nu.mul(2 * g)).pow(1.5));
  const forward = henyey(0.72), glow = forward.mul(0.09).add(henyey(-0.2).mul(0.18));
  // Skylight on the shaded side: the sky itself, greyed toward cloud blue.
  const skylight = skyColor.mul(0.55).add(vec3(0.2, 0.25, 0.34).mul(day.mul(0.85).add(0.15)));
  // Where the ray drops below the horizon no deck is drawn.
  const horizon = smoothstep(0.045, 0.27, view.y);

  let color = skyColor;
  // Highest first, so that nearer decks cover farther ones.
  for (const [index, layer] of [...cloudLayers(api).entries()].reverse()) {
    const {altitude, thickness, tile, threshold, soft, extinction, opacity, windX, windZ} = layer;
    // Distance to a shell above a curved Earth, without cancellation.
    const reach = altitude * (2 * EARTH + altitude);
    const drop = up.mul(EARTH);
    const distance = float(reach).div(drop.mul(drop).add(reach).sqrt().add(drop));
    // Noise is sampled upwind, so the pattern travels with the wind.
    const drift = vec2(windX, windZ).mul(time).div(tile).fract();
    const uv = view.xz.mul(distance).div(tile).sub(drift).add(vec2(index * 0.37, index * 0.61));
    // Break up the repeating tile at grazing angles with a slower field.
    const weather = texture(map, uv.mul(0.31));
    const warp = weather.ba.sub(0.5).mul(0.14);
    const detail = texture(map, uv.mul(3).add(drift.mul(0.5))).g;
    const cirrus = index === 2;
    const density = (at) => {
      const sample = texture(map, at.add(warp));
      const shape = cirrus ? sample.a : sample.r;
      return smoothstep(threshold - 0.055, threshold + soft + 0.18,
        shape.add(weather.b.sub(0.5).mul(0.55)).sub(detail.mul(cirrus ? 0.05 : 0.08)).add(0.035));
    };
    const here = density(uv);
    // Steps toward the sun through the deck, longer when the sun is low.
    const lean = sun.xz.div(sun.y.max(0.18)).mul(thickness / tile);
    const between = density(uv.add(lean.mul(0.45))).add(density(uv.add(lean)))
      .add(density(uv.add(lean.mul(1.9))).mul(0.6));
    const shade = between.mul(-0.42 * extinction).exp();
    // Thin edges facing the sun scatter forward: the silver lining.
    const rim = here.oneMinus().mul(forward).mul(0.07);
    const direct = sunlight.mul(shade.mul(glow.add(0.54)).add(rim.mul(day)));
    const lit = skylight.mul(here.mul(cirrus ? 0.1 : 0.38).oneMinus()).add(direct);
    // Grazing rays pass through more cloud; far decks dissolve into the sky.
    const path = float(1).div(up.add(0.25)).min(2.5);
    const alpha = here.mul(-extinction).mul(path).exp().oneMinus()
      .mul(opacity * 0.65).mul(horizon).mul(distance.div(-140000).exp());
    color = mix(color, lit, alpha);
  }
  return color;
}
