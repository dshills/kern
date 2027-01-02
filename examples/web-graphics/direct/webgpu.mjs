// A plain WebGPU backend for a validated std/scene registry. The caller
// collects the draws, lights and camera. This file only uploads and draws.
//
//   const renderer = await createRenderer(canvas);
//   renderer.draw({draws,stats,ambient,toSun,sun,viewProjection,eye,background});
//   renderer.dispose();
//
// For preflighted PAL1 frames use createRenderer(canvas,{profile:'PAL1'}).
// See tests/skeletal-animation/palette-webgpu-render for the caller contract.
//
// Shading is Lambert in linear light, clamped and then encoded as sRGB. The
// background is sRGB already. Roughness, metalness and eye have no effect,
// unless the frame has shading:'pbr'. Then a GGX highlight and a reflection of
// the ambient light share the energy with the diffuse part. The first such
// frame compiles the shaders. Maps have no effect in either. A frame with
// toneMapping:'neutral' replaces the clamp in either with tone.mjs.
//
// A frame with openness:true multiplies ambient light, and only that, by the
// first texture coordinate. Geometry without coordinates keeps the other shader.
//
// If the frame has a shadow from shadow.mjs, then a depth pass over the same
// draws comes first, unless the map already shows them. The map lives until a
// frame has none or another size. A list of shadows has a map for each.
//
// A frame with photo:{gain,environment} adds HDR environment light and a
// photographic output curve. See photo.mjs. The environment textures live
// until a frame has none or another environment object.
//
// For transactional publication await prepare(frame), commit the CPU revision,
// then await ticket.submit(). Call ticket.discard() instead on stale work.
// One outstanding ticket. Only draw, submit and device failures are terminal.
// Completion covers WebGPU queue work, not compositor display acknowledgement.
import {MIN_ROUGHNESS, ggxTotal, ggxEdge, sameIndices} from './scene.mjs';
import {wgslShadow, wgslShadows, mapContent, reuseMaps, sameContent, shadowFilter, shadowList} from './shadow.mjs';
import {TONES, wgslTone} from './tone.mjs';
import {wgslPhoto, wgslSky, photoMode} from './photo.mjs';
import {LAYERS, filterEnvironment} from './photo-environment.mjs';

const MAX_SUNS = 4, SAMPLES = 4, DEPTH = 'depth24plus', MAP = 'depth32float';
const STRIDES = [6,8,12]; // f32 components per vertex in scene opcodes 2, 13 and 14
const FRAME_FLOATS = 24+8*MAX_SUNS, NODE_FLOATS = 36, SHADOW_FLOATS = 24;

const limit = (light, tone) => tone ? `tone(${light})` : `min(${light},vec3f(1))`;
// Multisampling can extrapolate past the values at the vertices, so clamp here.
const ambientLight = open => open ? 'frame.ambient*clamp(openness,0,1)' : 'frame.ambient';
// Shadow is a shadowFilter. Several shadows number their variables from 0.
const several = shadow => shadow && shadow.includes('+');
const each = (shadow, text) => shadow ? several(shadow) ? shadow.split('+').map((_,k) => text(k,k)).join('') : text('',0) : '';
// PAL1 leaves have one actor placement and no instance stream. Use its
// attribute slots for the registry's two packed arrays. Both passes perform
// the same four transforms and weighted sum before applying world once.
const inputs = skin => skin
  ? '@location(2) joints: vec4u, @location(3) weights: vec4f'
  : '@location(2) i0: vec4f, @location(3) i1: vec4f, @location(4) i2: vec4f, @location(5) i3: vec4f';
