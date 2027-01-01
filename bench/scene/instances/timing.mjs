import {upload} from './partial.mjs';

const cases = [
  ['same',0,0],['one',1,1],['four',4,1],['eight',8,1],
  ['nine',9,1],['twelve',12,1],['sixteen',16,1],['quarter',1,64],['half',1,128],['all',1,256],
];

async function target(backend) {
  if (backend === 'webgl2') {
    const gl = document.createElement('canvas').getContext('webgl2');
    const buffer = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER,buffer);
    gl.bufferData(gl.ARRAY_BUFFER,16384,gl.DYNAMIC_DRAW);
    return {
      write:(offset,data) => gl.bufferSubData(gl.ARRAY_BUFFER,offset,data),
      drain() { gl.finish(); if (gl.getError()) throw Error('WebGL error'); },
      close() { gl.deleteBuffer(buffer); },
    };
  }
  const device = await (await navigator.gpu.requestAdapter()).requestDevice();
  const buffer = device.createBuffer({size:16384,usage:GPUBufferUsage.VERTEX|GPUBufferUsage.COPY_DST});
  let error;
  device.onuncapturederror = e => error = e.error;
  return {
    write:(offset,data) => device.queue.writeBuffer(buffer,offset,data),
    async drain() {
      device.queue.submit([]);
      await device.queue.onSubmittedWorkDone();
      if (error) throw error;
    },
    close() { buffer.destroy(); device.destroy(); },
  };
}

const repetitions = 512, rounds = 9;
export async function timings() {
  const result = {repetitions,rounds};
  for (const backend of ['webgl2','webgpu']) {
    const {write,drain,close} = await target(backend);
    const rows = result[backend] = {};
    try {
      for (const [name,runs,size] of cases) {
        const a = new Float32Array(4096), b = a.slice(), ranges = [];
        for (let i = 0; i < runs; i++) {
          const first = 16*Math.floor((i+0.5)*256/runs-size/2);
          ranges.push([first,first+16*size]);
          for (let j = first; j < first+16*size; j += 16) b[j+12] = 1;
        }
        let bytes = 0;
        const count = (_,data) => bytes += data.byteLength;
        const methods = {
          full:(_,next) => write(0,next),
          known:(_,next) => {
            for (const [from,to] of ranges) write(4*from,next.subarray(from,to));
          },
          scan:(prev,next) => upload(prev,next,count,Infinity,Infinity),
          uncapped:(prev,next) => upload(prev,next,write,Infinity,Infinity),
          policy:(prev,next) => upload(prev,next,write),
        };
        const keys = Object.keys(methods), samples = rows[name] = {};
        for (const key of keys) samples[key] = [];
        write(0,a);
        await drain();
        for (let round = -2; round < rounds; round++) {
          for (const key of round % 2 ? keys.slice().reverse() : keys) {
            const run = methods[key];
            const start = performance.now();
            for (let i = 0; i < repetitions; i += 2) {
              run(a,b);
              run(b,a);
            }
            const us = 1000*(performance.now()-start)/repetitions;
            if (round >= 0) samples[key].push(+us.toFixed(3));
            await drain();
          }
        }
        if (bytes !== (rounds+2)*repetitions*runs*size*64) throw Error(name);
      }
    } finally { close(); }
  }
  return result;
}
