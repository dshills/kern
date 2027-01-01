// A geometry-only view of a validated scene registry in plain WebGL 2.
// The registry replaces a record whenever it changes, so record identity
// tells us what to upload. An empty cache rebuilds everything, which is
// also how a restored context recovers.
import {NDC_WEBGL} from '../projection.mjs';
import {MAX_SUNS, background, identity, collectLights, collectDraws} from './scene.mjs';

const vertexSource = `#version 300 es
layout(location=0) in vec3 position;
layout(location=1) in vec3 normal;
layout(location=2) in mat4 instance;
uniform mat4 viewProjection, world;
uniform mat3 worldNormal;
out vec3 worldPosition, shadingNormal;
void main() {
  vec4 p = world*instance*vec4(position,1.);
  worldPosition = p.xyz;
  // Instance axes are orthogonal, so the inverse transpose is a rescale.
  vec3 a = instance[0].xyz, b = instance[1].xyz, c = instance[2].xyz;
  shadingNormal = worldNormal*(a*(normal.x/dot(a,a))+b*(normal.y/dot(b,b))+c*(normal.z/dot(c,c)));
  gl_Position = viewProjection*p;
}`;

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

export function createRenderer(canvas, {projector} = {}) {
  if (!projector?.viewProjection) throw Error('WebGL 2 diagnostic requires a Kern projector');
  const gl = canvas.getContext('webgl2',{alpha:false,antialias:true});
  if (!gl) throw Error('WebGL 2 is unavailable');
  let program, uniforms, geometry, nodes, single;
  const uploads = {count:0,bytes:0};
  const vp = new Float32Array(16);

  function compile(type, source) {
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
  function build() {
    program = gl.createProgram();
    const shaders = [compile(gl.VERTEX_SHADER,vertexSource),compile(gl.FRAGMENT_SHADER,fragmentSource)];
    gl.linkProgram(program);
    if (!gl.getProgramParameter(program,gl.LINK_STATUS) && !gl.isContextLost()) {
      throw Error([gl.getProgramInfoLog(program),...shaders.map(s => gl.getShaderInfoLog(s))].filter(Boolean).join('\n'));
    }
    for (const shader of shaders) gl.deleteShader(shader);
    uniforms = Object.fromEntries(['viewProjection','world','worldNormal','albedo','ambient','eye','toSun','sun']
      .map(name => [name,gl.getUniformLocation(program,name)]));
    geometry = new Map();
    nodes = new Map();
    single = gl.createBuffer();
    upload(gl.ARRAY_BUFFER,single,new Float32Array(identity));
    gl.useProgram(program);
    gl.enable(gl.DEPTH_TEST);
    gl.enable(gl.CULL_FACE);
    gl.clearColor(...background,1);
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
      gl.bindBuffer(gl.ARRAY_BUFFER,item.instances);
      for (let i = 0; i < 4; i++) {
        attribute(2+i,4,16,4*i);
        gl.vertexAttribDivisor(2+i,1);
      }
    }
    return item;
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
      const {width,height} = canvas, {ambient,toSun,sun} = collectLights(objects);
      gl.viewport(0,0,width,height);
      gl.clear(gl.COLOR_BUFFER_BIT|gl.DEPTH_BUFFER_BIT);
      gl.uniform3fv(uniforms.eye,camera.eye);
      gl.uniform3fv(uniforms.ambient,ambient);
      gl.uniform3fv(uniforms.toSun,toSun);
      gl.uniform3fv(uniforms.sun,sun);
      gl.uniformMatrix4fv(uniforms.viewProjection,false,
        projector.viewProjection(camera,{width,height},{ndcMode:NDC_WEBGL,out:vp}));
      sweep(objects);
      for (const {node,geometry,instances,world,worldNormal,albedo} of draws) {
        gl.bindVertexArray(syncNode(node,syncGeometry(geometry)).array);
        gl.uniformMatrix4fv(uniforms.world,false,world);
        gl.uniformMatrix3fv(uniforms.worldNormal,false,worldNormal);
        gl.uniform3fv(uniforms.albedo,albedo);
        gl.drawElementsInstanced(gl.TRIANGLES,geometry.indices.length,gl.UNSIGNED_INT,0,instances);
      }
      return stats;
    },
  };
}
