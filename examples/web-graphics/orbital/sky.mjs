import * as T from 'three/webgpu';
import {dot, float, mix, positionWorldDirection, smoothstep, texture, vec2, vec3, uniform} from 'three/tsl';

function field() {
  let seed = 44021;
  const bytes = new Uint8Array(512*512*4);
  for(let i=0;i<bytes.length;i++){
    seed = (Math.imul(seed,1664525)+1013904223)>>>0;
    bytes[i]=seed>>>24;
  }
  const tex = new T.DataTexture(bytes,512,512);
  tex.wrapS = tex.wrapT = T.RepeatWrapping;
  tex.magFilter = T.LinearFilter;
  tex.minFilter = T.LinearMipmapLinearFilter;
  tex.generateMipmaps = tex.needsUpdate = true;
  return tex;
}

// The ray intersects a sphere of unit radius from 400 km above the surface.
// Texture scale is in planet radii. Compression at the limb is perspective,
// so the cloud deck stays attached to the planet through a camera cut.
export function sky(view) {
  const tex = field();
  const motion = uniform(0);
  const dir = positionWorldDirection.normalize();
  const sun = vec3(-.741,-.297,-.636).normalize();
  const alt = dir.y.negate();
  const h = 1+400/6371;
  const tangent = Math.sqrt(1-1/(h*h));
  const depth = alt.sub(tangent);
  const t = alt.mul(h).sub(alt.mul(alt).sub(tangent*tangent).max(0).sqrt().mul(h));
  const uv = dir.xz.mul(t).add(vec2(.24,motion));
  const wave = (coord,scale)=>texture(tex,coord.mul(scale/512));
  const jet = wave(uv,28).rg.add(wave(uv,78).rg.mul(.32));
  const warped = uv.add(jet.mul(.014)).add(wave(uv,210).rg.mul(.001));
  const coverage = wave(warped,39).r.mul(.45).add(wave(warped,92).g.mul(.32))
    .add(wave(warped,225).b.mul(.23));
  let cumulus = float(0);
  for (const [i,scale] of [394,817,1631,3523,6992,14100,28300,58000].entries())
    cumulus = cumulus.add(wave(warped,scale).r.sub(.5).mul(.18*Math.pow(.81,i)));
  const density = coverage.add(cumulus);
  const clouds = smoothstep(.47,.62,density);
  const shade = smoothstep(.48,.62,coverage.add(cumulus.mul(.6)));
  const land = wave(uv,13).a.mul(.68).add(wave(warped,31).b.mul(.24)).add(density.mul(.08));
  const beach = smoothstep(.633,.657,land);
  const ocean = mix(vec3(.002,.044,.135),vec3(.012,.255,.34),beach);
  const earth = mix(ocean,mix(vec3(.022,.083,.072),vec3(.28,.23,.15),smoothstep(.64,.9,land)),smoothstep(.65,.66,land));
  const shadow = smoothstep(.50,.63,coverage).mul(.52);
  const air = depth.max(0).mul(-18).exp();
  const separation = dir.sub(sun).length();
  const light = separation.mul(-3).exp();
  const white = mix(vec3(.12,.24,.44),vec3(.99,.98,.94),shade).mul(cumulus.mul(1.85).add(.89));
  const planet = mix(earth.mul(shadow.oneMinus()),white,clouds).mul(light.mul(.9).add(.60))
    .add(vec3(1,.61,.28).mul(light.pow(3))).add(vec3(.016,.081,.23).mul(air));
  const st = dir.xy.div(dir.z.abs().max(.5));
  const dust = wave(st,365).r;
  const stars = smoothstep(.925,.996,dust).pow(3).mul(wave(st,26).a);
  const night = vec3(.0012,.0027,.0075).add(vec3(.65,.81,1).mul(stars))
    .add(vec3(.006,.016,.036).mul(wave(st,6).g.pow(3)));
  const glow = depth.abs().mul(-65).exp();
  const rim = mix(vec3(.018,.27,.89),vec3(.96,.56,.22),light.pow(2));
  const base = mix(night,planet,smoothstep(-.002,.008,depth));
  const glare = light.pow(3).mul(.65).add(light.pow(14).mul(2.7)).add(smoothstep(.009,.014,separation).oneMinus().mul(5));
  view.scene.backgroundNode = base.add(rim.mul(glow)).add(vec3(.45,.84,1).mul(glow.pow(5)))
    .add(vec3(1,.57,.26).mul(glare));
  view.get(20).addEventListener('dispose',()=>tex.dispose());
  return ticks=>{motion.value=ticks/60*.0012};
}
