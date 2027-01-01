// Physically based shading for ?shading=pbr. The lighting is written once, in
// the part of GLSL that wgsl() below can translate, so both APIs evaluate the
// same expressions. Everything is linear light until display().

import {cross} from './scene.mjs';

// Seen from 400 km up, the planet's edge dips this far below the local level.
const HEIGHT = 1+400/6371, DIP = Math.sqrt(1-1/HEIGHT**2);

const shared = `
// One directional light. 'sun' is irradiance over pi, as in the flat shader,
// so the pi in the GGX distribution cancels.
vec3 direct(vec3 n, vec3 v, vec3 l, vec3 sun, vec3 albedo, float metalness, float roughness) {
  // Opposing view and light vectors have no defined half-vector.
  if (dot(n,l) <= 0. || dot(n,v) <= 0.) { return vec3(0.); }
  vec3 h = normalize(l+v);
  float nl = max(dot(n,l),0.);
  float nv = max(dot(n,v),.0001);
  float nh = clamp(dot(n,h),0.,1.);
  float a = roughness*roughness;
  float a2 = a*a;
  float d = nh*nh*(a2-1.)+1.;
  // Smith masking and shadowing, correlated by height.
  float visible = .5/(nl*sqrt(nv*nv*(1.-a2)+a2)+nv*sqrt(nl*nl*(1.-a2)+a2));
  vec3 f0 = mix(vec3(.04),albedo,metalness);
  vec3 f = f0+(vec3(1.)-f0)*pow(1.-clamp(dot(v,h),0.,1.),5.);
  return sun*nl*((vec3(1.)-f)*albedo*(1.-metalness)+f*(a2/(d*d)*visible));
}

// Black space over a sunlit planet, blurred to suit the roughness.
vec3 environment(vec3 d, float roughness) {
  float below = -d.y-${DIP.toFixed(5)};
  float blur = .015+.85*roughness*roughness;
  vec3 ground = mix(vec3(.38,.52,.80),vec3(.13,.20,.34),smoothstep(0.,.5,below));
  vec3 c = mix(vec3(.005,.008,.018),ground,smoothstep(-blur,blur,below));
  // The bright limb keeps its energy as it spreads.
  return c+vec3(.30,.62,1.)*(.03/(.03+blur))*exp(-abs(below)/(.03+blur));
}

// Ambient light plus the environment, with Karis' fit to the GGX integral.
vec3 indirect(vec3 n, vec3 v, vec3 ambient, vec3 albedo, float metalness, float roughness) {
  float nv = max(dot(n,v),0.);
  float x = 1.-roughness;
  float y = min(x*x,exp2(-9.28*nv))*x+.0425-.0275*roughness;
  float scale = -1.04*y+1.04-.572*roughness;
  float bias = 1.04*y-.04+.022*roughness;
  vec3 f0 = mix(vec3(.04),albedo,metalness);
  vec3 diffuse = albedo*(1.-metalness)*(ambient+environment(n,1.));
  return diffuse+environment(reflect(-v,n),roughness)*(f0*scale+vec3(bias));
}

// Exposure, Narkowicz's ACES curve, then the sRGB transfer function.
vec3 display(vec3 light) {
  vec3 x = light*.72;
  vec3 c = clamp(x*(2.51*x+vec3(.03))/(x*(2.43*x+vec3(.59))+vec3(.14)),vec3(0.),vec3(1.));
  return mix(12.92*c,1.055*pow(c,vec3(1./2.4))-vec3(.055),step(vec3(.0031308),c));
}

// Integer hashing gives the same clouds on every GPU.
float hash(vec2 p) {
  uint h = (uint(int(p.x))*0x9E3779B1u)^(uint(int(p.y))*0x85EBCA77u);
  h = (h^(h>>15u))*0x2C1B3C6Du;
  h = (h^(h>>12u))*0x297A2D39u;
  return float((h^(h>>15u))>>8u)/16777216.;
}
float noise(vec2 p) {
  vec2 i = floor(p);
  vec2 f = p-i;
  vec2 s = f*f*(vec2(3.)-2.*f);
  return mix(mix(hash(i),hash(i+vec2(1.,0.)),s.x),mix(hash(i+vec2(0.,1.)),hash(i+vec2(1.,1.)),s.x),s.y);
}
// Octaves finer than a pixel fade out. 'width' is a pixel's size in p.
float clouds(vec2 p, float width) {
  vec2 q = p;
  float w = width;
  float weight = .5;
  float sum = 0.;
  for (int i = 0; i < 9; i++) {
    sum += weight*(noise(q)-.5)*(1.-smoothstep(.3,.9,w));
    q = vec2(.8*q.x-.6*q.y,.6*q.x+.8*q.y)*2.03+vec2(17.3);
    w *= 2.03;
    weight *= .58;
  }
  return sum;
}

// What the camera sees behind the hardware.
vec3 backdrop(vec3 ray) {
  vec3 d = normalize(ray);
  float below = -d.y-${DIP.toFixed(5)};
  // Distance to a sphere of unit radius. Ground positions are in planet radii.
  float reach = ${HEIGHT.toFixed(5)}*(-d.y-sqrt(max(d.y*d.y-${(DIP*DIP).toFixed(5)},0.)));
  vec2 p = d.xz*reach;
  vec2 size = fwidth(p);
  float width = max(size.x,size.y);
  vec2 drift = vec2(clouds(p*15.+vec2(3.7),width*15.),clouds(p*15.+vec2(41.2),width*15.));
  float density = clouds(p*34.+drift*3.,width*34.);
  float cover = smoothstep(-.02,.24,density);
  float land = smoothstep(.04,.12,clouds(p*9.+vec2(8.1),width*9.));
  vec3 surface = mix(vec3(.010,.050,.135),vec3(.115,.105,.050),land);
  surface = mix(surface,mix(vec3(.24,.32,.45),vec3(.88,.90,.92),smoothstep(.02,.42,density)),cover);
  // Air thickens toward the edge and glows a little way past it.
  surface = mix(surface,vec3(.20,.42,.86),.12+.78*exp(-max(below,0.)*13.));
  // Stars sit in square cells on the faces of a cube.
  vec3 extent = abs(d);
  float onX = step(max(extent.y,extent.z),extent.x);
  float onY = (1.-onX)*step(extent.z,extent.y);
  vec3 face = mix(mix(d,vec3(d.xz,d.y),onY),vec3(d.yz,d.x),onX);
  vec2 sky = (face.xy/abs(face.z)+vec2(3.+2.*onX+4.*onY+step(0.,face.z)*12.))*70.;
  float span = length(fwidth(d))*70.;
  vec2 cell = floor(sky);
  vec2 star = sky-cell-vec2(.3)-.4*vec2(hash(cell+vec2(311.,0.)),hash(cell+vec2(0.,547.)));
  float glint = (1.-smoothstep(0.,1.3*span,length(star)))*step(.965,hash(cell));
  vec3 space = vec3(.0015,.0025,.006)+vec3(.8,.9,1.)*(glint*(.1+.9*pow(hash(cell+vec2(97.)),4.)));
  space += vec3(.10,.34,1.)*exp(min(below,0.)*85.);
  return mix(space,surface,smoothstep(-.0015,.0015,below));
}`;

// Each function header starts a line. Locals always have an initial value.
const types = {float:'f32',uint:'u32',int:'i32',vec2:'vec2f',vec3:'vec3f'};
export const wgsl = source => source
  .replace(/^(\w+) (\w+)\((.*)\) \{/gm,(_,result,name,parameters) =>
    'fn '+name+'('+parameters.replace(/(\w+) (\w+)/g,'$2: $1')+') -> '+result+' {')
  .replace(/\b(float|uint|int|vec2|vec3) (\w+) = /g,'var $2: $1 = ')
  .replace(/\b(?:float|uint|int|vec2|vec3)\b/g,type => types[type]);

export const glslShading = shared;
export const wgslShading = wgsl(shared);

// The view direction through clip point (x, y) is rays[0]+x*rays[1]+y*rays[2].
// It lies on the planes row0-x*row3 and row1-y*row3 of Kern's matrix, so their
// cross product gives it. Neither API's depth convention matters.
export function viewRays(m, out = new Float32Array(12)) {
  const row = r => [m[r],m[r+4],m[r+8]], x = row(0), y = row(1), w = row(3);
  [cross(y,x),cross(w,y),cross(x,w)].forEach((v,i) => out.set(v,4*i));
  return out;
}
