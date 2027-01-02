// Temporal accumulation policy from main.kern. Load the library with
// renderLibrary(bytes, signatures) and pass it to these wrappers.
export const signatures = {
  temporal_jitter: ['f64', 'u32', 'u32'],
  temporal_history_weight: ['f64', 'f64'],
  temporal_discontinuity: ['u32', 'f64', 'f64', 'f64', 'f64'],
};

// [x, y] subpixel offset in pixels for a non-negative frame index.
export function jitter(api, index) {
  return [api.temporal_jitter(index, 0), api.temporal_jitter(index, 1)];
}

export function historyWeight(api, age) {
  return api.temporal_history_weight(age);
}

// dt in seconds, translation in metres, dot of the two camera quaternions,
// fovDelta in degrees.
export function discontinuity(api, dt, translation, dot, fovDelta) {
  return api.temporal_discontinuity(dt, translation, dot, fovDelta) !== 0;
}
