// Reusable KPHYSTR1 full-state trace parser, validator, comparator, and CLI.
//
// Usage as CLI:
//   node specs/kern-physics/probe/trace_compare.mjs <ref.ktr> <cand.ktr> [options]
//
// Options:
//   --abs-tol=<f64>        Absolute continuous tolerance (default: 1e-10)
//   --rel-tol=<f64>        Relative continuous tolerance (default: 1e-9)
//   --discrete-mode=<m>    exact (default) or report (discrete diffs do not fail; continuous diffs still do)
//   --common-ticks         Compare only ticks present in both traces (needs one past tick 0)
//   --ignore-diag          Skip stored/kinetic/momentum even if both set HAS_DIAGNOSTICS
//   --require-diag         Require both traces to set HAS_DIAGNOSTICS and compare them
//   --check-header-meta    Also require header strength and seed to match
//   --allow-monotonic-off  Skip monotonic-damage check during validation
//   --json                 Emit JSON report instead of human-readable text
//
// Exit codes:
//   0  Traces valid and match within policy
//   1  Comparison mismatch or trace validation/parse error
//   2  Invalid CLI usage

import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import path from 'node:path';

export const TRACE_MAGIC = 'KPHYSTR1';
export const TRACE_VERSION = 1;
export const TRACE_HEADER_BYTES = 64;
export const TRACE_FLAG_DIAGNOSTICS = 1;
export const DEFAULT_TOLERANCE = Object.freeze({ absTol: 1e-10, relTol: 1e-9 });

const AXES = ['x', 'y', 'z'];

const COMPARE_OPTIONS = new Set([
  'absTol',
  'relTol',
  'discreteMode',
  'compareDiagnostics',
  'commonTicks',
  'checkHeaderMeta',
  'checkMonotonicDamage',
]);

// Rejects bad options up front: a misspelled mode or key must not silently weaken a comparison.
function resolveCompareOptions(options) {
  for (const key of Object.keys(options)) {
    if (!COMPARE_OPTIONS.has(key)) throw new TypeError(`Unknown compareTraces option: ${key}`);
  }
  const resolved = {
    absTol: options.absTol ?? DEFAULT_TOLERANCE.absTol,
    relTol: options.relTol ?? DEFAULT_TOLERANCE.relTol,
    discreteMode: options.discreteMode ?? 'exact',
    compareDiagnostics: options.compareDiagnostics ?? 'auto',
    commonTicks: options.commonTicks ?? false,
    checkHeaderMeta: options.checkHeaderMeta ?? false,
    checkMonotonicDamage: options.checkMonotonicDamage ?? true,
  };
  for (const key of ['absTol', 'relTol']) {
    if (!Number.isFinite(resolved[key]) || resolved[key] < 0) {
      throw new TypeError(`Invalid ${key}: ${String(resolved[key])} (expected a finite number >= 0)`);
    }
  }
  for (const [key, allowed] of [
    ['discreteMode', ['exact', 'report']],
    ['compareDiagnostics', ['auto', 'require', 'ignore']],
    ['commonTicks', [true, false]],
    ['checkHeaderMeta', [true, false]],
    ['checkMonotonicDamage', [true, false]],
  ]) {
    if (!allowed.includes(resolved[key])) {
      throw new TypeError(`Invalid ${key}: ${String(resolved[key])} (expected ${allowed.join(', ')})`);
    }
  }
  return resolved;
}

export function align8(n) {
  return (n + 7) & ~7;
}

export function expectedFrameBytes(nodeCount, linkCount) {
  return 56 + 48 * nodeCount + align8(linkCount);
}

function toUint8Array(input) {
  if (input instanceof Uint8Array) {
    return new Uint8Array(input.buffer, input.byteOffset, input.byteLength);
  }
  if (input instanceof ArrayBuffer) {
    return new Uint8Array(input);
  }
  if (ArrayBuffer.isView(input)) {
    return new Uint8Array(input.buffer, input.byteOffset, input.byteLength);
  }
  throw new TypeError('Expected Uint8Array, Buffer, or ArrayBuffer');
}

