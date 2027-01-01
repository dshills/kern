// A plain WebGPU backend for a validated std/scene registry. The caller
// collects the draws, lights and camera. This file only uploads and draws.
//
//   const renderer = await createRenderer(canvas);
//   renderer.draw({draws,stats,ambient,toSun,sun,viewProjection,eye,background});
//   renderer.dispose();
//
// Shading is Lambert in linear light, clamped and then encoded as sRGB. The
// background is sRGB already. Roughness, metalness and eye have no effect,
// unless the frame has shading:'pbr'. Then a GGX highlight and a reflection of
// the ambient light share the energy with the diffuse part. The first such
// frame compiles the shaders. Maps have no effect in either.
//
// Any failure releases every GPU resource and is final for this renderer. Call
// createRenderer again on the same canvas to recover, from a lost device too.
// WebGPU reports its own errors late, so the next draw throws those.
import {MIN_ROUGHNESS, ggxTotal, ggxEdge} from './scene.mjs';

const MAX_SUNS = 4, SAMPLES = 4, DEPTH = 'depth24plus';
const STRIDES = [6,8,12]; // f32 components per vertex in scene opcodes 2, 13 and 14
const FRAME_FLOATS = 24+8*MAX_SUNS, NODE_FLOATS = 36;

const code = pbr => `
struct Frame {
  viewProjection: mat4x4f,
  ambient: vec3f,
  toSun: array<vec4f,${MAX_SUNS}>,
  sun: array<vec4f,${MAX_SUNS}>,${pbr ? '\n  eye: vec3f,' : ''}
}
struct Node { world: mat4x4f, worldNormal: mat3x3f, albedo: vec3f${pbr ? ', metalness: f32, roughness: f32' : ''} }
@group(0) @binding(0) var<uniform> frame: Frame;
@group(0) @binding(1) var<uniform> node: Node;

struct Varyings { @builtin(position) clip: vec4f, @location(0) normal: vec3f${pbr ? ', @location(1) toEye: vec3f' : ''} }
fn largest(v: vec3f) -> f32 { return max(max(abs(v.x),abs(v.y)),abs(v.z)); }

@vertex fn vertex(@location(0) position: vec3f, @location(1) normal: vec3f,
    @location(2) i0: vec4f, @location(3) i1: vec4f, @location(4) i2: vec4f, @location(5) i3: vec4f) -> Varyings {
  // The cofactors are the inverse transpose up to a positive factor. Scale the
  // axes first, so that tiny instances do not underflow.
  let size = max(max(largest(i0.xyz),largest(i1.xyz)),largest(i2.xyz));
  let a = i0.xyz/size; let b = i1.xyz/size; let c = i2.xyz/size;
  let n = cross(b,c)*normal.x+cross(c,a)*normal.y+cross(a,b)*normal.z;
  let p = node.world*(mat4x4f(i0,i1,i2,i3)*vec4f(position,1));
  return Varyings(frame.viewProjection*p,node.worldNormal*n${pbr ? ',frame.eye-p.xyz' : ''});
}
${pbr ? pbrLight : ''}@fragment fn fragment(in: Varyings) -> @location(0) vec4f {
  let n = normalize(in.normal);
${pbr ? '  let c = min(shade(n,normalize(in.toEye/largest(in.toEye))),vec3f(1));' : `  var light = frame.ambient;
  for (var i = 0; i < ${MAX_SUNS}; i++) { light += frame.sun[i].xyz*max(dot(n,frame.toSun[i].xyz),0); }
  let c = min(node.albedo*light,vec3f(1));`}
  return vec4f(mix(12.92*c,1.055*pow(c,vec3f(1/2.4))-.055,step(vec3f(.0031308),c)),1);
}`;

