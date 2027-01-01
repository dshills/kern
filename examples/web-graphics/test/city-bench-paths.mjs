// Recorded, deterministic camera paths for Des Moines and Metropolis rendering benchmarks.
// Every path is derived from fixed authored waypoints so paired ?cull=0 vs ?cull=1 runs
// traverse identical camera poses across overview, corridor, close-up and river-mirror views.
import {createHash} from 'node:crypto';

const round3 = (n) => Math.round(n * 1000) / 1000;
const round4 = (n) => Math.round(n * 10000) / 10000;
const smoothstep = (u) => u * u * (3 - 2 * u);
const lerp = (a, b, u) => a + (b - a) * u;
const lerpVec3 = (a, b, u) => [
  round3(lerp(a[0], b[0], u)),
  round3(lerp(a[1], b[1], u)),
  round3(lerp(a[2], b[2], u)),
];

// Des Moines Freefall (60 s) deterministic timestamp segments.
// Each segment exercises a distinct culling regime:
// - skyline-approach: wide high approach over downtown rooftops
// - grand-avenue: low street corridor (strong frustum culling of off-axis trees/blocks)
// - tower-climb: ascending bank around 801 Grand
// - river-corridor: low skim over the dam/river under bridges (exercises both view + mirror)
// - capitol-finale: East Village and Iowa State Capitol grounds
export const DES_MOINES_SEGMENTS = [
  {name: 'skyline-approach', start: 1.0, end: 7.0},
  {name: 'grand-avenue', start: 13.5, end: 20.0},
  {name: 'tower-climb', start: 21.0, end: 29.0},
  {name: 'river-corridor', start: 35.5, end: 46.0},
  {name: 'capitol-finale', start: 51.0, end: 59.0},
];

export const DES_MOINES_WARMUP_TIMES = [
  {segment: 'skyline-approach', t: 2.0},
  {segment: 'grand-avenue', t: 15.0},
  {segment: 'tower-climb', t: 23.0},
  {segment: 'river-corridor', t: 37.5},
  {segment: 'river-corridor', t: 42.5},
  {segment: 'capitol-finale', t: 54.0},
];

// Metropolis OrbitControls constraints from examples/web-graphics/metropolis/app.mjs:
// minDistance: 13, maxDistance: 1650, maxPolarAngle: 1.47.
export const METROPOLIS_ORBIT_LIMITS = {
  minDistance: 13,
  maxDistance: 1650,
  maxPolarAngle: 1.47,
};

// Fixed Metropolis camera segments. Every endpoint and interior sample stays strictly
// inside OrbitControls limits so host.focus(eye, target) applies poses without clamping.
export const METROPOLIS_SEGMENTS = [
  {
    name: 'overview-sweep',
    fromEye: [188, 454, 729],
    toEye: [-240, 310, 380],
    fromTarget: [0, 8, 66],
    toTarget: [10, 8, -30],
  },
  {
    name: 'central-bridge-low',
    fromEye: [76, 52, 85],
    toEye: [-88, 36, -210],
    fromTarget: [0, 2, -60],
    toTarget: [12, 4, -340],
  },
  {
    name: 'east-park-canopy',
    fromEye: [122, 26, 74],
    toEye: [148, 38, -175],
    fromTarget: [65, 2, -15],
    toTarget: [35, 4, -295],
  },
  {
    name: 'river-corridor',
    fromEye: [55, 68, -260],
    toEye: [68, 72, 540],
    fromTarget: [0, 2, -420],
    toTarget: [0, 2, 400],
  },
];

export const METROPOLIS_WARMUP_POSES = [
  {segment: 'overview-sweep', eye: [188, 454, 729], target: [0, 8, 66], stepTick: false},
  {segment: 'central-bridge-low', eye: [68, 99, 85], target: [0, 1.5, -60], stepTick: false},
  {segment: 'east-park-canopy', eye: [122, 26, 74], target: [65, 2, -15], stepTick: false},
  {segment: 'river-corridor', eye: [55, 68, -260], target: [0, 2, -420], stepTick: false},
  {segment: 'river-corridor', eye: [68, 72, 540], target: [0, 2, 400], stepTick: false},
  {segment: 'central-bridge-low', eye: [-88, 36, -210], target: [12, 4, -340], stepTick: false},
];

function distributeCounts(total, buckets) {
  const base = Math.floor(total / buckets);
  const extra = total % buckets;
  return Array.from({length: buckets}, (_, i) => base + (i < extra ? 1 : 0));
}

