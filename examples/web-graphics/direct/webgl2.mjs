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
// Any failure releases every GPU resource and is final for this renderer. Call
// createRenderer again on the same canvas to recover. After a lost context it
// waits for the browser to restore one.
import {MIN_ROUGHNESS, ggxTotal, ggxEdge, sameIndices} from './scene.mjs';
import {glslShadow, glslShadows, mapContent, reuseMaps, sameContent, shadowFilter, shadowList} from './shadow.mjs';
import {TONES, glslTone} from './tone.mjs';

const MAX_SUNS = 4, RESTORE_MS = 5000;
const IDENTITY = new Float32Array([1,0,0,0, 0,1,0,0, 0,0,1,0, 0,0,0,1]);

// Shadow is a shadowFilter. Several shadows number their variables from 0.
const several = shadow => shadow && shadow.includes('+');
const each = (shadow, text) => shadow ? several(shadow) ? shadow.split('+').map((_,k) => text(k)).join('') : text('') : '';
// PAL1 stores three affine rows per joint. Keep them as columns and
// multiply on the left. Both passes use the same model-space deformation.
const paletteSource = `
layout(location=7) in uvec4 joints;
layout(location=8) in vec4 weights;
uniform highp sampler2D palette;
mat3x4 joint(int j) {
  return mat3x4(texelFetch(palette,ivec2(0,j),0),
                texelFetch(palette,ivec2(1,j),0),
                texelFetch(palette,ivec2(2,j),0));
}
mat3x4 blend(out mat3x4 dominant) {
  vec4 w = weights / dot(weights,vec4(1.));
  dominant = joint(int(joints.x));
  mat3x4 pose = w.x * dominant;
  for (int i = 1; i < 4; i++)
    if (w[i] > 0.) pose += w[i] * joint(int(joints[i]));
  return pose;
}
`;
const placement = skin => skin ? `  mat3x4 dominant;
  mat3x4 pose = blend(dominant);
  vec4 p = world*vec4(vec4(position,1.)*pose,1.);` :
  '  vec4 p = world*(instance*vec4(position,1.));';

const vertexSource = (pbr, shadow, open, skin) => `#version 300 es
precision highp float;
layout(location=0) in vec3 position;
${skin ? paletteSource : ''}
layout(location=1) in vec3 normal;
layout(location=2) in mat4 instance;
${open ? 'layout(location=6) in float vertexOpenness;\nout float openness;\n' : ''}uniform mat4 viewProjection, world;
uniform mat3 worldNormal;
out vec3 shadingNormal;
${pbr ? 'uniform vec3 eye;\nout vec3 toEye;\n' : ''}${each(shadow,k => `uniform mat4 toLight${k};\nout vec3 inLight${k};\n`)}float largest(vec3 v) { v = abs(v); return max(v.x,max(v.y,v.z)); }
void main() {
${open ? '  openness = vertexOpenness;\n' : ''}${placement(skin)}
${pbr ? '  toEye = eye-p.xyz;\n' : ''}${each(shadow,k => `  inLight${k} = (toLight${k}*p).xyz;\n`)}  gl_Position = viewProjection*p;
${skin ? `  vec3 turned = vec4(normal,0.)*pose;
  if (length(turned) < 1e-6) turned = vec4(normal,0.)*dominant;
  shadingNormal = normalize(worldNormal*normalize(turned));` : `
  // Instances are right-handed, so cofactors are the inverse transpose up to
  // a positive factor. Rescale first to keep tiny and huge scales in range.
  mat3 m = mat3(instance);
  m /= max(largest(m[0]),max(largest(m[1]),largest(m[2])));
  mat3 n = mat3(cross(m[1],m[2]),cross(m[2],m[0]),cross(m[0],m[1]));
  n /= max(largest(n[0]),max(largest(n[1]),largest(n[2])));
  shadingNormal = worldNormal*(n*normal);`}
}`;

