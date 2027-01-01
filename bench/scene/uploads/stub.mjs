// Just enough of both graphics APIs for the direct renderers to run in Node.
// Nothing is drawn. The meter does the counting here and in a browser alike.
function stubGl() {
  const answers = {getError:0,isContextLost:false,getProgramParameter:true,getShaderInfoLog:'',getProgramInfoLog:''};
  return new Proxy({drawingBufferWidth:640,drawingBufferHeight:480},{get(target, name) {
    if (name in target || typeof name === 'symbol') return target[name];
    if (/^[A-Z_0-9]+$/.test(name)) return name;
    return target[name] = name in answers ? () => answers[name] : () => name.startsWith('create') || name === 'getUniformLocation' ? {name} : undefined;
  }});
}

function stubDevice() {
  const object = () => ({});
  const texture = ({size:[width,height]}) => ({width,height,createView:object,destroy() {}});
  const pass = () => ({setPipeline() {},setBindGroup() {},setVertexBuffer() {},setIndexBuffer() {},drawIndexed() {},end() {}});
  return {
    limits:{maxTextureDimension2D:8192,minUniformBufferOffsetAlignment:256}, // the WebGPU defaults
    lost:new Promise(() => {}),
    queue:{writeBuffer() {},submit() {}},
    createBuffer:({size,usage}) => ({size,usage,destroy() {}}),
    createTexture:texture,
    createCommandEncoder:() => ({beginRenderPass:pass,finish:object}),
    createShaderModule:object, createBindGroupLayout:object, createPipelineLayout:object, createBindGroup:object,
    createSampler:object, createRenderPipeline:object, createRenderPipelineAsync:async () => ({}),
    destroy() {},
  };
}

// Returns a canvas whose context and device the meter watches.
export function stubCanvas(meter) {
  const canvas = Object.assign(new EventTarget(),{width:640,height:480});
  let context;
  canvas.getContext = type => context ??= type === 'webgl2' ? meter.gl(stubGl()) :
    {configure() {},unconfigure() {},getCurrentTexture:() => ({createView:() => ({})})};
  Object.defineProperty(globalThis,'navigator',{configurable:true,value:{gpu:{
    getPreferredCanvasFormat:() => 'bgra8unorm',
    requestAdapter:async () => ({limits:{maxTextureDimension2D:8192},requestDevice:async () => meter.device(stubDevice())}),
  }}});
  globalThis.GPUBufferUsage = {INDEX:16,VERTEX:32,UNIFORM:64,COPY_DST:8};
  globalThis.GPUShaderStage = {VERTEX:1,FRAGMENT:2};
  globalThis.GPUTextureUsage = {TEXTURE_BINDING:4,RENDER_ATTACHMENT:16};
  return canvas;
}
