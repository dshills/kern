// Optional stage preset for compact scenes with a stable lighting rig.
// Keep model data and scene IDs out of the renderer.
import {Box3, Sphere, RenderPipeline, ACESFilmicToneMapping, PCFShadowMap} from 'three/webgpu';
import {pass, vec4} from 'three/tsl';
import {automaticResponse} from './optics/automatic.mjs';
import {displayPolicy} from './display.mjs';

function createPipeline(renderer, scene, camera) {
  let sun;
  scene.traverseVisible(object => {
    if (object.isDirectionalLight && object.intensity > (sun?.intensity ?? 0)) sun = object;
  });
  if (!sun) return {render: () => renderer.render(scene, camera), dispose() {}};

  // SCN1 directional lights aim at the origin. Fit around that target,
  // allowing space behind the unit-distance light for occluders.
  const sphere = new Box3().setFromObject(scene).getBoundingSphere(new Sphere());
  const radius = Math.max(0.1, (sphere.center.length() + sphere.radius) * 1.05);
  const shadow = sun.shadow;
  Object.assign(shadow.camera, {
    left: -radius, right: radius, bottom: -radius, top: radius,
    near: sun.position.length() - radius, far: sun.position.length() + radius,
  });
  shadow.camera.updateProjectionMatrix();
  shadow.mapSize.set(2048, 2048);
  shadow.normalBias = radius / 1024;
  shadow.bias = -0.0001;
  renderer.shadowMap.enabled = true;
  renderer.shadowMap.type = PCFShadowMap;
  sun.castShadow = true;
  scene.traverse(object => {
    if (object.isMesh) object.castShadow = object.receiveShadow = true;
  });

  renderer.toneMapping = ACESFilmicToneMapping;
  const source = pass(scene, camera);
  const color = source.getTextureNode('output');
  const pipeline = new RenderPipeline(renderer);
  pipeline.outputNode = vec4(automaticResponse(color.rgb, camera, sun.position), color.a);
  return {
    render: () => pipeline.render(),
    dispose() {
      pipeline.dispose();
      source.dispose();
      shadow.dispose();
      shadow.map = null;
    },
  };
}

export function photographic(params) {
  return {display: displayPolicy(params), createPipeline};
}
