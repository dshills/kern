import {openScene} from '/web-graphics/scene-session.mjs';
import {directFrame} from '/web-graphics/direct/frame.mjs';
import {createRenderer} from '/web-graphics/direct/renderer.mjs';

const now = () => performance.now();
const equal = (a,b) => a.length === b.length && a.every((x,i) => x === b[i]);

// Independent host blend, following the Wildlife parity test. Outside both timers.
function verify(cpu, pal) {
  if (!equal(cpu.viewProjection,pal.viewProjection)) throw Error('Camera mismatch');
  let worst = 0, count = 0;
  const out = new Float64Array(6);
  for (let id = 30; id < 35; id++) {
    const a = cpu.draws.find(d => d.node.id === id), b = pal.draws.find(d => d.node.id === id);
    const posed = a.geometry.vertices, rest = b.geometry.vertices;
    if (!equal(a.world,b.world) || posed.length !== rest.length || a.skin || !b.skin)
      throw Error('Deer draw mismatch '+id);
    const {joints,weights} = b.skin, {rows} = b.palette;
    for (let v = 0, k = 0; v < rest.length; v += 6, k += 4) {
      count++;
      out.fill(0);
      for (let j = k; j < k+4; j++) {
        if (!weights[j]) continue;
        for (let c = 0; c < 6; c++) {
          const r = joints[j]*12 + (c%3)*4, p = c < 3 ? v : v+3;
          out[c] += weights[j]*(rows[r]*rest[p]+rows[r+1]*rest[p+1]+rows[r+2]*rest[p+2]+(c < 3 ? rows[r+3] : 0));
        }
      }
      const length = Math.hypot(out[3],out[4],out[5]);
      for (let c = 0; c < 6; c++)
        worst = Math.max(worst, Math.abs(posed[v+c]-out[c]/(c < 3 ? 1 : length)));
    }
  }
  if (count !== 6510 || !(worst <= 3e-7)) throw Error('Pose mismatch '+count+' vertices, error '+worst);
  return worst;
}

async function player(mode, width, height, errors) {
  const profile = mode === 'pal' ? 'PAL1' : undefined;
  const {canvas,renderer} = await createRenderer('webgpu', () =>
    Object.assign(document.createElement('canvas'), {width,height}), {profile});
  const device = canvas.getContext('webgpu').getConfiguration().device;
  const {vendor,architecture,description,isFallbackAdapter} = device.adapterInfo;
  if (isFallbackAdapter !== false || /swiftshader|llvmpipe/i.test([vendor,architecture,description].join(' ')))
    throw Error('Hardware WebGPU required');
  device.addEventListener('uncapturederror', e => errors.push(e.error.message));
  device.lost.then(info => { if (info.reason !== 'destroyed') errors.push('Device lost '+info.message); });

  // Observe checked()'s existing fences. Return the original promise unchanged.
  const queue = device.queue, done = queue.onSubmittedWorkDone.bind(queue);
  let fences;
  queue.onSubmittedWorkDone = () => {
    const start = now(), promise = done();
    promise.then(() => fences.push(now()-start), () => {});
    return promise;
  };
  let frame, before, after;
  function plan(candidate) {
    before = now();
    frame = directFrame(candidate,width,height,renderer.backend,{profile,shadow:true});
    after = now();
    return true;
  }
  const bytes = await (await fetch('/'+mode+'.wasm')).arrayBuffer();
  const session = openScene(bytes,{profile,preflight:plan});
  return {
    adapter:{vendor,architecture,description,isFallbackAdapter},
    get frame() { return frame; },
    get camera() { return session.registry.camera; },
    async step(input) {
      fences = [];
      const timing = {};
      const start = now();
      const stage = session.step(input,timing);
      if (!profile) plan(stage.candidate);
      const planned = now();
      const ticket = await renderer.prepare(frame);
      const ready = now();
      try { ticket.validate(); stage.commit(); } catch (e) { ticket.discard(); throw e; }
      const committed = now();
      await ticket.submit();
      const end = now();
      if (!frame.shadow || stage.bytes <= 16 || fences.length !== 2) throw Error('Missing shadow, update or fence');
      return {inputMs:timing.input, generationMs:timing.generation, validationMs:timing.validation,
        stepMs:planned-start-(after-before), directFrameMs:after-before, prepareMs:ready-planned,
        commitMs:committed-ready, submitMs:end-committed, totalMs:end-start,
        prepareFenceMs:fences[0], submitFenceMs:fences[1]};
    },
    dispose() { session.dispose(); renderer.dispose(); },
  };
}

export async function run({width,height,delta,warm,count}) {
  globalThis.TESTING = true; // Enable scene-session timing hooks in this isolated page.
  const errors = [], pairs = [];
  const cpu = await player('cpu',width,height,errors), pal = await player('pal',width,height,errors);
  try {
    if (JSON.stringify(cpu.adapter) !== JSON.stringify(pal.adapter)) throw Error('Different adapters');
    let maxPoseError = 0, changedPoses = 0, previous;
    for (let tick = 0; tick <= warm+count; tick++) {
      const input = {width,height,delta,eye:cpu.camera?.eye,target:cpu.camera?.target};
      const pair = {tick, first:tick%2 ? 'cpu' : 'pal'};
      for (const mode of tick%2 ? ['cpu','pal'] : ['pal','cpu'])
        pair[mode] = await (mode === 'cpu' ? cpu : pal).step(input);
      maxPoseError = Math.max(maxPoseError,verify(cpu.frame,pal.frame));
      const rows = pal.frame.draws.find(d => d.node.id === 30).palette.rows;
      if (tick > warm && !equal(previous,rows)) changedPoses++;
      previous = rows.slice();
      if (errors.length) throw Error(errors.join('\n'));
      if (tick > warm) pairs.push(pair);
    }
    if (!changedPoses) throw Error('No measured animation');
    return {adapter:cpu.adapter, isolated:crossOriginIsolated, changedPoses, maxPoseError, pairs};
  } finally {
    cpu.dispose();
    pal.dispose();
  }
}
