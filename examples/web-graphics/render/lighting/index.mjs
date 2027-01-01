// Reusable cascaded directional shadows (extending Three.js CSMShadowNode)
// and depth-aware contact occlusion / AO driven by main.kern.
import * as T from 'three/webgpu';
import {
  Fn,
  cos,
  depthToViewZ,
  float,
  interleavedGradientNoise,
  isBackgroundDepth,
  reference,
  screenCoordinate,
  screenUV,
  sin,
  smoothstep,
  textureSize,
  vec2,
} from 'three/tsl';
import {CSMShadowNode} from 'three/addons/csm/CSMShadowNode.js';
import {CSMFrustum} from 'three/addons/csm/CSMFrustum.js';
import {ao} from 'three/addons/tsl/display/GTAONode.js';

export const signatures = {
  lighting_cascade_count: ['u32', 'u32'],
  lighting_shadow_max_far: ['f64', 'f64', 'u32'],
  lighting_cascade_lambda: ['f64', 'u32'],
  lighting_cascade_map_size: ['u32', 'u32', 'u32', 'u32'],
  lighting_cascade_break: ['f64', 'u32', 'u32', 'f64', 'f64', 'f64'],
  lighting_light_margin: ['f64', 'u32', 'u32', 'f64'],
  lighting_cascade_depth_far: ['f64', 'f64', 'f64'],
  lighting_cascade_normal_bias: ['f64', 'f64', 'u32'],
  lighting_cascade_bias: ['f64', 'f64', 'f64', 'u32'],
  lighting_cascade_radius: ['f64', 'u32', 'u32'],
  lighting_snap_texel: ['f64', 'f64', 'f64'],
  lighting_ao_param: ['f64', 'u32'],
};

const REQUIRED_LIGHTING = [
  'lighting_cascade_count',
  'lighting_shadow_max_far',
  'lighting_cascade_lambda',
  'lighting_cascade_map_size',
  'lighting_cascade_break',
  'lighting_light_margin',
  'lighting_cascade_depth_far',
  'lighting_cascade_normal_bias',
  'lighting_cascade_bias',
  'lighting_cascade_radius',
  'lighting_snap_texel',
];

const _cameraToLightMatrix = new T.Matrix4();
const _lightSpaceFrustum = new CSMFrustum();
const _center = new T.Vector3();
const _bbox = new T.Box3();
const _lightDirection = new T.Vector3();
const _lightPosition = new T.Vector3();
const _targetPosition = new T.Vector3();
const _lightOrientationMatrix = new T.Matrix4();
const _lightOrientationMatrixInverse = new T.Matrix4();
const _upY = new T.Vector3(0, 1, 0);
const _upZ = new T.Vector3(0, 0, 1);

function requireExports(api, names) {
  const exports = api?.exports ?? api;
  for (const name of names) {
    if (typeof exports?.[name] !== 'function') {
      throw Error(`Lighting export missing: ${name}`);
    }
  }
  return exports;
}

function detectWebGL(renderer) {
  if (!renderer) return false;
  if (renderer.backend?.isWebGLBackend === true) return true;
  if (renderer.backend?.isWebGPUBackend === true) return false;
  return renderer.coordinateSystem === T.WebGLCoordinateSystem;
}

function findSunLight(view) {
  const direct = view?.get?.(7);
  if (direct?.isDirectionalLight) return direct;
  let found = null;
  view?.scene?.traverse?.((node) => {
    if (!found && node.isDirectionalLight) found = node;
  });
  if (!found) throw Error('Lighting requires a DirectionalLight in the scene');
  return found;
}

function projectionSignature(camera) {
  return `${camera.fov}|${camera.aspect}|${camera.near}|${camera.far}|${camera.zoom}`;
}

/**
 * CSMShadowNode specialization that:
 * - Binds strictly to the primary scene camera (never an oblique reflector virtual camera).
 * - Syncs every cascade shadow camera's layers.mask from the sun's shadow camera so tree
 *   shadow layers configured later by cullForest are always respected.
 * - Shares each frame's rendered cascade shadow maps across nested passes (e.g. river
 *   reflection) instead of re-rendering all cascades for different camera culling layers.
 * - Tightens each cascade's near/far depth range, mapSize, normalBias, bias and texel
 *   snapping using the wasm32 Kern lighting module.
 */
