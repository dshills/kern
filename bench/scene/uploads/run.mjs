// Runs one workload through the scene host and a direct renderer. Works in
// Node with the stubs of stub.mjs, and in a browser.
import {openScene} from '../../../examples/web-graphics/scene-session.mjs';
import {directFrame} from '../../../examples/web-graphics/direct/frame.mjs';
import {createRenderer} from '../../../examples/web-graphics/direct/renderer.mjs';
import {createMeter} from './meter.mjs';

export const FRAMES = 60, BACKENDS = ['webgl2','webgpu'], WIDTH = 640, HEIGHT = 480;
// The order is that of main.kern.
export const WORKLOADS = [
  ['still','Static','Nothing changes'],
  ['camera','Static','Only the camera moves'],
  ['resend','Static','Scene sends the same mesh again'],
  ['transform','Rigid','Mesh, new node transform'],
  ['rebake','Rigid','Mesh, moved vertices sent'],
  ['batch-node','Rigid','256 instances, new node transform'],
  ['batch-all','Rigid','256 instances, all matrices change'],
  ['batch-one','Rigid','256 instances, one matrix changes'],
  ['bump-whole','Partial','Bump moves, one mesh'],
  ['bump-patches','Partial','Bump moves, 64 patches'],
  ['hole','Partial','Hole moves, only indices change'],
].map(([name,group,title]) => ({name,group,title}));

const IDENTITY = new Float32Array([1,0,0,0, 0,1,0,0, 0,0,1,0, 0,0,0,1]);
function same(words, data) {
  const other = new Uint32Array(data.buffer,data.byteOffset,data.length);
  return words?.length === other.length && words.every((x,i) => x === other[i]);
}

function add(total, sent) {
  for (const [key,value] of Object.entries(sent)) {
    if (typeof value === 'object') add(total[key] ??= {},value);
    else total[key] = (total[key] ?? 0)+value;
  }
  return total;
}
export const geometryBytes = ({vertices,indices}) => vertices.bytes+indices.bytes;

// Yields each committed frame of a workload. The pointer selects it.
export function* frames(wasm, name) {
  const workload = WORKLOADS.findIndex(w => w.name === name);
  if (workload < 0) throw Error('Unknown workload '+name);
  const session = openScene(wasm);
  try {
    for (let tick = 0; tick <= FRAMES; tick++) {
      const step = session.step({width:WIDTH,height:HEIGHT,delta:tick && 1/64,...!tick && {pointer:[workload,0]}});
      step.commit();
      yield {tick,wire:step.bytes,registry:session.registry};
    }
  } finally { session.dispose(); }
}

// The tests use tamper to change a registry behind the renderer's back.
export async function measure(wasm, name, backend, {canvas, tamper}) {
  let expected, drawn;
  // Reuse must never show old data: each draw has to read exactly what the
  // scene holds now.
  const meter = createMeter(({vertices,indices,instances,indexCount,instanceCount}) => {
    const {node,geometry,instances:count} = expected.draws[drawn++];
    if (!same(vertices,geometry.vertices) || !same(indices,geometry.indices) || !same(instances,node.matrices ?? IDENTITY) ||
        indexCount !== geometry.indices.length || instanceCount !== count) throw Error(name+': node '+node.id+' draws stale data');
  });
  const {renderer} = await createRenderer(backend,() => canvas(meter));
  const startup = meter.take();
  const result = {wire:{first:0,rest:0},startup,first:undefined,rest:{},peak:0};
  function draw(registry) {
    expected = directFrame(registry,WIDTH,HEIGHT,backend);
    drawn = 0;
    renderer.draw(expected);
    if (drawn !== expected.draws.length) throw Error(name+': '+drawn+' of '+expected.draws.length+' draws');
    return meter.take();
  }
  try {
    for (const {tick,wire,registry} of frames(wasm,name)) {
      tamper?.(registry,tick);
      const sent = draw(registry);
      result.wire[tick ? 'rest' : 'first'] += wire;
      if (!tick) result.first = sent;
      else {
        add(result.rest,sent);
        result.peak = Math.max(result.peak,geometryBytes(sent));
      }
      if (tick === FRAMES) {
        // A browser reports errors late, and the next draw throws them.
        await new Promise(resolve => setTimeout(resolve,globalThis.document ? 50 : 0));
        const again = draw(registry);
        if (geometryBytes(again)+again.instances.bytes+again.storage) throw Error(name+': drawing twice uploads');
      }
    }
  } finally { renderer.dispose(); }
  return result;
}

export async function measureAll(wasm, backends, platform) {
  const results = {};
  for (const backend of backends) {
    results[backend] = {};
    for (const {name} of WORKLOADS) results[backend][name] = await measure(wasm,name,backend,platform);
  }
  return results;
}
