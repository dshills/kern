// The same geometry view in plain WebGPU. Record identity decides what to
// upload, as in renderer.mjs. All uniforms go up in one write per frame.
import {NDC_WEBGPU} from '../projection.mjs';
import {wgslShading, wgsl, viewRays} from './pbr.mjs';
import {LAYERS, MAP_SIZE, receiverSource, sunlightSource, collectShadows, countShadows} from './shadow.mjs';
import {MAP_LAYERS, surfaceOf, mappingSource, reliefSource} from './surface.mjs';
import {MAX_SUNS, background, identity, collectLights, collectDraws} from './scene.mjs';

const SAMPLES = 4;
// Shaders without PBR or shadows ignore the values that those modes add.
const RAYS = 24+8*MAX_SUNS, SHADOWS = RAYS+12, NODE_FLOATS = 36;

// Keep the lighting in step with the GLSL in renderer.mjs.
const code = (pbr, shadows, surfaces) => `
struct Frame {
  viewProjection: mat4x4f,
  eye: vec3f,
  ambient: vec3f,
  toSun: array<vec4f,${MAX_SUNS}>,
  sun: array<vec4f,${MAX_SUNS}>,${pbr ? '\n  rays: array<vec4f,3>,' : ''}${shadows ? `
  shadowMatrix: array<mat4x4f,${LAYERS}>,
  texel: array<vec4f,${LAYERS}>,
  toKey: vec3f,
  key: f32,` : ''}
}
struct Node { world: mat4x4f, worldNormal: mat3x3f, albedo: vec3f, metalness: f32, roughness: f32${shadows || surfaces ? ', layer: f32' : ''}${surfaces ? ', surface: f32, turned: f32' : ''} }
@group(0) @binding(0) var<uniform> frame: Frame;
@group(0) @binding(1) var<uniform> node: Node;

struct Varyings {
  @builtin(position) clip: vec4f,
  @location(0) worldPosition: vec3f,
  @location(1) shadingNormal: vec3f,${shadows ? '\n  @location(2) shadowPosition: vec3f,' : ''}${surfaces ? `
  @location(3) mapAt: vec3f,
  @location(4) gradientU: vec3f,
  @location(5) gradientV: vec3f,` : ''}
}
@vertex fn vertex(@location(0) position: vec3f, @location(1) normal: vec3f,
    @location(2) i0: vec4f, @location(3) i1: vec4f, @location(4) i2: vec4f, @location(5) i3: vec4f${surfaces ? ', @location(6) uv: vec2f, @builtin(instance_index) instance: u32' : ''}) -> Varyings {
  let p = node.world*mat4x4f(i0,i1,i2,i3)*vec4f(position,1);
  // Instance axes are orthogonal, so the inverse transpose is a rescale.
  let a = i0.xyz; let b = i1.xyz; let c = i2.xyz;
  let n = a*(normal.x/dot(a,a))+b*(normal.y/dot(b,b))+c*(normal.z/dot(c,c));${surfaces ? surfaceVertex : ''}${shadows ? `
  let turned = node.worldNormal*n;
  var q = vec3f(0);
  if (node.layer >= 0) {
    let layer = i32(node.layer);
    q = (frame.shadowMatrix[layer]*vec4f(receiver(p.xyz,normalize(turned),frame.toKey,frame.texel[layer].x),1)).xyz;
  }
  return Varyings(frame.viewProjection*p,p.xyz,turned,q${surfaces ? ',mapAt,gradientU,gradientV' : ''});` : `
  return Varyings(frame.viewProjection*p,p.xyz,node.worldNormal*n${surfaces ? ',mapAt,gradientU,gradientV' : ''});`}
}
${pbr ? pbrCode(shadows,surfaces) : flatCode}`;
const surfaceVertex = `
  var mapAt = vec3f(0);
  var gradientU = vec3f(0);
  var gradientV = vec3f(0);
  if (node.surface >= 0) {
    let m = node.world*mat4x4f(i0,i1,i2,i3);
    let axes = mat3x3f(m[0].xyz,m[1].xyz,m[2].xyz);
    let size = vec3f(length(axes[0]),length(axes[1]),length(axes[2]));
    let side = facing(normal/size,node.turned);
    let part = f32(instance);
    let way = mirror(part,node.surface);
    mapAt = vec3f(phase(part,node.surface)+way*mapPoint(position,size,side,node.surface,uv.x),mapped(size,side,node.surface,node.turned));
    gradientU = axes*(way.x*alongU(position,size,side,node.surface)/size);
    gradientV = axes*(way.y*alongV(size,side,node.surface)/size);
  }`;

