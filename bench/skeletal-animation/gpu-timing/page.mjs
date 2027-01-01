import {encodeInput} from '/web-graphics/scene-protocol.mjs';
import {player, verify} from '/probe.mjs';

const equal = (a, b) => a.length === b.length && a.every((x, i) => x === b[i]);

function isSoftwareAdapter({vendor = '', architecture = '', description = '', isFallbackAdapter}) {
  return isFallbackAdapter !== false ||
    /swiftshader|llvmpipe|software/i.test([vendor, architecture, description].join(' '));
}

export async function probe(backend) {
  if (backend === 'webgpu') {
    if (!navigator.gpu) {
      return {backend, supported: false, reason: 'navigator.gpu is unavailable'};
    }
    const adapter = await navigator.gpu.requestAdapter();
    if (!adapter) {
      return {backend, supported: false, reason: 'requestAdapter() returned null'};
    }
    const {vendor, architecture, description, isFallbackAdapter} = adapter.info;
    const adapterInfo = {vendor, architecture, description, isFallbackAdapter};
    if (isSoftwareAdapter(adapterInfo)) {
      return {backend, supported: false, adapter: adapterInfo, reason: 'Hardware WebGPU adapter required'};
    }
    const adapterHasFeature = adapter.features.has('timestamp-query');
    if (!adapterHasFeature) {
      return {
        backend,
        supported: false,
        adapter: adapterInfo,
        details: {adapterHasFeature: false},
        reason: 'WebGPU adapter does not expose timestamp-query',
      };
    }
    let device;
    try {
      device = await adapter.requestDevice({requiredFeatures: ['timestamp-query']});
      const deviceHasFeature = device.features.has('timestamp-query');
      if (!deviceHasFeature) {
        return {
          backend,
          supported: false,
          adapter: adapterInfo,
          details: {adapterHasFeature: true, deviceHasFeature: false},
          reason: 'WebGPU device did not enable timestamp-query',
        };
      }
      const querySet = device.createQuerySet({type: 'timestamp', count: 2});
      const resolveBuffer = device.createBuffer({
        size: 16,
        usage: GPUBufferUsage.QUERY_RESOLVE | GPUBufferUsage.COPY_SRC,
      });
      const readBuffer = device.createBuffer({
        size: 16,
        usage: GPUBufferUsage.MAP_READ | GPUBufferUsage.COPY_DST,
      });
      const target = device.createTexture({
        size: [64, 64],
        format: navigator.gpu.getPreferredCanvasFormat(),
        usage: GPUTextureUsage.RENDER_ATTACHMENT,
      });
      const encoder = device.createCommandEncoder();
      const pass = encoder.beginRenderPass({
        colorAttachments: [{
          view: target.createView(),
          loadOp: 'clear',
          storeOp: 'store',
          clearValue: {r: 0, g: 0, b: 0, a: 1},
        }],
        timestampWrites: {querySet, beginningOfPassWriteIndex: 0, endOfPassWriteIndex: 1},
      });
      pass.end();
      encoder.resolveQuerySet(querySet, 0, 2, resolveBuffer, 0);
      encoder.copyBufferToBuffer(resolveBuffer, 0, readBuffer, 0, 16);
      device.queue.submit([encoder.finish()]);
      await readBuffer.mapAsync(GPUMapMode.READ);
      const values = Array.from(new BigUint64Array(readBuffer.getMappedRange()), v => v);
      readBuffer.unmap();
      const valid = values[0] > 0n && values[1] >= values[0];
      const deltaNs = Number(values[1] - values[0]);
      return {
        backend,
        supported: valid,
        adapter: adapterInfo,
        isolated: crossOriginIsolated,
        details: {
          feature: 'timestamp-query',
          adapterHasFeature,
          deviceHasFeature,
          selfTestTimestampsNs: values.map(v => v.toString()),
          selfTestDeltaNs: deltaNs,
        },
        ...(!valid && {reason: 'WebGPU timestamp self-test produced invalid timestamps'}),
      };
    } catch (error) {
      return {
        backend,
        supported: false,
        adapter: adapterInfo,
        details: {adapterHasFeature: true},
        reason: String(error?.message ?? error),
      };
    } finally {
      device?.destroy();
    }
  }

  if (backend === 'webgl2') {
    const canvas = Object.assign(document.createElement('canvas'), {width: 64, height: 64});
    const gl = canvas.getContext('webgl2', {alpha: false, antialias: true});
    if (!gl) {
      return {backend, supported: false, reason: 'WebGL 2 context is unavailable'};
    }
    try {
      const debug = gl.getExtension('WEBGL_debug_renderer_info');
      const vendor = debug ? gl.getParameter(debug.UNMASKED_VENDOR_WEBGL) : null;
      const description = debug ? gl.getParameter(debug.UNMASKED_RENDERER_WEBGL) : null;
      const adapterInfo = {vendor, description};
      if (!description || /swiftshader|llvmpipe|software/i.test(description)) {
        return {backend, supported: false, adapter: adapterInfo, reason: 'Identifiable hardware WebGL 2 required'};
      }
      const ext = gl.getExtension('EXT_disjoint_timer_query_webgl2');
      if (!ext) {
        return {
          backend,
          supported: false,
          adapter: adapterInfo,
          details: {extension: 'EXT_disjoint_timer_query_webgl2', available: false},
          reason: 'EXT_disjoint_timer_query_webgl2 is unavailable',
        };
      }
      const timeElapsedBits = gl.getQuery(ext.TIME_ELAPSED_EXT, ext.QUERY_COUNTER_BITS_EXT);
      const timestampBits = gl.getQuery(ext.TIMESTAMP_EXT, ext.QUERY_COUNTER_BITS_EXT);
      if (!(timeElapsedBits > 0)) {
        return {
          backend,
          supported: false,
          adapter: adapterInfo,
          details: {extension: 'EXT_disjoint_timer_query_webgl2', available: true, timeElapsedBits, timestampBits},
          reason: 'TIME_ELAPSED_EXT reports 0 counter bits',
        };
      }
      gl.getParameter(ext.GPU_DISJOINT_EXT);
      const query = gl.createQuery();
      const {port1, port2} = new MessageChannel();
      try {
        gl.beginQuery(ext.TIME_ELAPSED_EXT, query);
        gl.clearColor(0.1, 0.2, 0.3, 1);
        gl.clear(gl.COLOR_BUFFER_BIT);
        gl.endQuery(ext.TIME_ELAPSED_EXT);
        gl.flush();
        const start = performance.now();
        let available = false;
        while (!available && performance.now() - start < 2000) {
          await new Promise(resolve => { port1.onmessage = resolve; port2.postMessage(null); });
          if (gl.isContextLost()) throw Error('WebGL 2 context lost during probe');
          available = Boolean(gl.getQueryParameter(query, gl.QUERY_RESULT_AVAILABLE));
        }
        const disjoint = Boolean(gl.getParameter(ext.GPU_DISJOINT_EXT));
        const elapsedNs = available ? gl.getQueryParameter(query, gl.QUERY_RESULT) : null;
        const glError = gl.getError();
        const valid = available && !disjoint && glError === gl.NO_ERROR && Number.isFinite(elapsedNs) && elapsedNs >= 0;
        return {
          backend,
          supported: valid,
          adapter: adapterInfo,
          isolated: crossOriginIsolated,
          details: {
            extension: 'EXT_disjoint_timer_query_webgl2',
            available: true,
            timeElapsedBits,
            timestampBits,
            selfTestAvailable: available,
            selfTestDisjoint: disjoint,
            selfTestElapsedNs: elapsedNs,
          },
          ...(!valid && {reason: `TIME_ELAPSED_EXT self-test failed (available=${available}, disjoint=${disjoint}, glError=0x${glError.toString(16)})`}),
        };
      } finally {
        port1.close();
        port2.close();
        gl.deleteQuery(query);
      }
    } finally {
      gl.getExtension('WEBGL_lose_context')?.loseContext();
    }
  }

  throw Error('Unknown backend ' + backend);
}

