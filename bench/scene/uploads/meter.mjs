// Counts what a renderer sends through the browser's graphics API. It wraps a
// real or a stubbed WebGL 2 context or WebGPU device, and keeps a copy of each
// buffer. So it knows how much of a write was new, and what each draw reads.
//
// It wraps the calls that the direct renderers use for buffers. A buffer filled
// in another way would differ from its copy here and fail the check in run.mjs.
const wordsOf = data => new Uint32Array(data.buffer,data.byteOffset,data.byteLength/4);
const ROLES = ['vertices','indices','instances','uniforms'];

function differing(words, old, start = 0) {
  let n = 0;
  for (let i = 0; i < words.length; i++) if (words[i] !== old[start+i]) n++;
  return 4*n;
}

// onDraw gets the copies that a draw reads, when the GPU may first read them.
export function createMeter(onDraw) {
  const buffers = new WeakMap();
  let writes = [], uniforms = {calls:0,bytes:0}, storage = 0;
  const wrap = (object, name, before) => {
    const original = object[name];
    object[name] = function(...args) {
      const after = before(...args), result = original.apply(object,args);
      after?.(result);
      return result;
    };
  };
  const held = buffer => buffers.get(buffer) ?? buffers.set(buffer,{}).get(buffer);

  // New storage counts as changed only where it differs from storage of the
  // same size that it replaces.
  function write(buffer, data, offset = 0, replace = false) {
    const item = held(buffer), words = wordsOf(data);
    const old = item.words?.length === words.length || !replace ? item.words : undefined;
    const changed = old ? differing(words,old,offset/4) : data.byteLength;
    if (replace) item.words = words.slice();
    else item.words.set(words,offset/4);
    writes.push({item,bytes:data.byteLength,changed});
  }
  function read(slots, indexCount, instanceCount) {
    for (const role of ['vertices','indices','instances']) held(slots[role]).role = role;
    const words = role => held(slots[role]).words;
    return {vertices:words('vertices'),indices:words('indices'),instances:words('instances'),indexCount,instanceCount};
  }

  function gl(gl) {
    const none = {}, arrays = new WeakMap([[none,{}]]);
    let array = none, vertexBuffer;
    const slots = () => arrays.get(array);
    const bound = target => target === gl.ARRAY_BUFFER ? vertexBuffer : slots().indices;
    wrap(gl,'bindVertexArray',next => {
      array = next ?? none;
      if (!arrays.has(array)) arrays.set(array,{});
    });
    wrap(gl,'bindBuffer',(target, buffer) => {
      if (target === gl.ARRAY_BUFFER) vertexBuffer = buffer;
      else if (target === gl.ELEMENT_ARRAY_BUFFER) slots().indices = buffer;
      else throw Error('The meter does not know this buffer target');
    });
    wrap(gl,'vertexAttribPointer',location => {
      if (location === 0) slots().vertices = vertexBuffer;
      if (location === 2) slots().instances = vertexBuffer;
    });
    wrap(gl,'bufferData',(target, data, usage, ...rest) => {
      if (!ArrayBuffer.isView(data) || rest.length) throw Error('The meter does not know this form of bufferData');
      storage++;
      write(bound(target),data,0,true);
    });
    wrap(gl,'bufferSubData',(target, offset, data, ...rest) => {
      if (rest.length) throw Error('The meter does not know this form of bufferSubData');
      write(bound(target),data,offset);
    });
    wrap(gl,'drawElementsInstanced',(mode, count, type, offset, instances) => onDraw(read(slots(),count,instances)));
    const uniform = (location, ...args) => {
      const values = args.at(-1);
      uniforms.calls++;
      uniforms.bytes += 4*(values.length ?? args.length);
    };
    for (const n of [1,2,3,4]) for (const type of ['f','i','ui']) for (const v of ['','v']) wrap(gl,'uniform'+n+type+v,uniform);
    for (const size of ['2','3','4','2x3','3x2','2x4','4x2','3x4','4x3']) wrap(gl,'uniformMatrix'+size+'fv',uniform);
    return gl;
  }

  function device(device) {
    let draws = [];
    wrap(device,'createBuffer',({size,usage,mappedAtCreation}) => {
      if (mappedAtCreation) throw Error('The meter does not know mapped buffers');
      storage++;
      return buffer => buffers.set(buffer,{words:new Uint32Array(size/4),fresh:true,
        ...usage & GPUBufferUsage.UNIFORM && {role:'uniforms'}});
    });
    wrap(device.queue,'writeBuffer',(buffer, offset, data, from = 0, count = data.length-from) => {
      const part = data.subarray(from,from+count), item = held(buffer);
      if (item.role === 'uniforms') {
        uniforms.calls++;
        uniforms.bytes += part.byteLength;
        return;
      }
      write(buffer,part,offset);
      // Zeros in new storage were sent too, and nothing was there to keep.
      if (item.fresh) writes.at(-1).changed = part.byteLength;
      item.fresh = false;
    });
    wrap(device,'createCommandEncoder',() => encoder => wrap(encoder,'beginRenderPass',() => pass => {
      const slots = {};
      wrap(pass,'setVertexBuffer',(slot, buffer) => { slots[['vertices','instances'][slot]] = buffer; });
      wrap(pass,'setIndexBuffer',buffer => { slots.indices = buffer; });
      wrap(pass,'drawIndexed',(count, instances) => { draws.push([{...slots},count,instances]); });
    }));
    // All earlier writes reach the GPU before the draws of a submission.
    wrap(device.queue,'submit',() => {
      for (const draw of draws) onDraw(read(...draw));
      draws = [];
    });
    return device;
  }

  // What was sent since the last call. New storage is a buffer created by
  // WebGPU, or (re)allocated by bufferData.
  function take() {
    const sent = Object.fromEntries(ROLES.map(role => [role,{calls:0,bytes:0,...role !== 'uniforms' && {changed:0}}]));
    Object.assign(sent.uniforms,uniforms);
    for (const {item:{role},bytes,changed} of writes) {
      // Only the identity matrix for single meshes can await its first draw.
      const sum = sent[role ?? 'instances'];
      sum.calls++;
      sum.bytes += bytes;
      sum.changed += changed;
    }
    const result = {...sent,storage};
    writes = [];
    uniforms = {calls:0,bytes:0};
    storage = 0;
    return result;
  }
  return {gl,device,take};
}
