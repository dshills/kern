// A camera record uses a right-handed world with +Y up, looking down -Z
// in view space. The two browser APIs disagree on the near clip plane.
import {background, collectDraws, collectLights, cross, multiply} from './scene.mjs';
import {directionalShadows} from './shadow.mjs';
import {paletteDraws, checkPaletteViews} from './palette-preflight.mjs';
import {TONES} from './tone.mjs';

function unit(v) {
  const length = Math.hypot(...v);
  return v.map(x => x / length);
}

export function project({eye, target, fov, near, far}, aspect, backend) {
  if (backend !== 'webgpu' && backend !== 'webgl2') throw Error('Unknown direct renderer');
  if (!(aspect > 0 && Number.isFinite(aspect))) throw Error('Invalid camera aspect');
  const z = unit(eye.map((v,i) => v - target[i]));
  const x = unit([z[2], 0, -z[0]]);
  const y = cross(z, x);
  const offset = axis => -(axis[0]*eye[0] + axis[1]*eye[1] + axis[2]*eye[2]);
  const view = [
    x[0], y[0], z[0], 0,
    x[1], y[1], z[1], 0,
    x[2], y[2], z[2], 0,
    offset(x), offset(y), offset(z), 1,
  ];
  const scale = 1 / Math.tan(fov / 2);
  const gl = backend === 'webgl2';
  const projection = [
    scale/aspect, 0, 0, 0,
    0, scale, 0, 0,
    0, 0, (far + (gl ? near : 0))/(near-far), -1,
    0, 0, (gl ? 2 : 1)*near*far/(near-far), 0,
  ];
  const matrix = new Float32Array(multiply(projection, view));
  if (!matrix.every(Number.isFinite)) throw Error('Camera projection exceeds f32 range');
  return matrix;
}

// Diffuse shading is the default. Pass {shading:'pbr'} to light materials by
// their metalness and roughness too, and {shadow:true} to let one directional
// light cast shadows, as in shadow.md. Pass a list for multiple lights.
// {toneMapping:'neutral'} rolls off bright
// light instead of clipping it. {openness:true} dims ambient light by the first
// texture coordinate of each vertex, where 0 is dark and 1 is open. Reject
// resources that require a separate texture or environment pass.
export function directFrame({objects, camera, environment}, width, height, backend, {shading = 'diffuse', shadow, toneMapping = 'none', openness = false, profile} = {}) {
  if (shading !== 'diffuse' && shading !== 'pbr') throw Error('Unknown direct shading '+shading);
  if (!TONES.includes(toneMapping)) throw Error('Unknown tone mapping '+toneMapping);
  if (typeof openness !== 'boolean') throw Error('The openness option is true or false');
  if (!camera) throw Error('Commit the scene before drawing');
  if (environment) throw Error('Direct lighting does not support HDR environments');
  if (!(width > 0 && height > 0)) throw Error('Invalid viewport');
  if (profile !== undefined && profile !== 'PAL1') throw Error('Unknown direct frame profile');
  const posed = profile === 'PAL1' ? paletteDraws(objects) : undefined;
  const frame = collectDraws(objects, posed && new Map(posed.map(draw=>[draw.node.id,draw])));
  for (const {node} of frame.draws) {
    if (objects.get(node.material).normalMap) throw Error('Direct lighting does not support normal maps');
  }
  if (posed?.length && shadow) throw Error('PAL1 shadow preparation unavailable');
  const lights = collectLights(objects), cast = shadow && directionalShadows(objects, frame.draws, shadow);
  const viewProjection = project(camera, width/height, backend);
  if (posed) checkPaletteViews(posed,viewProjection,cast);
  return {...frame, ...lights, background, shading, toneMapping, eye:camera.eye,
    viewProjection, ...cast && {shadow:cast}, ...openness && {openness}};
}
