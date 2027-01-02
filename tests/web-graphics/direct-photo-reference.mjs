// A CPU reference for frame.photo, written from the model and not from the
// shaders or the filter. It sums each lobe over a fine grid in f64.
import {ambient, brdf, dot, encode, fitted, unit} from './direct-material-reference.mjs';

// Bilinear radiance toward a direction, as PROTOCOL.md maps the texels of op 17.
export function lookup({width, height, pixels}, [x,y,z]) {
  const u = (Math.atan2(z,x)/(2*Math.PI)+.5)*width-.5, v = (.5-Math.asin(Math.max(-1,Math.min(1,y)))/Math.PI)*height-.5;
  const i = Math.floor(u), j = Math.floor(v), s = u-i, t = v-j, out = [0,0,0];
  for (const [di,dj,w] of [[0,0,(1-s)*(1-t)],[1,0,s*(1-t)],[0,1,(1-s)*t],[1,1,s*t]]) {
    const at = Math.min(height-1,Math.max(0,j+dj))*width+(i+di+width)%width;
    for (let k = 0; k < 3; k++) out[k] += w*pixels[3*at+k];
  }
  return out;
}

const grids = new WeakMap();
function grid(environment, rows = 192) {
  let cells = grids.get(environment);
  if (!cells) {
    cells = [];
    for (let j = 0; j < rows; j++) for (let i = 0; i < 2*rows; i++) {
      const b = Math.PI*(.5-(j+.5)/rows), a = Math.PI*((i+.5)/rows-1);
      const d = [Math.cos(b)*Math.cos(a),Math.sin(b),Math.cos(b)*Math.sin(a)];
      cells.push([...d,Math.cos(b),...lookup(environment,d)]);
    }
    grids.set(environment,cells);
  }
  return cells;
}
// The mean around n, by the cosine (roughness 0) or a GGX lobe with N = V = R.
export function lobe(environment, n, roughness = 0) {
  const a2 = roughness**4, sum = [0,0,0];
  let total = 0;
  for (const [x,y,z,area,r,g,b] of grid(environment)) {
    const nl = x*n[0]+y*n[1]+z*n[2];
    if (nl <= 0) continue;
    const w = area*nl*(roughness ? a2/((1+nl)/2*(a2-1)+1)**2 : 1);
    total += w; sum[0] += w*r; sum[1] += w*g; sum[2] += w*b;
  }
  return sum.map(x => x/total);
}

export function toneScale(luminance) { // render.tone_scale
  const s = (luminance-.18)/(luminance+.18)*(luminance/(luminance+.04))/(luminance*.5+1), factor = 1+.1*s;
  const excess = Math.max(0,luminance*factor-.28);
  return factor/(1+.5*excess*excess/(excess+.08));
}
const IN = [[.59719,.35458,.04823],[.076,.90834,.01566],[.0284,.13383,.83777]];
const OUT = [[1.60475,-.53108,-.07367],[-.10208,1.10813,-.00605],[-.00327,-.07276,1.07602]];
export function display(light, gain = 1) { // Linear light to 0..255.
  const c = light.map(x => x*gain), k = toneScale(.2126*c[0]+.7152*c[1]+.0722*c[2]);
  const fit = IN.map(row => dot(row,c)*k/.6).map(x => (x*(x+.0245786)-.000090537)/(x*(.983729*x+.432951)+.238081));
  return OUT.map(row => encode(Math.max(0,dot(row,fit))));
}

// Linear light leaving a surface. Ambient and suns are as in a direct frame.
export function shade(material, n, v, {ambient:fill, toSun, sun, openness = 1}, environment) {
  const r = Math.max(.05,material.roughness), nv = Math.max(1e-4,dot(n,v)), a2 = r**4;
  const reflected = v.map((x,i) => (1-a2)*(2*dot(n,v)*n[i]-x)+a2*n[i]);
  const around = environment && lobe(environment,n);
  const mirror = environment && (r <= .05 ? lookup(environment,unit(reflected)) : lobe(environment,unit(reflected),r));
  return [0,1,2].map(k => {
    const one = {...material,albedo:material.albedo[k]}, all = ambient(one,nv);
    let light = openness*fill[k]*all;
    if (environment) {
      const f0 = .04+(one.albedo-.04)*one.metalness, [total,edge] = fitted(nv,r), once = f0*total+(1-f0)*edge;
      light += openness*(around[k]*(all-once)+mirror[k]*once);
    }
    for (let i = 0; i < 4; i++) if (sun[3*i+k]) light += sun[3*i+k]*Math.PI*brdf(one,n,v,[...toSun.slice(3*i,3*i+3)]);
    return light;
  });
}

// A dim sky with a hot blue-white lobe across the -X seam, a red one around
// the south pole and a green one overhead.
export function sky(id = 1, height = 32, scale = 1) {
  const width = 2*height, pixels = new Float32Array(3*width*height);
  const lobes = [[unit([-1,.25,.05]),.3,[30,36,48]],[[0,-1,0],.35,[9,1,.5]],[unit([.1,1,.2]),.3,[1,8,2]]];
  for (let j = 0; j < height; j++) for (let i = 0; i < width; i++) {
    const b = Math.PI*(.5-(j+.5)/height), a = 2*Math.PI*((i+.5)/width-.5);
    const d = [Math.cos(b)*Math.cos(a),Math.sin(b),Math.cos(b)*Math.sin(a)];
    const color = [.1+.1*d[1],.14+.1*d[1],.2+.15*d[1]];
    for (const [to,size,rgb] of lobes) {
      const t = Math.max(0,1-Math.acos(Math.min(1,dot(to,d)))/(2*size));
      rgb.forEach((x,k) => { color[k] += x*t*t*(3-2*t); });
    }
    pixels.set(color.map(x => scale*x),3*(j*width+i));
  }
  return {id,width,height,pixels};
}