export function parseTrace(input) {
  const bytes = toUint8Array(input);
  if (bytes.byteLength < TRACE_HEADER_BYTES) {
    throw new Error(`Truncated trace header: got ${bytes.byteLength} bytes, need at least ${TRACE_HEADER_BYTES}`);
  }
  const magic = String.fromCharCode(...bytes.subarray(0, 8));
  if (magic !== TRACE_MAGIC) {
    throw new Error(`Bad trace magic: expected "${TRACE_MAGIC}", got ${JSON.stringify(magic)}`);
  }

  const dv = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  const version = dv.getUint32(8, true);
  if (version !== TRACE_VERSION) {
    throw new Error(`Unsupported trace version: expected ${TRACE_VERSION}, got ${version}`);
  }
  const flags = dv.getUint32(12, true);
  if ((flags & ~TRACE_FLAG_DIAGNOSTICS) !== 0) {
    throw new Error(`Unknown trace flags: 0x${flags.toString(16)}`);
  }
  const nodeCount = dv.getUint32(16, true);
  const linkCount = dv.getUint32(20, true);
  const frameCount = dv.getUint32(24, true);
  const reserved = dv.getUint32(28, true);
  if (reserved !== 0) {
    throw new Error(`Non-zero reserved header field: ${reserved}`);
  }

  const dt = dv.getFloat64(32, true);
  const strength = dv.getFloat64(40, true);
  const seed = dv.getBigUint64(48, true);
  const frameBytesBig = dv.getBigUint64(56, true);

  if (!Number.isFinite(dt) || dt <= 0) {
    throw new Error(`Invalid header dt: ${dt}`);
  }
  if (!Number.isFinite(strength)) {
    throw new Error(`Invalid header strength: ${strength}`);
  }

  const expectedStride = expectedFrameBytes(nodeCount, linkCount);
  if (frameBytesBig !== BigInt(expectedStride)) {
    throw new Error(
      `Header frame_bytes mismatch: header=${frameBytesBig}, expected=${expectedStride} (nodes=${nodeCount}, links=${linkCount})`
    );
  }
  const expectedTotal = TRACE_HEADER_BYTES + frameCount * expectedStride;
  if (bytes.byteLength !== expectedTotal) {
    throw new Error(
      `Trace byte length mismatch: got ${bytes.byteLength}, expected ${expectedTotal} (frames=${frameCount}, frame_bytes=${expectedStride})`
    );
  }

  const pRelOffset = 56;
  const vRelOffset = 56 + 24 * nodeCount;
  const brokenRelOffset = 56 + 48 * nodeCount;

  return {
    bytes,
    dv,
    header: {
      magic,
      version,
      flags,
      hasDiagnostics: (flags & TRACE_FLAG_DIAGNOSTICS) !== 0,
      nodeCount,
      linkCount,
      frameCount,
      dt,
      strength,
      seed,
      frameBytes: expectedStride,
    },
    layout: {
      pRelOffset,
      vRelOffset,
      brokenRelOffset,
      padBytes: align8(linkCount) - linkCount,
    },
    frameOffset(frameIndex) {
      if (frameIndex < 0 || frameIndex >= frameCount) {
        throw new RangeError(`Frame index ${frameIndex} out of range 0..${frameCount - 1}`);
      }
      return TRACE_HEADER_BYTES + frameIndex * expectedStride;
    },
    tickAt(frameIndex) {
      return dv.getBigUint64(TRACE_HEADER_BYTES + frameIndex * expectedStride, true);
    },
  };
}

export function readFrameMask(trace, frameIndex) {
  const { linkCount } = trace.header;
  const base = trace.frameOffset(frameIndex) + trace.layout.brokenRelOffset;
  let mask = 0n;
  for (let j = 0; j < linkCount; j++) {
    if (trace.bytes[base + j] !== 0) {
      mask |= 1n << BigInt(j);
    }
  }
  return mask;
}

export function formatMaskHex(mask, linkCount) {
  const hexDigits = Math.max(1, Math.ceil(linkCount / 4));
  return '0x' + mask.toString(16).padStart(hexDigits, '0');
}