// Test-only hook: request 'timestamp-query' while player() initializes WebGPU,
// leaving production renderer code untouched.
async function withWebGPUTimestampFeature(fn) {
  const proto = GPUAdapter.prototype;
  const original = proto.requestDevice;
  proto.requestDevice = function(descriptor = {}) {
    if (!this.features.has('timestamp-query')) {
      return original.call(this, descriptor);
    }
    const features = new Set(descriptor.requiredFeatures ?? []);
    features.add('timestamp-query');
    return original.call(this, {...descriptor, requiredFeatures: [...features]});
  };
  try {
    return await fn();
  } finally {
    proto.requestDevice = original;
  }
}

// Test-only hook: inject timestampWrites into each direct WebGPU render pass
// and resolve into a readback buffer on encoder.finish().
function hookWebGPU(canvas, actors) {
  const device = canvas.getContext('webgpu').getConfiguration().device;
  if (!device.features.has('timestamp-query')) {
    throw Error('WebGPU device missing timestamp-query');
  }
  const MAX_PASSES = 4;
  const querySet = device.createQuerySet({type: 'timestamp', count: MAX_PASSES * 2});
  const byteSize = MAX_PASSES * 2 * 8;
  const resolveBuffer = device.createBuffer({
    size: byteSize,
    usage: GPUBufferUsage.QUERY_RESOLVE | GPUBufferUsage.COPY_SRC,
  });
  const readBuffer = device.createBuffer({
    size: byteSize,
    usage: GPUBufferUsage.MAP_READ | GPUBufferUsage.COPY_DST,
  });

  const origCreateCommandEncoder = device.createCommandEncoder.bind(device);
  let lastPasses = [];

  device.createCommandEncoder = (...args) => {
    const encoder = origCreateCommandEncoder(...args);
    const origBeginRenderPass = encoder.beginRenderPass.bind(encoder);
    const origFinish = encoder.finish.bind(encoder);
    const passes = [];

    encoder.beginRenderPass = descriptor => {
      const index = passes.length;
      if (index >= MAX_PASSES) throw Error('Exceeded instrumented WebGPU pass limit');
      const kind = descriptor.colorAttachments?.length === 0 ? 'shadow' : 'color';
      const passInfo = {kind, draws: 0};
      passes.push(passInfo);
      const pass = origBeginRenderPass({
        ...descriptor,
        timestampWrites: {
          querySet,
          beginningOfPassWriteIndex: index * 2,
          endOfPassWriteIndex: index * 2 + 1,
        },
      });
      const origDrawIndexed = pass.drawIndexed.bind(pass);
      pass.drawIndexed = (...dargs) => {
        passInfo.draws++;
        return origDrawIndexed(...dargs);
      };
      return pass;
    };

    encoder.finish = (...fargs) => {
      if (passes.length > 0) {
        encoder.resolveQuerySet(querySet, 0, passes.length * 2, resolveBuffer, 0);
        encoder.copyBufferToBuffer(resolveBuffer, 0, readBuffer, 0, passes.length * 2 * 8);
        lastPasses = passes;
      }
      return origFinish(...fargs);
    };
    return encoder;
  };

  return {
    reset() { lastPasses = []; },
    async read() {
      if (lastPasses.length !== 2 || lastPasses[0].kind !== 'shadow' || lastPasses[1].kind !== 'color') {
        throw Error('Unexpected WebGPU render passes: ' + JSON.stringify(lastPasses));
      }
      if (lastPasses[0].draws !== actors || lastPasses[1].draws !== actors) {
        throw Error(`Unexpected WebGPU draw counts: shadow=${lastPasses[0].draws}, color=${lastPasses[1].draws}, expected=${actors}`);
      }
      await readBuffer.mapAsync(GPUMapMode.READ);
      const raw = new BigUint64Array(readBuffer.getMappedRange(0, 32).slice(0));
      readBuffer.unmap();
      if (!(raw[0] > 0n && raw[1] >= raw[0] && raw[2] > 0n && raw[3] >= raw[2])) {
        throw Error('Invalid WebGPU timestamps: ' + Array.from(raw, v => v.toString()).join(','));
      }
      const shadowNs = Number(raw[1] - raw[0]);
      const colorNs = Number(raw[3] - raw[2]);
      const totalNs = shadowNs + colorNs;
      return {
        shadowPassMs: shadowNs / 1e6,
        colorPassMs: colorNs / 1e6,
        gpuPassTotalMs: totalNs / 1e6,
        shadowNs,
        colorNs,
        totalNs,
        disjoint: false,
      };
    },
    dispose() {
      device.createCommandEncoder = origCreateCommandEncoder;
      querySet.destroy();
      resolveBuffer.destroy();
      readBuffer.destroy();
    },
  };
}