export class CascadedShadowNode extends CSMShadowNode {
  constructor(light, {camera, api, isWebGL = false, maxFar, cascades, lambda}) {
    const webglFlag = isWebGL ? 1 : 0;
    const count = cascades ?? api.lighting_cascade_count(webglFlag);
    const farLimit = maxFar ?? api.lighting_shadow_max_far(camera?.far ?? 6800, webglFlag);
    const splitLambda = lambda ?? api.lighting_cascade_lambda(webglFlag);

    super(light, {
      cascades: count,
      maxFar: farLimit,
      mode: 'custom',
      lightMargin: api.lighting_light_margin(0, count, 100),
      customSplitsCallback: (amount, near, far, target) => {
        for (let i = 0; i < amount; i++) {
          target.push(api.lighting_cascade_break(i, amount, near, far, splitLambda));
        }
      },
    });

    this.primaryCamera = camera;
    this.api = api;
    this.isWebGL = isWebGL;
    this.lambda = splitLambda;
    this.fade = true;
    this._lastFrameId = -1;
    this._lastProjSig = '';
    this._configuredShadows = false;
  }

  _init({camera, renderer}) {
    const mainCamera = this.primaryCamera || camera;
    mainCamera.updateProjectionMatrix();
    super._init({camera: mainCamera, renderer});
    this._configureCascades();
    this._lastProjSig = projectionSignature(mainCamera);
  }

  _configureCascades() {
    if (this._configuredShadows) return;
    this._configuredShadows = true;
    const webglFlag = this.isWebGL ? 1 : 0;
    const sunLayersMask = this.light.shadow.camera.layers.mask;

    for (let i = 0; i < this.lights.length; i++) {
      const lShadow = this.lights[i].shadow;
      const size = this.api.lighting_cascade_map_size(i, this.cascades, webglFlag);
      lShadow.mapSize.set(size, size);
      lShadow.radius = this.api.lighting_cascade_radius(i, webglFlag);
      lShadow.autoUpdate = true;
      lShadow.needsUpdate = true;
      lShadow.camera.near = 1;
      lShadow.camera.layers.mask = sunLayersMask;

      // Cascade maps follow the primary camera and render the sun's own shadow
      // layers (layer 0 + treeLayers.source). Share them across nested passes
      // (such as the river reflector's virtualCamera) within the same frame.
      const shadowNode = this._shadowNodes[i];
      if (shadowNode) {
        shadowNode.needsRefresh = function needsRefreshOncePerFrame(frame) {
          const last = this._lastUpdate;
          return !(last.frameId === frame.frameId && last.sceneId === frame.scene.id);
        };
      }
    }
  }