export function validateTrace(trace, options = {}) {
  const checkMonotonicDamage = options.checkMonotonicDamage ?? true;
  const { nodeCount, linkCount, frameCount, hasDiagnostics } = trace.header;
  const { pRelOffset, vRelOffset, brokenRelOffset, padBytes } = trace.layout;
  const { dv, bytes } = trace;

  if (frameCount === 0) {
    return {
      ok: false,
      error: {
        kind: 'validation',
        tick: null,
        field: 'frame_count',
        id: null,
        component: null,
        value: 0,
        message: 'Trace has no frames (frame_count must be at least 1)',
      },
    };
  }

  let prevTick = null;
  const prevBroken = checkMonotonicDamage ? new Uint8Array(linkCount) : null;

  for (let f = 0; f < frameCount; f++) {
    const off = TRACE_HEADER_BYTES + f * trace.header.frameBytes;
    const tick = dv.getBigUint64(off, true);
    if (prevTick !== null && tick <= prevTick) {
      return {
        ok: false,
        error: {
          kind: 'validation',
          tick: Number(tick),
          field: 'tick',
          id: f,
          component: null,
          message: `Ticks not strictly increasing at frame ${f}: prev=${prevTick}, curr=${tick}`,
        },
      };
    }
    prevTick = tick;

    const scalars = [
      ['lost', null, dv.getFloat64(off + 8, true)],
      ['stored', null, dv.getFloat64(off + 16, true)],
      ['kinetic', null, dv.getFloat64(off + 24, true)],
      ['momentum', 'x', dv.getFloat64(off + 32, true)],
      ['momentum', 'y', dv.getFloat64(off + 40, true)],
      ['momentum', 'z', dv.getFloat64(off + 48, true)],
    ];
    for (const [field, component, val] of scalars) {
      if (!Number.isFinite(val)) {
        return {
          ok: false,
          error: {
            kind: 'nonfinite',
            tick: Number(tick),
            field,
            id: null,
            component,
            value: val,
            message: `Non-finite ${field}${component ? '.' + component : ''} (${val}) at tick ${tick}`,
          },
        };
      }
      if (!hasDiagnostics && field !== 'lost' && val !== 0) {
        return {
          ok: false,
          error: {
            kind: 'validation',
            tick: Number(tick),
            field,
            id: null,
            component,
            value: val,
            message: `HAS_DIAGNOSTICS is clear but ${field}${component ? '.' + component : ''} is ${val} (expected 0) at tick ${tick}`,
          },
        };
      }
    }

    const pBase = off + pRelOffset;
    const vBase = off + vRelOffset;
    for (let i = 0; i < nodeCount; i++) {
      for (let c = 0; c < 3; c++) {
        const pv = dv.getFloat64(pBase + 24 * i + 8 * c, true);
        if (!Number.isFinite(pv)) {
          return {
            ok: false,
            error: {
              kind: 'nonfinite',
              tick: Number(tick),
              field: 'p',
              id: i,
              component: AXES[c],
              value: pv,
              message: `Non-finite p[${i}].${AXES[c]} (${pv}) at tick ${tick}`,
            },
          };
        }
        const vv = dv.getFloat64(vBase + 24 * i + 8 * c, true);
        if (!Number.isFinite(vv)) {
          return {
            ok: false,
            error: {
              kind: 'nonfinite',
              tick: Number(tick),
              field: 'v',
              id: i,
              component: AXES[c],
              value: vv,
              message: `Non-finite v[${i}].${AXES[c]} (${vv}) at tick ${tick}`,
            },
          };
        }
      }
    }

    const bBase = off + brokenRelOffset;
    for (let j = 0; j < linkCount; j++) {
      const flag = bytes[bBase + j];
      if (flag !== 0 && flag !== 1) {
        return {
          ok: false,
          error: {
            kind: 'validation',
            tick: Number(tick),
            field: 'broken',
            id: j,
            component: null,
            value: flag,
            message: `Invalid broken[${j}] flag byte ${flag} (expected 0 or 1) at tick ${tick}`,
          },
        };
      }
      if (prevBroken !== null && prevBroken[j] === 1 && flag === 0) {
        return {
          ok: false,
          error: {
            kind: 'validation',
            tick: Number(tick),
            field: 'broken',
            id: j,
            component: null,
            value: flag,
            message: `Broken link ${j} healed (1 -> 0) at tick ${tick}`,
          },
        };
      }
      if (prevBroken !== null) prevBroken[j] = flag;
    }

    for (let k = 0; k < padBytes; k++) {
      const padVal = bytes[bBase + linkCount + k];
      if (padVal !== 0) {
        return {
          ok: false,
          error: {
            kind: 'validation',
            tick: Number(tick),
            field: 'pad',
            id: k,
            component: null,
            value: padVal,
            message: `Non-zero padding byte ${padVal} at offset +${k} in tick ${tick}`,
          },
        };
      }
    }
  }

  return { ok: true, error: null };
}

function makePeakTracker() {
  return { abs: 0, rel: 0, tick: 0, id: null, component: null };
}

function updatePeak(tracker, absDiff, relDiff, tick, id, component) {
  if (absDiff > tracker.abs) {
    tracker.abs = absDiff;
    tracker.rel = relDiff;
    tracker.tick = tick;
    tracker.id = id;
    tracker.component = component;
  }
}

function continuousDiff(a, b, absTol, relTol) {
  const absDiff = Math.abs(a - b);
  const scale = Math.max(Math.abs(a), Math.abs(b));
  const limit = absTol + relTol * scale;
  const relDiff = scale > 0 ? absDiff / scale : absDiff;
  return { ok: absDiff <= limit, absDiff, relDiff, limit };
}

