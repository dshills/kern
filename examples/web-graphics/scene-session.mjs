import {openLibrary} from '../wasm64/host.mjs';
import {encodeInput, MAX_BYTES, SceneRegistry} from './scene-protocol.mjs';

const args = {scene_version: [], scene_state_bytes: [], scene_output_bytes: [],
  scene_step: ['usize', 'usize', 'usize', 'u32']};
const results = {scene_version: 'u32', scene_state_bytes: 'u32', scene_output_bytes: 'u32', scene_step: 'i32'};

function diagnose(error, code, target) {
  return Object.assign(error, {code, target});
}

function checkPick(pick, registry) {
  if (!pick?.id) return;
  const r = registry.objects.get(pick.id);
  const instance = pick.instance ?? 0xffffffff;
  if (r?.op === 5 ? instance >= r.matrices.length / 16 :
      (r?.op !== 4 && r?.op !== 10) || instance !== 0xffffffff) {
    throw Object.assign(Error('Invalid pick of ID ' + pick.id), {id: pick.id, offset: 32});
  }
}

// One allocation, then one call per step. Keep the last committed CPU scene
// available on failure. A rejected step may already have advanced Wasm state.
export function openScene(bytes, {target = 'wasm32', assets = []} = {}) {
  let code = 'MODULE', library, registry, state, input, output, capacity, buffer;
  try {
    const module = bytes instanceof WebAssembly.Module ? bytes : new WebAssembly.Module(bytes);
    const exports = WebAssembly.Module.exports(module);
    if (exports.length !== 5 || exports.some(({name, kind}) =>
        name === 'memory' ? kind !== 'memory' : kind !== 'function' || !Object.hasOwn(args, name))) {
      throw Error('Expected scene protocol v1 exports');
    }
    library = openLibrary(module, args, target, results);
    code = 'TRAP';
    const version = library.call('scene_version');
    if (version !== 1) {
      code = 'MODULE';
      throw Error('Unsupported scene version ' + version);
    }
    const size = library.call('scene_state_bytes');
    capacity = library.call('scene_output_bytes');
    code = 'MEMORY';
    if (size > MAX_BYTES || capacity < 16 || capacity > MAX_BYTES) {
      throw Error('Invalid scene storage requirements');
    }
    const aligned = Math.max(16, Math.ceil(size / 16) * 16);
    const offset = n => target === 'wasm64' ? BigInt(n) : n;
    state = library.reserve(aligned + 80 + capacity);
    input = state + offset(aligned);
    output = state + offset(aligned + 80);
    // Freshly grown pages are zero-initialized, including application state.
    buffer = library.view(output, capacity, 16).buffer;
    code = 'ASSET';
    registry = new SceneRegistry({assets});
  } catch (error) {
    throw diagnose(error, code, target);
  }

  let tick = 0, setup = true, pending = false, failure;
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
      const bytes = range(input, 80);
      code = 'FRAME';
      const values = {...frame, tick, setup};
      if (typeof TESTING !== 'undefined' && TESTING && timing) timing.input = performance.now();
      encodeInput(bytes, values);
      if (typeof TESTING !== 'undefined' && TESTING && timing) timing.input = performance.now()-timing.input;
      checkPick(values.pick, registry);
      code = 'TRAP';
      if (typeof TESTING !== 'undefined' && TESTING && timing) timing.generation = performance.now();
      const length = library.call('scene_step', state, input, output, capacity);
      if (typeof TESTING !== 'undefined' && TESTING && timing) {
        timing.validation = performance.now();
        timing.generation = timing.validation-timing.generation;
      }
      code = 'MEMORY';
      const data = range(output, capacity);
      code = 'FRAME';
      if (length < 16 || length > capacity) {
        const reason = ['insufficient capacity', 'invalid input', 'application error'][-length - 1];
        throw Error('scene_step returned ' + length + (reason ? ' (' + reason + ')' : ''));
      }
      const staged = registry.stage(data.subarray(0, length));
      if (typeof TESTING !== 'undefined' && TESTING && timing) timing.validation = performance.now()-timing.validation;
      return {...staged, commit() {
        if (failure) throw failure;
        staged.commit();
        pending = false;
        setup = false;
        tick = (tick + 1) >>> 0;
      }};
    } catch (error) {
      failure = diagnose(error, code, target);
      throw failure;
    }
  }
  return {registry, step, dispose() {
    failure ??= diagnose(Error('Disposed scene session'), 'FRAME', target);
    library = buffer = null;
  }};
}