  updateBefore(frame) {
    if (this.mainFrustum === null) return;
    if (frame?.frameId !== undefined && frame.frameId === this._lastFrameId) return;
    if (frame?.frameId !== undefined) this._lastFrameId = frame.frameId;

    const light = this.light;
    const parent = light.parent;
    const camera = this.primaryCamera || this.camera;
    this.camera = camera;

    const sig = projectionSignature(camera);
    if (sig !== this._lastProjSig) {
      this._lastProjSig = sig;
      this.maxFar = this.api.lighting_shadow_max_far(camera.far, this.isWebGL ? 1 : 0);
      this.updateFrustums();
    }

    camera.updateMatrixWorld();
    light.updateMatrixWorld();
    light.target.updateMatrixWorld();

    const frustums = this.frustums;
    const sunLayersMask = light.shadow.camera.layers.mask;

    for (let i = 0; i < this.lights.length; i++) {
      const lwLight = this.lights[i];
      if (lwLight.parent === null && parent !== null) {
        parent.add(lwLight.target);
        parent.add(lwLight);
      }
      lwLight.shadow.camera.layers.mask = sunLayersMask;
    }

    _lightPosition.setFromMatrixPosition(light.matrixWorld);
    _targetPosition.setFromMatrixPosition(light.target.matrixWorld);
    _lightDirection.subVectors(_targetPosition, _lightPosition);
    if (_lightDirection.lengthSq() < 1e-10) _lightDirection.set(0, -1, 0);
    else _lightDirection.normalize();

    const up = Math.abs(_lightDirection.y) > 0.99 ? _upZ : _upY;
    _lightOrientationMatrix.lookAt(_lightPosition, _targetPosition, up);
    _lightOrientationMatrixInverse.copy(_lightOrientationMatrix).invert();

    _cameraToLightMatrix.multiplyMatrices(_lightOrientationMatrixInverse, camera.matrixWorld);

    for (let i = 0; i < frustums.length; i++) {
      const lwLight = this.lights[i];
      const lShadow = lwLight.shadow;
      const shadowCam = lShadow.camera;

      const spanX = shadowCam.right - shadowCam.left;
      const spanY = shadowCam.top - shadowCam.bottom;
      const texelWidth = spanX / lShadow.mapSize.width;
      const texelHeight = spanY / lShadow.mapSize.height;
      const texelSize = Math.max(texelWidth, texelHeight);

      frustums[i].toSpace(_cameraToLightMatrix, _lightSpaceFrustum);
      const nearVerts = _lightSpaceFrustum.vertices.near;
      const farVerts = _lightSpaceFrustum.vertices.far;

      _bbox.makeEmpty();
      for (let j = 0; j < 4; j++) {
        _bbox.expandByPoint(nearVerts[j]);
        _bbox.expandByPoint(farVerts[j]);
      }

      const margin = this.api.lighting_light_margin(i, this.cascades, Math.max(spanX, spanY));
      const depthSpan = _bbox.max.z - _bbox.min.z;
      const depthFar = this.api.lighting_cascade_depth_far(margin, depthSpan);

      shadowCam.near = 1;
      shadowCam.far = depthFar;
      shadowCam.updateProjectionMatrix();

      lShadow.normalBias = this.api.lighting_cascade_normal_bias(texelSize, i);
      lShadow.bias = this.api.lighting_cascade_bias(texelSize, depthFar - shadowCam.near, i);

      _bbox.getCenter(_center);
      _center.z = _bbox.max.z + margin;
      _center.x = this.api.lighting_snap_texel(_center.x, texelWidth);
      _center.y = this.api.lighting_snap_texel(_center.y, texelHeight);
      _center.applyMatrix4(_lightOrientationMatrix);

      lwLight.position.copy(_center);
      lwLight.target.position.copy(_center).add(_lightDirection);

      lwLight.updateMatrixWorld();
      lwLight.target.updateMatrixWorld();
    }
  }

  dispose() {
    for (const shadowNode of this._shadowNodes) {
      shadowNode.dispose?.();
    }
    this._shadowNodes.length = 0;
    super.dispose();
  }
}

/**
 * Upgrade the scene's directional sunlight to cascaded shadow maps.
 * Call after Des Moines's lighting() and before cullForest().
 *
 * @param view createSceneView result ({scene, camera, get})
 * @param renderer Three.js WebGPURenderer (WebGPU or WebGL 2 backend)
 * @param api WebAssembly.Instance.exports of lighting/main.kern
 */
export function applyLighting(view, renderer, api) {
  const exports = requireExports(api, REQUIRED_LIGHTING);
  const sun = findSunLight(view);
  const camera = view?.camera;
  if (!camera) throw Error('Lighting requires view.camera');

  const isWebGL = detectWebGL(renderer);
  const csm = new CascadedShadowNode(sun, {camera, api: exports, isWebGL});

  sun.castShadow = true;
  sun.shadow.autoUpdate = true;
  sun.shadow.needsUpdate = true;
  sun.shadow.shadowNode = csm;

  if (renderer?.shadowMap) {
    renderer.shadowMap.enabled = true;
    renderer.shadowMap.type = T.PCFShadowMap;
  }

  return {
    csm,
    light: sun,
    cascades: csm.cascades,
    maxFar: csm.maxFar,
    backend: isWebGL ? 'webgl2' : 'webgpu',
    updateFrustums() {
      csm.updateFrustums();
    },
    dispose() {
      if (sun.shadow.shadowNode === csm) sun.shadow.shadowNode = null;
      csm.dispose();
    },
  };
}

/**
 * Depth-aware ambient and micro-contact occlusion returning a TSL scalar
 * in [floor, 1] (and 1 on background/sky pixels) to replace the raw GTAO
 * occlusion expression in film.mjs.
 *
 * Combines:
 * 1. Tuned GTAO (tighter radius & silhouette thickness) with an inline 5-tap
 *    depth-aware bilateral smooth (zero extra render targets).
 * 2. Full-resolution paired-sample micro-contact creases that cancel flat
 *    sloped surfaces and isolate ground/curb/plinth contact without halos.
 *
 * @param depth PassTextureNode for scene depth (scenePass.getTextureNode('depth'))
 * @param camera Three.js camera
 * @param api WebAssembly.Instance.exports of lighting/main.kern
 */