const instanceLayout = {arrayStride:64,stepMode:'instance',
  attributes:[0,1,2,3].map(i => ({shaderLocation:2+i,offset:16*i,format:'float32x4'}))};

const flatCode = `
@fragment fn fragment(in: Varyings) -> @location(0) vec4f {
  let n = normalize(in.shadingNormal);
  var light = frame.ambient+.25*max(dot(n,normalize(frame.eye-in.worldPosition)),0);
  for (var i = 0; i < ${MAX_SUNS}; i++) { light += frame.sun[i].xyz*max(dot(n,frame.toSun[i].xyz),0); }
  let c = min(node.albedo*light,vec3f(1));
  return vec4f(mix(12.92*c,1.055*pow(c,vec3f(1/2.4))-.055,step(vec3f(.0031308),c)),1);
}`;

// The same entry points as the GLSL in renderer.mjs.
const pbrCode = (shadows, surfaces) => `
${wgslShading}${shadows ? shadowCode : ''}${surfaces ? surfaceCode(shadows ? 2 : 1) : ''}
@fragment fn fragment(in: Varyings) -> @location(0) vec4f {
  ${surfaces ? 'var' : 'let'} n = normalize(in.shadingNormal);
  let v = normalize(frame.eye-in.worldPosition);
  ${surfaces ? 'var' : 'let'} r = max(node.roughness,.05);${surfaces ? surfaceBody : ''}
  var light = indirect(n,v,frame.ambient,${surfaces ? 'base' : 'node.albedo'},node.metalness,r);${shadows ? `
  let key = i32(frame.key);
  var lit = 1.;
  ${surfaces ? `// Folds can lean toward a sun that the surface itself faces away from.
  if (node.layer >= 0) { lit = select(0,sunlight(in.shadowPosition,node.layer),dot(flatNormal,frame.toKey) > 0); }` :
  'if (node.layer >= 0 && dot(n,frame.toKey) > 0) { lit = sunlight(in.shadowPosition,node.layer); }'}` : ''}
  for (var i = 0; i < ${MAX_SUNS}; i++) {
    light += ${shadows ? 'select(1,lit,i == key)*' : ''}direct(n,v,frame.toSun[i].xyz,frame.sun[i].xyz,${surfaces ? 'base' : 'node.albedo'},node.metalness,r);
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

const shadowCode = `
@group(1) @binding(0) var shadowMap: texture_depth_2d_array;
@group(1) @binding(1) var shadowSampler: sampler_comparison;
fn tap(q: vec3f, layer: f32) -> f32 {
  return textureSampleCompareLevel(shadowMap,shadowSampler,q.xy,i32(layer),q.z);
}
${wgsl(receiverSource+sunlightSource)}
override casterLayer = 0;
@vertex fn caster(@location(0) position: vec3f,
    @location(2) i0: vec4f, @location(3) i1: vec4f, @location(4) i2: vec4f, @location(5) i3: vec4f) -> @builtin(position) vec4f {
  let q = frame.shadowMatrix[casterLayer]*(node.world*mat4x4f(i0,i1,i2,i3)*vec4f(position,1));
  // Texture rows run down from the top of clip space.
  return vec4f(2*q.x-1,1-2*q.y,q.z,1);
}`;

// The same mapping and blending as the GLSL in renderer.mjs.
const surfaceCode = group => `
@group(${group}) @binding(0) var albedoMap: texture_2d_array<f32>;
@group(${group}) @binding(1) var reliefMap: texture_2d_array<f32>;
@group(${group}) @binding(2) var surfaceSampler: sampler;
fn reliefAt(p: vec2f, layer: f32) -> vec3f { return textureSample(reliefMap,surfaceSampler,p,i32(layer)).rgb; }
${wgsl(mappingSource+reliefSource)}`;
const surfaceBody = `
  var base = node.albedo;
  let flatNormal = n;
  if (node.surface >= 0) {
    let tint = textureSample(albedoMap,surfaceSampler,in.mapAt.xy,i32(node.surface)).rgb;
    let shape = relief(in.mapAt.xy,node.surface);
    if (in.mapAt.z > .5) {
      base = tint*mix(vec3f(1),node.albedo,node.surface);
      r = max(shape.z,.05);
      n = raised(n,v,shape.xy,in.gradientU,in.gradientV);
    }
  }`;

// A lost device takes every resource with it. Start again on a new one, then
// call restored. Errors that arrive between frames go to fail.
export async function createRenderer(canvas, {restored, fail, projector, pbr = false, shadows = false, surfaces} = {}) {
  if (!projector?.viewProjection) throw Error('WebGPU diagnostic requires a Kern projector');
  if (surfaces && !pbr) throw Error('Surface maps need PBR shading');
  const uploads = {count:0,bytes:0}, FRAME_FLOATS = shadows ? SHADOWS+20*LAYERS+4 : RAYS+(pbr ? 12 : 0);
  let context, device, format, module, layout, pipelineLayout, pipelines, sky, geometry, nodes, single;
  let uniforms, bindings, values, targets, map, maps;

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
    module = device.createShaderModule({code:code(pbr,shadows,surfaces)});
    const {VERTEX,FRAGMENT} = GPUShaderStage;
    layout = device.createBindGroupLayout({entries:[
      {binding:0,visibility:VERTEX|FRAGMENT,buffer:{minBindingSize:4*FRAME_FLOATS}},
      {binding:1,visibility:VERTEX|FRAGMENT,buffer:{hasDynamicOffset:true,minBindingSize:4*NODE_FLOATS}},
    ]});
    pipelineLayout = device.createPipelineLayout({bindGroupLayouts:[layout]});
    pipelines = new Map();
    if (shadows) buildShadows();
    if (surfaces) buildSurfaces();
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

  function buildShadows() {
    const texture = device.createTexture({size:[MAP_SIZE,MAP_SIZE,LAYERS],format:'depth32float',
      usage:GPUTextureUsage.RENDER_ATTACHMENT|GPUTextureUsage.TEXTURE_BINDING});
    const group = device.createBindGroupLayout({entries:[
      {binding:0,visibility:GPUShaderStage.FRAGMENT,texture:{sampleType:'depth',viewDimension:'2d-array'}},
      {binding:1,visibility:GPUShaderStage.FRAGMENT,sampler:{type:'comparison'}},
    ]});
    map = {
      group,
      casters:new Map(),
      layout:device.createPipelineLayout({bindGroupLayouts:[layout,group]}),
      views:Array.from({length:LAYERS},(_,i) => texture.createView({dimension:'2d',baseArrayLayer:i,arrayLayerCount:1})),
      bindings:device.createBindGroup({layout:group,entries:[
        {binding:0,resource:texture.createView({dimension:'2d-array'})},
        {binding:1,resource:device.createSampler({minFilter:'linear',magFilter:'linear',compare:'less-equal'})},
      ]}),
    };
  }

  function buildSurfaces() {
    const visibility = GPUShaderStage.FRAGMENT, texture = {viewDimension:'2d-array'};
    const group = device.createBindGroupLayout({entries:[
      {binding:0,visibility,texture},{binding:1,visibility,texture},{binding:2,visibility,sampler:{}},
    ]});
    const [albedo,relief] = [['albedo','rgba8unorm-srgb'],['relief','rgba8unorm']].map(([name,format]) => {
      const levels = surfaces[name], made = device.createTexture({size:[surfaces.size,surfaces.size,MAP_LAYERS],format,
        mipLevelCount:levels.length,usage:GPUTextureUsage.TEXTURE_BINDING|GPUTextureUsage.COPY_DST});
      levels.forEach(({size,data},mipLevel) => {
        device.queue.writeTexture({texture:made,mipLevel},data,{bytesPerRow:4*size,rowsPerImage:size},[size,size,MAP_LAYERS]);
        uploads.count++;
        uploads.bytes += data.byteLength;
      });
      return made.createView({dimension:'2d-array'});
    });
    maps = {
      index:shadows ? 2 : 1,
      layout:device.createPipelineLayout({bindGroupLayouts:[layout,...shadows ? [map.group] : [],group]}),
      bindings:device.createBindGroup({layout:group,entries:[
        {binding:0,resource:albedo},{binding:1,resource:relief},
        {binding:2,resource:device.createSampler({addressModeU:'repeat',addressModeV:'repeat',
          minFilter:'linear',magFilter:'linear',mipmapFilter:'linear',maxAnisotropy:8})},
      ]}),
    };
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
      layout:surfaces ? maps.layout : shadows ? map.layout : pipelineLayout,
      vertex:{module,entryPoint:'vertex',buffers:[
        {arrayStride:4*stride,attributes:[...[0,1].map(i => ({shaderLocation:i,offset:12*i,format:'float32x3'})),
          ...surfaces ? [{shaderLocation:6,offset:24,format:'float32x2'}] : []]},
        instanceLayout,
      ]},
      fragment:{module,entryPoint:'fragment',targets:[{format}]},
      primitive:{topology:'triangle-list',cullMode:'back'},
      depthStencil:{format:'depth24plus',depthWriteEnabled:true,depthCompare:'less'},
      multisample:{count:SAMPLES},
    }));
    return pipelines.get(stride);
  }
  // Every triangle blocks the sun, so open shells cast from either side.
  function caster(stride, layer) {
    const name = stride+'/'+layer;
    if (!map.casters.has(name)) map.casters.set(name,device.createRenderPipeline({
      layout:pipelineLayout,
      vertex:{module,entryPoint:'caster',constants:{casterLayer:layer},buffers:[
        {arrayStride:4*stride,attributes:[{shaderLocation:0,offset:0,format:'float32x3'}]},instanceLayout]},
      primitive:{topology:'triangle-list',cullMode:'none'},
      depthStencil:{format:'depth32float',depthWriteEnabled:true,depthCompare:'less'},
    }));
    return map.casters.get(name);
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
  function writeUniforms(draws, {ambient, toSun, sun}, camera, width, height, shade) {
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
    if (shade) {
      shade.layers.forEach(({matrix,texel},i) => {
        values.set(matrix,SHADOWS+16*i);
        values[SHADOWS+16*LAYERS+4*i] = texel;
      });
      values.set(toSun.subarray(3*shade.key,3*shade.key+3),SHADOWS+20*LAYERS);
      values[SHADOWS+20*LAYERS+3] = shade.key;
    }
    draws.forEach(({node,geometry,world,worldNormal,albedo,metalness,roughness},i) => {
      const at = start+stride*i;
      values.set(world,at);
      for (let c = 0; c < 3; c++) values.set(worldNormal.slice(3*c,3*c+3),at+16+4*c);
      values.set(albedo,at+28);
      values[at+31] = metalness;
      values[at+32] = roughness;
      if (shade) values[at+33] = shade.layerOf[i];
      if (surfaces) {
        const {layer,turned} = surfaceOf({node,geometry});
        values[at+34] = layer;
        values[at+35] = turned;
      }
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

  function draw(pass, pipeline, {node, geometry, instances}, offset) {
    const shape = syncGeometry(geometry);
    pass.setPipeline(pipeline);
    pass.setBindGroup(0,bindings,[offset]);
    pass.setVertexBuffer(0,shape.vertices);
    pass.setVertexBuffer(1,syncInstances(node));
    pass.setIndexBuffer(shape.indices,'uint32');
    pass.drawIndexed(geometry.indices.length,instances);
  }
  function drawShadows(encoder, {layers}, draws, offset) {
    const offsets = new Map(draws.map((item,i) => [item,offset(i)]));
    layers.forEach(({draws},layer) => {
      const pass = encoder.beginRenderPass({colorAttachments:[],
        depthStencilAttachment:{view:map.views[layer],depthClearValue:1,depthLoadOp:'clear',depthStoreOp:'store'}});
      for (const item of draws) draw(pass,caster(item.geometry.stride,layer),item,offsets.get(item));
      pass.end();
    });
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
      const shade = shadows && collectShadows(objects,draws,lights);
      sweep(objects);
      const offset = writeUniforms(draws,lights,camera,width,height,shade), encoder = device.createCommandEncoder();
      if (shade) {
        drawShadows(encoder,shade,draws,offset);
        countShadows(shade,stats);
      }
      const pass = encoder.beginRenderPass(attachments(width,height));
      if (pbr) {
        pass.setPipeline(sky);
        pass.setBindGroup(0,bindings,[offset(0)]); // The sky reads only the frame.
        pass.draw(3);
        stats.draws++;
        stats.instances++;
        stats.triangles++;
      }
      if (shade) pass.setBindGroup(1,map.bindings);
      if (surfaces) pass.setBindGroup(maps.index,maps.bindings);
      draws.forEach((item,i) => draw(pass,pipeline(item.geometry.stride),item,offset(i)));
      pass.end();
      device.queue.submit([encoder.finish()]);
      return stats;
    },
  };
}