export function compareTraces(refInput, candInput, options = {}) {
  const { absTol, relTol, discreteMode, compareDiagnostics, commonTicks, checkHeaderMeta, checkMonotonicDamage } =
    resolveCompareOptions(options);
  const ref = refInput.header ? refInput : parseTrace(refInput);
  const cand = candInput.header ? candInput : parseTrace(candInput);

  const refValid = validateTrace(ref, { checkMonotonicDamage });
  if (!refValid.ok) {
    return {
      ok: false,
      bitwiseEqual: false,
      validationError: { side: 'reference', ...refValid.error },
      firstDiff: { side: 'reference', ...refValid.error },
    };
  }
  const candValid = validateTrace(cand, { checkMonotonicDamage });
  if (!candValid.ok) {
    return {
      ok: false,
      bitwiseEqual: false,
      validationError: { side: 'candidate', ...candValid.error },
      firstDiff: { side: 'candidate', ...candValid.error },
    };
  }

  const rh = ref.header;
  const ch = cand.header;
  if (rh.nodeCount !== ch.nodeCount || rh.linkCount !== ch.linkCount) {
    return {
      ok: false,
      bitwiseEqual: false,
      firstDiff: {
        kind: 'structural',
        tick: null,
        field: 'header',
        id: null,
        component: 'shape',
        expected: { nodeCount: rh.nodeCount, linkCount: rh.linkCount },
        actual: { nodeCount: ch.nodeCount, linkCount: ch.linkCount },
        message: `Shape mismatch: ref=(${rh.nodeCount} nodes, ${rh.linkCount} links), cand=(${ch.nodeCount} nodes, ${ch.linkCount} links)`,
      },
    };
  }

  // Relative only: an absolute floor would hide real differences between very small steps.
  const dtCheck = continuousDiff(rh.dt, ch.dt, 0, 1e-12);
  if (!dtCheck.ok) {
    return {
      ok: false,
      bitwiseEqual: false,
      firstDiff: {
        kind: 'structural',
        tick: null,
        field: 'header',
        id: null,
        component: 'dt',
        expected: rh.dt,
        actual: ch.dt,
        absDiff: dtCheck.absDiff,
        limit: dtCheck.limit,
        message: `Header dt mismatch: ref=${rh.dt}, cand=${ch.dt}`,
      },
    };
  }

  if (checkHeaderMeta) {
    const strCheck = continuousDiff(rh.strength, ch.strength, 0, 1e-12);
    if (!strCheck.ok || rh.seed !== ch.seed) {
      return {
        ok: false,
        bitwiseEqual: false,
        firstDiff: {
          kind: 'structural',
          tick: null,
          field: 'header',
          id: null,
          component: 'meta',
          expected: { strength: rh.strength, seed: rh.seed.toString() },
          actual: { strength: ch.strength, seed: ch.seed.toString() },
          message: `Header metadata mismatch: ref=(strength=${rh.strength}, seed=${rh.seed}), cand=(strength=${ch.strength}, seed=${ch.seed})`,
        },
      };
    }
  }

  let doDiag = false;
  if (compareDiagnostics === 'require') {
    if (!rh.hasDiagnostics || !ch.hasDiagnostics) {
      return {
        ok: false,
        bitwiseEqual: false,
        firstDiff: {
          kind: 'structural',
          tick: null,
          field: 'header',
          id: null,
          component: 'flags',
          expected: TRACE_FLAG_DIAGNOSTICS,
          actual: { refFlags: rh.flags, candFlags: ch.flags },
          message: `Diagnostics required by policy, but flags are ref=${rh.flags}, cand=${ch.flags}`,
        },
      };
    }
    doDiag = true;
  } else if (compareDiagnostics === 'auto') {
    doDiag = rh.hasDiagnostics && ch.hasDiagnostics;
  }

  // Pair frames to compare.
  const pairs = [];
  if (!commonTicks) {
    if (rh.frameCount !== ch.frameCount) {
      return {
        ok: false,
        bitwiseEqual: false,
        firstDiff: {
          kind: 'structural',
          tick: null,
          field: 'header',
          id: null,
          component: 'frame_count',
          expected: rh.frameCount,
          actual: ch.frameCount,
          message: `Frame count mismatch: ref=${rh.frameCount}, cand=${ch.frameCount}`,
        },
      };
    }
    for (let f = 0; f < rh.frameCount; f++) {
      const rt = ref.tickAt(f);
      const ct = cand.tickAt(f);
      if (rt !== ct) {
        return {
          ok: false,
          bitwiseEqual: false,
          firstDiff: {
            kind: 'structural',
            tick: Number(rt),
            field: 'tick',
            id: f,
            component: null,
            expected: Number(rt),
            actual: Number(ct),
            message: `Tick mismatch at frame index ${f}: ref=${rt}, cand=${ct}`,
          },
        };
      }
      pairs.push([f, f, Number(rt)]);
    }
  } else {
    let ri = 0;
    let ci = 0;
    while (ri < rh.frameCount && ci < ch.frameCount) {
      const rt = ref.tickAt(ri);
      const ct = cand.tickAt(ci);
      if (rt === ct) {
        pairs.push([ri, ci, Number(rt)]);
        ri++;
        ci++;
      } else if (rt < ct) {
        ri++;
      } else {
        ci++;
      }
    }
    // Ticks increase strictly, so the last pair tells whether any stepped state overlaps.
    // Tick 0 alone is only the shared initial condition.
    if (pairs.length === 0 || pairs[pairs.length - 1][2] === 0) {
      return {
        ok: false,
        bitwiseEqual: false,
        firstDiff: {
          kind: 'structural',
          tick: null,
          field: 'tick',
          id: null,
          component: null,
          expected: 'at least one common tick after tick 0',
          actual: pairs.length,
          message:
            pairs.length === 0
              ? 'No common ticks found between reference and candidate traces'
              : 'Only tick 0 is common to both traces: no stepped state to compare',
        },
      };
    }
  }

  let bitwiseEqual =
    !commonTicks &&
    ref.bytes.byteLength === cand.bytes.byteLength &&
    Buffer.compare(ref.bytes, cand.bytes) === 0;

  const { nodeCount, linkCount, frameBytes } = rh;
  const { pRelOffset, vRelOffset, brokenRelOffset } = ref.layout;
  const rdv = ref.dv;
  const cdv = cand.dv;
  const rbytes = ref.bytes;
  const cbytes = cand.bytes;

  let firstDiff = null;
  let firstBrokenDiff = null;
  let firstContinuousDiff = null;
  let discreteMismatchTicks = 0;
  let discreteMismatchTotal = 0;
  let continuousMismatchTotal = 0;

  const maxErrors = {
    p: makePeakTracker(),
    v: makePeakTracker(),
    lost: makePeakTracker(),
    stored: makePeakTracker(),
    kinetic: makePeakTracker(),
    momentum: makePeakTracker(),
  };

  function recordContinuous(tick, field, id, component, a, b, tracker) {
    const d = continuousDiff(a, b, absTol, relTol);
    updatePeak(tracker, d.absDiff, d.relDiff, tick, id, component);
    if (!d.ok) {
      continuousMismatchTotal++;
      const entry = {
        kind: 'continuous',
        tick,
        field,
        id,
        component,
        expected: a,
        actual: b,
        absDiff: d.absDiff,
        relDiff: d.relDiff,
        limit: d.limit,
      };
      if (firstContinuousDiff === null) firstContinuousDiff = entry;
      if (firstDiff === null) firstDiff = entry;
    }
  }

  for (let idx = 0; idx < pairs.length; idx++) {
    const [rf, cf, tick] = pairs[idx];
    const ro = TRACE_HEADER_BYTES + rf * frameBytes;
    const co = TRACE_HEADER_BYTES + cf * frameBytes;

    // 1. Discrete broken flags (checked first on each tick, in ascending link ID order).
    let tickBrokenDiffs = 0;
    const rbBase = ro + brokenRelOffset;
    const cbBase = co + brokenRelOffset;
    for (let j = 0; j < linkCount; j++) {
      const rb = rbytes[rbBase + j];
      const cb = cbytes[cbBase + j];
      if (rb !== cb) {
        tickBrokenDiffs++;
        discreteMismatchTotal++;
        const entry = {
          kind: 'discrete',
          tick,
          field: 'broken',
          id: j,
          component: null,
          expected: rb,
          actual: cb,
          absDiff: Math.abs(rb - cb),
          relDiff: null,
          limit: 0,
        };
        if (firstBrokenDiff === null) firstBrokenDiff = entry;
        if (firstDiff === null) firstDiff = entry;
      }
    }
    if (tickBrokenDiffs > 0) discreteMismatchTicks++;

    // 2. Positions p[0..N-1]
    const rpBase = ro + pRelOffset;
    const cpBase = co + pRelOffset;
    for (let i = 0; i < nodeCount; i++) {
      for (let c = 0; c < 3; c++) {
        const off = 24 * i + 8 * c;
        recordContinuous(
          tick,
          'p',
          i,
          AXES[c],
          rdv.getFloat64(rpBase + off, true),
          cdv.getFloat64(cpBase + off, true),
          maxErrors.p
        );
      }
    }

    // 3. Velocities v[0..N-1]
    const rvBase = ro + vRelOffset;
    const cvBase = co + vRelOffset;
    for (let i = 0; i < nodeCount; i++) {
      for (let c = 0; c < 3; c++) {
        const off = 24 * i + 8 * c;
        recordContinuous(
          tick,
          'v',
          i,
          AXES[c],
          rdv.getFloat64(rvBase + off, true),
          cdv.getFloat64(cvBase + off, true),
          maxErrors.v
        );
      }
    }

    // 4. Cumulative dissipation lost
    recordContinuous(
      tick,
      'lost',
      null,
      null,
      rdv.getFloat64(ro + 8, true),
      cdv.getFloat64(co + 8, true),
      maxErrors.lost
    );

    // 5. Optional diagnostics (when both traces provide them)
    if (doDiag) {
      recordContinuous(
        tick,
        'stored',
        null,
        null,
        rdv.getFloat64(ro + 16, true),
        cdv.getFloat64(co + 16, true),
        maxErrors.stored
      );
      recordContinuous(
        tick,
        'kinetic',
        null,
        null,
        rdv.getFloat64(ro + 24, true),
        cdv.getFloat64(co + 24, true),
        maxErrors.kinetic
      );
      for (let c = 0; c < 3; c++) {
        recordContinuous(
          tick,
          'momentum',
          null,
          AXES[c],
          rdv.getFloat64(ro + 32 + 8 * c, true),
          cdv.getFloat64(co + 32 + 8 * c, true),
          maxErrors.momentum
        );
      }
    }
  }

  const lastPair = pairs[pairs.length - 1];
  const finalMaskRef = readFrameMask(ref, lastPair[0]);
  const finalMaskCand = readFrameMask(cand, lastPair[1]);

  const discreteOk = firstBrokenDiff === null;
  const continuousOk = firstContinuousDiff === null;
  // 'report' excuses discrete differences only.
  const ok = continuousOk && (discreteMode === 'report' || discreteOk);

  return {
    ok,
    discreteOk,
    continuousOk,
    bitwiseEqual,
    framesCompared: pairs.length,
    comparedDiagnostics: doDiag,
    tolerance: { absTol, relTol },
    discreteMode,
    firstDiff,
    firstBrokenDiff,
    firstContinuousDiff,
    discreteMismatchTicks,
    discreteMismatchTotal,
    continuousMismatchTotal,
    finalMaskRef: formatMaskHex(finalMaskRef, linkCount),
    finalMaskCand: formatMaskHex(finalMaskCand, linkCount),
    finalMaskEqual: finalMaskRef === finalMaskCand,
    maxErrors,
  };
}

