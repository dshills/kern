// A CPU picture of {shading:'pbr'} for the direct material tests. It is
// written from the model and not from the shaders: textbook GGX and Smith
// terms in f64, and a ray caster. Only the fitted tables are shared, and
// direct-material.test.mjs checks those against the exact integral.
import {MIN_ROUGHNESS, ggxTotal, ggxEdge} from '../../examples/web-graphics/direct/scene.mjs';

export const dot = (a,b) => a[0]*b[0]+a[1]*b[1]+a[2]*b[2];
export const unit = v => v.map(x => x/Math.hypot(...v));
const sub = (a,b) => a.map((x,i) => x-b[i]);
const cross = (a,b) => [a[1]*b[2]-a[2]*b[1],a[2]*b[0]-a[0]*b[2],a[0]*b[1]-a[1]*b[0]];
export const encode = x => { const c = Math.min(1,x); return 255*(c < .0031308 ? 12.92*c : 1.055*c**(1/2.4)-.055); };

// The distribution times the visibility term, G2/(4 nl nv), and no Fresnel.
export function ggx(nl, nv, nh, roughness) {
  const a2 = roughness**4, tan2 = c => 1/(c*c)-1;
  const D = a2/(Math.PI*(nh*nh*(a2-1)+1)**2);
  const lambda = c => (Math.sqrt(1+a2*tan2(c))-1)/2;
  return D/((1+lambda(nl)+lambda(nv))*4*nl*nv);
}
const schlick = (f0, vh) => f0+(1-f0)*(1-vh)**5;

export function fitted(c, roughness) {
  const s = c/(c+1.2*roughness**2+.002);
  const cubic = table => table.reduce((sum,x,i) => sum+x*roughness**Math.floor(i/4)*s**(i%4),0);
  const total = Math.min(1,cubic(ggxTotal));
  return [total,Math.min(total,Math.max(0,(1-c)**5*cubic(ggxEdge)))];
}
export function reflectance(f0, c, roughness) {
  const [total,edge] = fitted(c,roughness);
  return (f0*total+(1-f0)*edge)*(1-f0+f0/total);
}

// Reflected over arriving radiance per steradian, times nl, for one channel.
export function brdf({albedo, metalness, roughness}, n, v, l) {
  const r = Math.max(roughness,MIN_ROUGHNESS), f0 = .04+(albedo-.04)*metalness;
  const nl = dot(n,l), nv = Math.max(1e-4,dot(n,v));
  if (nl <= 0) return 0;
  const h = unit([0,1,2].map(i => l[i]+v[i]));
  const diffuse = albedo*(1-metalness)*(1-reflectance(.04,nl,r))*(1-reflectance(.04,nv,r))/Math.PI;
  return nl*(diffuse+ggx(nl,nv,dot(n,h),r)*schlick(f0,dot(v,h))*(1-f0+f0/fitted(nv,r)[0]));
}
export function ambient({albedo, metalness, roughness}, nv) {
  const r = Math.max(roughness,MIN_ROUGHNESS), c = Math.max(1e-4,nv);
  return reflectance(.04+(albedo-.04)*metalness,c,r)+albedo*(1-metalness)*(1-reflectance(.04,c,r));
}

// Khronos PBR Neutral without its toe, written like the published code.
export function neutral(color) {
  const start = .8, desaturation = .15, peak = Math.max(...color);
  if (peak < start) return color;
  const d = 1-start, newPeak = 1-d*d/(peak+d-start), g = 1-1/(desaturation*(peak-newPeak)+1);
  return color.map(x => x*newPeak/peak*(1-g)+newPeak*g);
}

function shade(draw, n, v, frame, channel, openness) {
  const material = {...draw,albedo:draw.albedo[channel]};
  let light = openness*frame.ambient[channel]*(frame.shading === 'pbr' ? ambient(material,dot(n,v)) : material.albedo);
  for (let i = 0; i < 4; i++) {
    const l = frame.toSun.slice(3*i,3*i+3), sun = frame.sun[3*i+channel];
    if (!sun) continue;
    light += sun*(frame.shading === 'pbr' ? Math.PI*brdf(material,n,v,l) : material.albedo*Math.max(0,dot(n,l)));
  }
  return light;
}