// Keep in step with the GLSL in webgl2.mjs. The lights are irradiance over pi,
// so the pi in the GGX distribution and in the diffuse term cancels.
const pbrLight = `
// Single-bounce reflectance of uniform light: with Fresnel 1, then the edge.
fn bounce(c: f32, r: f32) -> vec2f {
  let s = c/(c+1.2*r*r+.002);
  let powers = vec4f(1,s,s*s,s*s*s); let rough = vec4f(1,r,r*r,r*r*r);
  let total = clamp(dot(powers,mat4x4f(${ggxTotal})*rough),.01,1);
  return vec2f(total,clamp(pow(1-c,5)*dot(powers,mat4x4f(${ggxEdge})*rough),0,total));
}
// Light that leaves after more bounces has met the surface color more often.
fn rebound(f0: vec3f, total: f32) -> vec3f { return 1+f0*(1/total-1); }
fn reflectance(f0: vec3f, e: vec2f) -> vec3f { return (f0*e.x+(1-f0)*e.y)*rebound(f0,e.x); }

fn shade(n: vec3f, v: vec3f) -> vec3f {
  let r = max(node.roughness,${MIN_ROUGHNESS}); let a = r*r; let a2 = a*a;
  let f0 = mix(vec3f(.04),node.albedo,node.metalness);
  // Interpolated normals can lean away from the eye along an outline.
  let nv = clamp(dot(n,v),.0001,1);
  let e = bounce(nv,r);
  let mirror = reflectance(f0,e);
  // A material mixes a metal with a dielectric, and only the latter has a
  // diffuse layer. What its coat reflects, both ways, never gets there.
  let diffuse = node.albedo*(1-node.metalness)*(1-reflectance(vec3f(.04),e).x);
  // Ambient light is uniform, so its reflection needs no direction.
  var light = frame.ambient*(diffuse+mirror);
  for (var i = 0; i < ${MAX_SUNS}; i++) {
    let l = frame.toSun[i].xyz;
    let nl = min(dot(n,l),1);
    if (nl <= 0) { continue; }
    let half = l+v;
    let h = half/max(length(half),.0001);
    // 1-dot(n,h)^2 loses every digit in the middle of a sharp highlight.
    let nh = dot(n,h); let off = cross(n,h);
    let d = a2*nh*nh+dot(off,off);
    let masking = .5/(nl*sqrt(nv*nv*(1-a2)+a2)+nv*sqrt(nl*nl*(1-a2)+a2));
    let fresnel = f0+(1-f0)*pow(1-clamp(dot(v,h),0,1),5);
    light += frame.sun[i].xyz*nl*(diffuse*(1-reflectance(vec3f(.04),bounce(nl,r)).x)
      +fresnel*rebound(f0,e.x)*(a2/(d*d)*masking));
  }
  return light;
}
`;