export function summarizeRingTrace(input) {
  const trace = input.header ? input : parseTrace(input);
  const { nodeCount, linkCount, frameCount, dt, strength, seed, hasDiagnostics } = trace.header;
  const { pRelOffset, vRelOffset, brokenRelOffset } = trace.layout;
  const { dv, bytes } = trace;
  if (frameCount === 0) throw new Error('Cannot summarize a trace with no frames');
  const steps = frameCount - 1;
  const w = 200 * Math.sin(Math.PI / nodeCount);

  let mask = 0n;
  let firstBreakTick = null;
  let peakEnergyRel = null; // null: no diagnostics, or no positive initial energy to compare with
  let peakMomentum = 0;
  let peakIntactXError = 0;
  let initialEnergy = null;

  for (let f = 0; f < frameCount; f++) {
    const off = TRACE_HEADER_BYTES + f * trace.header.frameBytes;
    const tick = Number(dv.getBigUint64(off, true));
    let next = 0n;
    for (let j = 0; j < linkCount; j++) {
      const flag = bytes[off + brokenRelOffset + j];
      if (flag !== 0 && flag !== 1) {
        throw new Error(`Invalid broken flag ${flag} at tick ${tick}, link ${j}`);
      }
      if (flag === 1) next |= 1n << BigInt(j);
    }
    if ((next & mask) !== mask) {
      throw new Error(`Broken link healed at tick ${tick}`);
    }
    mask = next;
    if (mask !== 0n && firstBreakTick === null) firstBreakTick = tick;

    const lost = dv.getFloat64(off + 8, true);
    let stored = 0;
    let kinetic = 0;
    let px = 0;
    let py = 0;
    let pz = 0;
    if (hasDiagnostics) {
      stored = dv.getFloat64(off + 16, true);
      kinetic = dv.getFloat64(off + 24, true);
      px = dv.getFloat64(off + 32, true);
      py = dv.getFloat64(off + 40, true);
      pz = dv.getFloat64(off + 48, true);
    } else {
      for (let i = 0; i < nodeCount; i++) {
        const vx = dv.getFloat64(off + vRelOffset + 24 * i, true);
        const vy = dv.getFloat64(off + vRelOffset + 24 * i + 8, true);
        const vz = dv.getFloat64(off + vRelOffset + 24 * i + 16, true);
        kinetic += 0.5 * (vx * vx + vy * vy + vz * vz);
        px += vx;
        py += vy;
        pz += vz;
      }
    }
    const energy = lost + stored + kinetic;
    if (initialEnergy === null) initialEnergy = energy;
    const momMag = Math.hypot(px, py, pz);
    if (hasDiagnostics && initialEnergy > 0) {
      peakEnergyRel = Math.max(peakEnergyRel ?? 0, Math.abs(energy / initialEnergy - 1));
    }
    peakMomentum = Math.max(peakMomentum, momMag);
    if (mask === 0n && nodeCount > 0) {
      const xExact = 1 + Math.sin(w * tick * dt) / w;
      const xActual = dv.getFloat64(off + pRelOffset, true);
      peakIntactXError = Math.max(peakIntactXError, Math.abs(xActual - xExact));
    }
  }

  const bits = mask.toString(2).padStart(linkCount, '0');
  const pieces = Math.max(1, bits.split('1').length - 1);
  const runs = (bits + bits).split('1').map((run) => run.length + 1);
  const largestNodes = Math.min(nodeCount, Math.max(...runs));

  const lastOff = TRACE_HEADER_BYTES + (frameCount - 1) * trace.header.frameBytes;
  const finalLost = dv.getFloat64(lastOff + 8, true);

  return {
    strength,
    steps,
    seed: Number(seed),
    dt,
    firstBreakTick,
    firstBreakMs: firstBreakTick === null ? null : firstBreakTick * dt * 1000,
    pieces,
    largestNodes,
    finalMask: mask,
    finalMaskHex: formatMaskHex(mask, linkCount),
    brokenCount: bits.split('1').length - 1,
    finalLost,
    peakEnergyRel,
    peakMomentum,
    peakIntactXError,
  };
}

