export const rings = 384, sides = 32, stride = 24;
const vertexShader = `#version 300 es
layout(location=0) in vec3 position;
layout(location=1) in vec3 normal;
uniform vec2 angles, scale;
out vec3 n;
out vec2 band;
out float depth;
mat2 rot(float a) { return mat2(cos(a),sin(a),-sin(a),cos(a)); }
vec3 turn(vec3 v) {
  v.xy = rot(angles.x) * v.xy;
  v.yz = rot(angles.y) * v.yz;
  return v;
}
void main() {
  vec3 p = turn(position);
  n = turn(normal);
  depth = p.z;
  float t = float(gl_VertexID % 32) * 6.2831853 / 32.;
  band = vec2(cos(t),sin(t));
  gl_Position = vec4(p.xy * scale, -p.z * .25, 1.);
}`;
const fragmentShader = `#version 300 es
precision highp float;
in vec3 n;
in vec2 band;
in float depth;
out vec4 color;
void main() {
  vec3 N = normalize(n);
  vec3 L = normalize(vec3(-.55,.85,.68));
  vec3 H = normalize(L + vec3(0,0,1));
  float lambert = max(0.,dot(N,L));
  float gloss = max(0.,dot(N,H));
  float rim = pow(1.-abs(N.z),3.);
  float stripe = smoothstep(.855,.875,band.x) - smoothstep(.945,.965,band.x);
  vec3 base = mix(vec3(.025,.22,.29),vec3(.025,.85,.67),.5+.5*band.y);
  base = mix(base, vec3(1.,.65,.22), stripe);
  vec3 lit = base * (.45 + .78*lambert) * (.9+.22*depth);
  lit += vec3(.75,.96,1.) * (.38*pow(gloss,12.)+.53*pow(gloss,100.)+.42*rim);
  color = vec4(lit,1.);
}`;

function indices() {
  const data = new Uint16Array(rings * sides * 6);
  let at = 0;
  for (let i = 0; i < rings; i++) {
    for (let j = 0; j < sides; j++) {
      const a = i * sides, b = ((i + 1) % rings) * sides, k = (j + 1) % sides;
      data.set([a+j, b+j, b+k, a+j, b+k, a+k], at);
      at += 6;
    }
  }
  return data;
}

export function renderer(gl) {
  const canvas = gl.canvas;
  const program = gl.createProgram();
  for (const [type, source] of [[gl.VERTEX_SHADER, vertexShader], [gl.FRAGMENT_SHADER, fragmentShader]]) {
    const shader = gl.createShader(type);
    gl.shaderSource(shader, source);
    gl.compileShader(shader);
    if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS)) throw Error(gl.getShaderInfoLog(shader));
    gl.attachShader(program, shader);
    gl.deleteShader(shader);
  }
  gl.linkProgram(program);
  if (!gl.getProgramParameter(program, gl.LINK_STATUS)) throw Error(gl.getProgramInfoLog(program));
  gl.useProgram(program);
  gl.enable(gl.DEPTH_TEST);
  const angles = gl.getUniformLocation(program, 'angles'), scale = gl.getUniformLocation(program, 'scale');
  const elements = indices();
  gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, gl.createBuffer());
  gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, elements, gl.STATIC_DRAW);
  gl.bindBuffer(gl.ARRAY_BUFFER, gl.createBuffer());
  gl.bufferData(gl.ARRAY_BUFFER, rings * sides * stride, gl.DYNAMIC_DRAW);
  for (let i = 0; i < 2; i++) {
    gl.enableVertexAttribArray(i);
    gl.vertexAttribPointer(i, 3, gl.FLOAT, false, stride, i * 12);
  }
  return (yaw, tilt, vertices) => {
    if (vertices) gl.bufferSubData(gl.ARRAY_BUFFER, 0, vertices);
    const dpr = Math.min(devicePixelRatio, 2);
    const w = Math.round(canvas.clientWidth * dpr), h = Math.round(canvas.clientHeight * dpr);
    if (canvas.width !== w || canvas.height !== h) { canvas.width = w; canvas.height = h; }
    gl.viewport(0, 0, w, h);
    gl.clear(gl.COLOR_BUFFER_BIT | gl.DEPTH_BUFFER_BIT);
    const s = Math.min(w,h) / 1.82;
    gl.uniform2f(scale, s/w, s/h);
    gl.uniform2f(angles, yaw, tilt);
    gl.drawElements(gl.TRIANGLES, elements.length, gl.UNSIGNED_SHORT, 0);
    if (vertices && gl.getError() !== gl.NO_ERROR) throw Error('WebGL upload or draw failed');
  };
}