export function contactOcclusion(depth, camera, api) {
  const exports = requireExports(api, ['lighting_ao_param']);
  if (!depth) throw Error('contactOcclusion requires a scene depth node');
  if (!camera) throw Error('contactOcclusion requires a camera');

  const param = (k) => exports.lighting_ao_param(k);
  const aoRadius = param(0);
  const aoThickness = param(1);
  const aoSamples = Math.max(4, Math.round(param(2)));
  const aoPower = param(3);
  const aoResScale = param(4);
  const blurEdgeRatio = param(5);
  const contactPx = param(6);
  const contactMinDelta = param(7);
  const contactMaxDelta = param(8);
  const contactStrength = param(9);
  const fadeNear = param(10);
  const fadeFar = param(11);
  const floor = param(12);

  const gtao = ao(depth, null, camera);
  gtao.radius.value = aoRadius;
  gtao.thickness.value = aoThickness;
  gtao.samples.value = aoSamples;
  gtao.scale.value = aoPower;
  gtao.resolutionScale = aoResScale;

  const aoTex = gtao.getTextureNode();
  const near = reference('near', 'float', camera);
  const far = reference('far', 'float', camera);
  const viewZAt = (at) => depthToViewZ(depth.sample(at).r, near, far, camera);

  const occlusion = Fn(() => {
    const centerDepth = depth.sample(screenUV).r.toConst();
    const centerZ = depthToViewZ(centerDepth, near, far, camera).toConst();
    const dist = centerZ.negate().max(0.01).toConst();

    // 5-tap depth-aware bilateral smooth on the GTAO buffer (no extra RT).
    const aoStep = vec2(1.25).div(vec2(textureSize(aoTex, 0)).max(vec2(1))).toConst();
    const edgeSigma = dist.mul(blurEdgeRatio).max(0.35).toConst();
    let aoSum = aoTex.sample(screenUV).r;
    let aoWeight = float(1);

    for (const [ox, oy] of [
      [-1, -1],
      [1, -1],
      [-1, 1],
      [1, 1],
    ]) {
      const suv = screenUV.add(aoStep.mul(vec2(ox, oy))).clamp(vec2(0.001), vec2(0.999));
      const sz = viewZAt(suv);
      const w = sz.sub(centerZ).abs().div(edgeSigma).negate().exp().mul(0.65);
      aoSum = aoSum.add(aoTex.sample(suv).r.mul(w));
      aoWeight = aoWeight.add(w);
    }
    const broad = aoSum.div(aoWeight).clamp(0, 1);

    // Paired-sample micro-contact creases in full-res depth.
    // Opposite taps cancel flat angled planes; concave seams darken cleanly.
    const depthStep = vec2(contactPx).div(vec2(textureSize(depth, 0)).max(vec2(1))).toConst();
    const angle = interleavedGradientNoise(screenCoordinate.xy).mul(Math.PI).toConst();
    const c = cos(angle).toConst();
    const s = sin(angle).toConst();
    const dirA = vec2(c, s).mul(depthStep).toConst();
    const dirB = vec2(s.negate(), c).mul(depthStep).toConst();

    const pairCrease = (dir) => {
      const uvP = screenUV.add(dir).clamp(vec2(0.001), vec2(0.999));
      const uvN = screenUV.sub(dir).clamp(vec2(0.001), vec2(0.999));
      const dP = viewZAt(uvP).sub(centerZ);
      const dN = viewZAt(uvN).sub(centerZ);
      const concavity = dP.add(dN).mul(0.5);
      const span = dP.abs().max(dN.abs());
      const valid = smoothstep(contactMaxDelta * 0.45, contactMaxDelta, span).oneMinus();
      return smoothstep(contactMinDelta, contactMaxDelta * 0.55, concavity).mul(valid);
    };

    const crease = pairCrease(dirA).add(pairCrease(dirB)).mul(0.5).clamp(0, 1);
    const fade = smoothstep(fadeNear, fadeFar, dist).oneMinus();
    const fine = float(1).sub(crease.mul(fade).mul(contactStrength));

    const combined = broad.mul(fine).mul(1 - floor).add(floor);
    return isBackgroundDepth(centerDepth).select(float(1), combined.clamp(floor, 1));
  })();

  occlusion.gtao = gtao;
  return occlusion;
}
