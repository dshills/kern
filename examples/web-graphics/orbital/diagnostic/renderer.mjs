// A geometry-only view of a validated scene registry in plain WebGL 2.
// The registry replaces a record whenever it changes, so record identity
// tells us what to upload. An empty cache rebuilds everything, which is
// also how a restored context recovers.
const MAX_SUNS = 4;
const background = [.13,.17,.23]; // sRGB. Dark hardware must still have an outline.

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

const identity = [1,0,0,0, 0,1,0,0, 0,0,1,0, 0,0,0,1];
const cross = (a,b) => [a[1]*b[2]-a[2]*b[1], a[2]*b[0]-a[0]*b[2], a[0]*b[1]-a[1]*b[0]];
const dot = (a,b) => a[0]*b[0]+a[1]*b[1]+a[2]*b[2];
const unit = v => v.map(x => x/Math.hypot(...v));

function multiply(a, b) {
  const out = new Array(16);
  for (let c = 0; c < 16; c += 4) for (let r = 0; r < 4; r++) {
    out[c+r] = a[r]*b[c]+a[r+4]*b[c+1]+a[r+8]*b[c+2]+a[r+12]*b[c+3];
  }
  return out;
}

function local({translation, rotation, scale}) {
  const [x,y,z,w] = unit(rotation), [a,b,c] = scale;
  return [
    a*(1-2*(y*y+z*z)), a*2*(x*y+z*w), a*2*(x*z-y*w), 0,
    b*2*(x*y-z*w), b*(1-2*(x*x+z*z)), b*2*(y*z+x*w), 0,
    c*2*(x*z+y*w), c*2*(y*z-x*w), c*(1-2*(x*x+y*y)), 0,
    ...translation, 1,
  ];
}

// Inverse transpose up to a positive factor. Scene scales are positive.
function normals(m) {
  const a = m.slice(0,3), b = m.slice(4,7), c = m.slice(8,11);
  const columns = [...cross(b,c),...cross(c,a),...cross(a,b)];
  const largest = Math.max(...columns.map(Math.abs));
  return columns.map(x => x/largest);
}

// The same framing as the Three.js host, which zooms out below square.
function viewProjection({eye, target, fov, far}, near, aspect) {
  const z = unit(eye.map((v,i) => v-target[i])), x = unit(cross([0,1,0],z)), y = cross(z,x);
  const view = [x[0],y[0],z[0],0, x[1],y[1],z[1],0, x[2],y[2],z[2],0, -dot(x,eye),-dot(y,eye),-dot(z,eye),1];
  const f = Math.min(1,aspect)/Math.tan(fov/2), d = near-far;
  return multiply([f/aspect,0,0,0, 0,f,0,0, 0,0,(far+near)/d,-1, 0,0,2*far*near/d,0],view);
}

export function createRenderer(canvas) {
  const gl = canvas.getContext('webgl2',{alpha:false,antialias:true});
  if (!gl) throw Error('WebGL 2 is unavailable');
  let program, uniforms, geometry, nodes, single;
  const uploads = {count:0,bytes:0};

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

  function setLights(objects) {
    const ambient = [0,0,0], toSun = new Float32Array(3*MAX_SUNS), sun = new Float32Array(3*MAX_SUNS);
    let n = 0;
    for (const r of objects.values()) {
      if (r.op !== 7 && r.op !== 8) continue;
      // Intensities are irradiance. A diffuse surface returns 1/pi of it.
      const light = r.color.map(x => x*r.intensity/Math.PI);
      if (r.op === 7) light.forEach((x,i) => { ambient[i] += x; });
      else {
        if (n === MAX_SUNS) throw Error('The diagnostic supports '+MAX_SUNS+' directional lights');
        sun.set(light,3*n);
        toSun.set(r.direction.map(x => -x),3*n++);
      }
    }
    gl.uniform3fv(uniforms.ambient,ambient);
    gl.uniform3fv(uniforms.toSun,toSun);
    gl.uniform3fv(uniforms.sun,sun);
  }

  build();
  return {
    gl, uploads,
    limit:gl.getParameter(gl.MAX_RENDERBUFFER_SIZE),
    restore:build,
    // Draw every node in the committed registry. Nothing is culled on the
    // CPU, so the draw count depends only on the scene.
    render({objects, camera}) {
      const stats = {draws:0,instances:0,triangles:0};
      if (gl.isContextLost()) return stats;
      const {width,height} = canvas;
      gl.viewport(0,0,width,height);
      gl.clear(gl.COLOR_BUFFER_BIT|gl.DEPTH_BUFFER_BIT);
      gl.uniform3fv(uniforms.eye,camera.eye);
      setLights(objects);
      sweep(objects);
      gl.uniformMatrix4fv(uniforms.viewProjection,false,viewProjection(camera,camera.near,width/height));
      const worlds = new Map([[0,identity]]);
      for (const r of objects.values()) { // Parents precede children.
        if (r.parent === undefined) continue;
        const parent = worlds.get(r.parent);
        const world = r.transform ? multiply(parent,local(r.transform)) : parent;
        if (r.op === 1) { worlds.set(r.id,world); continue; }
        if (r.op === 10) throw Error('The diagnostic does not draw model assets');
        const shape = syncGeometry(objects.get(r.geometry)), node = syncNode(r,shape);
        gl.bindVertexArray(node.array);
        gl.uniformMatrix4fv(uniforms.world,false,world);
        gl.uniformMatrix3fv(uniforms.worldNormal,false,normals(world));
        gl.uniform3fv(uniforms.albedo,objects.get(r.material).color);
        const indices = shape.record.indices.length, count = r.matrices ? r.matrices.length/16 : 1;
        gl.drawElementsInstanced(gl.TRIANGLES,indices,gl.UNSIGNED_INT,0,count);
        stats.draws++;
        stats.instances += count;
        stats.triangles += count*indices/3;
      }
      return stats;
    },
  };
}
