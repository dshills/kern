import {openLibrary} from '/wasm64/host.mjs';
import {SceneRegistry,encodeInput} from '/web-graphics/scene-protocol.mjs';
import {directFrame} from '/web-graphics/direct/frame.mjs';
import {createRenderer} from '/web-graphics/direct/renderer.mjs';

const now = () => performance.now();
const equal = (a,b) => a.length === b.length && a.every((x,i) => x === b[i]);

// Independent host blend, following the Wildlife parity test. Outside both timers.
export function verify(cpu, pal, actors) {
  if (!equal(cpu.viewProjection,pal.viewProjection)) throw Error('Camera mismatch');
  let worst = 0, count = 0;
  const out = new Float64Array(6);
  for (let id = 30; id < 30+actors; id++) {
    const a = cpu.draws.find(d => d.node.id === id-10), b = pal.draws.find(d => d.node.id === id);
    const posed = a.geometry.vertices, rest = b.geometry.vertices;
    if (!equal(a.world,b.world) || posed.length !== rest.length || a.skin || !b.skin || b.skin.jointCount !== 64 || !equal(a.geometry.indices,b.geometry.indices))
      throw Error('Actor draw mismatch '+id);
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
  if (count !== actors*20000 || !(worst <= 1e-5)) throw Error('Pose mismatch '+count+' vertices, error '+worst);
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

// The transport workload has no light or actor offsets. Decorate only the
// renderer's view, preserving the staged records and original wire traffic.
export function litScene(candidate, profile, actors) {
  const objects = new Map(candidate.objects);
  objects.set(5,{op:8,id:5,color:[1,1,1],intensity:3,direction:[-.36,-.48,-.8]});
  for (let i=0; i<actors; i++) {
    const id = (profile ? 10 : 20)+i;
    const translation = actors === 1 ? [-1,-.5,0] : [(i%2)*2.2-2.1,(i>>1)*1.2-1.1,0];
    objects.set(id,{...objects.get(id),transform:{translation,rotation:[0,0,0,1],scale:[1,1,1]}});
  }
  return {...candidate,objects};
}

export async function player(mode, {backend,width,height,actors,shadow}, errors) {
  const profile = mode === 'pal1' ? 'PAL1' : undefined;
  const signatures = {state_bytes:[],init:['usize','u32'],evaluate:['usize','u32'],
    submit:['usize','usize','usize','u32']};
  const results = {state_bytes:'u32',init:'i32',evaluate:'i32',submit:'i32'};
  if (!profile) {
    signatures.deform = ['usize'];
    results.deform = 'i32';
  }
  const bytes = await (await fetch('/'+mode+'.wasm')).arrayBuffer();
  const lib = openLibrary(bytes,signatures,'wasm32',results);
  const setupBytes = profile ? 1432988+3156*actors : 104+952876*actors;
  const updateBytes = 16+(profile ? 3092 : 952848)*actors;
  const retainedBytes = profile ? 1432824+3072*actors : 952824*actors;
  const capacity = setupBytes+1024, state = Math.ceil(lib.call('state_bytes')/16)*16;
  const raw = lib.reserve(state+80+capacity), input = raw+state, output = input+80;
  const dst = lib.view(input,80,16), data = lib.view(output,capacity,16);
  const memory = data.buffer.byteLength;
  if (lib.call('init',raw,actors)) throw Error('Initialization failed');
  const registry = new SceneRegistry({profile});
  const {canvas,renderer} = await createRenderer(backend, () =>
    Object.assign(document.createElement('canvas'), {width,height}), {profile});
  const observer = backend === 'webgpu' ? observeGPU(canvas,errors) : observeGL(canvas);
  let frame;
  return {
    adapter:observer.adapter,
    canvas,
    renderer,
    sizes:{setupBytes,updateBytes,retainedBytes,memory},
    get frame() { return frame; },
    async step(tick, encoded) {
      dst.set(encoded);
      observer.reset?.();
      const start = now();
      const evaluated = lib.call('evaluate',raw,tick);
      const posed = now();
      const deformed = profile ? 0 : lib.call('deform',raw);
      const blended = profile ? posed : now();
      const n = lib.call('submit',raw,input,output,capacity);
      const generated = now();
      if (evaluated || deformed || n !== (tick ? updateBytes : setupBytes)) throw Error(mode+' invalid step '+tick);
      const stage = registry.stage(data.subarray(0,n));
      const staged = now();
      frame = directFrame(litScene(stage.candidate,profile,actors),width,height,renderer.backend,{profile,shadow});
      const planned = now();
      const ticket = await renderer.prepare(frame);
      const ready = now();
      try { ticket.validate(); stage.commit(); } catch (e) { ticket.discard(); throw e; }
      const committed = now();
      await ticket.submit();
      const end = now();
      const completion = await observer.finish(start,committed,end);
      if (registry.retainedBytes !== retainedBytes || data.buffer.byteLength !== memory ||
          frame.shadow?.size !== shadow.size || frame.stats.draws !== actors || frame.stats.triangles !== 39402*actors)
        throw Error('Unexpected resources or draw workload');
      return {evaluateMs:posed-start,deformMs:blended-posed,serializeMs:generated-blended,
        stageMs:staged-generated,stepMs:staged-start,directFrameMs:planned-staged,prepareMs:ready-planned,
        commitMs:committed-ready,submitMs:end-committed,...completion};
    },
    dispose() { observer.dispose?.(); renderer.dispose(); },
  };
}

export async function run(plan) {
  const {actors,width,height,delta,warm,count} = plan;
  const errors = [], pairs = [], encoded = new Uint8Array(80);
  const v1 = await player('v1',plan,errors);
  let pal1;
  try {
    pal1 = await player('pal1',plan,errors);
    if (JSON.stringify(v1.adapter) !== JSON.stringify(pal1.adapter)) throw Error('Different adapters');
    let maxPoseError = 0;
    const previous = new Map();
    for (let tick=0; tick<=warm+count; tick++) {
      encodeInput(encoded,{tick,setup:tick===0,width,height,delta});
      const order = (tick + (plan.runIndex ?? 0))%2 ? ['v1','pal1'] : ['pal1','v1'];
      const pair = {tick,first:order[0]};
      for (const mode of order) pair[mode] = await (mode === 'v1' ? v1 : pal1).step(tick,encoded);
      maxPoseError = Math.max(maxPoseError,verify(v1.frame,pal1.frame,actors));
      for (const {node,palette} of pal1.frame.draws) {
        if (tick && equal(previous.get(node.id),palette.rows)) throw Error('Static actor '+node.id);
        previous.set(node.id,palette.rows.slice());
      }
      if (errors.length) throw Error(errors.join('\n'));
      if (tick > warm) pairs.push(pair);
    }
    return {adapter:v1.adapter,isolated:crossOriginIsolated,maxPoseError,sizes:{v1:v1.sizes,pal1:pal1.sizes},pairs};
  } finally {
    v1.dispose();
    pal1?.dispose();
  }
}
