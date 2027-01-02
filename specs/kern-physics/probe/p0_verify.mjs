// P0 independent full-state trace verification harness.
//
// Builds native and wasm32 reference runners from the untouched original
// specs/kern-physics/probe/ring.kern, runs all 18 reference cases on both
// targets, checks original 194-double parity, within-target repeatability,
// cross-target full-state agreement, sensitive-case reporting, and
// fault-injection tests against trace_compare.mjs.
//
// Usage:
//   node specs/kern-physics/probe/p0_verify.mjs [--kern=dist/physics-study/kern] [--out-dir=dist/physics-study/p0]

import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { openLibrary } from '../../../examples/wasm64/host.mjs';
import {
  DEFAULT_TOLERANCE,
  TRACE_HEADER_BYTES,
  compareTraces,
  formatDiffEntry,
  mutateTraceBytes,
  parseTrace,
  summarizeRingTrace,
  validateTrace,
} from './trace_compare.mjs';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const REPO_ROOT = path.resolve(__dirname, '../../..');

const SEED = 42n;
const STABLE_GROUPS = [
  { strength: 1, pieces: 21, largest: 5, stepsList: [400, 800, 1600, 3200] },
  { strength: 2, pieces: 12, largest: 12, stepsList: [400, 800, 1600, 3200] },
  { strength: 3, pieces: 1, largest: 64, stepsList: [400, 800, 1600, 3200] },
];
const SENSITIVE_GROUP = {
  strength: 1.75,
  stepsList: [400, 800, 1600, 3200, 6400, 12800],
};

function parseArgs(argv) {
  const opts = {
    kernBin: 'dist/physics-study/kern',
    outDir: 'dist/physics-study/p0',
  };
  for (const arg of argv) {
    if (arg.startsWith('--kern=')) {
      opts.kernBin = path.resolve(arg.slice('--kern='.length));
    } else if (arg.startsWith('--out-dir=')) {
      opts.outDir = path.resolve(arg.slice('--out-dir='.length));
    } else if (arg === '-h' || arg === '--help') {
      console.log('Usage: node specs/kern-physics/probe/p0_verify.mjs [--kern=dist/physics-study/kern] [--out-dir=dist/physics-study/p0]');
      process.exit(0);
    } else {
      throw new Error(`Unknown argument: ${arg}`);
    }
  }
  return opts;
}

function runCmd(cmd, args, cwd = REPO_ROOT) {
  return execFileSync(cmd, args, {
    cwd,
    encoding: 'utf8',
    maxBuffer: 64 * 1024 * 1024,
  });
}

function caseTag(strength, steps) {
  return `s${String(strength).replace('.', 'p')}_n${steps}`;
}

function verifyLegacy194Parity(lib, legacyBase, traceBytes, strength, steps) {
  const stride = 194;
  const count = 64;
  const size = (steps + 1) * stride;
  const raw = lib.view(legacyBase, 8 * size, 8);
  const frames = new Float64Array(raw.buffer, raw.byteOffset, size);
  frames.fill(NaN);
  lib.call('simulate', legacyBase, steps, strength, SEED);
  assert(frames.every(Number.isFinite), `legacy simulate produced non-finite value for ${strength}x/${steps}`);

  const trace = parseTrace(traceBytes);
  const { dv, bytes } = trace;
  const { pRelOffset, brokenRelOffset } = trace.layout;
  assert.equal(trace.header.frameCount, steps + 1);

  let maxPosDiff = 0;
  let maxEnergyDiff = 0;
  let maxMomDiff = 0;

  for (let t = 0; t <= steps; t++) {
    const legAt = t * stride;
    const off = TRACE_HEADER_BYTES + t * trace.header.frameBytes;
    for (let i = 0; i < count; i++) {
      const lx = frames[legAt + 3 * i];
      const ly = frames[legAt + 3 * i + 1];
      const lb = frames[legAt + 3 * i + 2];
      const tx = dv.getFloat64(off + pRelOffset + 24 * i, true);
      const ty = dv.getFloat64(off + pRelOffset + 24 * i + 8, true);
      const tz = dv.getFloat64(off + pRelOffset + 24 * i + 16, true);
      const tb = bytes[off + brokenRelOffset + i];

      assert.equal(lb, tb, `legacy broken mismatch at tick ${t}, link ${i}`);
      assert.equal(tz, 0, `planar ring z != 0 at tick ${t}, node ${i}`);
      const dx = Math.abs(lx - tx);
      const dy = Math.abs(ly - ty);
      maxPosDiff = Math.max(maxPosDiff, dx, dy);
      assert.equal(lx, tx, `legacy x bit mismatch at tick ${t}, node ${i}`);
      assert.equal(ly, ty, `legacy y bit mismatch at tick ${t}, node ${i}`);
    }
    const legEnergy = frames[legAt + 192];
    const legMom = frames[legAt + 193];
    const trEnergy =
      dv.getFloat64(off + 8, true) + dv.getFloat64(off + 16, true) + dv.getFloat64(off + 24, true);
    const trMom = Math.hypot(
      dv.getFloat64(off + 32, true),
      dv.getFloat64(off + 40, true),
      dv.getFloat64(off + 48, true)
    );
    maxEnergyDiff = Math.max(maxEnergyDiff, Math.abs(legEnergy - trEnergy));
    maxMomDiff = Math.max(maxMomDiff, Math.abs(legMom - trMom));
    assert(
      Math.abs(legEnergy - trEnergy) <= 1e-12,
      `legacy energy diff ${Math.abs(legEnergy - trEnergy)} at tick ${t}`
    );
    assert(
      Math.abs(legMom - trMom) <= 1e-14,
      `legacy momentum diff ${Math.abs(legMom - trMom)} at tick ${t}`
    );
  }
  return { maxPosDiff, maxEnergyDiff, maxMomDiff };
}