// Test-only hook: wrap WebGL 2 shadow and color render passes with
// EXT_disjoint_timer_query_webgl2 TIME_ELAPSED_EXT queries.
function hookWebGL2(canvas, actors) {
  const gl = canvas.getContext('webgl2');
  const ext = gl.getExtension('EXT_disjoint_timer_query_webgl2');
  if (!ext || !(gl.getQuery(ext.TIME_ELAPSED_EXT, ext.QUERY_COUNTER_BITS_EXT) > 0)) {
    throw Error('EXT_disjoint_timer_query_webgl2 TIME_ELAPSED_EXT unavailable');
  }
  gl.getParameter(ext.GPU_DISJOINT_EXT);

  const origBindFramebuffer = gl.bindFramebuffer.bind(gl);
  const origClear = gl.clear.bind(gl);
  const origDrawElementsInstanced = gl.drawElementsInstanced.bind(gl);
  const origBindVertexArray = gl.bindVertexArray.bind(gl);
  const {port1, port2} = new MessageChannel();

  let boundFBO = null;
  let activePass = null;
  let shadowQuery = null;
  let colorQuery = null;
  let shadowEnded = false;
  let colorEnded = false;
  let shadowDraws = 0;
  let colorDraws = 0;

  gl.bindFramebuffer = (target, framebuffer) => {
    if (target === gl.FRAMEBUFFER && framebuffer === null && activePass === 'shadow') {
      gl.endQuery(ext.TIME_ELAPSED_EXT);
      activePass = null;
      shadowEnded = true;
    }
    origBindFramebuffer(target, framebuffer);
    if (target === gl.FRAMEBUFFER || target === gl.DRAW_FRAMEBUFFER) {
      boundFBO = framebuffer;
    }
  };

  gl.clear = mask => {
    if (mask === gl.DEPTH_BUFFER_BIT && boundFBO !== null && !shadowQuery) {
      shadowQuery = gl.createQuery();
      gl.beginQuery(ext.TIME_ELAPSED_EXT, shadowQuery);
      activePass = 'shadow';
    } else if (mask === (gl.COLOR_BUFFER_BIT | gl.DEPTH_BUFFER_BIT) && boundFBO === null && shadowEnded && !colorQuery) {
      colorQuery = gl.createQuery();
      gl.beginQuery(ext.TIME_ELAPSED_EXT, colorQuery);
      activePass = 'color';
    }
    origClear(mask);
  };

  gl.drawElementsInstanced = (...args) => {
    origDrawElementsInstanced(...args);
    if (activePass === 'shadow') shadowDraws++;
    else if (activePass === 'color') colorDraws++;
  };

  gl.bindVertexArray = vao => {
    if (vao === null && activePass === 'color') {
      gl.endQuery(ext.TIME_ELAPSED_EXT);
      activePass = null;
      colorEnded = true;
    }
    origBindVertexArray(vao);
  };

  function releaseQueries() {
    if (shadowQuery) { gl.deleteQuery(shadowQuery); shadowQuery = null; }
    if (colorQuery) { gl.deleteQuery(colorQuery); colorQuery = null; }
  }

  return {
    reset() {
      releaseQueries();
      // Clear any sticky disjoint flag outside the timed step.
      gl.getParameter(ext.GPU_DISJOINT_EXT);
      activePass = null;
      shadowEnded = false;
      colorEnded = false;
      shadowDraws = 0;
      colorDraws = 0;
    },
    async read() {
      if (!shadowQuery || !colorQuery || !shadowEnded || !colorEnded) {
        throw Error(`Incomplete WebGL 2 timer passes (shadowEnded=${shadowEnded}, colorEnded=${colorEnded})`);
      }
      if (shadowDraws !== actors || colorDraws !== actors) {
        throw Error(`Unexpected WebGL 2 draw counts: shadow=${shadowDraws}, color=${colorDraws}, expected=${actors}`);
      }
      try {
        const start = performance.now();
        for (;;) {
          if (gl.isContextLost()) throw Error('WebGL 2 context lost waiting for timer queries');
          const sAvail = gl.getQueryParameter(shadowQuery, gl.QUERY_RESULT_AVAILABLE);
          const cAvail = gl.getQueryParameter(colorQuery, gl.QUERY_RESULT_AVAILABLE);
          if (sAvail && cAvail) break;
          if (performance.now() - start > 5000) throw Error('WebGL 2 timer query timed out');
          await new Promise(resolve => { port1.onmessage = resolve; port2.postMessage(null); });
        }
        const disjoint = Boolean(gl.getParameter(ext.GPU_DISJOINT_EXT));
        const shadowNs = gl.getQueryParameter(shadowQuery, gl.QUERY_RESULT);
        const colorNs = gl.getQueryParameter(colorQuery, gl.QUERY_RESULT);
        const err = gl.getError();
        if (err !== gl.NO_ERROR) throw Error('WebGL 2 timer query error 0x' + err.toString(16));
        if (!Number.isFinite(shadowNs) || !Number.isFinite(colorNs) || shadowNs < 0 || colorNs < 0) {
          throw Error(`Invalid WebGL 2 timer values: shadow=${shadowNs}, color=${colorNs}`);
        }
        const totalNs = shadowNs + colorNs;
        return {
          shadowPassMs: shadowNs / 1e6,
          colorPassMs: colorNs / 1e6,
          gpuPassTotalMs: totalNs / 1e6,
          shadowNs,
          colorNs,
          totalNs,
          disjoint,
        };
      } finally {
        releaseQueries();
      }
    },
    dispose() {
      releaseQueries();
      port1.close();
      port2.close();
      gl.bindFramebuffer = origBindFramebuffer;
      gl.clear = origClear;
      gl.drawElementsInstanced = origDrawElementsInstanced;
      gl.bindVertexArray = origBindVertexArray;
    },
  };
}

