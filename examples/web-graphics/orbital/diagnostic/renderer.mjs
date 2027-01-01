// A geometry-only view of a validated scene registry in plain WebGL 2.
// The registry replaces a record whenever it changes, so record identity
// tells us what to upload. An empty cache rebuilds everything, which is
// also how a restored context recovers.
import {NDC_WEBGL} from '../projection.mjs';
import {glslShading, viewRays} from './pbr.mjs';
import {LAYERS, MAP_SIZE, receiverSource, sunlightSource, collectShadows, countShadows} from './shadow.mjs';
import {MAP_LAYERS, surfaceOf, mappingSource, reliefSource} from './surface.mjs';
import {MAX_SUNS, background, identity, collectLights, collectDraws} from './scene.mjs';

const vertexSource = (shadows, surfaces) => `#version 300 es
layout(location=0) in vec3 position;
layout(location=1) in vec3 normal;
layout(location=2) in mat4 instance;
uniform mat4 viewProjection, world;
uniform mat3 worldNormal;
out vec3 worldPosition, shadingNormal;${shadows ? shadowVertex : ''}${surfaces ? surfaceVertex : ''}
void main() {
  vec4 p = world*instance*vec4(position,1.);
  worldPosition = p.xyz;
  // Instance axes are orthogonal, so the inverse transpose is a rescale.
  vec3 a = instance[0].xyz, b = instance[1].xyz, c = instance[2].xyz;
  shadingNormal = worldNormal*(a*(normal.x/dot(a,a))+b*(normal.y/dot(b,b))+c*(normal.z/dot(c,c)));
  gl_Position = viewProjection*p;${shadows ? `
  shadowPosition = layer < 0 ? vec3(0.) :
    (shadowMatrix[layer]*vec4(receiver(p.xyz,normalize(shadingNormal),toKey,texel[layer]),1.)).xyz;` : ''}${surfaces ? `
  mapAt = gradientU = gradientV = vec3(0.);
  if (surface >= 0.) {
    mat3 axes = mat3(world*instance);
    vec3 size = vec3(length(axes[0]),length(axes[1]),length(axes[2]));
    float side = facing(normal/size,turned);
    float part = float(gl_InstanceID);
    vec2 way = mirror(part,surface);
    mapAt = vec3(phase(part,surface)+way*mapPoint(position,size,side,surface,uv.x),mapped(size,side,surface,turned));
    gradientU = axes*(way.x*alongU(position,size,side,surface)/size);
    gradientV = axes*(way.y*alongV(size,side,surface)/size);
  }` : ''}
}`;
const surfaceVertex = `
layout(location=6) in vec2 uv;
uniform float surface, turned;
out vec3 mapAt, gradientU, gradientV;
${mappingSource}`;
const shadowVertex = `
uniform mat4 shadowMatrix[${LAYERS}];
uniform float texel[${LAYERS}];
uniform vec3 toKey;
uniform int layer;
out vec3 shadowPosition;
${receiverSource}`;
const casterVertexSource = `#version 300 es
layout(location=0) in vec3 position;
layout(location=2) in mat4 instance;
uniform mat4 shadowMatrix, world;
void main() { gl_Position = vec4(2.*(shadowMatrix*(world*instance*vec4(position,1.))).xyz-1.,1.); }`;
const casterSource = `#version 300 es
void main() {}`;

// Lambert with the scene's own lights, plus a weak light at the eye so
// surfaces facing away from every sun keep their shape.
const fragmentSource = `#version 300 es
precision highp float;
in vec3 worldPosition, shadingNormal;
uniform vec3 albedo, ambient, eye;
uniform vec3 toSun[${MAX_SUNS}], sun[${MAX_SUNS}];
out vec4 color;
void main() {
  vec3 n = normalize(shadingNormal);
  vec3 light = ambient+.25*max(dot(n,normalize(eye-worldPosition)),0.);
  for (int i=0; i<${MAX_SUNS}; i++) light += sun[i]*max(dot(n,toSun[i]),0.);
  vec3 c = min(albedo*light,1.);
  color = vec4(mix(12.92*c,1.055*pow(c,vec3(1./2.4))-.055,step(.0031308,c)),1.);
}`;