function runInjectedDifferenceTests(baseTraceBytes, outDir) {
  const results = [];
  const baseTrace = parseTrace(baseTraceBytes);

  // Locate a link that is intact at tick 100 and a link that breaks during the run.
  let intactLinkAt100 = -1;
  let brokenLink = -1;
  let brokenLinkFirstTick = -1;
  const { linkCount, frameCount } = baseTrace.header;
  const { brokenRelOffset } = baseTrace.layout;

  for (let j = 0; j < linkCount; j++) {
    const flag100 = baseTrace.bytes[baseTrace.frameOffset(100) + brokenRelOffset + j];
    const flagEnd = baseTrace.bytes[baseTrace.frameOffset(frameCount - 1) + brokenRelOffset + j];
    if (flag100 === 0 && flagEnd === 0 && intactLinkAt100 === -1) {
      intactLinkAt100 = j;
    }
    if (flagEnd === 1 && brokenLink === -1) {
      brokenLink = j;
      for (let f = 0; f < frameCount; f++) {
        if (baseTrace.bytes[baseTrace.frameOffset(f) + brokenRelOffset + j] === 1) {
          brokenLinkFirstTick = f;
          break;
        }
      }
    }
  }
  assert(intactLinkAt100 >= 0, 'Expected at least one surviving link in 1x/400 fixture');
  assert(brokenLink >= 0 && brokenLinkFirstTick > 0, 'Expected at least one broken link in 1x/400 fixture');

  function record(name, passed, detail) {
    results.push({ name, passed, detail });
    assert(passed, `Injected test "${name}" failed: ${detail}`);
  }

  // 1. Injected early/spurious broken flag (monotonic valid trace, wrong discrete state)
  {
    const bad = mutateTraceBytes(baseTraceBytes, {
      kind: 'broken_from',
      frame: 100,
      id: intactLinkAt100,
      value: 1,
    });
    const cmp = compareTraces(baseTraceBytes, bad);
    const ok =
      !cmp.ok &&
      cmp.firstDiff?.kind === 'discrete' &&
      cmp.firstDiff?.tick === 100 &&
      cmp.firstDiff?.field === 'broken' &&
      cmp.firstDiff?.id === intactLinkAt100 &&
      cmp.firstDiff?.expected === 0 &&
      cmp.firstDiff?.actual === 1;
    record('injected_spurious_break_flag', ok, formatDiffEntry(cmp.firstDiff));
  }

  // 2. Injected missed break (suppress a real break from its break tick onward)
  {
    const bad = mutateTraceBytes(baseTraceBytes, {
      kind: 'broken_from',
      frame: brokenLinkFirstTick,
      id: brokenLink,
      value: 0,
    });
    const cmp = compareTraces(baseTraceBytes, bad);
    const ok =
      !cmp.ok &&
      cmp.firstDiff?.kind === 'discrete' &&
      cmp.firstDiff?.tick === brokenLinkFirstTick &&
      cmp.firstDiff?.field === 'broken' &&
      cmp.firstDiff?.id === brokenLink &&
      cmp.firstDiff?.expected === 1 &&
      cmp.firstDiff?.actual === 0;
    record('injected_missed_break_flag', ok, formatDiffEntry(cmp.firstDiff));
  }

  // 3. Injected healed link (single-tick 1 -> 0 after break)
  {
    const healTick = Math.min(frameCount - 1, brokenLinkFirstTick + 1);
    const bad = mutateTraceBytes(baseTraceBytes, {
      kind: 'broken',
      frame: healTick,
      id: brokenLink,
      value: 0,
    });
    const cmp = compareTraces(baseTraceBytes, bad);
    const ok =
      !cmp.ok &&
      cmp.validationError?.side === 'candidate' &&
      cmp.validationError?.field === 'broken' &&
      cmp.validationError?.id === brokenLink &&
      cmp.validationError?.tick === healTick;
    record('injected_healed_link', ok, formatDiffEntry(cmp.firstDiff));
  }

  // 4. Injected invalid flag byte (2)
  {
    const bad = mutateTraceBytes(baseTraceBytes, {
      kind: 'broken',
      frame: 50,
      id: 0,
      value: 2,
    });
    const cmp = compareTraces(baseTraceBytes, bad);
    const ok =
      !cmp.ok &&
      cmp.validationError?.side === 'candidate' &&
      cmp.validationError?.field === 'broken' &&
      cmp.validationError?.tick === 50;
    record('injected_invalid_flag_byte', ok, formatDiffEntry(cmp.firstDiff));
  }

  // 5. Injected changed velocity (above tolerance)
  {
    const bad = mutateTraceBytes(baseTraceBytes, {
      kind: 'v',
      frame: 120,
      id: 5,
      component: 'y',
      delta: 1e-6,
    });
    const cmp = compareTraces(baseTraceBytes, bad);
    const ok =
      !cmp.ok &&
      cmp.firstDiff?.kind === 'continuous' &&
      cmp.firstDiff?.tick === 120 &&
      cmp.firstDiff?.field === 'v' &&
      cmp.firstDiff?.id === 5 &&
      cmp.firstDiff?.component === 'y';
    record('injected_changed_velocity', ok, formatDiffEntry(cmp.firstDiff));
  }

  // 6. Injected changed position (above tolerance)
  {
    const bad = mutateTraceBytes(baseTraceBytes, {
      kind: 'p',
      frame: 80,
      id: 3,
      component: 'x',
      delta: 1e-6,
    });
    const cmp = compareTraces(baseTraceBytes, bad);
    const ok =
      !cmp.ok &&
      cmp.firstDiff?.kind === 'continuous' &&
      cmp.firstDiff?.tick === 80 &&
      cmp.firstDiff?.field === 'p' &&
      cmp.firstDiff?.id === 3 &&
      cmp.firstDiff?.component === 'x';
    record('injected_changed_position', ok, formatDiffEntry(cmp.firstDiff));
  }

  // 7. Injected changed cumulative dissipation `lost`
  {
    const bad = mutateTraceBytes(baseTraceBytes, {
      kind: 'lost',
      frame: frameCount - 1,
      delta: 1e-6,
    });
    const cmp = compareTraces(baseTraceBytes, bad);
    const ok =
      !cmp.ok &&
      cmp.firstDiff?.kind === 'continuous' &&
      cmp.firstDiff?.tick === frameCount - 1 &&
      cmp.firstDiff?.field === 'lost';
    record('injected_changed_lost', ok, formatDiffEntry(cmp.firstDiff));
  }

  // 8. Injected sub-tolerance velocity delta (must PASS continuous check)
  {
    const tiny = mutateTraceBytes(baseTraceBytes, {
      kind: 'v',
      frame: 120,
      id: 5,
      component: 'y',
      delta: 1e-12,
    });
    const cmp = compareTraces(baseTraceBytes, tiny);
    const ok = cmp.ok && !cmp.bitwiseEqual && cmp.maxErrors.v.abs > 5e-13 && cmp.maxErrors.v.abs < 2e-12;
    record('sub_tolerance_velocity_passes', ok, `max_dv=${cmp.maxErrors.v.abs.toExponential(3)} bitwise=${cmp.bitwiseEqual}`);
  }

  // 9. Injected NaN velocity (must FAIL validation)
  {
    const bad = mutateTraceBytes(baseTraceBytes, {
      kind: 'v',
      frame: 50,
      id: 0,
      component: 'z',
      value: Number.NaN,
    });
    const cmp = compareTraces(baseTraceBytes, bad);
    const ok =
      !cmp.ok &&
      cmp.validationError?.kind === 'nonfinite' &&
      cmp.validationError?.tick === 50 &&
      cmp.validationError?.field === 'v' &&
      cmp.validationError?.id === 0 &&
      cmp.validationError?.component === 'z';
    record('injected_nan_velocity', ok, formatDiffEntry(cmp.firstDiff));
  }

  // 10. Injected truncated file (must fail parsing)
  {
    const trunc = mutateTraceBytes(baseTraceBytes, { kind: 'truncate', bytes: baseTraceBytes.byteLength - 16 });
    let threw = false;
    let msg = '';
    try {
      parseTrace(trunc);
    } catch (err) {
      threw = true;
      msg = err.message;
    }
    record('injected_truncated_trace', threw, msg);
  }

  // 11. Minimal uninstrumented lab trace (HAS_DIAGNOSTICS=0) passes in auto mode, fails in require mode
  {
    const labMinimal = mutateTraceBytes(baseTraceBytes, { kind: 'strip_diagnostics' });
    const cmpAuto = compareTraces(baseTraceBytes, labMinimal, { compareDiagnostics: 'auto' });
    const cmpReq = compareTraces(baseTraceBytes, labMinimal, { compareDiagnostics: 'require' });
    const ok = cmpAuto.ok && !cmpAuto.comparedDiagnostics && !cmpReq.ok;
    record(
      'minimal_lab_trace_no_diagnostics',
      ok,
      `auto.ok=${cmpAuto.ok} (diag=${cmpAuto.comparedDiagnostics}), require.ok=${cmpReq.ok}`
    );
  }

  // 12. Common-ticks subset comparison (replay cadence compatibility)
  {
    const subsetFrames = [];
    for (let f = 0; f < frameCount; f += 20) subsetFrames.push(f);
    const sub = mutateTraceBytes(baseTraceBytes, { kind: 'subset_frames', frames: subsetFrames });
    const cmpOk = compareTraces(baseTraceBytes, sub, { commonTicks: true });
    const subBad = mutateTraceBytes(sub, { kind: 'v', frame: 5, id: 2, component: 'x', delta: 1e-6 });
    const cmpBad = compareTraces(baseTraceBytes, subBad, { commonTicks: true });
    const ok =
      cmpOk.ok &&
      cmpOk.framesCompared === subsetFrames.length &&
      !cmpBad.ok &&
      cmpBad.firstDiff?.tick === 100 &&
      cmpBad.firstDiff?.field === 'v' &&
      cmpBad.firstDiff?.id === 2;
    record(
      'common_ticks_subset_comparison',
      ok,
      `ok.frames=${cmpOk.framesCompared}, bad=${formatDiffEntry(cmpBad.firstDiff)}`
    );
  }

  // 13. CLI end-to-end exit code checks for trace_compare.mjs
  {
    const cliDir = path.join(outDir, 'fault-cli');
    mkdirSync(cliDir, { recursive: true });
    const refPath = path.join(cliDir, 'ref.ktr');
    const okPath = path.join(cliDir, 'ok.ktr');
    const badVelPath = path.join(cliDir, 'bad_vel.ktr');
    const badFlagPath = path.join(cliDir, 'bad_flag.ktr');
    writeFileSync(refPath, baseTraceBytes);
    writeFileSync(okPath, baseTraceBytes);
    writeFileSync(
      badVelPath,
      mutateTraceBytes(baseTraceBytes, { kind: 'v', frame: 120, id: 5, component: 'y', delta: 1e-6 })
    );
    writeFileSync(
      badFlagPath,
      mutateTraceBytes(baseTraceBytes, { kind: 'broken_from', frame: 100, id: intactLinkAt100, value: 1 })
    );

    const compareCli = path.join(__dirname, 'trace_compare.mjs');
    runCmd(process.execPath, [compareCli, refPath, okPath]);

    let badVelFailed = false;
    try {
      runCmd(process.execPath, [compareCli, refPath, badVelPath]);
    } catch (err) {
      badVelFailed = err.status === 1;
    }

    let badFlagFailed = false;
    try {
      runCmd(process.execPath, [compareCli, refPath, badFlagPath]);
    } catch (err) {
      badFlagFailed = err.status === 1;
    }
    record(
      'cli_exit_codes',
      badVelFailed && badFlagFailed,
      `match=0, bad_vel_exit1=${badVelFailed}, bad_flag_exit1=${badFlagFailed}`
    );
  }

  // Copies a trace and edits its header fields in place.
  const withHeader = (bytes, edit) => {
    const copy = Uint8Array.from(bytes);
    edit(new DataView(copy.buffer));
    return copy;
  };

  // 14. 'report' mode excuses discrete differences but never continuous ones
  {
    const flagOnly = mutateTraceBytes(baseTraceBytes, {
      kind: 'broken_from',
      frame: 100,
      id: intactLinkAt100,
      value: 1,
    });
    const both = mutateTraceBytes(flagOnly, { kind: 'v', frame: 120, id: 5, component: 'y', delta: 1e-6 });
    const cmpFlag = compareTraces(baseTraceBytes, flagOnly, { discreteMode: 'report' });
    const cmpBoth = compareTraces(baseTraceBytes, both, { discreteMode: 'report' });
    const ok =
      cmpFlag.ok &&
      !cmpFlag.discreteOk &&
      cmpFlag.firstBrokenDiff?.tick === 100 &&
      !cmpBoth.ok &&
      !cmpBoth.continuousOk &&
      cmpBoth.firstContinuousDiff?.tick === 120;
    record('report_mode_keeps_continuous', ok, `flag_only.ok=${cmpFlag.ok}, flag_and_velocity.ok=${cmpBoth.ok}`);
  }

  // 15. Common-tick overlap must include stepped state, not just the initial condition
  {
    const even = mutateTraceBytes(baseTraceBytes, { kind: 'subset_frames', frames: [0, 2, 4] });
    const odd = mutateTraceBytes(baseTraceBytes, { kind: 'subset_frames', frames: [0, 1, 3] });
    const later = mutateTraceBytes(baseTraceBytes, { kind: 'subset_frames', frames: [0, 1, 4] });
    const zeroOnly = compareTraces(even, odd, { commonTicks: true });
    const stepped = compareTraces(even, later, { commonTicks: true });
    const ok = !zeroOnly.ok && zeroOnly.firstDiff?.field === 'tick' && stepped.ok && stepped.framesCompared === 2;
    record('common_ticks_needs_stepped_state', ok, formatDiffEntry(zeroOnly.firstDiff));
  }

  // 16. Header dt and strength compare relatively, even far below the old 1e-15 absolute floor
  {
    const compareField = (offset, a, b) =>
      compareTraces(
        withHeader(baseTraceBytes, (dv) => dv.setFloat64(offset, a, true)),
        withHeader(baseTraceBytes, (dv) => dv.setFloat64(offset, b, true)),
        { checkHeaderMeta: true }
      );
    const dtBad = compareField(32, 1e-16, 2e-16);
    const dtRounded = compareField(32, 1e-16, 1e-16 * (1 + 1e-15));
    const strengthBad = compareField(40, 1e-16, 2e-16);
    const ok =
      !dtBad.ok && dtBad.firstDiff?.component === 'dt' && dtRounded.ok &&
      !strengthBad.ok && strengthBad.firstDiff?.component === 'meta';
    record('header_scalars_compare_relatively', ok, formatDiffEntry(dtBad.firstDiff));
  }

  // 17. Energy drift is null, not a perfect 0, when a trace carries no diagnostics
  {
    const bare = summarizeRingTrace(mutateTraceBytes(baseTraceBytes, { kind: 'strip_diagnostics' }));
    const full = summarizeRingTrace(baseTraceBytes);
    const ok = bare.peakEnergyRel === null && full.peakEnergyRel > 0 && bare.finalMask === full.finalMask;
    record('uninstrumented_energy_is_null', ok, `bare=${bare.peakEnergyRel}, full=${full.peakEnergyRel}`);
  }

  // 18. Invalid programmatic options throw instead of silently changing the policy
  {
    const invalid = [
      { absTol: Number.NaN },
      { absTol: -1 },
      { relTol: Number.POSITIVE_INFINITY },
      { relTol: '1e-9' },
      { discreteMode: 'reprot' },
      { compareDiagnostics: 'required' },
      { commonTicks: 'false' },
      { checkHeaderMeta: 1 },
      { checkMonotonicDamage: 'no' },
      { absTolerance: 1e-10 },
    ];
    for (const options of invalid) {
      assert.throws(() => compareTraces(baseTraceBytes, baseTraceBytes, options), TypeError, JSON.stringify(options));
    }
    record('invalid_options_throw', true, `${invalid.length} invalid option sets rejected`);
  }

  // 19. A zero-frame trace is a validation failure, not a crash
  {
    const empty = mutateTraceBytes(baseTraceBytes, { kind: 'subset_frames', frames: [] });
    const cmp = compareTraces(empty, empty);
    const cmpCommon = compareTraces(baseTraceBytes, empty, { commonTicks: true });
    assert.throws(() => summarizeRingTrace(empty), /no frames/);
    const ok =
      !cmp.ok &&
      cmp.validationError?.field === 'frame_count' &&
      cmp.validationError?.side === 'reference' &&
      cmpCommon.validationError?.side === 'candidate';
    record('zero_frame_trace_rejected', ok, formatDiffEntry(cmp.firstDiff));
  }

  // 20. CLI exit codes for the same policies
  {
    const cliDir = path.join(outDir, 'fault-cli');
    const compareCli = path.join(__dirname, 'trace_compare.mjs');
    const ref = path.join(cliDir, 'ref.ktr');
    const status = (...args) => spawnSync(process.execPath, [compareCli, ...args], { encoding: 'utf8' }).status;
    const got = [
      status(ref, path.join(cliDir, 'bad_flag.ktr'), '--discrete-mode=report'),
      status(ref, path.join(cliDir, 'bad_vel.ktr'), '--discrete-mode=report', '--json'),
      status(ref, ref, '--abs-tol='),
      status(ref, ref, '--rel-tol=-1'),
    ];
    record('cli_policy_exit_codes', got.join() === '0,1,2,2', `exits=${got.join()}`);
  }

  return results;
}

