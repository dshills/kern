import {openLibrary} from '../../wasm64/host.mjs';

// Expose only the typed scalar entry points of a render module. Check its
// signatures once, before any of its results become shader constants.
export function renderLibrary(bytes, signatures) {
  const params = {}, results = {};
  for (const [name, [result, ...args]] of Object.entries(signatures)) {
    params[name] = args;
    results[name] = result;
  }
  const library = openLibrary(bytes, params, 'wasm32', results);
  return Object.fromEntries(Object.keys(params).map(name => [name, (...args) => library.call(name, ...args)]));
}
