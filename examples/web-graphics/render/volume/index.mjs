// Single scattering through a shallow layer of air. The roof sweep and mist
// maps are static, but each sample is in world space, even during a camera cut.
import {DataUtils, HalfFloatType} from 'three/webgpu';
import {Fn, Loop, float, mix, screenCoordinate, smoothstep, texture, uniform, uv, vec2, vec3, vec4} from 'three/tsl';
import {blockerField, BLOCKER_GRID} from '../shafts/index.mjs';
import {bounds, densityLUT, volumePolicy} from './policy.mjs';

// Float32 filtering is optional on both backends. Half precision is enough
// for a soft penumbra measured in metres, and for the normalized density.
function filtered(map) {
  map.image.data = Uint16Array.from(map.image.data, DataUtils.toHalfFloat);
  map.type = HalfFloatType;
  map.needsUpdate = true;
  return texture(map);
}

export function valleyLight(api, geometry, sun) {
  // roofField samples grid points, while the density LUT samples texel centres.
  const {step, x0, z0} = BLOCKER_GRID;
  const roofs = filtered(blockerField(geometry, sun, {
    ...BLOCKER_GRID, x0: x0 + step / 2, z0: z0 + step / 2,
  }));
  const mist = texture(densityLUT(api));
  const {falloff, extinction, riverGain} = volumePolicy(api);
  const light = vec3(...sun.toArray());
  const {minX, minZ, maxX, maxZ} = bounds;
  const steps = 20;
  return (color, camera, viewZ) => Fn(() => {
    // This runs on a fullscreen quad. Use the flight camera's matrices,
    // including the current temporal jitter, rather than the quad camera.
    const world = uniform(camera.matrixWorld);
    const ndc = uv().mul(2).sub(1).mul(vec2(1, -1));
    const eye = uniform(camera.projectionMatrixInverse).mul(vec4(ndc, 1, 1)).xyz;
    const ray = world.mul(vec4(eye, 0)).xyz;
    const stride = viewZ.negate().mul(ray.length()).min(1050).div(steps);
    const direction = ray.normalize();
    const offset = screenCoordinate.xy.dot(vec2(0.06711056, 0.00583715)).fract().mul(52.982).fract();
    const clear = float(1).toVar(), lit = float(0).toVar();
    // Integrate front to back so sunlight beyond a shaded bank of fog
    // contributes only through the remaining transmittance.
    Loop(steps, ({i}) => {
      const p = world[3].xyz.add(direction.mul(stride.mul(float(i).add(offset))));
      const st = p.xz.sub(vec2(minX, minZ)).div(vec2(maxX - minX, maxZ - minZ));
      const edge = st.min(st.oneMinus());
      const inside = smoothstep(0, 0.045, edge.x.min(edge.y));
      const h = p.y.max(0);
      const river = mist.sample(st).level(0).r.mul(riverGain).mul(h.div(-14).exp());
      const air = h.div(-falloff).exp().add(river).mul(inside);
      const sunlight = smoothstep(-3, 3, p.y.sub(roofs.sample(st).level(0).r));
      const transmission = air.mul(stride).mul(-extinction).exp();
      lit.addAssign(clear.mul(transmission.oneMinus()).mul(sunlight));
      clear.mulAssign(transmission);
    });
    const forward = direction.dot(light).clamp().pow(6);
    const sunlit = vec3(1, 0.69, 0.37).mul(forward.mul(1.65).add(0.88));
    return mix(vec3(0.19, 0.25, 0.35), color, clear).add(sunlit.mul(lit));
  })();
}