export async function createRenderer(canvas) {
  const adapter = await navigator.gpu?.requestAdapter();
  if (!adapter) throw Error('WebGPU is unavailable');
  const {maxTextureDimension2D} = adapter.limits; // The default is less than some displays need.
  const device = await adapter.requestDevice({requiredLimits:{maxTextureDimension2D}});
  // Scene IDs to GPU buffers. The registry replaces an array when its content
  // changes, so array identity decides what to upload.
  const vertices = new Map(), indices = new Map(), instances = new Map();
  let context, failure, released = false, values, uniforms, bindings, targets;

  function dispose() {
    if (released) return;
    released = true;
    failure ??= Error('The WebGPU renderer is disposed');
    for (const cache of [vertices,indices,instances]) cache.clear();
    values = uniforms = bindings = targets = undefined;
    context?.unconfigure();
    device.destroy(); // This frees every buffer and texture.
  }
  function fail(error) {
    failure ??= error;
    dispose();
  }
  // One bad object invalidates all that use it, so keep only the first error.
  device.onuncapturederror = e => fail(Error('WebGPU: '+e.error.message));
  device.lost.then(({message}) => fail(Error('The WebGPU device was lost. '+message)));

  try {
    context = canvas.getContext('webgpu');
    if (!context) throw Error('WebGPU cannot draw to this canvas');
    const format = navigator.gpu.getPreferredCanvasFormat();
    context.configure({device,format,alphaMode:'opaque'});
    const module = device.createShaderModule({code:code(false)});
    const layout = device.createBindGroupLayout({entries:[
      {binding:0,visibility:GPUShaderStage.VERTEX|GPUShaderStage.FRAGMENT,buffer:{minBindingSize:4*FRAME_FLOATS}},
      {binding:1,visibility:GPUShaderStage.VERTEX|GPUShaderStage.FRAGMENT,buffer:{hasDynamicOffset:true,minBindingSize:4*NODE_FLOATS}},
    ]});
    const pipelineLayout = device.createPipelineLayout({bindGroupLayouts:[layout]});
    // WebGPU fixes the vertex stride in the pipeline. Build the diffuse ones
    // now, so that a shader or pipeline error rejects createRenderer.
    const pipeline = (module, stride) => ({
      layout:pipelineLayout,
      vertex:{module,entryPoint:'vertex',buffers:[
        {arrayStride:4*stride,attributes:[0,1].map(i => ({shaderLocation:i,offset:12*i,format:'float32x3'}))},
        {arrayStride:64,stepMode:'instance',attributes:[0,1,2,3].map(i => ({shaderLocation:2+i,offset:16*i,format:'float32x4'}))},
      ]},
      fragment:{module,entryPoint:'fragment',targets:[{format}]},
      primitive:{topology:'triangle-list',cullMode:'back'},
      depthStencil:{format:DEPTH,depthWriteEnabled:true,depthCompare:'less'},
      multisample:{count:SAMPLES},
    });
    const diffuse = new Map(await Promise.all(STRIDES.map(async stride =>
      [stride,await device.createRenderPipelineAsync(pipeline(module,stride))])));
    let physical;
    if (failure) throw failure;

    function pipelinesFor(shading = 'diffuse') {
      if (shading === 'diffuse') return diffuse;
      if (shading !== 'pbr') throw Error('Unknown direct shading '+shading);
      if (!physical) {
        const module = device.createShaderModule({code:code(true)});
        physical = new Map(STRIDES.map(stride => [stride,device.createRenderPipeline(pipeline(module,stride))]));
      }
      return physical;
    }
    const single = sync(new Map(),0,GPUBufferUsage.VERTEX,new Float32Array([1,0,0,0, 0,1,0,0, 0,0,1,0, 0,0,0,1]));

    function sync(cache, id, usage, data) {
      let item = cache.get(id);
      if (item?.data === data) return item.buffer;
      if (item?.buffer.size !== data.byteLength) {
        item?.buffer.destroy();
        item = {buffer:device.createBuffer({size:data.byteLength,usage:usage|GPUBufferUsage.COPY_DST})};
        cache.set(id,item);
      }
      device.queue.writeBuffer(item.buffer,0,data);
      item.data = data;
      return item.buffer;
    }
    function sweep(cache, live) {
      for (const [id,{buffer}] of cache) if (!live.has(id)) {
        buffer.destroy();
        cache.delete(id);
      }
    }

    // One aligned block for the frame, then one for each draw, in one write.
    function writeUniforms({draws, ambient, toSun, sun, viewProjection, eye, shading}) {
      const align = device.limits.minUniformBufferOffsetAlignment/4;
      const block = floats => Math.ceil(floats/align)*align;
      const start = block(FRAME_FLOATS), stride = block(NODE_FLOATS);
      const length = start+stride*Math.max(1,draws.length);
      if (!(values?.length >= length)) {
        uniforms?.destroy();
        values = new Float32Array(Math.max(length,2*(values?.length ?? 0)));
        uniforms = device.createBuffer({size:values.byteLength,usage:GPUBufferUsage.UNIFORM|GPUBufferUsage.COPY_DST});
        bindings = device.createBindGroup({layout,entries:[
          {binding:0,resource:{buffer:uniforms,size:4*FRAME_FLOATS}},
          {binding:1,resource:{buffer:uniforms,size:4*NODE_FLOATS}},
        ]});
      }
      values.set(viewProjection,0);
      values.set(ambient,16);
      for (let i = 0; i < 3*MAX_SUNS; i++) {
        const at = 20+4*Math.floor(i/3)+i%3;
        values[at] = toSun[i];
        values[at+4*MAX_SUNS] = sun[i];
      }
      const pbr = shading === 'pbr';
      if (pbr) values.set(eye,20+8*MAX_SUNS);
      draws.forEach(({world,worldNormal,albedo,metalness,roughness},i) => {
        const at = start+stride*i;
        values.set(world,at);
        for (let j = 0; j < 9; j++) values[at+16+4*Math.floor(j/3)+j%3] = worldNormal[j];
        values.set(albedo,at+28);
        if (pbr) values.set([metalness,roughness],at+31);
      });
      device.queue.writeBuffer(uniforms,0,values,0,length);
      return i => 4*(start+stride*i);
    }

    function attachments([r,g,b]) {
      const {width,height} = canvas, limit = device.limits.maxTextureDimension2D;
      if (!width || !height || width > limit || height > limit) {
        throw Error('WebGPU cannot draw a '+width+' by '+height+' canvas. The limit is '+limit);
      }
      if (targets?.color.width !== width || targets.color.height !== height) {
        targets?.color.destroy();
        targets?.depth.destroy();
        const target = format => device.createTexture({size:[width,height],format,
          sampleCount:SAMPLES,usage:GPUTextureUsage.RENDER_ATTACHMENT});
        targets = {color:target(format),depth:target(DEPTH)};
      }
      return {
        colorAttachments:[{view:targets.color.createView(),resolveTarget:context.getCurrentTexture().createView(),
          clearValue:{r,g,b,a:1},loadOp:'clear',storeOp:'discard'}],
        depthStencilAttachment:{view:targets.depth.createView(),depthClearValue:1,depthLoadOp:'clear',depthStoreOp:'discard'},
      };
    }

    function render(frame) {
      const {draws} = frame, shapes = new Set(), batches = new Set(), pipelines = pipelinesFor(frame.shading);
      for (const {node,geometry} of draws) {
        if (!pipelines.has(geometry.stride)) throw Error('Unknown vertex stride '+geometry.stride+' (ID '+geometry.id+')');
        shapes.add(geometry.id);
        if (node.matrices) batches.add(node.id);
      }
      // Free what this frame no longer draws before it uploads more.
      sweep(vertices,shapes);
      sweep(indices,shapes);
      sweep(instances,batches);
      const offset = writeUniforms(frame), encoder = device.createCommandEncoder();
      const pass = encoder.beginRenderPass(attachments(frame.background));
      draws.forEach(({node,geometry,instances:count},i) => {
        pass.setPipeline(pipelines.get(geometry.stride));
        pass.setBindGroup(0,bindings,[offset(i)]);
        pass.setVertexBuffer(0,sync(vertices,geometry.id,GPUBufferUsage.VERTEX,geometry.vertices));
        pass.setVertexBuffer(1,node.matrices ? sync(instances,node.id,GPUBufferUsage.VERTEX,node.matrices) : single);
        pass.setIndexBuffer(sync(indices,geometry.id,GPUBufferUsage.INDEX,geometry.indices),'uint32');
        pass.drawIndexed(geometry.indices.length,count);
      });
      pass.end();
      device.queue.submit([encoder.finish()]);
    }

    return {
      backend:'webgpu',
      draw(frame) {
        if (failure) throw failure;
        try { render(frame); }
        catch (error) { fail(error); throw error; }
      },
      dispose,
    };
  } catch (error) {
    fail(error);
    throw failure;
  }
}
