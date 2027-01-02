// Physically based sky, sun and distance haze. main.kern integrates the
// scattering once into two small tables. The shaders add the phase functions.
import * as T from 'three/webgpu';
import {
  cameraPosition, equirectUV, float, mix, output, positionWorld, positionWorldDirection,
  smoothstep, texture, vec2, vec3, vec4,
} from 'three/tsl';

const WIDTH = 16, HEIGHT = 64;
const G = 0.76; // Forward scattering by aerosol.
const SHOULDER = 0.45;
const luminance = ([r, g, b]) => 0.2126 * r + 0.7152 * g + 0.0722 * b;
const rayleighPhase = (nu) => (3 / (16 * Math.PI)) * (1 + nu * nu);
const miePhase = (nu) =>
  ((3 / (8 * Math.PI)) * (1 - G * G) * (1 + nu * nu)) / ((2 + G * G) * (1 + G * G - 2 * G * nu) ** 1.5);

// The tables cover the cosine of the azimuth from the sun across and the
// square root of the view's upward cosine down. Smooth holds Rayleigh and
// diffuse radiance. Mie omits its phase, which is too sharp to tabulate.
export function scatteringTables(api, {sunY, altitude, aerosol, balance = [1, 1, 1], exposure = 1}) {
  const smooth = new Float32Array(WIDTH * HEIGHT * 4), mie = smooth.slice();
  for (let j = 0, at = 0; j < HEIGHT; j++) {
    const y = (j / (HEIGHT - 1)) ** 2;
    for (let i = 0; i < WIDTH; i++, at += 4) {
      const across = (2 * i) / (WIDTH - 1) - 1;
      const nu = y * sunY + Math.sqrt((1 - y * y) * (1 - sunY * sunY)) * across;
      const term = (c, n) => api.atmosphere_scatter(y, sunY, nu, altitude, aerosol, c, n);
      for (let c = 0; c < 3; c++) {
        const scale = balance[c] * exposure;
        smooth[at + c] = scale * (term(c, 0) * rayleighPhase(nu) + term(c, 2));
        mie[at + c] = scale * term(c, 1);
      }
      smooth[at + 3] = mie[at + 3] = 1;
    }
  }
  return {width: WIDTH, height: HEIGHT, smooth, mie};
}

// The film's sun colour fixes the white balance: the same camera must see
// both it and the sky. Exposure sets the horizon a quarter turn from the sun.
export function calibrate(api, {sunY, altitude, aerosol, sunColor, horizon}) {
  const light = [0, 1, 2].map((c) => api.atmosphere_sun(sunY, altitude, aerosol, c));
  const balance = light.map((t, c) => sunColor[c] / Math.max(t, 1e-3));
  const side = balance.map((b, c) => {
    const term = (n) => api.atmosphere_scatter(0, sunY, 0, altitude, aerosol, c, n);
    return b * (term(0) * rayleighPhase(0) + term(1) * miePhase(0) + term(2));
  });
  // Undo the shoulder, so that the displayed luminance is the one asked for.
  const exposure = horizon / (1 - SHOULDER * horizon) / luminance(side);
  return {light, balance, exposure};
}

function table(data) {
  const half = Uint16Array.from(data, T.DataUtils.toHalfFloat);
  const map = new T.DataTexture(half, WIDTH, HEIGHT, T.RGBAFormat, T.HalfFloatType);
  map.minFilter = map.magFilter = T.LinearFilter;
  map.needsUpdate = true;
  return map;
}

/**
 * Replace the scene's background and fog. Call after the scene's lights are
 * in place and before the first render.
 * @param view createSceneView result
 * @param sky equirectangular HDR texture, kept as the clouds
 * @param api WebAssembly.Instance.exports of main.kern
 */