// Returns a mutated copy of a KPHYSTR1 trace buffer for fault-injection testing.
export function mutateTraceBytes(input, mutation) {
  const src = toUint8Array(input);
  const copy = new Uint8Array(src.byteLength);
  copy.set(src);
  const trace = parseTrace(copy);
  const { dv, bytes } = trace;

  if (mutation.kind === 'truncate') {
    return copy.subarray(0, mutation.bytes ?? Math.max(0, copy.byteLength - 16));
  }
  if (mutation.kind === 'strip_diagnostics') {
    dv.setUint32(12, trace.header.flags & ~TRACE_FLAG_DIAGNOSTICS, true);
    for (let f = 0; f < trace.header.frameCount; f++) {
      const foff = trace.frameOffset(f);
      dv.setFloat64(foff + 16, 0, true);
      dv.setFloat64(foff + 24, 0, true);
      dv.setFloat64(foff + 32, 0, true);
      dv.setFloat64(foff + 40, 0, true);
      dv.setFloat64(foff + 48, 0, true);
    }
    return copy;
  }
  if (mutation.kind === 'subset_frames') {
    const indices = mutation.frames;
    const stride = trace.header.frameBytes;
    const out = new Uint8Array(TRACE_HEADER_BYTES + indices.length * stride);
    out.set(src.subarray(0, TRACE_HEADER_BYTES), 0);
    const outDv = new DataView(out.buffer, out.byteOffset, out.byteLength);
    outDv.setUint32(24, indices.length, true);
    for (let k = 0; k < indices.length; k++) {
      const srcOff = trace.frameOffset(indices[k]);
      out.set(src.subarray(srcOff, srcOff + stride), TRACE_HEADER_BYTES + k * stride);
    }
    return out;
  }

  const off = trace.frameOffset(mutation.frame);
  if (mutation.kind === 'broken') {
    const pos = off + trace.layout.brokenRelOffset + mutation.id;
    bytes[pos] = mutation.value;
    return copy;
  }
  if (mutation.kind === 'broken_from') {
    for (let f = mutation.frame; f < trace.header.frameCount; f++) {
      const pos = trace.frameOffset(f) + trace.layout.brokenRelOffset + mutation.id;
      bytes[pos] = mutation.value;
    }
    return copy;
  }
  if (mutation.kind === 'p') {
    const comp = AXES.indexOf(mutation.component ?? 'x');
    const pos = off + trace.layout.pRelOffset + 24 * mutation.id + 8 * comp;
    const val = mutation.value !== undefined ? mutation.value : dv.getFloat64(pos, true) + mutation.delta;
    dv.setFloat64(pos, val, true);
    return copy;
  }
  if (mutation.kind === 'v') {
    const comp = AXES.indexOf(mutation.component ?? 'x');
    const pos = off + trace.layout.vRelOffset + 24 * mutation.id + 8 * comp;
    const val = mutation.value !== undefined ? mutation.value : dv.getFloat64(pos, true) + mutation.delta;
    dv.setFloat64(pos, val, true);
    return copy;
  }
  if (mutation.kind === 'lost') {
    const pos = off + 8;
    const val = mutation.value !== undefined ? mutation.value : dv.getFloat64(pos, true) + mutation.delta;
    dv.setFloat64(pos, val, true);
    return copy;
  }
  throw new Error(`Unknown mutation kind: ${mutation.kind}`);
}

