import {openChrome} from '../../../examples/web-graphics/test/launch.mjs';
import {plans} from './plans.mjs';

// Stretch only the gaps between runs, leaving the eight payloads unchanged.
function workload([count, bytes, runs], gap = 0) {
  const edits = Array.from({length:count}, (_, i) => (i*13%32)*2);
  const indices = edits.map(at => {
    const run = runs.findIndex(([a,b]) => a <= at && at < b);
    if (run < 0) throw Error('missing edit ' + at);
    return at + run*gap;
  });
  const spans = runs.map(([a,b], i) => [a+i*gap,b+i*gap]);
  if (spans.length !== 8 || spans.reduce((sum,[a,b]) => sum + (b-a)*64, 0) !== bytes ||
      spans.at(-1)[1] > 4096) throw Error('invalid upload plan');
  return {count, gap, indices, spans};
}

async function measure({cases, smoke}) {
  const n = 4096, width = 192, height = 64;
  if (!navigator.gpu) throw Error('WebGPU unavailable');
  const adapter = await navigator.gpu.requestAdapter();
  if (!adapter) throw Error('No WebGPU adapter');
  const {vendor,architecture,device:deviceID,description,isFallbackAdapter} = adapter.info;
  const renderer = {vendor,architecture,deviceID,description,isFallbackAdapter};
  const timer = !smoke && adapter.features.has('timestamp-query');
  const device = await adapter.requestDevice({requiredFeatures:timer ? ['timestamp-query'] : []});
  const {queue} = device;
  let failure;
  device.lost.then(info => { failure = 'device lost ' + info.message; });
  device.onuncapturederror = event => { failure = event.error.message; };
  device.pushErrorScope('validation');
  const module = device.createShaderModule({code:`
    @vertex fn vertex(@builtin(vertex_index) id:u32,
        @location(0) a:vec4f, @location(1) b:vec4f,
        @location(2) c:vec4f, @location(3) d:vec4f) -> @builtin(position) vec4f {
      let corners = array(vec2f(-.8,-.8),vec2f(.8,-.8),vec2f(0,.8));
      let p = mat4x4f(a,b,c,d) * vec4f(corners[id],0,1);
      // Texture row zero is at the top in WebGPU.
      let xy = p.xy * 2.0 / vec2f(${width},${height}) - 1.0;
      return vec4f(xy.x,-xy.y,p.zw);
    }
    @fragment fn fragment() -> @location(0) vec4f { return vec4f(1); }
  `});
  const format = 'rgba8unorm';
  const pipeline = await device.createRenderPipelineAsync({
    layout:'auto',
    vertex:{module,entryPoint:'vertex',buffers:[{
      arrayStride:64, stepMode:'instance',
      attributes:[0,1,2,3].map(shaderLocation => ({
        shaderLocation,offset:shaderLocation*16,format:'float32x4',
      })),
    }]},
    fragment:{module,entryPoint:'fragment',targets:[{format}]},
  });
  const size = [width,height];
  const texture = device.createTexture({size,format,
    usage:GPUTextureUsage.RENDER_ATTACHMENT | GPUTextureUsage.COPY_SRC});
  const colorAttachments = [{view:texture.createView(),loadOp:'clear',storeOp:'store',
    clearValue:[0,0,0,0]}];
  const pass = {colorAttachments};
  const queries = timer && device.createQuerySet({type:'timestamp',count:2});
  const resolve = timer && device.createBuffer({size:16,
    usage:GPUBufferUsage.QUERY_RESOLVE | GPUBufferUsage.COPY_SRC});
  const first = {colorAttachments,timestampWrites:{querySet:queries,beginningOfPassWriteIndex:0}};
  const last = {colorAttachments,timestampWrites:{querySet:queries,endOfPassWriteIndex:1}};

  // One white pixel per triangle. Each instance owns three horizontal pixels.
  const initial = new Float32Array(n*16);
  for (let i = 0; i < n; i++) {
    for (let j = 0; j < 16; j += 5) initial[i*16+j] = 1;
    initial[i*16+12] = (i%64)*3 + 1.5;
    initial[i*16+13] = Math.floor(i/64) + .5;
  }
  // One mapping drains the batch and returns matrices, tightly packed RGBA
  // (768 bytes per row), and optionally two timestamps.
  const pixelBytes = width*height*4, timeOffset = initial.byteLength + pixelBytes;
  const readback = device.createBuffer({size:timeOffset+16,
    usage:GPUBufferUsage.COPY_DST | GPUBufferUsage.MAP_READ});
  const iterations = 128, rows = [];
  for (const {count,gap,indices,spans} of cases) {
    const dirty = new Set(indices);
    const frames = [-1,1].map(shift => {
      const data = initial.slice();
      for (const i of indices) data[i*16+12] += shift;
      const expected = new Uint8Array(pixelBytes);
      for (let i = 0; i < n; i++) {
        const at = (i*3 + 1 + (dirty.has(i) ? shift : 0))*4;
        expected.fill(255, at, at+4);
      }
      return {data, words:new Uint32Array(data.buffer), expected};
    });
    async function method(name, ranges) {
      const buffer = device.createBuffer({size:initial.byteLength,
        usage:GPUBufferUsage.VERTEX | GPUBufferUsage.COPY_DST | GPUBufferUsage.COPY_SRC});
      queue.writeBuffer(buffer,0,initial);
      const slices = ranges.map(([a,b]) => ({dst:a*64,src:a*16,words:(b-a)*16}));
      const row = {count,gap,name,bytes:slices.reduce((sum,s) => sum+s.words*4,0),cpu:[],gpu:[]};
      rows.push(row);
      function draw({data}, descriptor = pass) {
        for (const s of slices) queue.writeBuffer(buffer,s.dst,data,s.src,s.words);
        const encoder = device.createCommandEncoder();
        const render = encoder.beginRenderPass(descriptor);
        render.setPipeline(pipeline);
        render.setVertexBuffer(0,buffer);
        render.draw(3,n);
        render.end();
        // Submit before the next writeBuffer so each draw sees its own phase.
        queue.submit([encoder.finish()]);
      }
      async function check({words,expected}, timed) {
        const encoder = device.createCommandEncoder();
        encoder.copyBufferToBuffer(buffer,0,readback,0,initial.byteLength);
        encoder.copyTextureToBuffer({texture},
          {buffer:readback,offset:initial.byteLength,bytesPerRow:width*4},size);
        if (timed) {
          encoder.resolveQuerySet(queries,0,2,resolve,0);
          encoder.copyBufferToBuffer(resolve,0,readback,timeOffset,16);
        }
        queue.submit([encoder.finish()]);
        await readback.mapAsync(GPUMapMode.READ);
        const mapped = readback.getMappedRange();
        const received = new Uint32Array(mapped,0,words.length);
        const pixels = new Uint8Array(mapped,initial.byteLength,pixelBytes);
        const label = count + '/' + gap + '/' + name;
        if (failure) throw Error(label + ' ' + failure);
        for (let i = 0; i < words.length; i++)
          if (received[i] !== words[i]) throw Error(label + ' word mismatch ' + i);
        for (let i = 0; i < pixels.length; i++)
          if (pixels[i] !== expected[i]) throw Error(label + ' pixel byte mismatch ' + i);
        if (timed) {
          const [start,end] = new BigUint64Array(mapped,timeOffset,2);
          if (end <= start) throw Error(label + ' invalid GPU interval');
          row.gpu.push(Number(end-start)/1000/iterations);
        }
        readback.unmap();
      }
      for (const frame of frames) {
        draw(frame);
        await check(frame,false);
      }
      return {buffer,async sample(round) {
        const timed = timer && round >= 0;
        const start = performance.now();
        for (let i = 0; i < iterations; i++)
          draw(frames[i&1], timed && i === 0 ? first : timed && i === iterations-1 ? last : pass);
        const elapsed = performance.now() - start;
        await check(frames[1],timed);
        if (round >= 0) row.cpu.push(elapsed*1000/iterations);
      }};
    }
    const methods = [await method('full', [[0,n]]), await method('cover', [[0,Math.max(...indices)+1]]),
      await method('eight', spans)];
    if (!smoke) {
      for (let round = -3; round < 9; round++)
        for (let j = 0; j < 3; j++) await methods[(round+3+j)%3].sample(round);
    }
    for (const {buffer} of methods) buffer.destroy();
  }
  const error = await device.popErrorScope();
  if (error || failure) throw Error(error?.message || failure);
  device.destroy();
  return {renderer,rows,gpu:timer ? 'first pass start to last pass end' : 'timestamp-query unavailable',iterations};
}