// The opt-in physically based shading. webgpu.mjs has the same entry points.
const pbrSource = (shadows, surfaces) => `#version 300 es
precision highp float;
precision highp int;
in vec3 worldPosition, shadingNormal;
uniform vec3 albedo, ambient, eye;
uniform float metalness, roughness;
uniform vec3 toSun[${MAX_SUNS}], sun[${MAX_SUNS}];
out vec4 color;
${glslShading}${shadows ? shadowFragment : ''}${surfaces ? surfaceFragment : ''}
void main() {
  vec3 n = normalize(shadingNormal), v = normalize(eye-worldPosition);
  float r = max(roughness,.05);${surfaces ? surfaceBody : ''}
  vec3 light = indirect(n,v,ambient,${surfaces ? 'base' : 'albedo'},metalness,r);${shadows ? surfaces ? `
  // Folds can lean toward a sun that the surface itself faces away from.
  float lit = layer < 0 ? 1. : dot(flatNormal,toSun[key]) <= 0. ? 0. : sunlight(shadowPosition,float(layer));` : `
  float lit = layer < 0 || dot(n,toSun[key]) <= 0. ? 1. : sunlight(shadowPosition,float(layer));` : ''}
  for (int i=0; i<${MAX_SUNS}; i++) light += ${shadows ? '(i == key ? lit : 1.)*' : ''}direct(n,v,toSun[i],sun[i],${surfaces ? 'base' : 'albedo'},metalness,r);
  color = vec4(display(light),1.);
}`;
const shadowFragment = `
precision highp sampler2DArrayShadow;
in vec3 shadowPosition;
uniform sampler2DArrayShadow shadowMap;
uniform int layer, key;
float tap(vec3 q, float layer) { return texture(shadowMap,vec4(q.xy,layer,q.z)); }
${sunlightSource}`;
const surfaceFragment = `
precision highp sampler2DArray;
in vec3 mapAt, gradientU, gradientV;
uniform sampler2DArray albedoMap, reliefMap;
uniform float surface;
vec3 reliefAt(vec2 p, float layer) { return texture(reliefMap,vec3(p,layer)).rgb; }
${reliefSource}`;
// The solar map is the final color. The blanket map tints the material.
const surfaceBody = `
  vec3 base = albedo, flatNormal = n;
  if (surface >= 0.) {
    vec3 tint = texture(albedoMap,vec3(mapAt.xy,surface)).rgb, shape = relief(mapAt.xy,surface);
    if (mapAt.z > .5) {
      base = tint*mix(vec3(1.),albedo,surface);
      r = max(shape.z,.05);
      n = raised(n,v,shape.xy,gradientU,gradientV);
    }
  }`;
const skyVertexSource = `#version 300 es
uniform vec4 rays[3];
out vec3 ray;
void main() {
  // One triangle covers the screen.
  vec2 p = vec2(gl_VertexID == 1 ? 3. : -1.,gl_VertexID == 2 ? 3. : -1.);
  ray = rays[0].xyz+p.x*rays[1].xyz+p.y*rays[2].xyz;
  gl_Position = vec4(p,0.,1.);
}`;
const skySource = `#version 300 es
precision highp float;
precision highp int;
in vec3 ray;
out vec4 color;
${glslShading}
void main() { color = vec4(display(backdrop(ray)),1.); }`;

