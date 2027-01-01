// The same geometry view in plain WebGPU. Record identity decides what to
// upload, as in renderer.mjs. All uniforms go up in one write per frame.
import {NDC_WEBGPU} from '../projection.mjs';
import {wgslShading, viewRays} from './pbr.mjs';
import {MAX_SUNS, background, identity, collectLights, collectDraws} from './scene.mjs';

const SAMPLES = 4;
// The flat shader ignores the sky rays and the last two node values.
const RAYS = 24+8*MAX_SUNS, NODE_FLOATS = 36;

// Keep the lighting in step with the GLSL in renderer.mjs.
const code = pbr => `
struct Frame {
  viewProjection: mat4x4f,
  eye: vec3f,
  ambient: vec3f,
  toSun: array<vec4f,${MAX_SUNS}>,
  sun: array<vec4f,${MAX_SUNS}>,${pbr ? '\n  rays: array<vec4f,3>,' : ''}
}
struct Node { world: mat4x4f, worldNormal: mat3x3f, albedo: vec3f, metalness: f32, roughness: f32 }
@group(0) @binding(0) var<uniform> frame: Frame;
@group(0) @binding(1) var<uniform> node: Node;

struct Varyings {
  @builtin(position) clip: vec4f,
  @location(0) worldPosition: vec3f,
  @location(1) shadingNormal: vec3f,
}
@vertex fn vertex(@location(0) position: vec3f, @location(1) normal: vec3f,
    @location(2) i0: vec4f, @location(3) i1: vec4f, @location(4) i2: vec4f, @location(5) i3: vec4f) -> Varyings {
  let p = node.world*mat4x4f(i0,i1,i2,i3)*vec4f(position,1);
  // Instance axes are orthogonal, so the inverse transpose is a rescale.
  let a = i0.xyz; let b = i1.xyz; let c = i2.xyz;
  let n = a*(normal.x/dot(a,a))+b*(normal.y/dot(b,b))+c*(normal.z/dot(c,c));
  return Varyings(frame.viewProjection*p,p.xyz,node.worldNormal*n);
}
${pbr ? pbrCode : flatCode}`;

const flatCode = `
@fragment fn fragment(in: Varyings) -> @location(0) vec4f {
  let n = normalize(in.shadingNormal);
  var light = frame.ambient+.25*max(dot(n,normalize(frame.eye-in.worldPosition)),0);
  for (var i = 0; i < ${MAX_SUNS}; i++) { light += frame.sun[i].xyz*max(dot(n,frame.toSun[i].xyz),0); }
  let c = min(node.albedo*light,vec3f(1));
  return vec4f(mix(12.92*c,1.055*pow(c,vec3f(1/2.4))-.055,step(vec3f(.0031308),c)),1);
}`;

// The same entry points as the GLSL in renderer.mjs.
const pbrCode = `
${wgslShading}
@fragment fn fragment(in: Varyings) -> @location(0) vec4f {
  let n = normalize(in.shadingNormal);
  let v = normalize(frame.eye-in.worldPosition);
  let r = max(node.roughness,.05);
  var light = indirect(n,v,frame.ambient,node.albedo,node.metalness,r);
  for (var i = 0; i < ${MAX_SUNS}; i++) {
    light += direct(n,v,frame.toSun[i].xyz,frame.sun[i].xyz,node.albedo,node.metalness,r);
  }
  return vec4f(display(light),1);
}
struct Sky { @builtin(position) clip: vec4f, @location(0) ray: vec3f }
@vertex fn skyVertex(@builtin(vertex_index) i: u32) -> Sky {
  // One triangle covers the screen.
  let p = vec2f(select(-1.,3.,i == 1),select(-1.,3.,i == 2));
  return Sky(vec4f(p,0,1),frame.rays[0].xyz+p.x*frame.rays[1].xyz+p.y*frame.rays[2].xyz);
}
@fragment fn skyFragment(in: Sky) -> @location(0) vec4f { return vec4f(display(backdrop(in.ray)),1); }`;

