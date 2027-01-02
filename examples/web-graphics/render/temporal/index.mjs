// Perspective-camera TAA. Store linear HDR color and positive eye distance
// together so disocclusion checks don't need another depth texture.
import * as T from 'three/webgpu';
import {float, mix, smoothstep, texture, uniform, uv, vec2, vec4} from 'three/tsl';
import {discontinuity, historyWeight, jitter} from './policy.mjs';

function resolve(current, history, transform, pixel, weight, still) {
  const here = uv();
  const sample = texture(current.texture, here);
  const z = sample.a;
  const clip = transform.mul(vec4(here.mul(2).sub(1).mul(vec2(1, -1)).mul(z), z, 1));
  const previous = clip.xy.div(clip.w.max(0.001)).mul(vec2(0.5, -0.5)).add(0.5);
  const old = history.sample(previous);
  const edge = previous.min(previous.oneMinus());
  const valid = edge.x.min(edge.y).greaterThan(0).and(clip.w.greaterThan(0));
  const depthError = old.a.sub(clip.w).abs().div(clip.w.max(1));
  const confidence = smoothstep(0.005, 0.035, depthError).oneMinus();

  // Constrain reprojected color to the current cross-shaped neighborhood.
  // Independent motion (traffic, vegetation and water) has no velocity buffer.
  let lo = sample.rgb, hi = sample.rgb, sum = sample.rgb.mul(0);
  for (const [x, y] of [[-1, 0], [1, 0], [0, -1], [0, 1]]) {
    const neighbor = sample.sample(here.add(pixel.mul(vec2(x, y)))).rgb;
    sum = sum.add(neighbor);
    lo = lo.min(neighbor);
    hi = hi.max(neighbor);
  }
  const safe = old.rgb.clamp(lo, hi);
  const change = safe.sub(sample.rgb).length().div(sample.rgb.length().add(0.15));
  const trust = smoothstep(0.3, 1.2, change).mul(0.65).oneMinus();
  // Repeated bilinear resampling softens fast pans. Keep more current
  // detail after a few pixels of travel without overshooting local extrema.
  const speed = previous.sub(here).div(pixel).length();
  const moving = smoothstep(0.25, 4, speed);
  const blend = valid.select(weight.mul(confidence).mul(trust).mul(moving.mul(-0.48).add(1)), float(0));
  const detail = sample.rgb.sub(sum.mul(0.25)).mul(0.24).mul(moving);
  const resolved = mix(sample.rgb, safe, blend).add(detail).clamp(lo, hi);
  // At an identical pose and time, jitter alone changes edge coverage.
  // Rejecting those samples by depth would defeat subpixel accumulation.
  const result = still.select(mix(sample.rgb, old.rgb, weight), resolved);
  return vec4(weight.equal(0).select(sample.rgb, result), z);
}

export function temporalPipeline(renderer, camera, color, viewZ, api) {
  const target = () => new T.RenderTarget(1, 1, {type: T.HalfFloatType, depthBuffer: false});
  const current = target();
  let read = target(), write = target();
  const history = texture(read.texture);
  const output = texture(write.texture);
  const pixel = uniform(new T.Vector2());
  const transform = uniform(new T.Matrix4());
  const weight = uniform(0);
  const still = uniform(false, 'bool');
  const beauty = new T.RenderPipeline(renderer);
  beauty.outputColorTransform = false;
  beauty.outputNode = vec4(color, viewZ.negate());
  const accumulate = new T.RenderPipeline(renderer);
  accumulate.outputColorTransform = false;
  accumulate.outputNode = resolve(current, history, transform, pixel, weight, still);
  const display = new T.RenderPipeline(renderer);
  display.outputNode = vec4(output.rgb, 1);

  const previous = new T.Matrix4();
  const position = new T.Vector3(), rotation = new T.Quaternion();
  const size = new T.Vector2();
  let lastTime, fov;
  const stats = {age: 0, weight: 0};
  return {
    stats,
    render(time, reset = false) {
      const {x: width, y: height} = renderer.getDrawingBufferSize(size);
      const resized = current.width !== width || current.height !== height;
      if (resized) {
        for (const rt of [current, read, write]) rt.setSize(width, height);
      }
      const cut = reset || resized || lastTime === undefined || discontinuity(api,
        time - lastTime, position.distanceTo(camera.position), rotation.dot(camera.quaternion), camera.fov - fov);
      still.value = !cut && time === lastTime && fov === camera.fov &&
        position.equals(camera.position) && rotation.equals(camera.quaternion);
      stats.age = cut ? 0 : stats.age + 1;
      stats.weight = weight.value = historyWeight(api, stats.age);
      pixel.value.set(1 / width, 1 / height);
      const [x, y] = jitter(api, stats.age);
      camera.updateMatrixWorld();
      camera.updateProjectionMatrix();
      // Map unjittered pixel centres and linear depth into the last clip
      // space. Static geometry accumulates at a fixed output pixel. The
      // projection's depth convention cancels, including on WebGL 2.
      const p = camera.projectionMatrix.elements;
      transform.value.set(1 / p[0], 0, p[8] / p[0], 0,
        0, 1 / p[5], p[9] / p[5], 0, 0, 0, -1, 0, 0, 0, 0, 1)
        .premultiply(camera.matrixWorld).premultiply(previous);
      previous.multiplyMatrices(camera.projectionMatrix, camera.matrixWorldInverse);
      position.copy(camera.position);
      rotation.copy(camera.quaternion);
      fov = camera.fov;
      lastTime = time;
      const saved = renderer.getRenderTarget();
      const aspect = camera.aspect;
      const view = camera.view && {...camera.view};
      try {
        camera.setViewOffset(width, height, x, y, width, height);
        renderer.setRenderTarget(current);
        beauty.render();
        history.value = read.texture;
        output.value = write.texture;
        renderer.setRenderTarget(write);
        accumulate.render();
      } finally {
        camera.view = view;
        camera.aspect = aspect;
        camera.updateProjectionMatrix();
        renderer.setRenderTarget(saved);
      }
      display.render();
      [read, write] = [write, read];
    },
    dispose() {
      for (const item of [beauty, accumulate, display, current, read, write]) item.dispose();
    },
  };
}
