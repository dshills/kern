import {openChrome} from '../../../examples/web-graphics/test/launch.mjs';

// Successful eight-run plans from dirty-budget (458747fa), in half-open
// matrix units. Freeze the planner output to measure submission in isolation.
const plans = [
  [9, 640, [[0,3],[14,15],[16,17],[26,27],[28,29],[40,41],[52,53],[54,55]]],
  [12, 1024, [[0,5],[14,17],[26,29],[30,31],[40,41],[42,43],[52,53],[54,55]]],
  [16, 1536, [[0,7],[14,19],[26,31],[40,43],[44,45],[52,53],[54,55],[56,57]]],
  [32, 3584, [[0,37],[38,39],[40,49],[50,51],[52,57],[58,59],[60,61],[62,63]]],
];

function measure({plans, smoke}) {
  const gl = document.createElement('canvas').getContext('webgl2');
  if (!gl) throw Error('WebGL2 unavailable');
  const debug = gl.getExtension('WEBGL_debug_renderer_info');
  const renderer = gl.getParameter(debug ? debug.UNMASKED_RENDERER_WEBGL : gl.RENDERER);
  const target = gl.ARRAY_BUFFER;
  const n = 4096, initial = new Uint32Array(n*16);
  for (let i = 0; i < initial.length; i += 16)
    for (let j = 0; j < 16; j += 5) initial[i+j] = 0x3f800000;
  const received = new Uint32Array(initial.length);
  const rows = [];
  for (const [count, bytes, runs] of plans) {
    const indices = Array.from({length:count}, (_, i) => (i*13%32)*2);
    const frames = [0,1].map(phase => {
      const words = initial.slice();
      indices.forEach((at,j) => { words[16*at+12] = 0x3f800000 + phase*65536 + j; });
      return words;
    });
    if (runs.length !== 8 || runs.reduce((sum,[a,b]) => sum + (b-a)*64, 0) !== bytes)
      throw Error('unexpected payload for clustered' + count);

    function method(name, spans) {
      const buffer = gl.createBuffer();
      gl.bindBuffer(target, buffer);
      gl.bufferData(target, initial, gl.DYNAMIC_DRAW);
      const slices = spans.map(([a,b]) => ({dst:a*64, src:a*16, words:(b-a)*16}));
      function upload(frame) {
        for (let i = 0; i < slices.length; i++) {
          const s = slices[i];
          gl.bufferSubData(target, s.dst, frame, s.src, s.words);
        }
      }
      function check(expected) {
        gl.getBufferSubData(target, 0, received);
        const error = gl.getError();
        if (gl.isContextLost() || error) throw Error('WebGL error ' + error);
        for (let i = 0; i < received.length; i++)
          if (received[i] !== expected[i]) throw Error('clustered' + count + ' ' + name + ' mismatch at word ' + i);
      }
      for (const frame of frames) {
        upload(frame);
        check(frame);
      }
      // Keep small uploads above the clock resolution without queuing GiB of full writes.
      const iterations = name === 'full' ? 256 : 8192;
      const samples = [];
      return {buffer, name, calls:slices.length, samples,
        bytes:slices.reduce((total,s) => total + s.words*4, 0),
        sample(round) {
          gl.bindBuffer(target, buffer);
          const start = performance.now();
          for (let i = 0; i < iterations; i++) upload(frames[i & 1]);
          const elapsed = performance.now() - start;
          check(frames[1]); // Drain this batch outside the clock before switching.
          if (round >= 0) samples.push(elapsed*1000/iterations);
        }};
    }
    const methods = [method('full', [[0,n]]), method('eight', runs),
      method('cover', [[0,Math.max(...indices)+1]])];
    if (!smoke) {
      for (let round = -3; round < 15; round++)
        for (let j = 0; j < methods.length; j++)
          methods[(round+3+j)%methods.length].sample(round);
    }
    for (const {buffer,name,calls,bytes,samples} of methods) {
      gl.deleteBuffer(buffer);
      rows.push({count,name,calls,bytes,samples});
    }
  }
  return {renderer,rows};
}

const smoke = process.argv.includes('--smoke');
const browser = await openChrome();
try {
  const page = await browser.newPage({offline:true});
  const {renderer,rows} = await page.evaluate(measure, {plans,smoke});
  console.log('Chrome', browser.version(), renderer);
  console.log(rows.length, 'cases passed full-buffer readback. GPU time unmeasured.');
  if (!smoke) {
    console.log('clustered edits | method | calls | bytes | CPU submission us/frame (median, min, max)');
    for (const {count,name,calls,bytes,samples} of rows) {
      samples.sort((a,b) => a-b);
      console.log(count,name,calls,bytes,...[samples[7],samples[0],samples[14]].map(t => t.toFixed(3)));
    }
  }
} finally {
  await browser.close();
}
