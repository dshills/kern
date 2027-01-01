// The neutral shoulder of README.md as shader text. Both versions must match.
// It follows the Khronos PBR Neutral curve without its toe, so a color with no
// channel above .8 stays as it is. Above, the brightest channel approaches 1
// with a continuous slope. The others keep their ratio to it, and very bright
// colors fade to white. The first line keeps infinity out of the division.
export const TONES = ['none','neutral'];

export const glslTone = `
vec3 tone(vec3 c) {
  c = min(c,1e6);
  float peak = max(c.x,max(c.y,c.z));
  if (peak <= .8) return c;
  float top = 1.-.04/(peak-.6);
  return mix(vec3(top),c*(top/peak),1./(1.+.15*(peak-top)));
}
`;
export const wgslTone = `
fn tone(light: vec3f) -> vec3f {
  let c = min(light,vec3f(1e6));
  let peak = max(c.x,max(c.y,c.z));
  if (peak <= .8) { return c; }
  let top = 1-.04/(peak-.6);
  return mix(vec3f(top),c*(top/peak),1/(1+.15*(peak-top)));
}
`;