export function buildDesMoinesPath({warmup = 12, frames = 120} = {}) {
  if (!Number.isInteger(warmup) || warmup < 1) throw Error(`Invalid warmup count: ${warmup}`);
  if (!Number.isInteger(frames) || frames < DES_MOINES_SEGMENTS.length) {
    throw Error(`Des Moines requires at least ${DES_MOINES_SEGMENTS.length} frames, got ${frames}`);
  }
  const warmupFrames = Array.from({length: warmup}, (_, i) => {
    const base = DES_MOINES_WARMUP_TIMES[i % DES_MOINES_WARMUP_TIMES.length];
    return {index: i, segment: base.segment, t: round4(base.t)};
  });
  const counts = distributeCounts(frames, DES_MOINES_SEGMENTS.length);
  const measuredFrames = [];
  let index = 0;
  for (let s = 0; s < DES_MOINES_SEGMENTS.length; s++) {
    const seg = DES_MOINES_SEGMENTS[s];
    const count = counts[s];
    for (let i = 0; i < count; i++) {
      const u = count === 1 ? 0.5 : i / (count - 1);
      measuredFrames.push({
        index: index++,
        segment: seg.name,
        t: round4(lerp(seg.start, seg.end, u)),
      });
    }
  }
  const spec = {scene: 'des-moines', version: 1, warmup: warmupFrames, frames: measuredFrames};
  return {...spec, digest: pathDigest(spec)};
}

export function buildMetropolisPath({warmup = 12, frames = 120, stepEvery = 2} = {}) {
  if (!Number.isInteger(warmup) || warmup < 1) throw Error(`Invalid warmup count: ${warmup}`);
  if (!Number.isInteger(frames) || frames < METROPOLIS_SEGMENTS.length) {
    throw Error(`Metropolis requires at least ${METROPOLIS_SEGMENTS.length} frames, got ${frames}`);
  }
  if (!Number.isInteger(stepEvery) || stepEvery < 0) throw Error(`Invalid stepEvery: ${stepEvery}`);
  const warmupFrames = Array.from({length: warmup}, (_, i) => {
    const base = METROPOLIS_WARMUP_POSES[i % METROPOLIS_WARMUP_POSES.length];
    return {
      index: i,
      segment: base.segment,
      eye: [...base.eye],
      target: [...base.target],
      stepTick: false,
    };
  });
  const counts = distributeCounts(frames, METROPOLIS_SEGMENTS.length);
  const measuredFrames = [];
  let index = 0;
  for (let s = 0; s < METROPOLIS_SEGMENTS.length; s++) {
    const seg = METROPOLIS_SEGMENTS[s];
    const count = counts[s];
    for (let i = 0; i < count; i++) {
      const u = count === 1 ? 0.5 : smoothstep(i / (count - 1));
      measuredFrames.push({
        index,
        segment: seg.name,
        eye: lerpVec3(seg.fromEye, seg.toEye, u),
        target: lerpVec3(seg.fromTarget, seg.toTarget, u),
        stepTick: stepEvery > 0 && index % stepEvery === 0,
      });
      index++;
    }
  }
  validateMetropolisPath(warmupFrames);
  validateMetropolisPath(measuredFrames);
  const spec = {scene: 'metropolis', version: 1, stepEvery, warmup: warmupFrames, frames: measuredFrames};
  return {...spec, digest: pathDigest(spec)};
}

export function validateMetropolisPath(frames) {
  const {minDistance, maxDistance, maxPolarAngle} = METROPOLIS_ORBIT_LIMITS;
  for (const frame of frames) {
    const {eye, target} = frame;
    if (!Array.isArray(eye) || eye.length !== 3 || !Array.isArray(target) || target.length !== 3) {
      throw Error(`Invalid Metropolis pose at index ${frame.index}`);
    }
    if (![...eye, ...target].every(Number.isFinite)) {
      throw Error(`Non-finite Metropolis coordinate at index ${frame.index}`);
    }
    const dx = eye[0] - target[0];
    const dy = eye[1] - target[1];
    const dz = eye[2] - target[2];
    const dist = Math.hypot(dx, dy, dz);
    if (dist < minDistance || dist > maxDistance) {
      throw Error(`Metropolis frame ${frame.index} distance ${dist.toFixed(2)} outside [${minDistance}, ${maxDistance}]`);
    }
    const polar = Math.acos(Math.min(1, Math.max(-1, dy / dist)));
    if (polar > maxPolarAngle) {
      throw Error(`Metropolis frame ${frame.index} polar angle ${polar.toFixed(4)} exceeds ${maxPolarAngle}`);
    }
  }
}

export function pathDigest(spec) {
  return createHash('sha256').update(JSON.stringify(spec)).digest('hex').slice(0, 16);
}