const deform = group => `
@group(${group}) @binding(0) var<storage,read> rows: array<vec4f>;
fn transform(joint: u32, v: vec4f) -> vec3f {
  let i = 3u*joint;
  return vec3f(dot(rows[i],v),dot(rows[i+1u],v),dot(rows[i+2u],v));
}
fn blend(joints: vec4u, weights: vec4f, v: vec4f) -> vec3f {
  var result = vec3f(0);
  for (var lane = 0u; lane < 4u; lane++) {
    result += weights[lane]*transform(joints[lane],v);
  }
  return result;
}
`;
const point = skin => skin ? 'vec4f(blend(joints,weights,vec4f(position,1)),1)' : 'mat4x4f(i0,i1,i2,i3)*vec4f(position,1)';
const code = (pbr, shadow, tone, open, skin, photo) => `
${skin ? deform(shadow ? 3 : 1) : ''}
struct Frame {
  viewProjection: mat4x4f,
  ambient: vec3f,
  toSun: array<vec4f,${MAX_SUNS}>,
  sun: array<vec4f,${MAX_SUNS}>,${pbr ? '\n  eye: vec3f,' : ''}${photo ? ' gain: f32,' : ''}
}
struct Node { world: mat4x4f, worldNormal: mat3x3f, albedo: vec3f${pbr ? ', metalness: f32, roughness: f32' : ''} }
@group(0) @binding(0) var<uniform> frame: Frame;
@group(0) @binding(1) var<uniform> node: Node;

struct Varyings { @builtin(position) clip: vec4f, @location(0) normal: vec3f${pbr ? ', @location(1) toEye: vec3f' : ''}${each(shadow,(k,i) => `, @location(${2+i}) inLight${k}: vec3f`)}${open ? ', @location(6) openness: f32' : ''} }
fn largest(v: vec3f) -> f32 { return max(max(abs(v.x),abs(v.y)),abs(v.z)); }

@vertex fn vertex(@location(0) position: vec3f, @location(1) normal: vec3f,
    ${inputs(skin)}${open ? ', @location(6) vertexOpenness: f32' : ''}) -> Varyings {
${skin ? `  var direction = blend(joints,weights,vec4f(normal,0));
  if (length(direction) < 1e-6) { direction = transform(joints.x,vec4f(normal,0)); }
  let n = normalize(direction);` : `  // The cofactors are the inverse transpose up to a positive factor. Scale the
  // axes first, so that tiny instances do not underflow.
  let size = max(max(largest(i0.xyz),largest(i1.xyz)),largest(i2.xyz));
  let a = i0.xyz/size; let b = i1.xyz/size; let c = i2.xyz/size;
  let n = cross(b,c)*normal.x+cross(c,a)*normal.y+cross(a,b)*normal.z;`}
  let p = node.world*(${point(skin)});
  return Varyings(frame.viewProjection*p,node.worldNormal*n${pbr ? ',frame.eye-p.xyz' : ''}${each(shadow,k => `,(shadow${k}.toLight*p).xyz`)}${open ? ',vertexOpenness' : ''});
}
${open ? 'var<private> openness: f32;\n' : ''}${several(shadow) ? wgslShadows(shadow) : shadow ? wgslShadow(shadow === 'soft') : ''}${photo === 'sky' ? wgslSky : ''}${pbr ? pbrLight(shadow,open,photo === 'sky') : ''}${tone ? wgslTone : ''}${photo ? wgslPhoto : ''}@fragment fn fragment(in: Varyings) -> @location(0) vec4f {
${several(shadow) ? '  look(in);\n' : shadow ? '  visibility = seen(in.inLight);\n' : ''}${open ? '  openness = in.openness;\n' : ''}  let n = normalize(in.normal);
${photo ? '  let c = expose(shade(n,normalize(in.toEye/largest(in.toEye))));' : pbr ? `  let c = ${limit('shade(n,normalize(in.toEye/largest(in.toEye)))',tone)};` : `  var light = ${ambientLight(open)};
  for (var i = 0; i < ${MAX_SUNS}; i++) { light += ${shadow ? 'lit(i)' : 'frame.sun[i].xyz'}*max(dot(n,frame.toSun[i].xyz),0); }
  let c = ${limit('node.albedo*light',tone)};`}
  return vec4f(mix(12.92*c,1.055*pow(c,vec3f(1/2.4))-.055,step(vec3f(.0031308),c)),1);
}`;

// Depth as the light sees it. Both sides of a surface cast a shadow.
const depthCode = skin => `
${skin ? deform(2) : ''}
struct Shadow { toLight: mat4x4f, settings: vec4f }
@group(0) @binding(1) var<uniform> world: mat4x4f;
@group(1) @binding(0) var<uniform> shadow: Shadow;
@vertex fn vertex(@location(0) position: vec3f,
    ${inputs(skin)}) -> @builtin(position) vec4f {
  let p = shadow.toLight*(world*(${point(skin)}));
  return vec4f(p.xy,shadow.settings.x-shadow.settings.y*p.z,1);
}`;