export function createRenderer(canvas, {projector, pbr = false, shadows = false, surfaces} = {}) {
  if (!projector?.viewProjection) throw Error('WebGL 2 diagnostic requires a Kern projector');
  if (surfaces && !pbr) throw Error('Surface maps need PBR shading');
  const gl = canvas.getContext('webgl2',{alpha:false,antialias:true});
  if (!gl) throw Error('WebGL 2 is unavailable');
  let program, uniforms, sky, rays, geometry, nodes, single, caster, map;
  const uploads = {count:0,bytes:0};
  const vp = new Float32Array(16);

  function compile(program, type, source) {
    const shader = gl.createShader(type);
    gl.shaderSource(shader,source);
    gl.compileShader(shader);
    gl.attachShader(program,shader);
    return shader;
  }
  function upload(target, buffer, data, replace) {
    // An index binding belongs to the current vertex array. Use none here.
    gl.bindVertexArray(null);
    gl.bindBuffer(target,buffer);
    if (replace) gl.bufferSubData(target,0,data);
    else gl.bufferData(target,data,gl.STATIC_DRAW);
    uploads.count++;
    uploads.bytes += data.byteLength;
  }
  function link(vertex, fragment) {
    const program = gl.createProgram();
    const shaders = [compile(program,gl.VERTEX_SHADER,vertex),compile(program,gl.FRAGMENT_SHADER,fragment)];
    gl.linkProgram(program);
    if (!gl.getProgramParameter(program,gl.LINK_STATUS) && !gl.isContextLost()) {
      throw Error([gl.getProgramInfoLog(program),...shaders.map(s => gl.getShaderInfoLog(s))].filter(Boolean).join('\n'));
    }
    for (const shader of shaders) gl.deleteShader(shader);
    return program;
  }
  function build() {
    program = link(vertexSource(shadows,surfaces),pbr ? pbrSource(shadows,surfaces) : fragmentSource);
    if (pbr) {
      sky = link(skyVertexSource,skySource);
      rays = gl.getUniformLocation(sky,'rays');
    }
    const material = [...pbr ? ['metalness','roughness'] : [],...shadows ? ['shadowMatrix','texel','toKey','layer','key'] : [],
      ...surfaces ? ['surface','turned','albedoMap','reliefMap'] : []];
    uniforms = Object.fromEntries(['viewProjection','world','worldNormal','albedo','ambient','eye','toSun','sun',...material]
      .map(name => [name,gl.getUniformLocation(program,name)]));
    geometry = new Map();
    nodes = new Map();
    single = gl.createBuffer();
    upload(gl.ARRAY_BUFFER,single,new Float32Array(identity));
    gl.useProgram(program);
    gl.enable(gl.DEPTH_TEST);
    gl.enable(gl.CULL_FACE);
    gl.clearColor(...background,1);
    if (shadows) buildShadows();
    if (surfaces) buildSurfaces();
  }
  // Both textures stay bound for good, beside the shadow map in unit 0.
  function buildSurfaces() {
    const target = gl.TEXTURE_2D_ARRAY, filter = gl.getExtension('EXT_texture_filter_anisotropic');
    for (const [unit,name,format] of [[1,'albedo',gl.SRGB8_ALPHA8],[2,'relief',gl.RGBA8]]) {
      const levels = surfaces[name];
      gl.activeTexture(gl.TEXTURE0+unit);
      gl.bindTexture(target,gl.createTexture());
      gl.texStorage3D(target,levels.length,format,surfaces.size,surfaces.size,MAP_LAYERS);
      levels.forEach(({size,data},level) => {
        gl.texSubImage3D(target,level,0,0,0,size,size,MAP_LAYERS,gl.RGBA,gl.UNSIGNED_BYTE,data);
        uploads.count++;
        uploads.bytes += data.byteLength;
      });
      gl.texParameteri(target,gl.TEXTURE_MIN_FILTER,gl.LINEAR_MIPMAP_LINEAR); // The rest default to repeat and linear.
      if (filter) gl.texParameterf(target,filter.TEXTURE_MAX_ANISOTROPY_EXT,Math.min(8,gl.getParameter(filter.MAX_TEXTURE_MAX_ANISOTROPY_EXT)));
      gl.uniform1i(uniforms[name+'Map'],unit);
    }
    gl.activeTexture(gl.TEXTURE0);
  }
  function buildShadows() {
    const program = link(casterVertexSource,casterSource);
    caster = {program,matrix:gl.getUniformLocation(program,'shadowMatrix'),world:gl.getUniformLocation(program,'world')};
    // The map stays bound to unit 0, where its sampler looks by default.
    const texture = gl.createTexture(), target = gl.TEXTURE_2D_ARRAY;
    gl.bindTexture(target,texture);
    gl.texStorage3D(target,1,gl.DEPTH_COMPONENT32F,MAP_SIZE,MAP_SIZE,LAYERS);
    for (const [name,value] of [['MIN_FILTER','LINEAR'],['MAG_FILTER','LINEAR'],['WRAP_S','CLAMP_TO_EDGE'],['WRAP_T','CLAMP_TO_EDGE'],
      ['COMPARE_MODE','COMPARE_REF_TO_TEXTURE'],['COMPARE_FUNC','LEQUAL']]) gl.texParameteri(target,gl['TEXTURE_'+name],gl[value]);
    map = Array.from({length:LAYERS},(_,layer) => {
      const framebuffer = gl.createFramebuffer();
      gl.bindFramebuffer(gl.FRAMEBUFFER,framebuffer);
      gl.framebufferTextureLayer(gl.FRAMEBUFFER,gl.DEPTH_ATTACHMENT,texture,0,layer);
      gl.drawBuffers([gl.NONE]);
      gl.readBuffer(gl.NONE);
      const status = gl.checkFramebufferStatus(gl.FRAMEBUFFER);
      if (status !== gl.FRAMEBUFFER_COMPLETE && !gl.isContextLost()) throw Error('The shadow map is unavailable');
      return framebuffer;
    });
    gl.bindFramebuffer(gl.FRAMEBUFFER,null);
  }

  function syncGeometry(record) {
    let item = geometry.get(record.id);
    if (item?.record === record) return item;
    item ??= {vertices:gl.createBuffer(),indices:gl.createBuffer()};
    upload(gl.ARRAY_BUFFER,item.vertices,record.vertices);
    upload(gl.ELEMENT_ARRAY_BUFFER,item.indices,record.indices);
    item.record = record;
    geometry.set(record.id,item);
    return item;
  }
  // The registry never reissues a node ID or changes an instance count, so
  // a node keeps its geometry ID and its instance buffer keeps its size.
  function syncNode(record, shape) {
    let item = nodes.get(record.id);
    if (!item) {
      item = {array:gl.createVertexArray(),instances:record.matrices ? gl.createBuffer() : single};
      nodes.set(record.id,item);
    }
    const moved = item.matrices !== record.matrices;
    if (moved) upload(gl.ARRAY_BUFFER,item.instances,record.matrices,!!item.matrices);
    item.matrices = record.matrices;
    gl.bindVertexArray(item.array);
    if (item.stride !== shape.record.stride) {
      item.stride = shape.record.stride;
      gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER,shape.indices);
      function attribute(location, size, stride, offset) {
        gl.enableVertexAttribArray(location);
        gl.vertexAttribPointer(location,size,gl.FLOAT,false,stride*4,offset*4);
      }
      gl.bindBuffer(gl.ARRAY_BUFFER,shape.vertices);
      attribute(0,3,item.stride,0);
      attribute(1,3,item.stride,3);
      if (surfaces) attribute(6,2,item.stride,6);
      gl.bindBuffer(gl.ARRAY_BUFFER,item.instances);
      for (let i = 0; i < 4; i++) {
        attribute(2+i,4,16,4*i);
        gl.vertexAttribDivisor(2+i,1);
      }
    }
    return item;
  }
  // Drawn first and without depth, so the hardware covers it.
  function drawSky(stats) {
    gl.bindVertexArray(null);
    gl.useProgram(sky);
    gl.uniform4fv(rays,viewRays(vp));
    gl.disable(gl.DEPTH_TEST);
    gl.drawArrays(gl.TRIANGLES,0,3);
    gl.enable(gl.DEPTH_TEST);
    gl.useProgram(program);
    stats.draws++;
    stats.instances++;
    stats.triangles++;
  }
  // Every triangle blocks the sun, so open shells cast from either side.
  function drawShadows({key, layers}, toSun) {
    gl.useProgram(caster.program);
    gl.disable(gl.CULL_FACE);
    gl.viewport(0,0,MAP_SIZE,MAP_SIZE);
    layers.forEach(({matrix,draws},layer) => {
      gl.bindFramebuffer(gl.FRAMEBUFFER,map[layer]);
      gl.clear(gl.DEPTH_BUFFER_BIT);
      gl.uniformMatrix4fv(caster.matrix,false,matrix);
      for (const {node,geometry,instances,world} of draws) {
        gl.bindVertexArray(syncNode(node,syncGeometry(geometry)).array);
        gl.uniformMatrix4fv(caster.world,false,world);
        gl.drawElementsInstanced(gl.TRIANGLES,geometry.indices.length,gl.UNSIGNED_INT,0,instances);
      }
    });
    gl.bindFramebuffer(gl.FRAMEBUFFER,null);
    gl.enable(gl.CULL_FACE);
    gl.useProgram(program);
    const matrices = new Float32Array(16*LAYERS), texels = new Float32Array(LAYERS);
    layers.forEach(({matrix,texel},i) => { matrices.set(matrix,16*i); texels[i] = texel; });
    gl.uniformMatrix4fv(uniforms.shadowMatrix,false,matrices);
    gl.uniform1fv(uniforms.texel,texels);
    gl.uniform3fv(uniforms.toKey,toSun.subarray(3*key,3*key+3));
    gl.uniform1i(uniforms.key,key);
  }
  function sweep(objects) {
    for (const [id,item] of nodes) if (!objects.has(id)) {
      gl.deleteVertexArray(item.array);
      if (item.instances !== single) gl.deleteBuffer(item.instances);
      nodes.delete(id);
    }
    for (const [id,item] of geometry) if (!objects.has(id)) {
      gl.deleteBuffer(item.vertices);
      gl.deleteBuffer(item.indices);
      geometry.delete(id);
    }
  }

  build();
  return {
    gl, uploads,
    limit:gl.getParameter(gl.MAX_RENDERBUFFER_SIZE),
    restore:build,
    render({objects, camera}) {
      const {draws,stats} = collectDraws(objects);
      if (gl.isContextLost()) return {draws:0,instances:0,triangles:0};
      const {width,height} = canvas, lights = collectLights(objects), {ambient,toSun,sun} = lights;
      const shade = shadows && collectShadows(objects,draws,lights);
      sweep(objects);
      if (shade) {
        drawShadows(shade,toSun);
        countShadows(shade,stats);
      }
      gl.viewport(0,0,width,height);
      gl.clear(gl.COLOR_BUFFER_BIT|gl.DEPTH_BUFFER_BIT);
      gl.uniform3fv(uniforms.eye,camera.eye);
      gl.uniform3fv(uniforms.ambient,ambient);
      gl.uniform3fv(uniforms.toSun,toSun);
      gl.uniform3fv(uniforms.sun,sun);
      gl.uniformMatrix4fv(uniforms.viewProjection,false,
        projector.viewProjection(camera,{width,height},{ndcMode:NDC_WEBGL,out:vp}));
      if (pbr) drawSky(stats);
      for (const [i,{node,geometry,instances,world,worldNormal,albedo,metalness,roughness}] of draws.entries()) {
        gl.bindVertexArray(syncNode(node,syncGeometry(geometry)).array);
        gl.uniformMatrix4fv(uniforms.world,false,world);
        gl.uniformMatrix3fv(uniforms.worldNormal,false,worldNormal);
        gl.uniform3fv(uniforms.albedo,albedo);
        if (pbr) {
          gl.uniform1f(uniforms.metalness,metalness);
          gl.uniform1f(uniforms.roughness,roughness);
        }
        if (shade) gl.uniform1i(uniforms.layer,shade.layerOf[i]);
        if (surfaces) {
          const {layer,turned} = surfaceOf({node,geometry});
          gl.uniform1f(uniforms.surface,layer);
          gl.uniform1f(uniforms.turned,turned);
        }
        gl.drawElementsInstanced(gl.TRIANGLES,geometry.indices.length,gl.UNSIGNED_INT,0,instances);
      }
      return stats;
    },
  };
}