function main() {
  const opts = parseArgs(process.argv.slice(2));
  const tracesDir = path.join(opts.outDir, 'traces');
  mkdirSync(tracesDir, { recursive: true });

  const gitHead = runCmd('git', ['rev-parse', 'HEAD']).trim();
  const gitDirtyProbe = runCmd('git', ['status', '--short', 'specs/kern-physics']).trim();

  const ringKern = path.join(__dirname, 'ring.kern');
  const ringTraceKern = path.join(__dirname, 'ring_trace.kern');
  const ringTraceWasmKern = path.join(__dirname, 'ring_trace_wasm.kern');
  const ringTraceNativeKern = path.join(__dirname, 'ring_trace_native.kern');
  const checkMjs = path.join(__dirname, 'check.mjs');

  const origWasm = path.join(opts.outDir, 'ring-orig.wasm');
  const traceWasm = path.join(opts.outDir, 'ring-trace.wasm');
  const traceNative = path.join(opts.outDir, 'ring-trace-native');

  // 1. Build standalone original ring.kern -> wasm32 and run untouched check.mjs.
  runCmd(opts.kernBin, ['build', '--target=wasm32', '--opt=release', '-o', origWasm, ringKern]);
  const origCheckOut = runCmd(process.execPath, [checkMjs, origWasm]);

  // 2. Build wasm32 trace module (ring.kern + ring_trace.kern + ring_trace_wasm.kern)
  //    and verify untouched check.mjs gives identical output on it.
  runCmd(opts.kernBin, [
    'build',
    '--target=wasm32',
    '--opt=release',
    '-o',
    traceWasm,
    ringKern,
    ringTraceKern,
    ringTraceWasmKern,
  ]);
  const traceWasmCheckOut = runCmd(process.execPath, [checkMjs, traceWasm]);
  assert.equal(traceWasmCheckOut, origCheckOut, 'check.mjs output changed when trace exports were added');

  // 3. Build native trace CLI (ring.kern + ring_trace.kern + ring_trace_native.kern).
  runCmd(opts.kernBin, [
    'build',
    '--opt=release',
    '-o',
    traceNative,
    ringKern,
    ringTraceKern,
    ringTraceNativeKern,
  ]);

  // 4. Open wasm32 library and reserve buffers for legacy 194-double and full KPHYSTR1 traces.
  const wasmBytes = readFileSync(traceWasm);
  const lib = openLibrary(
    wasmBytes,
    {
      simulate: ['usize', 'usize', 'f64', 'u64'],
      trace_bytes_needed: ['usize'],
      simulate_trace: ['usize', 'usize', 'usize', 'f64', 'u64'],
    },
    'wasm32',
    {
      simulate: null,
      trace_bytes_needed: 'usize',
      simulate_trace: 'usize',
    }
  );

  const maxTraceBytes = lib.call('trace_bytes_needed', 12800);
  assert.equal(maxTraceBytes, 64 + 12801 * 3192);
  assert.equal(lib.call('trace_bytes_needed', 0), 0, 'trace_bytes_needed(0) must return 0');
  const traceBase = lib.reserve(maxTraceBytes);
  const legacyBase = lib.reserve(8 * 194 * 12801);

  // Preflight check: undersized buffer must return 0 and leave destination bytes untouched.
  {
    const sentinel = lib.view(traceBase, 64, 8);
    sentinel.fill(0xa5);
    assert.equal(lib.call('simulate_trace', traceBase, 32, 400, 1.0, SEED), 0);
    assert(sentinel.every((b) => b === 0xa5), 'undersized simulate_trace modified destination buffer');
  }

  function runWasmTrace(strength, steps) {
    const needed = lib.call('trace_bytes_needed', steps);
    const view = lib.view(traceBase, needed, 8);
    view.fill(0xff); // poison buffer before call
    const written = lib.call('simulate_trace', traceBase, needed, steps, strength, SEED);
    assert.equal(written, needed, `wasm32 simulate_trace returned ${written}, expected ${needed}`);
    return new Uint8Array(view.slice());
  }

  function runNativeTrace(strength, steps, outPath) {
    runCmd(traceNative, [outPath, String(strength), String(steps), String(SEED)]);
    return new Uint8Array(readFileSync(outPath));
  }

  const allRows = [];
  let trace1x400Ref = null;

  // 5. Run all 12 stable cases on native & wasm32.
  for (const group of STABLE_GROUPS) {
    let prevWasmSummary = null;
    let prevNativeSummary = null;

    for (const steps of group.stepsList) {
      const tag = caseTag(group.strength, steps);
      const nativePath = path.join(tracesDir, `native_${tag}.ktr`);
      const wasmPath = path.join(tracesDir, `wasm32_${tag}.ktr`);

      const nativeBytes = runNativeTrace(group.strength, steps, nativePath);
      const wasmBytesOut = runWasmTrace(group.strength, steps);
      writeFileSync(wasmPath, wasmBytesOut);

      if (group.strength === 1 && steps === 400) trace1x400Ref = nativeBytes;

      assert(validateTrace(parseTrace(nativeBytes)).ok, `native trace validation failed for ${tag}`);
      assert(validateTrace(parseTrace(wasmBytesOut)).ok, `wasm32 trace validation failed for ${tag}`);

      const legacyParity = verifyLegacy194Parity(lib, legacyBase, wasmBytesOut, group.strength, steps);

      const nativeSummary = summarizeRingTrace(nativeBytes);
      const wasmSummary = summarizeRingTrace(wasmBytesOut);

      for (const [targetName, s] of [
        ['native', nativeSummary],
        ['wasm32', wasmSummary],
      ]) {
        assert.equal(s.pieces, group.pieces, `${targetName} ${tag} pieces mismatch`);
        assert.equal(s.largestNodes, group.largest, `${targetName} ${tag} largest mismatch`);
        assert(s.peakMomentum < 1e-10, `${targetName} ${tag} momentum ${s.peakMomentum}`);
        assert(s.peakEnergyRel !== null && s.peakEnergyRel < 0.005, `${targetName} ${tag} energy_rel ${s.peakEnergyRel}`);
        assert(s.peakIntactXError < 3e-6, `${targetName} ${tag} intact_x_error ${s.peakIntactXError}`);
        if (group.strength === 3) {
          assert.equal(s.finalMask, 0n, `${targetName} ${tag} expected zero breaks`);
        }
      }

      if (prevNativeSummary) {
        assert.equal(nativeSummary.finalMask, prevNativeSummary.finalMask, `native mask changed across dt at ${tag}`);
        assert.equal(wasmSummary.finalMask, prevWasmSummary.finalMask, `wasm32 mask changed across dt at ${tag}`);
        if (group.strength === 3) {
          assert(nativeSummary.peakIntactXError < 0.26 * prevNativeSummary.peakIntactXError);
          assert(wasmSummary.peakIntactXError < 0.26 * prevWasmSummary.peakIntactXError);
        }
      }
      prevNativeSummary = nativeSummary;
      prevWasmSummary = wasmSummary;

      const cross = compareTraces(nativeBytes, wasmBytesOut, {
        ...DEFAULT_TOLERANCE,
        discreteMode: 'exact',
        compareDiagnostics: 'require',
        checkHeaderMeta: true,
      });
      assert(cross.ok, `Native vs wasm32 mismatch on stable fixture ${tag}: ${formatDiffEntry(cross.firstDiff)}`);

      allRows.push({
        category: 'stable',
        strength: group.strength,
        steps,
        nativeSummary,
        wasmSummary,
        legacyParity,
        cross,
        nativePath,
        wasmPath,
      });
    }
  }

  // 6. Run all 6 intentionally sensitive cases (1.75x) on native & wasm32.
  const sensitiveRows = [];
  for (const steps of SENSITIVE_GROUP.stepsList) {
    const strength = SENSITIVE_GROUP.strength;
    const tag = caseTag(strength, steps);
    const nativePath = path.join(tracesDir, `native_${tag}.ktr`);
    const wasmPath = path.join(tracesDir, `wasm32_${tag}.ktr`);

    const nativeBytes = runNativeTrace(strength, steps, nativePath);
    const wasmBytesOut = runWasmTrace(strength, steps);
    writeFileSync(wasmPath, wasmBytesOut);

    assert(validateTrace(parseTrace(nativeBytes)).ok, `native trace validation failed for ${tag}`);
    assert(validateTrace(parseTrace(wasmBytesOut)).ok, `wasm32 trace validation failed for ${tag}`);

    const legacyParity = verifyLegacy194Parity(lib, legacyBase, wasmBytesOut, strength, steps);
    const nativeSummary = summarizeRingTrace(nativeBytes);
    const wasmSummary = summarizeRingTrace(wasmBytesOut);

    for (const [targetName, s] of [
      ['native', nativeSummary],
      ['wasm32', wasmSummary],
    ]) {
      assert(s.peakMomentum < 1e-10, `${targetName} ${tag} momentum ${s.peakMomentum}`);
      assert(s.peakEnergyRel !== null && s.peakEnergyRel < 0.005, `${targetName} ${tag} energy_rel ${s.peakEnergyRel}`);
      assert(s.peakIntactXError < 3e-6, `${targetName} ${tag} intact_x_error ${s.peakIntactXError}`);
    }

    // Report differences explicitly without failing on threshold-sensitive fragment identity.
    const cross = compareTraces(nativeBytes, wasmBytesOut, {
      ...DEFAULT_TOLERANCE,
      discreteMode: 'report',
      compareDiagnostics: 'require',
      checkHeaderMeta: true,
    });

    const row = {
      category: 'sensitive',
      strength,
      steps,
      nativeSummary,
      wasmSummary,
      legacyParity,
      cross,
      nativePath,
      wasmPath,
    };
    allRows.push(row);
    sensitiveRows.push(row);
  }

  // 7. Within-target repeatability (1x@1600 -> 2x@1600 -> 1x@1600 in same instance/process).
  const wasmRepA = runWasmTrace(1, 1600);
  runWasmTrace(2, 1600);
  const wasmRepB = runWasmTrace(1, 1600);
  const wasmRepeatCmp = compareTraces(wasmRepA, wasmRepB, { compareDiagnostics: 'require', checkHeaderMeta: true });
  assert(wasmRepeatCmp.ok && wasmRepeatCmp.bitwiseEqual, 'wasm32 repeatability failed bitwise equality');

  const repDir = path.join(opts.outDir, 'repeat');
  mkdirSync(repDir, { recursive: true });
  const natA = path.join(repDir, 'nat_1x_a.ktr');
  const natMid = path.join(repDir, 'nat_2x_mid.ktr');
  const natB = path.join(repDir, 'nat_1x_b.ktr');
  runCmd(traceNative, [
    '--batch',
    natA, '1', '1600', String(SEED),
    natMid, '2', '1600', String(SEED),
    natB, '1', '1600', String(SEED),
  ]);
  const natRepeatCmp = compareTraces(readFileSync(natA), readFileSync(natB), {
    compareDiagnostics: 'require',
    checkHeaderMeta: true,
  });
  assert(natRepeatCmp.ok && natRepeatCmp.bitwiseEqual, 'native repeatability failed bitwise equality');

  // 8. Injected difference tests.
  const injectedTests = runInjectedDifferenceTests(trace1x400Ref, opts.outDir);

  // 9. Emit human-readable report + JSON report.
  const metadata = {
    sourceRevision: gitHead,
    compilerDriver: opts.kernBin,
    optFlags: '--opt=release',
    host: `${os.platform()} ${os.arch()} (${os.release()})`,
    nodeVersion: process.version,
    targetsTested: ['native (host)', 'wasm32'],
    untestedPaths: ['self-hosted kern-self', 'linux x86_64', 'wasm64', 'debug opt'],
    seed: Number(SEED),
    nodes: 64,
    links: 64,
    frameBytes: 3192,
    tolerance: DEFAULT_TOLERANCE,
    tracesDir,
  };

  console.log('=== Kern Physics P0 Full-State Reference & Comparison Report ===');
  console.log(`Source revision : ${metadata.sourceRevision}`);
  console.log(`Compiler driver : ${metadata.compilerDriver} (${metadata.optFlags})`);
  console.log(`Host / Node     : ${metadata.host} / ${metadata.nodeVersion}`);
  console.log(`Targets tested  : ${metadata.targetsTested.join(', ')}`);
  console.log(`Untested paths  : ${metadata.untestedPaths.join(', ')}`);
  console.log(`Tolerance       : abs=${DEFAULT_TOLERANCE.absTol}, rel=${DEFAULT_TOLERANCE.relTol} (exact discrete on stable cases)`);
  console.log(`Legacy check.mjs: PASS (orig wasm32 === trace wasm32, all 18 rows match)`);
  console.log(`Repeatability   : native bitwise=${natRepeatCmp.bitwiseEqual}, wasm32 bitwise=${wasmRepeatCmp.bitwiseEqual} (1x->2x->1x @ 1600)`);
  console.log('');
  console.log(
    'cat       str  steps  first_ms pcs lrg final_mask_native  lost_J     e_rel     mom_SI    x_err_m   nat_vs_wasm  max_dp    max_dv    max_dlost'
  );
  for (const r of allRows) {
    const ns = r.nativeSummary;
    const m = r.cross.maxErrors;
    const firstStr = ns.firstBreakMs === null ? '-' : ns.firstBreakMs.toFixed(4);
    const statusStr = r.cross.bitwiseEqual
      ? 'BIT-EQ'
      : r.cross.discreteOk && r.cross.continuousOk
        ? 'PASS'
        : r.cross.discreteOk
          ? 'CONT-DIFF'
          : 'DISC-DIFF';
    console.log(
      [
        r.category.padEnd(9),
        String(r.strength).padStart(4),
        String(r.steps).padStart(6),
        firstStr.padStart(8),
        String(ns.pieces).padStart(3),
        String(ns.largestNodes).padStart(3),
        ns.finalMaskHex.padEnd(18),
        ns.finalLost.toFixed(5).padStart(10),
        ns.peakEnergyRel.toExponential(2).padStart(9),
        ns.peakMomentum.toExponential(2).padStart(9),
        ns.peakIntactXError.toExponential(2).padStart(9),
        statusStr.padEnd(12),
        m.p.abs.toExponential(2).padStart(9),
        m.v.abs.toExponential(2).padStart(9),
        m.lost.abs.toExponential(2).padStart(9),
      ].join(' ')
    );
  }

  console.log('');
  console.log('--- Sensitive fixture (strength=1.75) step-refinement & cross-target report ---');
  for (const r of sensitiveRows) {
    const ns = r.nativeSummary;
    const ws = r.wasmSummary;
    const maskMatch = ns.finalMask === ws.finalMask;
    console.log(
      `  steps=${String(r.steps).padStart(5)}: native=(pcs=${ns.pieces}, lrg=${ns.largestNodes}, mask=${ns.finalMaskHex}) ` +
        `wasm32=(pcs=${ws.pieces}, lrg=${ws.largestNodes}, mask=${ws.finalMaskHex}) ` +
        `cross_mask_equal=${maskMatch}` +
        (r.cross.firstBrokenDiff ? ` first_broken_diff=(${formatDiffEntry(r.cross.firstBrokenDiff)})` : '') +
        (r.cross.firstContinuousDiff ? ` first_cont_diff=(${formatDiffEntry(r.cross.firstContinuousDiff)})` : '')
    );
  }

  console.log('');
  console.log(`--- Injected difference & comparator tests (${injectedTests.length}/${injectedTests.length} PASS) ---`);
  for (const t of injectedTests) {
    console.log(`  PASS ${t.name.padEnd(32)} ${t.detail}`);
  }

  const reportPath = path.join(opts.outDir, 'p0_report.json');
  writeFileSync(
    reportPath,
    JSON.stringify(
      {
        metadata,
        repeatability: {
          native: { ok: natRepeatCmp.ok, bitwiseEqual: natRepeatCmp.bitwiseEqual },
          wasm32: { ok: wasmRepeatCmp.ok, bitwiseEqual: wasmRepeatCmp.bitwiseEqual },
        },
        rows: allRows.map((r) => ({
          category: r.category,
          strength: r.strength,
          steps: r.steps,
          nativePath: r.nativePath,
          wasmPath: r.wasmPath,
          nativeSummary: { ...r.nativeSummary, finalMask: r.nativeSummary.finalMaskHex },
          wasmSummary: { ...r.wasmSummary, finalMask: r.wasmSummary.finalMaskHex },
          legacyParity: r.legacyParity,
          cross: r.cross,
        })),
        injectedTests,
        gitStatusSpecs: gitDirtyProbe,
      },
      null,
      2
    )
  );
  console.log('');
  console.log(`Report JSON written to: ${reportPath}`);
  console.log(`Reference traces written to: ${tracesDir}`);
}

main();
