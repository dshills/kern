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

function observeGPU(canvas, errors) {
  const device = canvas.getContext('webgpu').getConfiguration().device;
  const {vendor,architecture,description,isFallbackAdapter} = device.adapterInfo;
  if (isFallbackAdapter !== false || /swiftshader|llvmpipe/i.test([vendor,architecture,description].join(' ')))
    throw Error('Hardware WebGPU required');
  device.addEventListener('uncapturederror', e => errors.push(e.error.message));
  device.lost.then(info => { if (info.reason !== 'destroyed') errors.push('Device lost '+info.message); });

  // Observe checked()'s existing fences. Return the original promise unchanged.
  const queue = device.queue, done = queue.onSubmittedWorkDone.bind(queue);
  let fences, submitted;
  const submit = queue.submit.bind(queue);
  queue.submit = commands => {
    submit(commands);
    submitted = now();
  };
  queue.onSubmittedWorkDone = () => {
    const start = now(), promise = done();
    promise.then(() => fences.push(now()-start), () => {});
    return promise;
  };
  return {
    adapter:{vendor,architecture,description,isFallbackAdapter},
    reset() { fences = []; submitted = undefined; },
    finish(start, committed, end) {
      if (fences.length !== 2 || !(submitted >= committed)) throw Error('Missing WebGPU submission or fence');
      return {apiTotalMs:submitted-start, apiSubmitMs:submitted-committed,
        prepareFenceMs:fences[0], submitFenceMs:fences[1], totalMs:end-start};
    },
  };
}

function observeGL(canvas) {
  const gl = canvas.getContext('webgl2');
  const debug = gl.getExtension('WEBGL_debug_renderer_info');
  const description = debug && gl.getParameter(debug.UNMASKED_RENDERER_WEBGL);
  if (!description || /swiftshader|llvmpipe|software/i.test(description))
    throw Error('Identifiable hardware WebGL 2 required');
  // Sync status can only advance after returning to the browser event loop.
  const {port1,port2} = new MessageChannel();
  return {
    adapter:{vendor:gl.getParameter(debug.UNMASKED_VENDOR_WEBGL),description},
    dispose() { port1.close(); port2.close(); },
    async finish(start, committed, end) {
      const sync = gl.fenceSync(gl.SYNC_GPU_COMMANDS_COMPLETE,0);
      if (!sync) throw Error('WebGL 2 fence creation failed');
      try {
        gl.flush();
        for (;;) {
          await new Promise(resolve => { port1.onmessage = resolve; port2.postMessage(null); });
          const status = gl.clientWaitSync(sync,0,0);
          const done = now();
          if (gl.isContextLost()) throw Error('WebGL 2 context lost');
          if (status === gl.ALREADY_SIGNALED || status === gl.CONDITION_SATISFIED) {
            if (gl.getError() !== gl.NO_ERROR) throw Error('WebGL 2 fence error');
            return {apiTotalMs:end-start, apiSubmitMs:end-committed,
              submitFenceMs:done-end, totalMs:done-start};
          }
          if (status !== gl.TIMEOUT_EXPIRED || done-end > 5000) throw Error('WebGL 2 fence failed or timed out');
        }
      } finally {
        gl.deleteSync(sync);
      }
    },
  };
}

async function player(mode, backend, width, height, errors) {
  const profile = mode === 'pal' ? 'PAL1' : undefined;
  const {canvas,renderer} = await createRenderer(backend, () =>
    Object.assign(document.createElement('canvas'), {width,height}), {profile});
  const observer = backend === 'webgpu' ? observeGPU(canvas,errors) : observeGL(canvas);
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
    adapter:observer.adapter,
    get frame() { return frame; },
    get camera() { return session.registry.camera; },
    async step(input) {
      observer.reset?.();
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
      const completion = await observer.finish(start,committed,end);
      if (!frame.shadow || stage.bytes <= 16) throw Error('Missing shadow or update');
      return {inputMs:timing.input, generationMs:timing.generation, validationMs:timing.validation,
        stepMs:planned-start-(after-before), directFrameMs:after-before, prepareMs:ready-planned,
        commitMs:committed-ready, submitMs:end-committed, ...completion};
    },
    dispose() { observer.dispose?.(); session.dispose(); renderer.dispose(); },
  };
}

export async function run({backend = 'webgpu',width,height,delta,warm,count}) {
  globalThis.TESTING = true; // Enable scene-session timing hooks in this isolated page.
  const errors = [], pairs = [];
  const cpu = await player('cpu',backend,width,height,errors), pal = await player('pal',backend,width,height,errors);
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