// A lost device takes every resource with it. Start again on a new one, then
// call restored. Errors that arrive between frames go to fail.
export async function createRenderer(canvas, {restored, fail, projector, pbr = false} = {}) {
  if (!projector?.viewProjection) throw Error('WebGPU diagnostic requires a Kern projector');
  const uploads = {count:0,bytes:0}, FRAME_FLOATS = RAYS+(pbr ? 12 : 0);
  let context, device, format, module, layout, pipelineLayout, pipelines, sky, geometry, nodes, single;
  let uniforms, bindings, values, targets;

  async function build() {
    const adapter = await navigator.gpu?.requestAdapter();
    if (!adapter) throw Error('WebGPU is unavailable');
    const next = await adapter.requestDevice();
    context ??= canvas.getContext('webgpu');
    if (!context) throw Error('WebGPU cannot draw to this canvas');
    device = next;
    // One bad object invalidates all that use it. Only the first error helps.
    next.onuncapturederror = e => {
      next.onuncapturederror = null;
      fail(Error(e.error.message));
    };
    next.lost.then(async () => {
      device = undefined;
      await build();
      restored();
    }).catch(fail);
    format = navigator.gpu.getPreferredCanvasFormat();
    context.configure({device,format,alphaMode:'opaque'});
    module = device.createShaderModule({code:code(pbr)});
    const {VERTEX,FRAGMENT} = GPUShaderStage;
    layout = device.createBindGroupLayout({entries:[
      {binding:0,visibility:VERTEX|FRAGMENT,buffer:{minBindingSize:4*FRAME_FLOATS}},
      {binding:1,visibility:VERTEX|FRAGMENT,buffer:{hasDynamicOffset:true,minBindingSize:4*NODE_FLOATS}},
    ]});
    pipelineLayout = device.createPipelineLayout({bindGroupLayouts:[layout]});
    pipelines = new Map();
    // Drawn first and without depth, so the hardware covers it.
    if (pbr) sky = device.createRenderPipeline({
      layout:pipelineLayout,
      vertex:{module,entryPoint:'skyVertex'},
      fragment:{module,entryPoint:'skyFragment',targets:[{format}]},
      depthStencil:{format:'depth24plus',depthWriteEnabled:false,depthCompare:'always'},
      multisample:{count:SAMPLES},
    });
    geometry = new Map();
    nodes = new Map();
    uniforms = values = targets = undefined;
    single = buffer(GPUBufferUsage.VERTEX,new Float32Array(identity));
  }

  function write(target, data) {
    device.queue.writeBuffer(target,0,data);
    uploads.count++;
    uploads.bytes += data.byteLength;
  }
  function buffer(usage, data) {
    const made = device.createBuffer({size:data.byteLength,usage:usage|GPUBufferUsage.COPY_DST});
    write(made,data);
    return made;
  }

  // WebGPU fixes the vertex stride in the pipeline. ORB1 uses few strides.
  function pipeline(stride) {
    if (!pipelines.has(stride)) pipelines.set(stride,device.createRenderPipeline({
      layout:pipelineLayout,
      vertex:{module,entryPoint:'vertex',buffers:[
        {arrayStride:4*stride,attributes:[0,1].map(i => ({shaderLocation:i,offset:12*i,format:'float32x3'}))},
        {arrayStride:64,stepMode:'instance',
          attributes:[0,1,2,3].map(i => ({shaderLocation:2+i,offset:16*i,format:'float32x4'}))},
      ]},
      fragment:{module,entryPoint:'fragment',targets:[{format}]},
      primitive:{topology:'triangle-list',cullMode:'back'},
      depthStencil:{format:'depth24plus',depthWriteEnabled:true,depthCompare:'less'},
      multisample:{count:SAMPLES},
    }));
    return pipelines.get(stride);
  }

  function syncGeometry(record) {
    let item = geometry.get(record.id);
    if (item?.record === record) return item;
    item?.vertices.destroy();
    item?.indices.destroy();
    item = {record,vertices:buffer(GPUBufferUsage.VERTEX,record.vertices),indices:buffer(GPUBufferUsage.INDEX,record.indices)};
    geometry.set(record.id,item);
    return item;
  }
  // An instance count never changes, so a batch can rewrite its buffer.
  function syncInstances({id, matrices}) {
    if (!matrices) return single;
    let item = nodes.get(id);
    if (!item) nodes.set(id,item = {matrices,instances:buffer(GPUBufferUsage.VERTEX,matrices)});
    else if (item.matrices !== matrices) {
      write(item.instances,matrices);
      item.matrices = matrices;
    }
    return item.instances;
  }
  function sweep(objects) {
    for (const [id,item] of nodes) if (!objects.has(id)) {
      item.instances.destroy();
      nodes.delete(id);
    }
    for (const [id,item] of geometry) if (!objects.has(id)) {
      item.vertices.destroy();
      item.indices.destroy();
      geometry.delete(id);
    }
  }

  // One aligned block for the frame, then one for each draw.
  function writeUniforms(draws, {ambient, toSun, sun}, camera, width, height) {
    const align = device.limits.minUniformBufferOffsetAlignment/4;
    const block = floats => Math.ceil(floats/align)*align;
    const start = block(FRAME_FLOATS), stride = block(NODE_FLOATS), length = start+stride*draws.length;
    if (!(values?.length >= length)) {
      uniforms?.destroy();
      values = new Float32Array(length);
      uniforms = device.createBuffer({size:4*length,usage:GPUBufferUsage.UNIFORM|GPUBufferUsage.COPY_DST});
      bindings = device.createBindGroup({layout,entries:[
        {binding:0,resource:{buffer:uniforms,size:4*FRAME_FLOATS}},
        {binding:1,resource:{buffer:uniforms,size:4*NODE_FLOATS}},
      ]});
    }
    projector.viewProjection(camera,{width,height},{ndcMode:NDC_WEBGPU,out:values.subarray(0,16)});
    values.set(camera.eye,16);
    values.set(ambient,20);
    for (let i = 0; i < MAX_SUNS; i++) {
      values.set(toSun.subarray(3*i,3*i+3),24+4*i);
      values.set(sun.subarray(3*i,3*i+3),24+4*(MAX_SUNS+i));
    }
    if (pbr) values.set(viewRays(values),RAYS);
    draws.forEach(({world,worldNormal,albedo,metalness,roughness},i) => {
      const at = start+stride*i;
      values.set(world,at);
      for (let c = 0; c < 3; c++) values.set(worldNormal.slice(3*c,3*c+3),at+16+4*c);
      values.set(albedo,at+28);
      values[at+31] = metalness;
      values[at+32] = roughness;
    });
    device.queue.writeBuffer(uniforms,0,values,0,length);
    return i => 4*(start+stride*i);
  }

  function attachments(width, height) {
    if (targets?.width !== width || targets.height !== height) {
      targets?.color.destroy();
      targets?.depth.destroy();
      const target = format => device.createTexture({size:[width,height],format,
        sampleCount:SAMPLES,usage:GPUTextureUsage.RENDER_ATTACHMENT});
      targets = {width,height,color:target(format),depth:target('depth24plus')};
    }
    const [r,g,b] = background;
    return {
      colorAttachments:[{view:targets.color.createView(),resolveTarget:context.getCurrentTexture().createView(),
        clearValue:{r,g,b,a:1},loadOp:'clear',storeOp:'discard'}],
      depthStencilAttachment:{view:targets.depth.createView(),depthClearValue:1,depthLoadOp:'clear',depthStoreOp:'discard'},
    };
  }

  await build();
  return {
    uploads,
    get device() { return device; },
    get limit() { return device?.limits.maxTextureDimension2D ?? Infinity; },
    render({objects, camera}) {
      const {draws,stats} = collectDraws(objects);
      if (!device) return {draws:0,instances:0,triangles:0};
      const {width,height} = canvas, lights = collectLights(objects);
      sweep(objects);
      const offset = writeUniforms(draws,lights,camera,width,height);
      const encoder = device.createCommandEncoder(), pass = encoder.beginRenderPass(attachments(width,height));
      if (pbr) {
        pass.setPipeline(sky);
        pass.setBindGroup(0,bindings,[offset(0)]); // The sky reads only the frame.
        pass.draw(3);
        stats.draws++;
        stats.instances++;
        stats.triangles++;
      }
      draws.forEach(({node,geometry,instances},i) => {
        const shape = syncGeometry(geometry);
        pass.setPipeline(pipeline(geometry.stride));
        pass.setBindGroup(0,bindings,[offset(i)]);
        pass.setVertexBuffer(0,shape.vertices);
        pass.setVertexBuffer(1,syncInstances(node));
        pass.setIndexBuffer(shape.indices,'uint32');
        pass.drawIndexed(geometry.indices.length,instances);
      });
      pass.end();
      device.queue.submit([encoder.finish()]);
      return stats;
    },
  };
}
