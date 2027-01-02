// The optional frame.photo of both direct backends, as shader text.
//
//   photo: {gain, environment: null | {id,width,height,pixels}}
//
// It needs shading:'pbr', and toneMapping must stay 'none', because photo has
// its own highlight curve. Gain is the linear exposure multiplier, such as
// render.exposure_gain. See photo-environment.mjs for the environment. Its
// object identity decides what to filter and upload, so keep the object while
// the sky is the same and pass a new one when it changes.
//
// The environment adds to the ambient light, and openness dims both. Light
// that bounces more than once inside a rough surface comes from all around,
// so it takes irradiance and not the reflection.
//
// Output is gain * light, times render.tone_scale of its luminance, then the
// ACES fit that Three.js calls ACESFilmicToneMapping at exposure 1, then one
// sRGB encoding. The background is sRGB already and has none of these.
import {FIRST_ROUGHNESS, LAYERS, ROUGHNESS_STEP, SPECULAR_LAYERS} from './photo-environment.mjs';
import {MIN_ROUGHNESS} from './scene.mjs';

// From std/render.kern. direct-photo.test.mjs compares them.
export const CURVE = {luma_red:.2126, luma_green:.7152, luma_blue:.0722, contrast:.1, pivot:.18,
  shadow_floor:.04, highlight_fade:.5, rolloff_knee:.28, rolloff_soft:.08, rolloff_slope:.5};

// '' without photo, 'photo' without an environment, or 'sky'.
export function photoMode({photo, shading, toneMapping = 'none'}) {
  if (!photo) return '';
  const {gain, environment} = photo;
  if (shading !== 'pbr') throw Error("A photo frame needs shading:'pbr'");
  if (toneMapping !== 'none') throw Error('A photo frame has its own tone mapping');
  if (!(gain > 0 && Number.isFinite(Math.fround(gain)))) throw Error('Invalid photo gain '+gain);
  return environment ? 'sky' : 'photo';
}

// Both languages accept a decimal point in every number.
const n = x => Number.isInteger(x) ? x+'.' : String(x);
const k = Object.fromEntries(Object.entries(CURVE).map(([name,x]) => [name,n(x)]));
// Columns, where the published matrices are rows.
const ACES_IN = '.59719,.076,.0284, .35458,.90834,.13383, .04823,.01566,.83777';
const ACES_OUT = '1.60475,-.10208,-.00327, -.53108,1.10813,-.07276, -.07367,-.00605,1.07602';

// The limit keeps infinity out of the division.
export const glslPhoto = `
uniform float gain;
vec3 expose(vec3 light) {
  vec3 c = clamp(light*gain,0.,1e6);
  float luma = dot(c,vec3(${k.luma_red},${k.luma_green},${k.luma_blue}));
  float s = (luma-${k.pivot})/(luma+${k.pivot})*(luma/(luma+${k.shadow_floor}))/(luma*${k.highlight_fade}+1.);
  float factor = s*${k.contrast}+1.;
  float excess = max(luma*factor-${k.rolloff_knee},0.);
  c *= factor/(excess*excess/(excess+${k.rolloff_soft})*${k.rolloff_slope}+1.);
  c = mat3(${ACES_IN})*(c/.6);
  c = (c*(c+.0245786)-.000090537)/(c*(c*.983729+.432951)+.238081);
  return clamp(mat3(${ACES_OUT})*c,0.,1.);
}
`;
export const wgslPhoto = `
fn expose(light: vec3f) -> vec3f {
  var c = clamp(light*frame.gain,vec3f(0),vec3f(1e6));
  let luma = dot(c,vec3f(${k.luma_red},${k.luma_green},${k.luma_blue}));
  let s = (luma-${k.pivot})/(luma+${k.pivot})*(luma/(luma+${k.shadow_floor}))/(luma*${k.highlight_fade}+1);
  let factor = s*${k.contrast}+1;
  let excess = max(luma*factor-${k.rolloff_knee},0);
  c *= factor/(excess*excess/(excess+${k.rolloff_soft})*${k.rolloff_slope}+1);
  c = mat3x3f(${ACES_IN})*(c/.6);
  c = (c*(c+.0245786)-.000090537)/(c*(c*.983729+.432951)+.238081);
  return clamp(mat3x3f(${ACES_OUT})*c,vec3f(0),vec3f(1));
}
`;

// The longitude of an exact pole is undefined, and a level floor needs it.
// Between the mirror and the first layer, weigh by the growth of the lobe.
export const glslSky = `
uniform highp sampler2D skyBase;
uniform highp sampler2DArray skyLayers;
vec2 around(vec3 d) {
  float a = d.x == 0. && d.z == 0. ? 0. : atan(d.z,d.x);
  return vec2(a/${2*Math.PI}+.5,.5-atan(d.y,length(d.xz))/${Math.PI});
}
vec3 skyLayer(vec2 at, float layer) {
  float rows = float(textureSize(skyLayers,0).y);
  return textureLod(skyLayers,vec3(at.x,(at.y*(rows-1.)+.5)/rows,layer),0.).rgb;
}
vec3 skyFill(vec3 n) { return skyLayer(around(n),${n(LAYERS-1)}); }
vec3 skyMirror(vec3 d, float r) {
  vec2 at = around(d);
  if (r < ${n(FIRST_ROUGHNESS)}) {
    float t = max(r-${n(MIN_ROUGHNESS)},0.)/${n(FIRST_ROUGHNESS-MIN_ROUGHNESS)};
    return mix(textureLod(skyBase,at,0.).rgb,skyLayer(at,0.),t*t);
  }
  float x = min((r-${n(FIRST_ROUGHNESS)})/${n(ROUGHNESS_STEP)},${n(SPECULAR_LAYERS-1)}), low = min(floor(x),${n(SPECULAR_LAYERS-2)});
  return mix(skyLayer(at,low),skyLayer(at,low+1.),x-low);
}
`;
export const wgslSky = `
@group(0) @binding(2) var skyBase: texture_2d<f32>;
@group(0) @binding(3) var skyLayers: texture_2d_array<f32>;
@group(0) @binding(4) var skySampler: sampler;
fn around(d: vec3f) -> vec2f {
  var a = 0.;
  if (d.x != 0 || d.z != 0) { a = atan2(d.z,d.x); }
  return vec2f(a/${2*Math.PI}+.5,.5-atan2(d.y,length(d.xz))/${Math.PI});
}
fn skyLayer(at: vec2f, layer: f32) -> vec3f {
  let rows = f32(textureDimensions(skyLayers).y);
  return textureSampleLevel(skyLayers,skySampler,vec2f(at.x,(at.y*(rows-1)+.5)/rows),u32(layer),0).rgb;
}
fn skyFill(n: vec3f) -> vec3f { return skyLayer(around(n),${LAYERS-1}); }
fn skyMirror(d: vec3f, r: f32) -> vec3f {
  let at = around(d);
  if (r < ${FIRST_ROUGHNESS}) {
    let t = max(r-${MIN_ROUGHNESS},0)/${FIRST_ROUGHNESS-MIN_ROUGHNESS};
    return mix(textureSampleLevel(skyBase,skySampler,at,0).rgb,skyLayer(at,0),t*t);
  }
  let x = min((r-${FIRST_ROUGHNESS})/${ROUGHNESS_STEP},${SPECULAR_LAYERS-1}); let low = min(floor(x),${SPECULAR_LAYERS-2});
  return mix(skyLayer(at,low),skyLayer(at,low+1),x-low);
}
`;
