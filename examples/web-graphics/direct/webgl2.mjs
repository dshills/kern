// A plain WebGL 2 backend for a validated std/scene registry. The caller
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
// createRenderer again on the same canvas to recover. After a lost context it
// waits for the browser to restore one.
import {MIN_ROUGHNESS, ggxTotal, ggxEdge} from './scene.mjs';

const MAX_SUNS = 4, RESTORE_MS = 5000;
const IDENTITY = new Float32Array([1,0,0,0, 0,1,0,0, 0,0,1,0, 0,0,0,1]);

const vertexSource = pbr => `#version 300 es
precision highp float;
layout(location=0) in vec3 position;
layout(location=1) in vec3 normal;
layout(location=2) in mat4 instance;
uniform mat4 viewProjection, world;
uniform mat3 worldNormal;
out vec3 shadingNormal;
${pbr ? 'uniform vec3 eye;\nout vec3 toEye;\n' : ''}float largest(vec3 v) { v = abs(v); return max(v.x,max(v.y,v.z)); }
void main() {
${pbr ? `  vec4 p = world*(instance*vec4(position,1.));
  toEye = eye-p.xyz;
  gl_Position = viewProjection*p;` :
'  gl_Position = viewProjection*(world*(instance*vec4(position,1.)));'}
  // Instances are right-handed, so cofactors are the inverse transpose up to
  // a positive factor. Rescale first to keep tiny and huge scales in range.
  mat3 m = mat3(instance);
  m /= max(largest(m[0]),max(largest(m[1]),largest(m[2])));
  mat3 n = mat3(cross(m[1],m[2]),cross(m[2],m[0]),cross(m[0],m[1]));
  n /= max(largest(n[0]),max(largest(n[1]),largest(n[2])));
  shadingNormal = worldNormal*(n*normal);
}`;

const fragmentSource = pbr => `#version 300 es
precision highp float;
in vec3 shadingNormal;
uniform vec3 albedo, ambient;
uniform vec3 toSun[${MAX_SUNS}], sun[${MAX_SUNS}];
out vec4 color;
${pbr ? pbrLight : ''}void main() {
${pbr ? `  float far = max(abs(toEye.x),max(abs(toEye.y),abs(toEye.z)));
  vec3 c = min(shade(normalize(shadingNormal),normalize(toEye/far)),1.);` : `  vec3 n = normalize(shadingNormal), light = ambient;
  for (int i = 0; i < ${MAX_SUNS}; i++) light += sun[i]*max(dot(n,toSun[i]),0.);
  vec3 c = min(albedo*light,1.);`}
  color = vec4(mix(12.92*c,1.055*pow(c,vec3(1./2.4))-.055,step(.0031308,c)),1.);
}`;

// GLSL needs a decimal point in every number.
const glsl = numbers => numbers.map(x => Number.isInteger(x) ? x+'.' : x);
// Keep in step with the WGSL in webgpu.mjs. The lights are irradiance over pi,
// so the pi in the GGX distribution and in the diffuse term cancels.
const pbrLight = `
in vec3 toEye;
uniform float metalness, roughness;
// Single-bounce reflectance of uniform light: with Fresnel 1, then the edge.
vec2 bounce(float c, float r) {
  float s = c/(c+1.2*r*r+.002);
  vec4 powers = vec4(1.,s,s*s,s*s*s), rough = vec4(1.,r,r*r,r*r*r);
  float total = clamp(dot(powers,mat4(${glsl(ggxTotal)})*rough),.01,1.);
  return vec2(total,clamp(pow(1.-c,5.)*dot(powers,mat4(${glsl(ggxEdge)})*rough),0.,total));
}
// Light that leaves after more bounces has met the surface color more often.
vec3 rebound(vec3 f0, float total) { return 1.+f0*(1./total-1.); }
vec3 reflectance(vec3 f0, vec2 e) { return (f0*e.x+(1.-f0)*e.y)*rebound(f0,e.x); }

vec3 shade(vec3 n, vec3 v) {
  float r = max(roughness,${glsl([MIN_ROUGHNESS])}), a = r*r, a2 = a*a;
  vec3 f0 = mix(vec3(.04),albedo,metalness);
  // Interpolated normals can lean away from the eye along an outline.
  float nv = clamp(dot(n,v),.0001,1.);
  vec2 e = bounce(nv,r);
  vec3 mirror = reflectance(f0,e);
  // A material mixes a metal with a dielectric, and only the latter has a
  // diffuse layer. What its coat reflects, both ways, never gets there.
  vec3 diffuse = albedo*(1.-metalness)*(1.-reflectance(vec3(.04),e).x);
  // Ambient light is uniform, so its reflection needs no direction.
  vec3 light = ambient*(diffuse+mirror);
  for (int i = 0; i < ${MAX_SUNS}; i++) {
    vec3 l = toSun[i];
    float nl = min(dot(n,l),1.);
    if (nl <= 0.) continue;
    vec3 h = l+v;
    h /= max(length(h),.0001);
    // 1-dot(n,h)^2 loses every digit in the middle of a sharp highlight.
    float nh = dot(n,h);
    vec3 off = cross(n,h);
    float d = a2*nh*nh+dot(off,off);
    float masking = .5/(nl*sqrt(nv*nv*(1.-a2)+a2)+nv*sqrt(nl*nl*(1.-a2)+a2));
    vec3 fresnel = f0+(1.-f0)*pow(1.-clamp(dot(v,h),0.,1.),5.);
    light += sun[i]*nl*(diffuse*(1.-reflectance(vec3(.04),bounce(nl,r)).x)
      +fresnel*rebound(f0,e.x)*(a2/(d*d)*masking));
  }
  return light;
}
`;
const UNIFORMS = ['viewProjection','world','worldNormal','albedo','ambient','toSun','sun'];