// The same picture with the neutral shoulder. The background stays.
export function tonePicture({colors, light, ids}) {
  const out = colors.slice();
  ids.forEach((id,at) => { if (id >= 0) out.set(neutral([...light.subarray(3*at,3*at+3)]).map(encode),3*at); });
  return {colors:out,light,ids};
}

// Node and instance matrices here are rotations, translations and uniform
// scales, so normals turn with the same axes.
const multiply = (a,b) => [0,4,8,12].flatMap(c => [0,1,2,3].map(r => [0,1,2,3].reduce((s,k) => s+a[4*k+r]*b[c+k],0)));
const apply = (m, v, w) => [0,1,2].map(r => m[r]*v[0]+m[4+r]*v[1]+m[8+r]*v[2]+m[12+r]*w);

// Colors at pixel centers, the linear light behind them before any clipping,
// and the triangle there or -1.
export function picture(frame, {eye, target, fov}, width, height) {
  const back = unit(sub(eye,target)), right = unit(cross([0,1,0],back)), up = cross(back,right), t = Math.tan(fov/2);
  const triangles = frame.draws.flatMap(draw => {
    const all = draw.matrices ?? [1,0,0,0, 0,1,0,0, 0,0,1,0, 0,0,0,1], out = [];
    for (let at = 0; at < all.length; at += 16) {
      const m = multiply(draw.world,all.slice(at,at+16));
      for (let i = 0; i < draw.indices.length; i += 3) {
        const corners = draw.indices.slice(i,i+3).map(k => draw.vertices.slice(k*draw.stride,k*draw.stride+6));
        const [a,b,c] = corners.map(p => apply(m,p,1)), ab = sub(b,a), ac = sub(c,a), face = cross(ab,ac), from = sub(eye,a);
        if (dot(face,from) > 0) out.push({draw,face,height:dot(from,face),u:cross(ac,from),v:cross(from,ab),
          normals:corners.map(p => apply(m,p.slice(3),0)),
          openness:draw.indices.slice(i,i+3).map(k => frame.openness && draw.stride > 6 ? draw.vertices[k*draw.stride+6] : 1)});
      }
    }
    return out;
  });
  const colors = new Float64Array(3*width*height), light = new Float64Array(3*width*height), ids = new Int32Array(width*height).fill(-1);
  for (let y = 0; y < height; y++) for (let x = 0; x < width; x++) {
    const sx = (2*(x+.5)/width-1)*t*width/height, sy = (1-2*(y+.5)/height)*t, at = y*width+x;
    const ray = [0,1,2].map(i => sx*right[i]+sy*up[i]-back[i]);
    let nearest = Infinity, hit;
    triangles.forEach((triangle,id) => {
      const d = -dot(ray,triangle.face), u = dot(ray,triangle.u)/d, v = dot(ray,triangle.v)/d;
      if (!(d > 0) || u < 0 || v < 0 || u+v > 1 || triangle.height/d >= nearest) return;
      nearest = triangle.height/d;
      ids[at] = id;
      hit = {triangle,u,v};
    });
    if (!hit) { colors.set(frame.background.map(c => 255*c),3*at); continue; }
    const {triangle:{normals:[a,b,c],draw,openness:[p,q,r]},u,v} = hit;
    const n = unit([0,1,2].map(i => (1-u-v)*a[i]+u*b[i]+v*c[i])), view = unit(ray.map(x => -x));
    const openness = Math.min(1,Math.max(0,(1-u-v)*p+u*q+v*r));
    const linear = [0,1,2].map(i => shade(draw,n,view,frame,i,openness));
    light.set(linear,3*at);
    colors.set(linear.map(encode),3*at);
  }
  return {colors,light,ids};
}