const limit = (light, tone) => tone ? `tone(${light})` : `min(${light},1.)`;
// Multisampling can extrapolate past the values at the vertices, so clamp here.
const ambientLight = open => open ? 'ambient*clamp(openness,0.,1.)' : 'ambient';
const fragmentSource = (pbr, shadow, tone, open) => `#version 300 es
precision highp float;
in vec3 shadingNormal;
uniform vec3 albedo, ambient;
uniform vec3 toSun[${MAX_SUNS}], sun[${MAX_SUNS}];
out vec4 color;
${open ? 'in float openness;\n' : ''}${several(shadow) ? glslShadows(shadow) : shadow ? glslShadow(shadow === 'soft') : ''}${pbr ? pbrLight(shadow,open) : ''}${tone ? glslTone : ''}void main() {
${several(shadow) ? '  look();\n' : shadow ? '  visibility = seen();\n' : ''}${pbr ? `  float far = max(abs(toEye.x),max(abs(toEye.y),abs(toEye.z)));
  vec3 c = ${limit('shade(normalize(shadingNormal),normalize(toEye/far))',tone)};` : `  vec3 n = normalize(shadingNormal), light = ${ambientLight(open)};
  for (int i = 0; i < ${MAX_SUNS}; i++) light += ${shadow ? 'lit(i)' : 'sun[i]'}*max(dot(n,toSun[i]),0.);
  vec3 c = ${limit('albedo*light',tone)};`}
  color = vec4(mix(12.92*c,1.055*pow(c,vec3(1./2.4))-.055,step(.0031308,c)),1.);
}`;

// Depth as the light sees it. Both sides of a surface cast a shadow.
const depthVertexSource = skin => `#version 300 es
precision highp float;
layout(location=0) in vec3 position;
${skin ? paletteSource : ''}
layout(location=2) in mat4 instance;
uniform mat4 toLight, world;
uniform vec4 shadow;
void main() {
${placement(skin)}
  p = toLight*p;
  gl_Position = vec4(p.xy,2.*(shadow.x-shadow.y*p.z)-1.,1.);
}`;
const depthFragmentSource = `#version 300 es
void main() {}`;

