// Runs in the page before its own script. It notes the largest upload, can leave out one
// mesh of the picture, loses a device on request and simulates a weaker GPU.
export function instrument(block) {
  const devices = [], seen = {largest:0,hidden:undefined,skipped:0};
  let adapters = 0, software = false;
  const wrap = (type, name, make) => { type.prototype[name] = make(type.prototype[name]); };
  // Uniforms hold cameras and nodes, never the shape of the doe.
  const upload = bytes => { seen.largest = Math.max(seen.largest,bytes); };
  const skip = count => count === seen.hidden && ++seen.skipped > 0;
  // A view of an object with some of its properties replaced.
  const limited = (limits, values) => new Proxy(limits,{get:(o,key) => values[key] ?? o[key]});

  wrap(GPU,'requestAdapter',call => async function(...args) {
    adapters++;
    if (block.webgpu) return null;
    const adapter = await call.apply(this,args);
    software ||= !!adapter?.info.isFallbackAdapter;
    return adapter;
  });
  wrap(GPUAdapter,'requestDevice',call => async function(...args) {
    const device = await call.apply(this,args);
    devices.push(device);
    if (block.palette) Object.defineProperty(device,'limits',{value:limited(device.limits,{maxStorageBuffersInVertexStage:0})});
    return device;
  });
  wrap(GPUQueue,'writeBuffer',call => function(buffer, offset, data, from, size) {
    if (!(buffer.usage & GPUBufferUsage.UNIFORM)) upload(size === undefined ? data.byteLength : size*(data.BYTES_PER_ELEMENT ?? 1));
    return call.apply(this,arguments);
  });
  // Shadow passes have no color attachment. The hidden mesh keeps its shadow.
  const colored = new WeakSet();
  wrap(GPUCommandEncoder,'beginRenderPass',call => function(options) {
    const pass = call.call(this,options);
    if ([...options.colorAttachments].length) colored.add(pass);
    return pass;
  });
  wrap(GPURenderPassEncoder,'drawIndexed',call => function(count, ...rest) {
    if (!colored.has(this) || !skip(count)) call.call(this,count,...rest);
  });

  const gl2 = WebGL2RenderingContext;
  wrap(HTMLCanvasElement,'getContext',call => function(type, ...rest) {
    return block.webgl2 && type === 'webgl2' ? null : call.call(this,type,...rest);
  });
  wrap(gl2,'bufferData',call => function(...args) {
    upload(args[1]?.byteLength ?? 0);
    return call.apply(this,args);
  });
  wrap(gl2,'texSubImage2D',call => function(...args) {
    upload(args.at(-1)?.byteLength ?? 0);
    return call.apply(this,args);
  });
  wrap(gl2,'drawElementsInstanced',call => function(mode, count, ...rest) {
    if (this.getParameter(this.FRAMEBUFFER_BINDING) || !skip(count)) call.call(this,mode,count,...rest);
  });
  wrap(gl2,'getParameter',call => function(name) {
    return block.palette && name === this.MAX_VERTEX_TEXTURE_IMAGE_UNITS ? 0 : call.call(this,name);
  });

  const canvas = () => document.querySelector('#stage canvas');
  globalThis.wildlifeTest = Object.assign(seen,{
    lose(backend) {
      if (backend === 'webgpu') devices.at(-1).destroy();
      else canvas().getContext('webgl2').getExtension('WEBGL_lose_context').loseContext();
    },
    // A canvas answers only for the API that it is bound to.
    actual() {
      const gl = canvas().getContext('webgl2');
      const info = gl?.getExtension('WEBGL_debug_renderer_info');
      const named = info ? gl.getParameter(info.UNMASKED_RENDERER_WEBGL) : '';
      return {backend:gl ? 'webgl2' : canvas().getContext('webgpu') ? 'webgpu' : undefined,
        adapters,software:software || /swiftshader|llvmpipe/i.test(named)};
    },
  });
}