export function formatDiffEntry(diff) {
  if (!diff) return 'none';
  if (diff.message) return diff.message;
  const target =
    diff.id !== null && diff.id !== undefined
      ? `${diff.field}[${diff.id}]${diff.component ? '.' + diff.component : ''}`
      : `${diff.field}${diff.component ? '.' + diff.component : ''}`;
  if (diff.kind === 'discrete') {
    return `tick=${diff.tick} ${target}: expected=${diff.expected} actual=${diff.actual} (exact discrete mismatch)`;
  }
  return (
    `tick=${diff.tick} ${target}: expected=${diff.expected} actual=${diff.actual} ` +
    `absDiff=${diff.absDiff.toExponential(3)} limit=${diff.limit.toExponential(3)}`
  );
}

export function formatComparisonReport(result, label = '') {
  const lines = [];
  const head = label ? `[${label}] ` : '';
  const status = result.ok ? 'PASS' : 'FAIL';
  lines.push(`${head}${status} (frames=${result.framesCompared ?? 0}, bitwise=${result.bitwiseEqual}, diag=${result.comparedDiagnostics ?? false})`);
  if (result.firstDiff) {
    lines.push(`  first_diff: ${formatDiffEntry(result.firstDiff)}`);
  }
  if (result.firstBrokenDiff && result.firstBrokenDiff !== result.firstDiff) {
    lines.push(`  first_broken_diff: ${formatDiffEntry(result.firstBrokenDiff)}`);
  }
  if (result.firstContinuousDiff && result.firstContinuousDiff !== result.firstDiff) {
    lines.push(`  first_continuous_diff: ${formatDiffEntry(result.firstContinuousDiff)}`);
  }
  if (result.maxErrors) {
    const m = result.maxErrors;
    const fmtPeak = (p) =>
      p.id === null
        ? `${p.abs.toExponential(3)} (tick ${p.tick})`
        : `${p.abs.toExponential(3)} (tick ${p.tick}, id ${p.id}${p.component ? '.' + p.component : ''})`;
    lines.push(
      `  max_abs: p=${fmtPeak(m.p)} v=${fmtPeak(m.v)} lost=${m.lost.abs.toExponential(3)} (tick ${m.lost.tick})`
    );
    if (result.comparedDiagnostics) {
      lines.push(
        `  max_diag_abs: stored=${m.stored.abs.toExponential(3)} kinetic=${m.kinetic.abs.toExponential(3)} momentum=${m.momentum.abs.toExponential(3)}`
      );
    }
    lines.push(
      `  final_mask: ref=${result.finalMaskRef} cand=${result.finalMaskCand} equal=${result.finalMaskEqual}`
    );
  }
  return lines.join('\n');
}