// GLSL needs a decimal point in every number.
const glsl = numbers => numbers.map(x => Number.isInteger(x) ? x+'.' : x);
// Keep in step with the WGSL in webgpu.mjs. The lights are irradiance over pi,
// so the pi in the GGX distribution and in the diffuse term cancels.
const pbrLight = (shadow, open) => `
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
  vec3 light = ${ambientLight(open)}*(diffuse+mirror);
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
    light += ${shadow ? 'lit(i)' : 'sun[i]'}*nl*(diffuse*(1.-reflectance(vec3(.04),bounce(nl,r)).x)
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
  // when they change, so their identity decides what to upload. Only indices
  // are compared by content too.
  const geometries = new Map(), nodes = new Map(), programs = new Map();
  const skins = new Map(), palettes = new Map();
  let single, maps = [], tick = 0, allocated = false, failure;

  function alive(object) {
    if (!object) throw Error('WebGL 2 could not create a resource');
    return object;
  }
  function link(program, vertex, fragment) {
    const shaders = [];
    try {
      for (const [type,source] of [[gl.VERTEX_SHADER,vertex],[gl.FRAGMENT_SHADER,fragment]]) {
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
  // Select a program. The first use compiles it.
  function select(key, sources, uniforms) {
    let item = programs.get(key);
    if (!item) {
      item = {program:alive(gl.createProgram())};
      programs.set(key,item);
      link(item.program,...sources());
      item.uniforms = Object.fromEntries(uniforms.map(name => [name,gl.getUniformLocation(item.program,name)]));
    }
    gl.useProgram(item.program);
    return item.uniforms;
  }
  function use(shading = 'diffuse', shadow = false, toneMapping = 'none', open = false, skin = false) {
    const pbr = shading === 'pbr';
    if (!pbr && shading !== 'diffuse') throw Error('Unknown direct shading '+shading);
    if (!TONES.includes(toneMapping)) throw Error('Unknown tone mapping '+toneMapping);
    const tone = toneMapping !== 'none';
    return select([shading,shadow,tone,open,skin].join(),() => [vertexSource(pbr,shadow,open,skin),fragmentSource(pbr,shadow,tone,open)],
      [...UNIFORMS,...skin ? ['palette'] : [],...pbr ? ['eye','metalness','roughness'] : [],...shadow ? shadow.split('+').flatMap((filter,k) =>
        ['toLight','shadow','shadowSun','shadowMap',...filter === 'soft' ? ['softness'] : []].map(name => name+(several(shadow) ? k : ''))) : []]);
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
      if (!sameIndices(item.record?.indices,record.indices)) {
        allocate(gl.ELEMENT_ARRAY_BUFFER,item.indices,record.indices);
      }
      item.record = record;
    }
    return item;
  }
  // One influence pair per immutable skin, one mutable texture per palette ID.
  // Unit MAX_SUNS never aliases a shadow sampler.
  function syncPose({skin,palette}, uniforms) {
    let pair = skins.get(skin);
    if (!pair) {
      pair = {};
      skins.set(skin,pair);
      pair.joints = alive(gl.createBuffer());
      pair.weights = alive(gl.createBuffer());
      allocate(gl.ARRAY_BUFFER,pair.joints,skin.joints);
      allocate(gl.ARRAY_BUFFER,pair.weights,skin.weights);
    }
    pair.tick = tick;
    let item = palettes.get(palette.id);
    gl.activeTexture(gl.TEXTURE0+MAX_SUNS);
    if (!item || item.count !== palette.jointCount) {
      if (item) gl.deleteTexture(item.texture);
      palettes.delete(palette.id);
      item = {texture:alive(gl.createTexture()),count:palette.jointCount};
      palettes.set(palette.id,item);
      gl.bindTexture(gl.TEXTURE_2D,item.texture);
      gl.texStorage2D(gl.TEXTURE_2D,1,gl.RGBA32F,3,item.count);
      gl.texParameteri(gl.TEXTURE_2D,gl.TEXTURE_MIN_FILTER,gl.NEAREST);
      gl.texParameteri(gl.TEXTURE_2D,gl.TEXTURE_MAG_FILTER,gl.NEAREST);
      allocated = true;
    } else gl.bindTexture(gl.TEXTURE_2D,item.texture);
    if (item.revision !== palette.revision) {
      gl.texSubImage2D(gl.TEXTURE_2D,0,0,0,3,item.count,gl.RGBA,gl.FLOAT,palette.rows);
      item.revision = palette.revision;
    }
    item.tick = tick;
    gl.uniform1i(uniforms.palette,MAX_SUNS);
    return pair;
  }
  function syncNode(draw, uniforms, open = false) {
    const {id,matrices} = draw.node, geometry = syncGeometry(draw.geometry);
    const pair = draw.skin && syncPose(draw,uniforms);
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
    if (item.pair !== pair) {
      if (pair) {
        gl.bindBuffer(gl.ARRAY_BUFFER,pair.joints);
        gl.enableVertexAttribArray(7);
        gl.vertexAttribIPointer(7,4,gl.UNSIGNED_SHORT,0,0);
        gl.bindBuffer(gl.ARRAY_BUFFER,pair.weights);
        attribute(8,4,4,0);
      } else {
        gl.disableVertexAttribArray(7);
        gl.disableVertexAttribArray(8);
      }
      item.pair = pair;
    }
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
      if (item.open) gl.disableVertexAttribArray(6);
      Object.assign(item,{geometry,stride,source:instances,open:false});
    }
    // Other shaders ignore this attribute, so it stays until the next change.
    if (open && !item.open) {
      gl.bindBuffer(gl.ARRAY_BUFFER,geometry.vertices);
      attribute(6,1,stride,6);
      item.open = true;
    }
  }
  // Stride and offset count floats.
  function attribute(location, size, stride, offset) {
    gl.enableVertexAttribArray(location);
    gl.vertexAttribPointer(location,size,gl.FLOAT,false,4*stride,4*offset);
  }

  function dropMap(map) {
    gl.deleteFramebuffer(map.target ?? null);
    gl.deleteTexture(map.texture ?? null);
  }
  function createMap(size) {
    const limit = gl.getParameter(gl.MAX_TEXTURE_SIZE);
    if (size > limit) throw Error('WebGL 2 cannot draw a shadow map of size '+size+'. The limit is '+limit);
    const map = {size};
    maps.push(map); // Even if the rest fails, close can find it.
    map.texture = alive(gl.createTexture());
    gl.bindTexture(gl.TEXTURE_2D,map.texture);
    gl.texStorage2D(gl.TEXTURE_2D,1,gl.DEPTH_COMPONENT32F,size,size);
    allocated = true;
    for (const [name,value] of [['COMPARE_MODE','COMPARE_REF_TO_TEXTURE'],['COMPARE_FUNC','LEQUAL'],
      ['MIN_FILTER','LINEAR'],['MAG_FILTER','LINEAR'],['WRAP_S','CLAMP_TO_EDGE'],['WRAP_T','CLAMP_TO_EDGE']]) {
      gl.texParameteri(gl.TEXTURE_2D,gl['TEXTURE_'+name],gl[value]);
    }
    map.target = alive(gl.createFramebuffer());
    gl.bindFramebuffer(gl.FRAMEBUFFER,map.target);
    gl.framebufferTexture2D(gl.FRAMEBUFFER,gl.DEPTH_ATTACHMENT,gl.TEXTURE_2D,map.texture,0);
    const status = gl.checkFramebufferStatus(gl.FRAMEBUFFER);
    if (status !== gl.FRAMEBUFFER_COMPLETE) throw Error('WebGL 2 cannot draw a shadow map. Status '+status);
    return map;
  }
  // Leaves maps in the order of the shadows, and all of them up to date.
  function syncMaps({draws}, shadows) {
    const contents = shadows.map(shadow => mapContent({draws,shadow}));
    const {taken, unused} = reuseMaps(maps,shadows,contents);
    unused.forEach(dropMap);
    maps = maps.filter(map => !unused.includes(map));
    maps = shadows.map(({size},i) => taken[i] ?? createMap(size));
    shadows.forEach((shadow,i) => { if (!sameContent(maps[i].content,contents[i])) drawMap(draws,shadow,maps[i],contents[i]); });
  }
  function drawMap(draws, shadow, map, content) {
    let uniforms, skin;
    gl.bindTexture(gl.TEXTURE_2D,null);
    gl.bindFramebuffer(gl.FRAMEBUFFER,map.target);
    gl.viewport(0,0,map.size,map.size);
    gl.disable(gl.CULL_FACE);
    gl.clear(gl.DEPTH_BUFFER_BIT);
    for (const draw of draws) {
      const {node,geometry,instances,world} = draw;
      if (shadow.casters && !shadow.casters.has(node.id)) continue;
      if (skin !== !!draw.skin) {
        skin = !!draw.skin;
        uniforms = select(skin ? 'depthPAL1' : 'depth',() => [depthVertexSource(skin),depthFragmentSource],
          ['toLight','world','shadow',...skin ? ['palette'] : []]);
        setShadow(uniforms,shadow);
      }
      syncNode(draw,uniforms);
      gl.uniformMatrix4fv(uniforms.world,false,world);
      gl.drawElementsInstanced(gl.TRIANGLES,geometry.indices.length,gl.UNSIGNED_INT,0,instances);
    }
    gl.enable(gl.CULL_FACE);
    gl.bindFramebuffer(gl.FRAMEBUFFER,null);
    map.content = content;
  }
  function setShadow(uniforms, {matrix, depth, size, bias}, k = '') {
    gl.uniformMatrix4fv(uniforms['toLight'+k],false,matrix);
    gl.uniform4f(uniforms['shadow'+k],...depth,size,bias);
  }

  // Deleting null or an object of a lost context does nothing.
  function sweep(all) {
    for (const [skin,pair] of skins) if (all || pair.tick !== tick) {
      gl.deleteBuffer(pair.joints ?? null);
      gl.deleteBuffer(pair.weights ?? null);
      skins.delete(skin);
    }
    for (const [id,item] of palettes) if (all || item.tick !== tick) {
      gl.deleteTexture(item.texture);
      palettes.delete(id);
    }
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
    maps.forEach(dropMap);
    maps = [];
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

  function render(frame) {
    const {draws, ambient, toSun, sun, viewProjection, eye, background, shading, shadow, toneMapping, openness = false} = frame;
    if (toSun.length !== 3*MAX_SUNS || sun.length !== 3*MAX_SUNS) throw Error('Expected '+MAX_SUNS+' directional lights');
    tick++;
    const shadows = shadowList(shadow);
    syncMaps(frame,shadows);
    const filter = shadowFilter(shadow), pbr = shading === 'pbr';
    const isOpen = draw => !!openness && draw?.geometry.stride > 6, ready = new Set();
    let open = isOpen(draws[0]), skin = !!draws[0]?.skin;
    let uniforms = use(shading,filter,toneMapping,open,skin);
    // The browser may give a very large canvas a smaller drawing buffer.
    gl.viewport(0,0,gl.drawingBufferWidth,gl.drawingBufferHeight);
    gl.clearColor(...background,1);
    gl.clear(gl.COLOR_BUFFER_BIT|gl.DEPTH_BUFFER_BIT);
    // Each program of a frame needs these once.
    function begin() {
      ready.add(uniforms);
      gl.uniformMatrix4fv(uniforms.viewProjection,false,viewProjection);
      gl.uniform3fv(uniforms.ambient,ambient);
      gl.uniform3fv(uniforms.toSun,toSun);
      gl.uniform3fv(uniforms.sun,sun);
      if (pbr) gl.uniform3fv(uniforms.eye,eye);
      shadows.forEach((shadow,unit) => { // Each sampler reads its own texture unit.
        const k = shadows.length > 1 ? unit : '';
        gl.activeTexture(gl.TEXTURE0+unit);
        gl.bindTexture(gl.TEXTURE_2D,maps[unit].texture);
        gl.uniform1i(uniforms['shadowMap'+k],unit);
        setShadow(uniforms,shadow,k);
        gl.uniform1i(uniforms['shadowSun'+k],shadow.sun);
        if (shadow.softness) gl.uniform1f(uniforms['softness'+k],shadow.softness);
      });
    }
    begin();
    for (const draw of draws) {
      const {node,geometry,instances,world,worldNormal,albedo,metalness,roughness} = draw;
      if (isOpen(draw) !== open || !!draw.skin !== skin) {
        open = isOpen(draw);
        skin = !!draw.skin;
        uniforms = use(shading,filter,toneMapping,open,skin);
        if (!ready.has(uniforms)) begin();
      }
      syncNode(draw,uniforms,open);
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
    if (palettes.size) {
      gl.activeTexture(gl.TEXTURE0+MAX_SUNS);
      gl.bindTexture(gl.TEXTURE_2D,null);
      gl.activeTexture(gl.TEXTURE0);
    }
    for (let unit = shadows.length-1; unit >= 0; unit--) { // Unit 0 stays active.
      gl.activeTexture(gl.TEXTURE0+unit);
      gl.bindTexture(gl.TEXTURE_2D,null);
    }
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
