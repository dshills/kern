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
  const canvas = document.createElement('canvas');
  canvas.width = width;
  canvas.height = height;
  const gl = canvas.getContext('webgl2', {antialias:false, depth:false});
  if (!gl) throw Error('WebGL2 unavailable');
  const debug = gl.getExtension('WEBGL_debug_renderer_info');
  const renderer = gl.getParameter(debug ? debug.UNMASKED_RENDERER_WEBGL : gl.RENDERER);
  const timer = !smoke && gl.getExtension('EXT_disjoint_timer_query_webgl2');
  const program = gl.createProgram();
  function shader(type, source) {
    const s = gl.createShader(type);
    gl.shaderSource(s, '#version 300 es\n' + source);
    gl.compileShader(s);
    if (!gl.getShaderParameter(s, gl.COMPILE_STATUS)) throw Error(gl.getShaderInfoLog(s));
    gl.attachShader(program, s);
  }
  shader(gl.VERTEX_SHADER, `
    layout(location=0) in mat4 world;
    const vec2 corners[3] = vec2[3](vec2(-.8,-.8),vec2(.8,-.8),vec2(0,.8));
    void main() {
      vec4 p = world * vec4(corners[gl_VertexID],0,1);
      p.xy = p.xy * 2.0 / vec2(${width},${height}) - 1.0;
      gl_Position = p;
    }`);
  shader(gl.FRAGMENT_SHADER, `
    precision highp float;
    out vec4 color;
    void main() { color = vec4(1); }`);
  gl.linkProgram(program);
  if (!gl.getProgramParameter(program, gl.LINK_STATUS)) throw Error(gl.getProgramInfoLog(program));
  gl.useProgram(program);
  gl.disable(gl.DITHER);

  // One white pixel per triangle. Each instance owns three horizontal pixels.
  const initial = new Float32Array(n*16);
  for (let i = 0; i < n; i++) {
    for (let j = 0; j < 16; j += 5) initial[i*16+j] = 1;
    initial[i*16+12] = (i%64)*3 + 1.5;
    initial[i*16+13] = Math.floor(i/64) + .5;
  }
  const pixels = new Uint8Array(width*height*4);
  const received = new Uint32Array(initial.length);
  const target = gl.ARRAY_BUFFER;
  const iterations = 128, rows = [], pending = [];
  if (timer) gl.getParameter(timer.GPU_DISJOINT_EXT);
  for (const {count,gap,indices,spans} of cases) {
    const dirty = new Set(indices);
    const frames = [-1,1].map(shift => {
      const data = initial.slice();
      for (const i of indices) data[i*16+12] += shift;
      const expected = new Uint8Array(pixels.length);
      for (let i = 0; i < n; i++) {
        const at = (i*3 + 1 + (dirty.has(i) ? shift : 0))*4;
        expected.fill(255, at, at+4);
      }
      return {data, words:new Uint32Array(data.buffer), expected};
    });
    function method(name, ranges) {
      const vao = gl.createVertexArray(), buffer = gl.createBuffer();
      function bind() {
        gl.bindVertexArray(vao);
        gl.bindBuffer(target, buffer);
      }
      bind();
      gl.bufferData(target, initial, gl.DYNAMIC_DRAW);
      for (let col = 0; col < 4; col++) {
        gl.enableVertexAttribArray(col);
        gl.vertexAttribPointer(col, 4, gl.FLOAT, false, 64, col*16);
        gl.vertexAttribDivisor(col, 1);
      }
      const slices = ranges.map(([a,b]) => ({dst:a*64, src:a*16, words:(b-a)*16}));
      const row = {count,gap,name,bytes:slices.reduce((sum,s) => sum+s.words*4,0),cpu:[],gpu:[]};
      rows.push(row);
      function draw({data}) {
        for (let i = 0; i < slices.length; i++) {
          const s = slices[i];
          gl.bufferSubData(target, s.dst, data, s.src, s.words);
        }
        gl.clear(gl.COLOR_BUFFER_BIT);
        gl.drawArraysInstanced(gl.TRIANGLES, 0, 3, n);
      }
      function check({words,expected}) {
        gl.readPixels(0,0,width,height,gl.RGBA,gl.UNSIGNED_BYTE,pixels);
        gl.getBufferSubData(target, 0, received);
        const error = gl.getError();
        const label = count + '/' + gap + '/' + name;
        if (gl.isContextLost() || error) throw Error(label + ' WebGL error ' + error);
        for (let i = 0; i < words.length; i++)
          if (received[i] !== words[i]) throw Error(label + ' word mismatch ' + i);
        for (let i = 0; i < pixels.length; i++)
          if (pixels[i] !== expected[i]) throw Error(label + ' pixel byte mismatch ' + i);
      }
      for (const frame of frames) {
        draw(frame);
        check(frame);
      }
      return {vao,buffer,sample(round) {
        bind();
        const query = timer && round >= 0 ? gl.createQuery() : null;
        if (query) gl.beginQuery(timer.TIME_ELAPSED_EXT, query);
        const start = performance.now();
        for (let i = 0; i < iterations; i++) draw(frames[i&1]);
        const elapsed = performance.now() - start;
        if (query) {
          gl.endQuery(timer.TIME_ELAPSED_EXT);
          pending.push({query,row});
        }
        check(frames[1]);
        if (round >= 0) row.cpu.push(elapsed*1000/iterations);
      }};
    }
    const methods = [method('full', [[0,n]]), method('cover', [[0,Math.max(...indices)+1]]),
      method('eight', spans)];
    if (!smoke) {
      for (let round = -3; round < 9; round++)
        for (let j = 0; j < 3; j++) methods[(round+3+j)%3].sample(round);
    }
    for (const {vao,buffer} of methods) {
      gl.deleteVertexArray(vao);
      gl.deleteBuffer(buffer);
    }
  }

  // WebGL exposes query results only after returning to the event loop.
  let gpu = 'extension unavailable';
  if (timer) {
    const deadline = performance.now()+3000;
    while (performance.now() < deadline &&
           !pending.every(({query}) => gl.getQueryParameter(query,gl.QUERY_RESULT_AVAILABLE)))
      await new Promise(resolve => setTimeout(resolve, 10));
    if (gl.getParameter(timer.GPU_DISJOINT_EXT)) gpu = 'disjoint';
    else if (pending.some(({query}) => !gl.getQueryParameter(query,gl.QUERY_RESULT_AVAILABLE)))
      gpu = 'timeout';
    else {
      gpu = 'elapsed query';
      for (const {query,row} of pending)
        row.gpu.push(gl.getQueryParameter(query,gl.QUERY_RESULT)/1000/iterations);
    }
    for (const {query} of pending) gl.deleteQuery(query);
    if (gl.isContextLost() || gl.getError()) throw Error('GPU timer failure');
  }
  return {renderer,rows,gpu,iterations};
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
    console.log('edits gap method bytes | CPU submission | GPU elapsed (median min max, us/frame)');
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
