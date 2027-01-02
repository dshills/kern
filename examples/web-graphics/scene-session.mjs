import {openLibrary} from '../wasm64/host.mjs';
import {encodeInput, MAX_BYTES, SceneRegistry} from './scene-protocol.mjs';
import {commandBytes, summaryBytes, encodeCommand, decodeSummary} from './scene-met1.mjs';
import {encodeControls, telemetry, telemetryBytes} from './scene-orb1.mjs';

const args = {scene_version: [], scene_state_bytes: [], scene_output_bytes: [],
  scene_step: ['usize', 'usize', 'usize', 'u32']};
const results = {scene_version: 'u32', scene_state_bytes: 'u32', scene_output_bytes: 'u32', scene_step: 'i32'};

function diagnose(error, code, target) {
  return Object.assign(error, {code, target});
}

function checkPick(pick, registry, pal) {
  if (!pick?.id) return;
  const r = registry.objects.get(pick.id);
  const instance = pick.instance ?? 0xffffffff;
  if (r?.op === 5 ? instance >= r.matrices.length / 16 :
      (r?.op !== 4 && r?.op !== 10 && !(pal && r?.op === 20)) || instance !== 0xffffffff) {
    throw Object.assign(Error('Invalid pick of ID ' + pick.id), {id: pick.id, offset: 32});
  }
}

