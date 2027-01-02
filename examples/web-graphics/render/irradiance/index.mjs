// Baked street-level indirect light. Kern (main.kern) integrates each sector;
// this file only walks the arrays.

// {name: [result, ...arguments]}, as ../runtime.mjs takes them. Its library
// object and the raw instance exports both work as `api` below.
export const signatures = {
  irradiance_wall_share: ['f64', 'f64', 'f64'],
  irradiance_weight: ['f64', 'i32'],
  irradiance_wall_light: ['f64', 'f64', 'f64', 'f64'],
  irradiance_sector: ['f64', 'f64', 'f64', 'f64'],
};

const DIRECTIONS = 8, STRIDE = 5;

/**
 * samples: nx*nz cells x 8 directions x [distance, roof height, r, g, b].
 * Direction k is (cos(k*PI/4), sin(k*PI/4)) in world x, z. Distance 0 is no hit.
 * Returns nx*nz*8*3 floats: linear RGB received by a vertical surface whose
 * outward normal is direction k, at out[((cell*8)+k)*3]. Open sky is 1,1,1.
 *
 * grid also takes, all optional:
 *   ground    street elevation, in the same datum as roof heights (0)
 *   eye       receiver height above the street, metres (1.5)
 *   sun       {x, y, z} toward the sun, any length. Without it, or with
 *             y <= 0, every wall has brightness `albedo * bounce`
 *   bounce    wall brightness without a sun (1)
 *   skylight  shaded wall brightness with a sun (0.5)
 *   sunlight  added to a wall that faces the sun head-on (1.5)
 * step, x0 and z0 are for the caller's lookup; the bake does not use them.
 */
export function bakeIrradiance(api, grid, samples) {
  const {nx, nz, ground = 0, eye = 1.5, sun, bounce = 1, skylight = 0.5, sunlight = 1.5} = grid;
  if (!Number.isInteger(nx) || !Number.isInteger(nz) || nx < 0 || nz < 0) throw RangeError('bakeIrradiance: bad grid size');
  const cells = nx * nz;
  if (samples.length !== cells * DIRECTIONS * STRIDE) {
    throw RangeError(`bakeIrradiance: expected ${cells * DIRECTIONS * STRIDE} floats, got ${samples.length}`);
  }
  const length = sun ? Math.hypot(sun.x, sun.y, sun.z) : 0;
  const up = length > 0 && sun.y > 0;
  // The wall hit along direction j is taken to face back along -j.
  const light = Array.from({length: DIRECTIONS}, (_, j) => up
    ? api.irradiance_wall_light(
      -(Math.cos(j * Math.PI / 4) * sun.x + Math.sin(j * Math.PI / 4) * sun.z) / length, skylight, sunlight)
    : bounce);
  const weight = Array.from({length: DIRECTIONS}, (_, m) => api.irradiance_weight(m));
  const out = new Float32Array(cells * DIRECTIONS * 3);
  const sector = new Float64Array(DIRECTIONS * 3);
  for (let cell = 0; cell < cells; cell++) {
    for (let j = 0; j < DIRECTIONS; j++) {
      const at = (cell * DIRECTIONS + j) * STRIDE;
      const share = api.irradiance_wall_share(samples[at], samples[at + 1] - ground - eye);
      for (let c = 0; c < 3; c++) sector[j * 3 + c] = api.irradiance_sector(share, samples[at + 2 + c], light[j]);
    }
    for (let k = 0; k < DIRECTIONS; k++) {
      for (let c = 0; c < 3; c++) {
        let sum = 0;
        for (let j = 0; j < DIRECTIONS; j++) sum += weight[(j - k + DIRECTIONS) % DIRECTIONS] * sector[j * 3 + c];
        out[(cell * DIRECTIONS + k) * 3 + c] = sum;
      }
    }
  }
  return out;
}