// Keep in step with the GLSL in webgl2.mjs. The lights are irradiance over pi,
// so the pi in the GGX distribution and in the diffuse term cancels.
const pbrLight = (shadow, open, sky) => `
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
  var light = ${ambientLight(open)}*(diffuse+mirror);
${sky ? `  // A rough lobe leans toward the normal, since none of it is below the surface.
  let once = f0*e.x+(1-f0)*e.y;
  light += ${open ? 'clamp(openness,0,1)*' : ''}(skyFill(n)*(diffuse+mirror-once)+skyMirror(mix(reflect(-v,n),n,a2),r)*once);
` : ''}  for (var i = 0; i < ${MAX_SUNS}; i++) {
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
    light += ${shadow ? 'lit(i)' : 'frame.sun[i].xyz'}*nl*(diffuse*(1-reflectance(vec3f(.04),bounce(nl,r)).x)
      +fresnel*rebound(f0,e.x)*(a2/(d*d)*masking));
  }
  return light;
}
`;

const owners = new WeakMap();

export async function createRenderer(canvas, {profile} = {}) {
  if (profile !== undefined && profile !== 'PAL1') throw Error('Unknown WebGPU profile');
  const adapter = await navigator.gpu?.requestAdapter();
  if (!adapter) throw Error('WebGPU is unavailable');
  const {maxTextureDimension2D} = adapter.limits; // The default is less than some displays need.
  const device = await adapter.requestDevice({requiredLimits:{maxTextureDimension2D}});
  // Scene IDs to GPU buffers. The registry replaces an array when its content
  // changes, so array identity decides what to upload. Only indices are
  // compared by content too.
  const caches = ['vertices','indices','instances','joints','weights','palettes','shaded','layouts'];
  function snapshot(base) {
    const state = {maps:base?.maps ?? [],caster:base?.caster,lens:base?.lens,sky:base?.sky};
    for (const name of caches) state[name] = new Map(base?.[name]);
    return state;
  }
  let live = snapshot(), context, failure, released = false, busy = false, interrupt;

  function dispose() {
    if (released) return;
    released = true;
    failure ??= Error('The WebGPU renderer is disposed');
    interrupt?.(failure);
    live = undefined;
    if (context && owners.get(context) === device) {
      owners.delete(context);
      context.unconfigure();
    }
    device.destroy(); // This frees every buffer and texture.
  }
  function fail(error) {
    failure ??= error;
    dispose();
  }
  // One bad object invalidates all that use it, so keep only the first error.
  device.onuncapturederror = e => fail(Error('WebGPU: '+e.error.message));
  device.lost.then(({message}) => fail(Error('The WebGPU device was lost. '+message)));

  // Pop every scope even on a synchronous exception. Race outstanding work
  // against loss/disposal without accumulating callbacks on device.lost.
  async function checked(run) {
    const stopped = new Promise((_,reject) => { interrupt = reject; });
    const filters = ['internal','out-of-memory','validation'];
    const pending = [];
    let count = 0, result, error;
    try {
      for (const filter of filters) { device.pushErrorScope(filter); count++; }
      result = run();
      pending.push(device.queue.onSubmittedWorkDone());
    } catch (e) { error = e; }
    while (count--) {
      try { pending.push(device.popErrorScope()); }
      catch (e) { error ??= e; }
    }
    try {
      const outcomes = await Promise.race([Promise.all(pending),stopped]);
      if (failure || error) throw failure ?? error;
      const diagnostic = outcomes.find(Boolean);
      if (diagnostic) throw Error('WebGPU: '+diagnostic.message);
      return result;
    } finally { interrupt = undefined; }
  }

  try {
    context = canvas.getContext('webgpu');
    if (!context) throw Error('WebGPU cannot draw to this canvas');
    const format = navigator.gpu.getPreferredCanvasFormat();
    context.configure({device,format,alphaMode:'opaque',
      usage:GPUTextureUsage.RENDER_ATTACHMENT|GPUTextureUsage.COPY_DST});
    owners.set(context,device);
    const module = device.createShaderModule({code:code(false)});
    const layout = device.createBindGroupLayout({entries:[
      {binding:0,visibility:GPUShaderStage.VERTEX|GPUShaderStage.FRAGMENT,buffer:{minBindingSize:4*FRAME_FLOATS}},
      {binding:1,visibility:GPUShaderStage.VERTEX|GPUShaderStage.FRAGMENT,buffer:{hasDynamicOffset:true,minBindingSize:4*NODE_FLOATS}},
    ]});
    if (profile === 'PAL1') {
      const limits = device.limits;
      if (limits.maxBindGroups < 4 || limits.maxVertexBuffers < 3 || limits.maxVertexAttributes < 7 ||
          limits.maxStorageBuffersPerShaderStage < 1 || limits.maxStorageBuffersInVertexStage < 1) {
        throw Error('Insufficient WebGPU limits for PAL1');
      }
    }
    const paletteLayout = profile === 'PAL1' && device.createBindGroupLayout({entries:[
      {binding:0,visibility:GPUShaderStage.VERTEX,buffer:{type:'read-only-storage',minBindingSize:48}},
    ]});
    const withPalette = groups => device.createPipelineLayout({bindGroupLayouts:[...groups,paletteLayout]});
    const pipelineLayout = device.createPipelineLayout({bindGroupLayouts:[layout]});
    // WebGPU fixes the vertex stride in the pipeline. Build the diffuse ones
    // now, so that a shader or pipeline error rejects createRenderer.
    const buffers = (stride, open, skin) => [
      {arrayStride:4*stride,attributes:[...[0,1].map(i => ({shaderLocation:i,offset:12*i,format:'float32x3'})),
        ...open ? [{shaderLocation:6,offset:24,format:'float32'}] : []]},
      ...skin ? [
        {arrayStride:8,attributes:[{shaderLocation:2,offset:0,format:'uint16x4'}]},
        {arrayStride:16,attributes:[{shaderLocation:3,offset:0,format:'float32x4'}]},
      ] : [{arrayStride:64,stepMode:'instance',attributes:[0,1,2,3].map(i => ({shaderLocation:2+i,offset:16*i,format:'float32x4'}))}],
    ];
    const pipeline = (module, stride, layout = pipelineLayout, open = false, skin = false) => ({
      layout,
      vertex:{module,entryPoint:'vertex',buffers:buffers(stride,open,skin)},
      fragment:{module,entryPoint:'fragment',targets:[{format}]},
      primitive:{topology:'triangle-list',cullMode:'back'},
      depthStencil:{format:DEPTH,depthWriteEnabled:true,depthCompare:'less'},
      multisample:{count:SAMPLES},
    });
    const diffuse = new Map(await Promise.all(STRIDES.map(async stride =>
      [stride,await device.createRenderPipelineAsync(pipeline(module,stride))])));
    if (failure) throw failure;
    live.shaded.set('diffuse,false,false,false',diffuse);

    // The first frame that needs a shader compiles it.
    function pipelinesFor(state, {shading = 'diffuse', shadow, toneMapping = 'none', openness, photo}, skin = false) {
      const {shaded,caster} = state;
      if (shading !== 'diffuse' && shading !== 'pbr') throw Error('Unknown direct shading '+shading);
      if (!TONES.includes(toneMapping)) throw Error('Unknown tone mapping '+toneMapping);
      const mode = photoMode({photo,shading,toneMapping});
      const tone = toneMapping !== 'none', filter = shadowFilter(shadow);
      const open = !!openness, key = [shading,filter,tone,open].join()+(skin ? ',skin' : '')+(mode && ','+mode);
      if (!shaded.has(key)) {
        // Geometry without texture coordinates looks the same in both frames.
        const plain = open ? pipelinesFor(state,{shading,shadow,toneMapping,photo},skin) : new Map();
        const module = device.createShaderModule({code:code(shading === 'pbr',filter,tone,open,skin,mode)});
        const reads = shadow && caster.reads(state.layouts,shadowList(shadow).length);
        const colorLayout = mode === 'sky' ? device.createPipelineLayout({bindGroupLayouts:
          [state.lens.layout,...reads ? [reads.settings,reads.read] : [],...skin ? [paletteLayout] : []]}) : skin ? withPalette(reads ? [layout,reads.settings,reads.read] : [layout])
          : reads ? reads.colorLayout : pipelineLayout;
        shaded.set(key,new Map(STRIDES.map(stride => [stride,open && stride === 6 ? plain.get(6) :
          device.createRenderPipeline(pipeline(module,stride,colorLayout,open,skin))])));
      }
      return shaded.get(key);
    }
    // Everything that only shadows need. The first frame with one creates it.
    function createCaster() {
      const settingsFor = count => device.createBindGroupLayout({entries:Array.from({length:count},(_,binding) =>
        ({binding,visibility:GPUShaderStage.VERTEX|GPUShaderStage.FRAGMENT,buffer:{minBindingSize:4*SHADOW_FLOATS}}))});
      const settings = settingsFor(1);
      function depthPipelines(skin) {
        const module = device.createShaderModule({code:depthCode(skin)});
        const depthLayout = skin ? withPalette([layout,settings]) : device.createPipelineLayout({bindGroupLayouts:[layout,settings]});
        return new Map(STRIDES.map(stride => [stride,device.createRenderPipeline({
          layout:depthLayout,
          vertex:{module,entryPoint:'vertex',buffers:buffers(stride,false,skin)},
          primitive:{topology:'triangle-list',cullMode:'none'},
          depthStencil:{format:MAP,depthWriteEnabled:true,depthCompare:'less'},
        })]));
      }
      // What the color pass needs for this many shadows: their settings in one
      // group, and in another their maps followed by the sampler.
      function reads(layouts,count) {
        let item = layouts.get(count);
        if (!item) {
          const all = count === 1 ? settings : settingsFor(count);
          const read = device.createBindGroupLayout({entries:[
            ...Array.from({length:count},(_,binding) => ({binding,visibility:GPUShaderStage.FRAGMENT,texture:{sampleType:'depth'}})),
            {binding:count,visibility:GPUShaderStage.FRAGMENT,sampler:{type:'comparison'}},
          ]});
          item = {settings:all,read,colorLayout:device.createPipelineLayout({bindGroupLayouts:[layout,all,read]})};
          layouts.set(count,item);
        }
        return item;
      }
      return {
        settings, reads,
        sampler:device.createSampler({compare:'less-equal',magFilter:'linear',minFilter:'linear'}),
        depth:depthPipelines(false),
        skinned:paletteLayout && depthPipelines(true),
      };
    }
    // Track allocations immediately, including partially built attachments.
    function own(state, resource) {
      state.created?.push(resource);
      return resource;
    }
    function retire(state, resource) {
      if (!resource) return;
      if (state.retired) state.retired.push(resource);
      else resource.destroy();
    }
    function createMap(state, size, shared) {
      const limit = device.limits.maxTextureDimension2D;
      if (size > limit) throw Error('WebGPU cannot draw a shadow map of size '+size+'. The limit is '+limit);
      const texture = shared?.texture ?? own(state,device.createTexture({size:[size,size],format:MAP,
        usage:GPUTextureUsage.RENDER_ATTACHMENT|GPUTextureUsage.TEXTURE_BINDING}));
      const buffer = own(state,device.createBuffer({size:4*SHADOW_FLOATS,usage:GPUBufferUsage.UNIFORM|GPUBufferUsage.COPY_DST}));
      return {size,texture,buffer,view:texture.createView(),content:shared?.content,
        bindings:device.createBindGroup({layout:state.caster.settings,entries:[{binding:0,resource:{buffer}}]})};
    }
    function syncMaps(state, {draws}, shadows) {
      const {caster,maps:before} = state;
      const contents = shadows.map(shadow => mapContent({draws,shadow}));
      const {taken, unused} = reuseMaps(before,shadows,contents);
      for (const {texture,buffer} of unused) { retire(state,texture); retire(state,buffer); }
      const maps = state.maps = shadows.map(({size},i) => {
        const old = taken[i];
        if (!old) return createMap(state,size);
        if (!state.created) return old;
        // Even a clean depth texture can have different bias or softness.
        retire(state,old.buffer);
        if (sameContent(old.content,contents[i])) return createMap(state,size,old);
        retire(state,old.texture);
        return createMap(state,size);
      });
      if (!maps.length) state.reading = undefined;
      else if (!state.reading || before.length !== maps.length || maps.some((map,i) => map !== before[i])) {
        const {settings, read} = caster.reads(state.layouts,maps.length);
        state.reading = {
          settings:device.createBindGroup({layout:settings,entries:maps.map(({buffer},binding) => ({binding,resource:{buffer}}))}),
          maps:device.createBindGroup({layout:read,entries:[...maps.map(({view},binding) => ({binding,resource:view})),
            {binding:maps.length,resource:caster.sampler}]}),
        };
      }
      if (!maps.length) return contents;
      const values = new Float32Array(SHADOW_FLOATS);
      shadows.forEach(({size, bias, sun, matrix, depth, softness = 0},i) => {
        values.set(matrix);
        values.set([...depth,size,bias,sun,softness],16);
        device.queue.writeBuffer(maps[i].buffer,0,values);
      });
      return contents;
    }
    // Group 0 also holds the environment, because shadows and palettes need
    // the other three. Depth passes keep the smaller group.
    function createLens() {
      const texture = (binding, viewDimension) => ({binding,visibility:GPUShaderStage.FRAGMENT,texture:{viewDimension}});
      return {
        layout:device.createBindGroupLayout({entries:[
          {binding:0,visibility:GPUShaderStage.VERTEX|GPUShaderStage.FRAGMENT,buffer:{minBindingSize:4*FRAME_FLOATS}},
          {binding:1,visibility:GPUShaderStage.VERTEX|GPUShaderStage.FRAGMENT,buffer:{hasDynamicOffset:true,minBindingSize:4*NODE_FLOATS}},
          texture(2,'2d'),texture(3,'2d-array'),
          {binding:4,visibility:GPUShaderStage.FRAGMENT,sampler:{}},
        ]}),
        sampler:device.createSampler({addressModeU:'repeat',magFilter:'linear',minFilter:'linear'}),
      };
    }
    function syncSky(state, source) {
      if (state.sky?.source === source) return;
      const filtered = source && filterEnvironment(source);
      retire(state,state.sky?.base);
      retire(state,state.sky?.layers);
      state.sky = undefined;
      if (!source) return;
      const upload = (data, width, height, depth) => {
        const texture = own(state,device.createTexture({size:[width,height,depth],format:'rgba16float',
          usage:GPUTextureUsage.TEXTURE_BINDING|GPUTextureUsage.COPY_DST}));
        device.queue.writeTexture({texture},data,{bytesPerRow:8*width,rowsPerImage:height},[width,height,depth]);
        return texture;
      };
      state.sky = {source,base:upload(filtered.base,filtered.width,filtered.height,1),
        layers:upload(filtered.layers,filtered.cols,filtered.rows,LAYERS)};
    }
    // Uniforms move when they grow, so the group depends on them too.
    function skyBinding(state) {
      const {sky,lens,uniforms} = state;
      if (sky.uniforms === uniforms) return sky.group;
      const group = device.createBindGroup({layout:lens.layout,entries:[
        {binding:0,resource:{buffer:uniforms,size:4*FRAME_FLOATS}},
        {binding:1,resource:{buffer:uniforms,size:4*NODE_FLOATS}},
        {binding:2,resource:sky.base.createView()},
        {binding:3,resource:sky.layers.createView({dimension:'2d-array'})},
        {binding:4,resource:lens.sampler},
      ]});
      // A prepared frame may be discarded, so leave the live object alone.
      state.sky = {...sky,uniforms,group};
      return group;
    }
    const createSingle = () => sync(live,new Map(),0,GPUBufferUsage.VERTEX,
      new Float32Array([1,0,0,0, 0,1,0,0, 0,0,1,0, 0,0,0,1]));
    const single = profile === 'PAL1' ? await checked(createSingle) : createSingle();

    function sync(state, cache, id, usage, data) {
      let item = cache.get(id);
      if (item?.data === data) return item.buffer;
      if (usage === GPUBufferUsage.INDEX && sameIndices(item?.data,data)) {
        cache.set(id,{...item,data}); // The next frame finds it by identity again.
        return item.buffer;
      }
      if (state.created || item?.buffer.size !== data.byteLength) {
        retire(state,item?.buffer);
        item = {buffer:own(state,device.createBuffer({size:data.byteLength,usage:usage|GPUBufferUsage.COPY_DST}))};
        cache.set(id,item);
      }
      device.queue.writeBuffer(item.buffer,0,data);
      item.data = data;
      return item.buffer;
    }
    function paletteBinding(state, {revision,rows}) {
      const {palettes} = state;
      if (!palettes.has(revision)) {
        const buffer = sync(state,palettes,revision,GPUBufferUsage.STORAGE,rows);
        palettes.get(revision).group = device.createBindGroup({layout:paletteLayout,entries:[{binding:0,resource:{buffer}}]});
      }
      return palettes.get(revision).group;
    }
    function sweep(state, cache, live) {
      for (const [id,{buffer}] of cache) if (!live.has(id)) {
        retire(state,buffer);
        cache.delete(id);
      }
    }

    // One aligned block for the frame, then one for each draw, in one write.
    function writeUniforms(state, {draws, ambient, toSun, sun, viewProjection, eye, shading, photo}) {
      let {values,uniforms} = state;
      const align = device.limits.minUniformBufferOffsetAlignment/4;
      const block = floats => Math.ceil(floats/align)*align;
      const start = block(FRAME_FLOATS), stride = block(NODE_FLOATS);
      const length = start+stride*Math.max(1,draws.length);
      if (!(values?.length >= length)) {
        retire(state,uniforms);
        state.values = values = new Float32Array(Math.max(length,2*(values?.length ?? 0)));
        state.uniforms = uniforms = own(state,device.createBuffer({size:values.byteLength,usage:GPUBufferUsage.UNIFORM|GPUBufferUsage.COPY_DST}));
        state.bindings = device.createBindGroup({layout,entries:[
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
      if (photo) values[23+8*MAX_SUNS] = photo.gain;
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

    function attachments(state, [r,g,b]) {
      let {targets} = state;
      const {width,height} = canvas, limit = device.limits.maxTextureDimension2D;
      if (!width || !height || width > limit || height > limit) {
        throw Error('WebGPU cannot draw a '+width+' by '+height+' canvas. The limit is '+limit);
      }
      if (targets?.color.width !== width || targets.color.height !== height) {
        retire(state,targets?.color);
        retire(state,targets?.depth);
        const target = format => own(state,device.createTexture({size:[width,height],format,
          sampleCount:SAMPLES,usage:GPUTextureUsage.RENDER_ATTACHMENT}));
        state.targets = targets = {color:target(format),depth:target(DEPTH)};
      }
      // Canvas textures expire at the end of a browser frame. Resolve to
      // private storage so even finish() can be checked before CPU commit.
      if (state.created) {
        state.output = own(state,device.createTexture({size:[width,height],format,
          usage:GPUTextureUsage.RENDER_ATTACHMENT|GPUTextureUsage.COPY_SRC}));
      }
      const resolve = state.output ?? context.getCurrentTexture();
      return {
        colorAttachments:[{view:targets.color.createView(),resolveTarget:resolve.createView(),
          clearValue:{r,g,b,a:1},loadOp:'clear',storeOp:'discard'}],
        depthStencilAttachment:{view:targets.depth.createView(),depthClearValue:1,depthLoadOp:'clear',depthStoreOp:'discard'},
      };
    }

    function render(state, frame) {
      const {vertices,indices,instances,joints,weights,palettes} = state;
      const {draws, shadow} = frame, shadows = shadowList(shadow), shapes = new Set(), batches = new Set();
      if (shadow) state.caster ??= createCaster();
      const {caster} = state, environment = photoMode(frame) === 'sky' ? frame.photo.environment : undefined;
      if (environment) state.lens ??= createLens();
      const pipelines = pipelinesFor(state,frame);
      const skins = new Set(), revisions = new Set();
      for (const {node,skin,palette,geometry,instances} of draws) {
        if (!pipelines.has(geometry.stride)) throw Error('Unknown vertex stride '+geometry.stride+' (ID '+geometry.id+')');
        shapes.add(geometry.id);
        if (node.matrices) batches.add(node.id);
        if (!skin && !palette && node.op !== 20) continue;
        if (!paletteLayout || !skin || !palette?.revision || node.op !== 20 || instances !== 1 ||
            node.skin !== skin.id || node.palette !== palette.id || skin.geometry !== geometry.id) {
          throw Error('Expected a validated PAL1 draw and WebGPU profile');
        }
        if (palette.rows.byteLength > device.limits.maxStorageBufferBindingSize ||
            Math.max(palette.rows.byteLength,skin.joints.byteLength,skin.weights.byteLength) > device.limits.maxBufferSize) {
          throw Error('PAL1 data exceeds WebGPU buffer limits');
        }
        skins.add(skin);
        revisions.add(palette.revision);
      }
      const skinned = skins.size && pipelinesFor(state,frame,true);
      // Transactional sweeps defer destruction until submission completes.
      sweep(state,vertices,shapes);
      sweep(state,indices,shapes);
      sweep(state,instances,batches);
      sweep(state,joints,skins);
      sweep(state,weights,skins);
      sweep(state,palettes,revisions);
      const contents = syncMaps(state,frame,shadows);
      const {maps,reading} = state;
      syncSky(state,environment);
      const offset = writeUniforms(state,frame), encoder = device.createCommandEncoder();
      const record = (pass, pipelines, posed, group, bindings, casters) => draws.forEach(({node,geometry,skin,palette,instances:count},i) => {
        if (casters && !casters.has(node.id)) return;
        pass.setPipeline((skin ? posed : pipelines).get(geometry.stride));
        pass.setBindGroup(0,bindings,[offset(i)]);
        pass.setVertexBuffer(0,sync(state,vertices,geometry.id,GPUBufferUsage.VERTEX,geometry.vertices));
        if (skin) {
          pass.setBindGroup(group,paletteBinding(state,palette));
          pass.setVertexBuffer(1,sync(state,joints,skin,GPUBufferUsage.VERTEX,skin.joints));
          pass.setVertexBuffer(2,sync(state,weights,skin,GPUBufferUsage.VERTEX,skin.weights));
        } else pass.setVertexBuffer(1,node.matrices ? sync(state,instances,node.id,GPUBufferUsage.VERTEX,node.matrices) : single);
        pass.setIndexBuffer(sync(state,indices,geometry.id,GPUBufferUsage.INDEX,geometry.indices),'uint32');
        pass.drawIndexed(geometry.indices.length,count);
      });
      shadows.forEach((shadow,i) => {
        const map = maps[i];
        if (sameContent(map.content,contents[i])) return;
        const pass = encoder.beginRenderPass({colorAttachments:[],
          depthStencilAttachment:{view:map.view,depthClearValue:1,depthLoadOp:'clear',depthStoreOp:'store'}});
        pass.setBindGroup(1,map.bindings);
        record(pass,caster.depth,caster.skinned,2,state.bindings,shadow.casters);
        pass.end();
        map.content = contents[i];
      });
      const pass = encoder.beginRenderPass(attachments(state,frame.background));
      if (shadow) {
        pass.setBindGroup(1,reading.settings);
        pass.setBindGroup(2,reading.maps);
      }
      record(pass,pipelines,skinned,shadow ? 3 : 1,environment ? skyBinding(state) : state.bindings);
      pass.end();
      return encoder.finish();
    }

    function available() {
      if (failure) throw failure;
      if (busy) throw Error('WebGPU frame already pending');
    }
    async function prepare(frame) {
      available();
      let state = snapshot(live), commands;
      state.created = [];
      state.retired = [live.uniforms,live.targets?.color,live.targets?.depth].filter(Boolean);
      busy = true;
      let pending = true;
      function discard() {
        if (!pending) return;
        pending = false;
        busy = false;
        for (const resource of state.created) resource.destroy();
        state = commands = undefined;
      }
      try {
        commands = await checked(() => render(state,frame));
        if (failure) throw failure;
      } catch (error) {
        discard();
        throw error;
      }
      function validate() {
        if (failure) throw failure;
        if (!pending) throw Error('WebGPU frame already consumed');
        if (owners.get(context) !== device) throw Error('WebGPU canvas ownership changed');
        if (state.output.width !== canvas.width || state.output.height !== canvas.height)
          throw Error('WebGPU canvas resized after prepare');
      }
      return {discard,validate,async submit() {
        try { validate(); } catch (error) { discard(); throw error; }
        pending = false;
        try {
          await checked(() => {
            const {width,height} = state.output;
            const encoder = device.createCommandEncoder();
            encoder.copyTextureToTexture({texture:state.output},{texture:context.getCurrentTexture()},[width,height]);
            device.queue.submit([commands,encoder.finish()]);
          });
          if (failure) throw failure;
          for (const resource of state.retired) resource.destroy();
          state.output.destroy();
          state.created = state.retired = state.output = undefined;
          live = state;
        } catch (error) {
          fail(error);
          throw failure;
        } finally {
          state = commands = undefined;
          busy = false;
        }
      }};
    }

    return {
      backend:'webgpu',prepare,
      get limit() { return device.limits.maxTextureDimension2D; },
      get failure() { return failure; },
      draw(frame) {
        available();
        try { device.queue.submit([render(live,frame)]); }
        catch (error) { fail(error); throw error; }
      },
      dispose,
    };
  } catch (error) {
    fail(error);
    throw failure;
  }
}