export async function run(plan) {
  const {backend, actors, width, height, delta, warm, count} = plan;
  const errors = [], pairs = [], encoded = new Uint8Array(80);
  const open = mode => backend === 'webgpu'
    ? withWebGPUTimestampFeature(() => player(mode, plan, errors))
    : player(mode, plan, errors);

  const v1 = await open('v1');
  let pal1, v1Hook, pal1Hook;
  try {
    pal1 = await open('pal1');
    if (JSON.stringify(v1.adapter) !== JSON.stringify(pal1.adapter)) throw Error('Different adapters');
    const attach = p => backend === 'webgpu' ? hookWebGPU(p.canvas, actors) : hookWebGL2(p.canvas, actors);
    v1Hook = attach(v1);
    pal1Hook = attach(pal1);

    let maxPoseError = 0;
    const previous = new Map();
    for (let tick = 0; tick <= warm + count; tick++) {
      encodeInput(encoded, {tick, setup: tick === 0, width, height, delta});
      const order = (tick + (plan.runIndex ?? 0)) % 2 ? ['v1', 'pal1'] : ['pal1', 'v1'];
      const pair = {tick, first: order[0]};
      for (const mode of order) {
        const p = mode === 'v1' ? v1 : pal1;
        const h = mode === 'v1' ? v1Hook : pal1Hook;
        h.reset();
        const wall = await p.step(tick, encoded);
        const gpu = await h.read();
        pair[mode] = {
          shadowPassMs: gpu.shadowPassMs,
          colorPassMs: gpu.colorPassMs,
          gpuPassTotalMs: gpu.gpuPassTotalMs,
          shadowNs: gpu.shadowNs,
          colorNs: gpu.colorNs,
          totalNs: gpu.totalNs,
          disjoint: gpu.disjoint,
          stepMs: wall.stepMs,
          submitMs: wall.submitMs,
          totalMs: wall.totalMs,
        };
      }
      maxPoseError = Math.max(maxPoseError, verify(v1.frame, pal1.frame, actors));
      for (const {node, palette} of pal1.frame.draws) {
        if (tick && equal(previous.get(node.id), palette.rows)) throw Error('Static actor ' + node.id);
        previous.set(node.id, palette.rows.slice());
      }
      if (errors.length) throw Error(errors.join('\n'));
      if (tick > warm) pairs.push(pair);
    }
    return {
      adapter: v1.adapter,
      isolated: crossOriginIsolated,
      maxPoseError,
      sizes: {v1: v1.sizes, pal1: pal1.sizes},
      pairs,
    };
  } finally {
    v1Hook?.dispose();
    pal1Hook?.dispose();
    v1.dispose();
    pal1?.dispose();
  }
}