function runCli(argv) {
  const positional = [];
  const opts = {
    absTol: DEFAULT_TOLERANCE.absTol,
    relTol: DEFAULT_TOLERANCE.relTol,
    discreteMode: 'exact',
    commonTicks: false,
    compareDiagnostics: 'auto',
    checkHeaderMeta: false,
    checkMonotonicDamage: true,
  };
  let json = false;
  // Number('') is 0, so an empty tolerance has to be turned into an invalid one.
  const toleranceArg = (text) => (text.trim() === '' ? Number.NaN : Number(text));

  for (const arg of argv) {
    if (arg.startsWith('--abs-tol=')) {
      opts.absTol = toleranceArg(arg.slice('--abs-tol='.length));
    } else if (arg.startsWith('--rel-tol=')) {
      opts.relTol = toleranceArg(arg.slice('--rel-tol='.length));
    } else if (arg.startsWith('--discrete-mode=')) {
      opts.discreteMode = arg.slice('--discrete-mode='.length);
      if (opts.discreteMode !== 'exact' && opts.discreteMode !== 'report') {
        console.error(`Invalid --discrete-mode: ${opts.discreteMode} (expected exact or report)`);
        process.exit(2);
      }
    } else if (arg === '--common-ticks') {
      opts.commonTicks = true;
    } else if (arg === '--ignore-diag') {
      opts.compareDiagnostics = 'ignore';
    } else if (arg === '--require-diag') {
      opts.compareDiagnostics = 'require';
    } else if (arg === '--check-header-meta') {
      opts.checkHeaderMeta = true;
    } else if (arg === '--allow-monotonic-off') {
      opts.checkMonotonicDamage = false;
    } else if (arg === '--json') {
      json = true;
    } else if (arg === '-h' || arg === '--help') {
      console.log(
        'Usage: node trace_compare.mjs <ref.ktr> <cand.ktr> [--abs-tol=1e-10] [--rel-tol=1e-9] [--common-ticks] [--ignore-diag|--require-diag] [--check-header-meta] [--json]'
      );
      process.exit(0);
    } else if (arg.startsWith('-')) {
      console.error(`Unknown option: ${arg}`);
      process.exit(2);
    } else {
      positional.push(arg);
    }
  }

  if (positional.length !== 2) {
    console.error('Usage: node trace_compare.mjs <ref.ktr> <cand.ktr> [options]');
    process.exit(2);
  }
  if (!Number.isFinite(opts.absTol) || opts.absTol < 0 || !Number.isFinite(opts.relTol) || opts.relTol < 0) {
    console.error('Invalid tolerance values');
    process.exit(2);
  }

  let result;
  try {
    const refBytes = readFileSync(positional[0]);
    const candBytes = readFileSync(positional[1]);
    result = compareTraces(refBytes, candBytes, opts);
  } catch (err) {
    const failure = { ok: false, error: err.message };
    if (json) {
      console.log(JSON.stringify(failure, null, 2));
    } else {
      console.error(`FAIL: ${err.message}`);
    }
    process.exit(1);
  }

  if (json) {
    console.log(JSON.stringify(result, null, 2));
  } else {
    console.log(formatComparisonReport(result, `${path.basename(positional[0])} vs ${path.basename(positional[1])}`));
  }
  process.exit(result.ok ? 0 : 1);
}

const isMain = process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url);
if (isMain) {
  runCli(process.argv.slice(2));
}