// The browser restores a lost context only if a listener asks it to. This one
// outlives its renderer, and adding it to a canvas twice has no effect.
const keep = event => event.preventDefault();

function restored(canvas) {
  return new Promise((resolve,reject) => {
    const timer = setTimeout(() => {
      canvas.removeEventListener('webglcontextrestored',done);
      reject(Error('The browser did not restore the WebGL 2 context'));
    },RESTORE_MS);
    function done() { clearTimeout(timer); resolve(); }
    canvas.addEventListener('webglcontextrestored',done,{once:true});
  });
}

export async function createRenderer(canvas) {
  const gl = canvas.getContext('webgl2',{alpha:false,antialias:true});
  if (!gl) throw Error('WebGL 2 is unavailable');
  canvas.addEventListener('webglcontextlost',keep);
  if (gl.isContextLost()) await restored(canvas);
  // Scene IDs to GPU objects. The registry replaces a record or its matrices
  // when they change, so their identity decides what to upload.
  const geometries = new Map(), nodes = new Map(), programs = new Map();
  let single, tick = 0, allocated = false, failure;

  function alive(object) {
    if (!object) throw Error('WebGL 2 could not create a resource');
    return object;
  }
  function link(program, pbr) {
    const shaders = [];
    try {
      for (const [type,source] of [[gl.VERTEX_SHADER,vertexSource(pbr)],[gl.FRAGMENT_SHADER,fragmentSource(pbr)]]) {
        const shader = alive(gl.createShader(type));
        shaders.push(shader);
        gl.shaderSource(shader,source);
        gl.compileShader(shader);
        gl.attachShader(program,shader);
      }
      gl.linkProgram(program);
      if (!gl.getProgramParameter(program,gl.LINK_STATUS)) {
        const log = [gl.getProgramInfoLog(program),...shaders.map(s => gl.getShaderInfoLog(s))].filter(Boolean);
        throw Error('WebGL 2 shaders failed to link\n'+log.join('\n'));
      }
    } finally {
      for (const shader of shaders) gl.deleteShader(shader);
    }
  }
  // Select the program for a kind of shading. The first use compiles it.
  function use(shading = 'diffuse') {
    const pbr = shading === 'pbr';
    if (!pbr && shading !== 'diffuse') throw Error('Unknown direct shading '+shading);
    let item = programs.get(shading);
    if (!item) {
      item = {program:alive(gl.createProgram())};
      programs.set(shading,item);
      link(item.program,pbr);
      item.uniforms = Object.fromEntries([...UNIFORMS,...pbr ? ['eye','metalness','roughness'] : []]
        .map(name => [name,gl.getUniformLocation(item.program,name)]));
    }
    gl.useProgram(item.program);
    return item.uniforms;
  }
  function build() {
    while (gl.getError()); // An earlier renderer may have left some.
    use();
    single = alive(gl.createBuffer());
    allocate(gl.ARRAY_BUFFER,single,IDENTITY);
    gl.enable(gl.DEPTH_TEST);
    gl.enable(gl.CULL_FACE);
    gl.disable(gl.DITHER);
    check();
  }
  function check() {
    const error = gl.getError();
    if (error) throw Error('WebGL 2 error 0x'+error.toString(16));
    allocated = false;
  }

  // An index binding belongs to the current vertex array, so use none here.
  function bind(target, buffer) {
    gl.bindVertexArray(null);
    gl.bindBuffer(target,buffer);
  }
  function allocate(target, buffer, data) {
    bind(target,buffer);
    gl.bufferData(target,data,gl.STATIC_DRAW);
    allocated = true;
  }
  function syncGeometry(record) {
    let item = geometries.get(record.id);
    if (!item) {
      item = {};
      geometries.set(record.id,item);
      item.vertices = alive(gl.createBuffer());
      item.indices = alive(gl.createBuffer());
    }
    item.tick = tick;
    if (item.record !== record) {
      allocate(gl.ARRAY_BUFFER,item.vertices,record.vertices);
      allocate(gl.ELEMENT_ARRAY_BUFFER,item.indices,record.indices);
      item.record = record;
    }
    return item;
  }
  function syncNode({id, matrices}, geometry) {
    let item = nodes.get(id);
    if (!item) {
      item = {};
      nodes.set(id,item);
      item.array = alive(gl.createVertexArray());
    }
    item.tick = tick;
    if (matrices && item.matrices !== matrices) {
      item.instances ??= alive(gl.createBuffer());
      if (item.matrices?.length === matrices.length) {
        bind(gl.ARRAY_BUFFER,item.instances);
        gl.bufferSubData(gl.ARRAY_BUFFER,0,matrices);
      } else allocate(gl.ARRAY_BUFFER,item.instances,matrices);
    }
    item.matrices = matrices;
    const instances = matrices ? item.instances : single, {stride} = geometry.record;
    if (![6,8,12].includes(stride)) throw Error('Unknown vertex stride '+stride+' (ID '+geometry.record.id+')');
    gl.bindVertexArray(item.array);
    if (item.geometry !== geometry || item.stride !== stride || item.source !== instances) {
      gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER,geometry.indices);
      gl.bindBuffer(gl.ARRAY_BUFFER,geometry.vertices);
      attribute(0,3,stride,0);
      attribute(1,3,stride,3);
      gl.bindBuffer(gl.ARRAY_BUFFER,instances);
      for (let i = 0; i < 4; i++) {
        attribute(2+i,4,16,4*i);
        gl.vertexAttribDivisor(2+i,1);
      }
      Object.assign(item,{geometry,stride,source:instances});
    }
  }
  // Stride and offset count floats.
  function attribute(location, size, stride, offset) {
    gl.enableVertexAttribArray(location);
    gl.vertexAttribPointer(location,size,gl.FLOAT,false,4*stride,4*offset);
  }

  // Deleting null or an object of a lost context does nothing.
  function sweep(all) {
    for (const [id,item] of nodes) if (all || item.tick !== tick) {
      gl.deleteVertexArray(item.array ?? null);
      gl.deleteBuffer(item.instances ?? null);
      nodes.delete(id);
    }
    for (const [id,item] of geometries) if (all || item.tick !== tick) {
      gl.deleteBuffer(item.vertices ?? null);
      gl.deleteBuffer(item.indices ?? null);
      geometries.delete(id);
    }
  }
  function close(reason) {
    if (failure) return;
    failure = reason;
    canvas.removeEventListener('webglcontextlost',lost);
    sweep(true);
    gl.useProgram(null); // WebGL keeps a deleted program that is in use.
    gl.deleteBuffer(single ?? null);
    for (const {program} of programs.values()) gl.deleteProgram(program);
  }
  // A context can be lost and restored between draws, so remember the event.
  function lost() { close(Error('The WebGL 2 context was lost')); }
  function attempt(work) {
    if (!failure && gl.isContextLost()) lost();
    if (failure) throw failure;
    try { work(); } catch (error) {
      // A loss partway through makes other calls fail. Report the cause.
      if (gl.isContextLost()) lost();
      else close(error);
      throw failure;
    }
  }

  function render({draws, ambient, toSun, sun, viewProjection, eye, background, shading}) {
    if (toSun.length !== 3*MAX_SUNS || sun.length !== 3*MAX_SUNS) throw Error('Expected '+MAX_SUNS+' directional lights');
    const uniforms = use(shading), pbr = shading === 'pbr';
    tick++;
    // The browser may give a very large canvas a smaller drawing buffer.
    gl.viewport(0,0,gl.drawingBufferWidth,gl.drawingBufferHeight);
    gl.clearColor(...background,1);
    gl.clear(gl.COLOR_BUFFER_BIT|gl.DEPTH_BUFFER_BIT);
    gl.uniformMatrix4fv(uniforms.viewProjection,false,viewProjection);
    gl.uniform3fv(uniforms.ambient,ambient);
    gl.uniform3fv(uniforms.toSun,toSun);
    gl.uniform3fv(uniforms.sun,sun);
    if (pbr) gl.uniform3fv(uniforms.eye,eye);
    for (const {node,geometry,instances,world,worldNormal,albedo,metalness,roughness} of draws) {
      syncNode(node,syncGeometry(geometry));
      gl.uniformMatrix4fv(uniforms.world,false,world);
      gl.uniformMatrix3fv(uniforms.worldNormal,false,worldNormal);
      gl.uniform3fv(uniforms.albedo,albedo);
      if (pbr) {
        gl.uniform1f(uniforms.metalness,metalness);
        gl.uniform1f(uniforms.roughness,roughness);
      }
      gl.drawElementsInstanced(gl.TRIANGLES,geometry.indices.length,gl.UNSIGNED_INT,0,instances);
    }
    gl.bindVertexArray(null);
    sweep(false);
    // Reading the error waits for the GPU process. Do so only after new
    // allocations, which can run out of memory. WebGL keeps other errors.
    if (allocated) check();
  }

  canvas.addEventListener('webglcontextlost',lost);
  attempt(build);
  return {
    backend:'webgl2',
    draw(frame) { attempt(() => render(frame)); },
    dispose() { close(Error('The WebGL 2 renderer is disposed')); },
  };
}
