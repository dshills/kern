// A plain WebGL 2 backend for a validated std/scene registry. The caller
// collects the draws, lights and camera. This file only uploads and draws.
//
//   const renderer = await createRenderer(canvas);
//   renderer.draw({draws,stats,ambient,toSun,sun,viewProjection,eye,background});
//   renderer.dispose();
//
// Shading is Lambert in linear light, clamped and then encoded as sRGB. The
// background is sRGB already. Roughness, metalness, maps and eye have no effect.
//
// Any failure releases every GPU resource and is final for this renderer. Call
// createRenderer again on the same canvas to recover. After a lost context it
// waits for the browser to restore one.
const MAX_SUNS = 4, RESTORE_MS = 5000;
const IDENTITY = new Float32Array([1,0,0,0, 0,1,0,0, 0,0,1,0, 0,0,0,1]);

const vertexSource = `#version 300 es
precision highp float;
layout(location=0) in vec3 position;
layout(location=1) in vec3 normal;
layout(location=2) in mat4 instance;
uniform mat4 viewProjection, world;
uniform mat3 worldNormal;
out vec3 shadingNormal;
float largest(vec3 v) { v = abs(v); return max(v.x,max(v.y,v.z)); }
void main() {
  gl_Position = viewProjection*(world*(instance*vec4(position,1.)));
  // Instances are right-handed, so cofactors are the inverse transpose up to
  // a positive factor. Rescale first to keep tiny and huge scales in range.
  mat3 m = mat3(instance);
  m /= max(largest(m[0]),max(largest(m[1]),largest(m[2])));
  mat3 n = mat3(cross(m[1],m[2]),cross(m[2],m[0]),cross(m[0],m[1]));
  n /= max(largest(n[0]),max(largest(n[1]),largest(n[2])));
  shadingNormal = worldNormal*(n*normal);
}`;

const fragmentSource = `#version 300 es
precision highp float;
in vec3 shadingNormal;
uniform vec3 albedo, ambient;
uniform vec3 toSun[${MAX_SUNS}], sun[${MAX_SUNS}];
out vec4 color;
void main() {
  vec3 n = normalize(shadingNormal), light = ambient;
  for (int i = 0; i < ${MAX_SUNS}; i++) light += sun[i]*max(dot(n,toSun[i]),0.);
  vec3 c = min(albedo*light,1.);
  color = vec4(mix(12.92*c,1.055*pow(c,vec3(1./2.4))-.055,step(.0031308,c)),1.);
}`;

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
  const geometries = new Map(), nodes = new Map();
  let program, uniforms, single, tick = 0, allocated = false, failure;

  function alive(object) {
    if (!object) throw Error('WebGL 2 could not create a resource');
    return object;
  }
  function link() {
    program = alive(gl.createProgram());
    const shaders = [];
    try {
      for (const [type,source] of [[gl.VERTEX_SHADER,vertexSource],[gl.FRAGMENT_SHADER,fragmentSource]]) {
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
  function build() {
    while (gl.getError()); // An earlier renderer may have left some.
    link();
    uniforms = Object.fromEntries(['viewProjection','world','worldNormal','albedo','ambient','toSun','sun']
      .map(name => [name,gl.getUniformLocation(program,name)]));
    single = alive(gl.createBuffer());
    allocate(gl.ARRAY_BUFFER,single,IDENTITY);
    gl.useProgram(program);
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
    gl.deleteProgram(program ?? null);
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

  function render({draws, ambient, toSun, sun, viewProjection, background}) {
    if (toSun.length !== 3*MAX_SUNS || sun.length !== 3*MAX_SUNS) throw Error('Expected '+MAX_SUNS+' directional lights');
    tick++;
    // The browser may give a very large canvas a smaller drawing buffer.
    gl.viewport(0,0,gl.drawingBufferWidth,gl.drawingBufferHeight);
    gl.clearColor(...background,1);
    gl.clear(gl.COLOR_BUFFER_BIT|gl.DEPTH_BUFFER_BIT);
    gl.uniformMatrix4fv(uniforms.viewProjection,false,viewProjection);
    gl.uniform3fv(uniforms.ambient,ambient);
    gl.uniform3fv(uniforms.toSun,toSun);
    gl.uniform3fv(uniforms.sun,sun);
    for (const {node,geometry,instances,world,worldNormal,albedo} of draws) {
      syncNode(node,syncGeometry(geometry));
      gl.uniformMatrix4fv(uniforms.world,false,world);
      gl.uniformMatrix3fv(uniforms.worldNormal,false,worldNormal);
      gl.uniform3fv(uniforms.albedo,albedo);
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
