// Bakes what each horizontal probe ray reflects, using main.kern for the light.
//
// grid = {nx, nz, step, x0, z0}. Probe (ix, iz) stands at world
// (x0 + ix*step, z0 + iz*step) and is cell iz*nx + ix. samples holds 8
// directions per cell, each [distance, absolute roof height, albedo r, g, b],
// with distance 0 for no hit. The result holds [wall r, g, b, roof height]
// per sample, all zero for no hit.
export const signatures = {
  reflections_lit: ['f64', 'f64', 'f64', 'f64'],
  reflections_radiance: ['f64', 'u32', 'f64', 'f64', 'f64', 'u32'],
};

// The sun's azimuth (about 123 degrees) lies between directions 2 and 3.
const SUN_DIRECTIONS = [[2, 0.27], [3, 0.73]];
const DIRECTIONS = Array.from({length: 8}, (_, k) => [Math.cos((k * Math.PI) / 4), Math.sin((k * Math.PI) / 4)]);

export function bakeReflections(api, {nx, nz, step, x0, z0}, samples) {
  const count = nx * nz * 8;
  if (samples.length !== count * 5) throw Error(`reflections: expected ${count * 5} floats, got ${samples.length}`);
  const out = new Float32Array(count * 4);
  const cell = (v, n) => Math.min(n - 1, Math.max(0, Math.round(v)));
  for (let i = 0; i < count; i++) {
    const distance = samples[i * 5], roof = samples[i * 5 + 1];
    if (!(distance > 0)) continue;
    const c = i >> 3, k = i & 7;
    // Look for sun blockers from the probe just in front of the facade.
    const back = Math.max(0, distance - step / 2);
    const ix = cell(((c % nx) * step + DIRECTIONS[k][0] * back) / step, nx);
    const iz = cell((Math.floor(c / nx) * step + DIRECTIONS[k][1] * back) / step, nz);
    let lit = 0;
    for (const [s, weight] of SUN_DIRECTIONS) {
      const o = ((iz * nx + ix) * 8 + s) * 5;
      lit += weight * api.reflections_lit(roof, samples[o + 1], samples[o]);
    }
    for (let channel = 0; channel < 3; channel++) {
      out[i * 4 + channel] = api.reflections_radiance(k, distance, samples[i * 5 + 2 + channel], lit, channel);
    }
    out[i * 4 + 3] = roof;
  }
  return out;
}