const cases = [...plans.map(plan => workload(plan)), ...[32,128,256,512].map(gap => workload(plans[2],gap))];
const smoke = process.argv.includes('--smoke');
const browser = await openChrome();
try {
  const page = await browser.newPage({offline:true});
  // Serve a synthetic isolated document for finer performance.now() resolution.
  const url = 'https://benchmark.invalid/';
  await page.route(url, route => route.fulfill({
    contentType:'text/html', body:'<!doctype html>',
    headers:{'Cross-Origin-Opener-Policy':'same-origin', 'Cross-Origin-Embedder-Policy':'require-corp'},
  }));
  await page.goto(url);
  if (!await page.evaluate(() => crossOriginIsolated)) throw Error('page isolation unavailable');
  const {renderer,rows,gpu,iterations} = await page.evaluate(measure, {cases,smoke});
  console.log('Chrome', browser.version(), renderer);
  console.log(rows.length, 'cases passed pixel and buffer checks');
  if (!smoke) {
    console.log(iterations, 'frames/batch, GPU', gpu);
    console.log('edits gap method bytes | CPU submission | GPU batch span (median min max, us/frame)');
    function stats(values) {
      if (!values.length) return 'n/a';
      values.sort((a,b) => a-b);
      return [values[values.length>>1],values[0],values.at(-1)].map(v => v.toFixed(3)).join(' ');
    }
    for (const r of rows)
      console.log(r.count,r.gap,r.name,r.bytes,'|',stats(r.cpu),'|',stats(r.gpu));
  }
} finally {
  await browser.close();
}
