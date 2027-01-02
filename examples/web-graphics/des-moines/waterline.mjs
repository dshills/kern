import {MathUtils} from 'three/webgpu';

// Spans of the Center Street Dam, west to east: start, width and northward
// slope. Same aerial control points as damZ in main.kern.
export const damSpans = [
  [82, 16, 11 / 16],
  [98, 17, 7 / 17],
  [115, 30, 4 / 30],
  [145, 36, 1 / 9],
];
// Height of the pool above the dam, as in main.kern. The river below is at 0.
export const poolLevel = 1.18;
// There is one mirror for both levels. Use the level under the camera and
// change over just before the crest, where the spillway fills the view.
export function mirrorLevel({x, z}) {
  const d = damSpans.reduce((d, [a, w, k]) => d + MathUtils.clamp(x - a, 0, w) * k, z + 443);
  return poolLevel * (1 - MathUtils.smoothstep(d, -6, -2));
}

// Kern emits bridge supports as upright unit boxes scaled in metres.
// Read the submerged shafts before replacing the original soffit material.
// Avoid copying bridgeSpans into the renderer, including its turns-to-radians
// conversion. The local X and Z columns give width and streamwise length.
export function pierFootprint(matrix) {
  const m = matrix.elements;
  const x = m[12], z = m[14];
  const level = mirrorLevel({x, z});
  // Ignore collars and pointed cutwaters. Only the shaft continues up
  // through the bearing level, four metres above the river.
  const halfHeight = Math.abs(m[5]) * 0.5;
  if (m[13] - halfHeight >= level || m[13] + halfHeight < level + 4) return null;
  return {x, z, width: Math.hypot(m[0], m[2]), length: Math.hypot(m[8], m[10]),
    yaw: Math.atan2(m[8], m[10])};
}
