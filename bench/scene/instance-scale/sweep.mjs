export const sizes = [256,1024,4096,16384];

export function cases(n) {
  return [
    ['same',0,0],['one',1,1],['block16',16,1],
    ...[8,11,12,13,16,32,64,128,256,512,1024,2048].filter(r => r < n/2).map(r => ['spread'+r,r,r]),
    ['quarter',n/4,1],['quarter11',n/4,11],['quarter12',n/4,12],
    ['eighths3',3*n/8,1],['below',n/2-1,1],['half',n/2,1],['above',n/2+1,1],
    ['all',n,1],
  ];
}

export function pair(n,changed,runs) {
  const a = new Float32Array(n*16);
  for (let i = 0; i < a.length; i += 16) a[i] = a[i+5] = a[i+10] = a[i+15] = 1;
  const b = a.slice();
  for (let r = 0; r < runs; r++) {
    const length = Math.floor((r+1)*changed/runs)-Math.floor(r*changed/runs);
    const start = Math.floor((r+0.5)*n/runs-length/2);
    for (let i = start; i < start+length; i++) b[16*i+12] = 1;
  }
  return [a,b];
}

export function methods(upload,write) {
  return {
    full:(_,next) => write(0,next),
    // The prototype allows maxRuns runs before falling back on the next.
    policy:(prev,next) => upload(prev,next,write,11,0.5),
    uncapped:(prev,next) => upload(prev,next,write,Infinity,Infinity),
  };
}

export async function sweep(planner) {
  const {upload} = await import(planner);
  const adapter = await navigator.gpu.requestAdapter();
  if (!adapter) throw Error('WebGPU unavailable');
  const {vendor,architecture,description,isFallbackAdapter} = adapter.info;
  const device = await adapter.requestDevice();
  const {queue} = device;
  let error;
  device.onuncapturederror = e => error = e.error;
  const rounds = 12, warmups = 2, rows = [];
  async function drain() {
    queue.submit([]);
    await queue.onSubmittedWorkDone();
    if (error) throw error;
  }
  try {
    for (const n of sizes) {
      const size = n*64;
      const buffer = device.createBuffer({size,usage:GPUBufferUsage.VERTEX |
        GPUBufferUsage.COPY_DST | GPUBufferUsage.COPY_SRC});
      const read = device.createBuffer({size,usage:GPUBufferUsage.MAP_READ | GPUBufferUsage.COPY_DST});
      const write = (offset,data) => queue.writeBuffer(buffer,offset,data);
      const timed = methods(upload,write);
      for (const [name,changed,runs] of cases(n)) {
        // Bound transient allocations from highly fragmented uncapped writes.
        const repetitions = Math.min(Math.max(32,8388608/size), 2*Math.floor(32768/Math.max(1,runs)));
        const [a,b] = pair(n,changed,runs);
        const row = {n,name,changed,runs,repetitions};
        rows.push(row);
        const keys = Object.keys(timed);
        write(0,a);
        for (const key of keys) {
          const measurement = row[key] = {bytes:0,calls:0,us:[]};
          const check = methods(upload,(offset,data) => {
            measurement.calls++;
            measurement.bytes += data.byteLength;
            write(offset,data);
          })[key];
          const full = key === 'full' || (key === 'policy' && (runs >= 12 || changed >= n/2));
          for (const [prev,next] of [[a,b],[b,a]]) {
            measurement.calls = measurement.bytes = 0;
            check(prev,next);
            if (measurement.calls !== (full ? 1 : runs) || measurement.bytes !== (full ? size : changed*64))
              throw Error('unexpected traffic '+[n,name,key]);
            const encoder = device.createCommandEncoder();
            encoder.copyBufferToBuffer(buffer,0,read,0,size);
            queue.submit([encoder.finish()]);
            await read.mapAsync(GPUMapMode.READ);
            const actual = new Uint32Array(read.getMappedRange()), expected = new Uint32Array(next.buffer);
            for (let i = 0; i < actual.length; i++)
              if (actual[i] !== expected[i]) throw Error('readback '+[n,name,key,i]);
            read.unmap();
          }
        }
        await drain();
        // Rotate and reverse to balance all six execution orders.
        for (let round = -warmups; round < rounds; round++) {
          const order = keys.slice();
          for (let i = 0; i < (round+6)%3; i++) order.push(order.shift());
          if (round%2) order.reverse();
          for (const key of order) {
            const run = timed[key], start = performance.now();
            for (let i = 0; i < repetitions; i += 2) {
              run(a,b);
              run(b,a);
            }
            const us = 1000*(performance.now()-start)/repetitions;
            if (round >= 0) row[key].us.push(+us.toFixed(3));
            await drain();
          }
        }
      }
      buffer.destroy();
      read.destroy();
    }
    return {vendor,architecture,description,isFallbackAdapter,rounds,warmups,rows};
  } finally { device.destroy(); }
}
