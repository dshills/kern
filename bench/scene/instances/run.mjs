import {measure, BACKENDS} from '../uploads/run.mjs';
import {stubCanvas} from '../uploads/stub.mjs';
import {timings} from './timing.mjs';

let watching;
function canvas(meter) {
  watching = meter;
  const c = Object.assign(document.createElement('canvas'),{width:640,height:480});
  const get = c.getContext.bind(c);
  let gl;
  c.getContext = (type,...args) => type === 'webgl2' ? gl ??= meter.gl(get(type,...args)) : get(type,...args);
  return c;
}

export async function parity(wasm) {
  const browser = !!globalThis.document;
  const request = globalThis.GPUAdapter?.prototype.requestDevice;
  if (browser && request) GPUAdapter.prototype.requestDevice = async function(...args) {
    return watching.device(await request.apply(this,args));
  };
  try {
    const results = {};
    for (const backend of BACKENDS) {
      const rows = results[backend] = {};
      for (const name of ['batch-node','batch-one','batch-all','resend','spread','resize']) {
        const synthetic = ['resend','spread','resize'].includes(name);
        let initial;
        function tamper(registry,tick) {
          const node = registry.objects.get(3);
          const next = node.matrices.slice();
          if (name === 'resize') {
            initial ??= next;
            node.matrices = initial.slice(0,tick % 2 ? 128*16 : 256*16);
          } else {
            if (name === 'spread') for (const i of [0,73,101,255]) next[i*16+12] += 1;
            node.matrices = next;
          }
        }
        rows[name] = await measure(wasm,synthetic ? 'batch-node' : name,backend,
          {canvas:browser ? canvas : stubCanvas,tamper:synthetic ? tamper : undefined});
      }
    }
    return results;
  } finally {
    if (browser && request) GPUAdapter.prototype.requestDevice = request;
  }
}
export {timings};