// One allocation, then one call per step. Keep the last committed CPU scene
// available on failure. A rejected step may already have advanced Wasm state.
export function openScene(bytes, {target = 'wasm32', assets = [], profile, seed = 42, controlExport, createExtension, preflight} = {}) {
  const met = profile === 'MET1';
  const orb = profile === 'ORB1';
  const pal = profile === 'PAL1';
  const versionExpected = pal ? 4 : orb ? 3 : met ? 2 : 1;
  const inputSize = 80 + (orb ? 16 : met ? commandBytes : 0);
  const prefix = orb ? telemetryBytes : met ? summaryBytes : 0;
  let code = 'MODULE', extension, library, registry, state, input, output, capacity, buffer;
  try {
    if (profile !== undefined && !met && !orb && !pal) throw Error('Unknown scene profile');
    if (pal && typeof preflight !== 'function') throw Error('PAL1 requires renderer preflight');
    const module = bytes instanceof WebAssembly.Module ? bytes : new WebAssembly.Module(bytes);
    const exports = WebAssembly.Module.exports(module);
    // An opted-in scene may accept one u32 control through a separate setter.
    if (controlExport !== undefined && (profile !== undefined || typeof controlExport !== 'string' ||
        !controlExport || controlExport === 'memory' || Object.hasOwn(args, controlExport))) {
      throw Error('Invalid scene control export');
    }
    const signatures = controlExport ? {...args, [controlExport]: ['usize', 'u32']} : args;
    const returns = controlExport ? {...results, [controlExport]: 'i32'} : results;
    if (exports.length !== (controlExport ? 6 : 5) || exports.some(({name, kind}) =>
        name === 'memory' ? kind !== 'memory' : kind !== 'function' || !Object.hasOwn(signatures, name))) {
      throw Error('Expected scene protocol v' + versionExpected + ' exports');
    }
    library = openLibrary(module, signatures, target, returns);
    code = 'TRAP';
    const version = library.call('scene_version');
    if (version !== versionExpected) {
      code = 'MODULE';
      throw Error('Unsupported scene version ' + version);
    }
    const size = library.call('scene_state_bytes');
    capacity = library.call('scene_output_bytes');
    code = 'MEMORY';
    if (size > MAX_BYTES || capacity < 16 + prefix || capacity > MAX_BYTES) {
      throw Error('Invalid scene storage requirements');
    }
    const aligned = Math.max(16, Math.ceil(size / 16) * 16);
    const offset = n => target === 'wasm64' ? BigInt(n) : n;
    // Reserve optional profile scratch space before caching the memory buffer.
    // A later memory.grow would invalidate the scene's views.
    extension = createExtension?.(library, {target});
    state = library.reserve(aligned + inputSize + capacity);
    // Optional app-defined controls live inside the scene's own state.
    // Bind only after all reservations, never during a memory growth.
    extension?.bindState?.(library.view(state, size, 16));
    input = state + offset(aligned);
    output = state + offset(aligned + inputSize);
    // Freshly grown pages are zero-initialized, including application state.
    buffer = library.view(output, capacity, 16).buffer;
    code = 'ASSET';
    registry = new SceneRegistry({assets, profile:pal ? profile : undefined});
  } catch (error) {
    throw diagnose(error, code, target);
  }

  const memoryBytes = buffer.byteLength;
  let tick = 0, setup = true, pending = false, failure, summary, stepMs = 0;
  function range(ptr, size) {
    const view = library.view(ptr, size, 16);
    if (view.buffer !== buffer) throw Error('Scene memory changed after reservation');
    return view;
  }
  function step(frame, timing) {
    if (failure) throw failure;
    if (pending) throw diagnose(Error('Previous scene step is pending'), 'FRAME', target);
    pending = true;
    try {
      code = 'MEMORY';
      const bytes = range(input, inputSize);
      code = 'FRAME';
      const values = {...frame, tick, setup};
      if (typeof TESTING !== 'undefined' && TESTING && timing) timing.input = performance.now();
      const command = met && encodeCommand(bytes, seed, summary, values);
      if (orb) encodeControls(bytes,values.controls);
      encodeInput(bytes.subarray(inputSize-80), values);
      if (typeof TESTING !== 'undefined' && TESTING && timing) timing.input = performance.now()-timing.input;
      checkPick(values.pick, registry, pal);
      if (values.control !== undefined && (!controlExport || !Number.isInteger(values.control) ||
          values.control < 0 || values.control > 0xffffffff)) throw Error('Invalid scene control');
      code = 'TRAP';
      const start = met ? performance.now() : 0;
      if (typeof TESTING !== 'undefined' && TESTING && timing) timing.generation = performance.now();
      if (controlExport && values.control !== undefined &&
          library.call(controlExport, state, values.control) !== 0) {
        code = 'FRAME';
        throw Error('Rejected scene control');
      }
      const length = library.call('scene_step', state, input, output, capacity);
      const elapsed = met ? performance.now() - start : 0;
      if (typeof TESTING !== 'undefined' && TESTING && timing) {
        timing.validation = performance.now();
        timing.generation = timing.validation-timing.generation;
      }
      code = 'MEMORY';
      const data = range(output, capacity);
      code = 'FRAME';
      if (length < prefix + 16 || length > capacity) {
        const reason = ['insufficient capacity', 'invalid input', 'application error'][-length - 1];
        throw Error('scene_step returned ' + length + (reason ? ' (' + reason + ')' : ''));
      }
      const nextSummary = orb ? telemetry(data) : met ? decodeSummary(data, command, summary) : extension?.readSummary?.();
      const staged = registry.stage(data.subarray(prefix, length));
      if (typeof TESTING !== 'undefined' && TESTING && timing) timing.validation = performance.now()-timing.validation;
      // PAL1 preparation must finish before a commit can be offered. Any
      // rejection retires the Wasm session without publishing the candidate.
      if (pal && preflight(staged.candidate) !== true) throw Error('PAL1 preflight rejected');
      return {...staged, bytes:length, commit() {
        if (failure) throw failure;
        try { staged.commit(); }
        catch (error) {
          if (pal) failure = diagnose(error, 'FRAME', target);
          throw error;
        }
        summary = nextSummary;
        stepMs = elapsed;
        pending = false;
        setup = false;
        tick = (tick + 1) >>> 0;
      }};
    } catch (error) {
      failure = diagnose(error, code, target);
      throw failure;
    }
  }
  return {registry, step, extension, memoryBytes, get summary() { return summary; }, get stepMs() { return stepMs; }, dispose() {
    failure ??= diagnose(Error('Disposed scene session'), 'FRAME', target);
    extension?.dispose();
    extension = library = buffer = null;
  }};
}