export function applyAtmosphere(view, sky, api, {
  sun = view.get(7),
  cloudLayer,
  altitude = 300, // Metres above sea level, for the sky only.
  aerosol = 2.5, // Times clean continental air.
  visibility = 14000, // Metres through the haze at street level.
  hazeHeight = 420, // Metres over which the haze thins by 1/e.
  horizon = 0.57, // Scene luminance of the horizon beside the sun.
  edge = [1540, 2040, 2220, 3065], // Map edge fades: |z| from, to, |x| from, to.
} = {}) {
  for (const name of ['atmosphere_sun', 'atmosphere_scatter', 'atmosphere_haze'])
    if (typeof api?.[name] !== 'function') throw Error(`Atmosphere export missing: ${name}`);
  const toward = sun.position.clone().normalize();
  if (!(toward.y > 0 && toward.y < 1)) throw Error('The atmosphere needs a sun above the horizon');
  const sunColor = sun.color.toArray();
  const setting = {sunY: toward.y, altitude, aerosol};
  const {balance, exposure} = calibrate(api, {...setting, sunColor, horizon});
  const tables = scatteringTables(api, {...setting, balance, exposure});
  const smoothMap = table(tables.smooth), mieMap = table(tables.mie);

  const light = vec3(...toward.toArray());
  const flat = new T.Vector2(toward.x, toward.z).normalize();
  // Background and haze share this function, so they meet without a seam.
  function scattering(direction, highest) {
    const y = direction.y.clamp(0, highest);
    const across = direction.xz.div(direction.xz.length().max(1e-4)).dot(vec2(flat.x, flat.y));
    const uv = vec2(
      across.mul(0.5).add(0.5).mul((WIDTH - 1) / WIDTH).add(0.5 / WIDTH),
      y.sqrt().mul((HEIGHT - 1) / HEIGHT).add(0.5 / HEIGHT),
    );
    const nu = direction.dot(light).clamp(-1, 1);
    const phase = nu.mul(nu).add(1).mul((3 * (1 - G * G)) / (8 * Math.PI * (2 + G * G)))
      .div(float(1 + G * G).sub(nu.mul(2 * G)).pow(1.5));
    const aureole = texture(mieMap, uv).level(0).rgb.mul(phase);
    const raw = texture(smoothMap, uv).level(0).rgb.add(aureole);
    const shoulder = raw.dot(vec3(0.2126, 0.7152, 0.0722)).mul(SHOULDER).add(1);
    return {radiance: raw.div(shoulder), aureole: aureole.div(shoulder)};
  }

  const direction = positionWorldDirection;
  const above = scattering(direction, 1);
  const clouds = texture(sky, equirectUV(direction)).rgb.min(2.9).mul(vec3(0.82, 0.9, 1));
  const cover = smoothstep(0, 0.27, direction.y);
  // The chord to the sun keeps its precision where a cosine rounds to 1.
  const radius = direction.sub(light).length().div(0.00465);
  const limb = radius.mul(radius).oneMinus().max(0).sqrt().mul(0.6).add(0.4);
  const disc = smoothstep(0.92, 1.08, radius).oneMinus().mul(limb).mul(38);
  const solar = vec3(...sunColor).mul(disc);
  // Retain the panorama's high-frequency sky detail under the moving decks.
  const background = mix(above.radiance, clouds, cover.mul(cloudLayer ? 0.68 : 1))
    .add(above.aureole.mul(cover).mul(0.45)).add(solar);
  view.scene.backgroundNode = cloudLayer ? cloudLayer(direction, light, background) : background;
  view.scene.backgroundIntensity = 1;

  // Closed-form optical depth through haze that thins exponentially upward.
  const ray = positionWorld.sub(cameraPosition);
  const distance = ray.length().max(1e-3);
  const low = cameraPosition.y.max(0).div(hazeHeight), high = positionWorld.y.max(0).div(hazeHeight);
  const rise = high.sub(low);
  const level = rise.abs().lessThan(0.001);
  const safe = level.select(float(1), rise);
  const mean = level.select(low.negate().exp(), low.negate().exp().sub(high.negate().exp()).div(safe));
  const extinction = vec3(...[0, 1, 2].map((c) => api.atmosphere_haze(visibility, c)));
  const clear = extinction.mul(distance).mul(mean).negate().exp();
  const border = smoothstep(edge[0], edge[1], positionWorld.z.abs())
    .max(smoothstep(edge[2], edge[3], positionWorld.x.abs()));
  const through = clear.mul(border.oneMinus());
  const air = scattering(ray.div(distance), 0.1).radiance;
  view.scene.fogNode = vec4(output.rgb.mul(through).add(air.mul(through.oneMinus())), output.a);

  return {
    exposure, balance,
    dispose() {
      smoothMap.dispose();
      mieMap.dispose();
    },
  };
}
