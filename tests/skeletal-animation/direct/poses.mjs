import {openScene} from '../../../examples/web-graphics/scene-session.mjs';
import {createRenderer} from '../../../examples/web-graphics/direct/renderer.mjs';
import {directFrame} from '../../../examples/web-graphics/direct/frame.mjs';
import {pick} from '../../../examples/web-graphics/direct/pick.mjs';

const width = 960, height = 540;
const deer = [30,31,32,33,34];
// Deterministic NDC probes covering the deer, clearing ground and empty sky.
const PROBES = {
  center:[0,0],
  upper:[0.2,0.2],
  crest:[0.15,0.35],
  ground:[0,-0.8],
  miss:[-0.95,0.95],
};
const copy = new OffscreenCanvas(width,height).getContext('2d',{willReadFrequently:true});
let startupMode, canvas, renderer, session, activeDevice, activeAdapter;
let first, initialMeshes, previous, actor, lastFrame, lastPixels;

// Capture the actual WebGPU adapter and device created by direct/webgpu.mjs.
let latestAdapter, latestDevicePromise;
if (window.GPUAdapter) {
  const requestDevice = GPUAdapter.prototype.requestDevice;
  GPUAdapter.prototype.requestDevice = function(...args) {
    const {vendor,architecture,device,description,isFallbackAdapter} = this.info;
    latestAdapter = {vendor,architecture,device,description,fallback:isFallbackAdapter};
    const promise = requestDevice.apply(this,args);
    latestDevicePromise = promise;
    return promise;
  };
}

function webglAdapter(target) {
  const gl = target.getContext('webgl2');
  const info = gl.getExtension('WEBGL_debug_renderer_info');
  return {
    vendor:gl.getParameter(info ? info.UNMASKED_VENDOR_WEBGL : gl.VENDOR),
    renderer:gl.getParameter(info ? info.UNMASKED_RENDERER_WEBGL : gl.RENDERER),
    fallback:false,
  };
}

async function rejects(fn, pattern) {
  try { await fn(); } catch (error) {
    if (pattern.test(error.message)) return error.message;
    throw Error('Unexpected error: '+error.message);
  }
  throw Error('Expected rejection matching '+pattern);
}

async function openRenderer(mode) {
  latestAdapter = undefined;
  latestDevicePromise = undefined;
  let attempts = 0, rejectedCanvas;
  const opened = mode === 'fallback'
    ? await createRenderer('auto',() => ++attempts === 1 ? (rejectedCanvas = {getContext:() => null}) : document.createElement('canvas'))
    : await createRenderer(mode);
  if (mode === 'fallback') {
    if (attempts !== 2 || opened.canvas === rejectedCanvas || !(opened.canvas instanceof HTMLCanvasElement)) {
      throw Error('Startup fallback did not switch to a fresh canvas');
    }
  } else {
    attempts = 1;
  }
  let adapter, device;
  if (opened.renderer.backend === 'webgpu') {
    adapter = latestAdapter;
    device = await latestDevicePromise;
  } else {
    adapter = webglAdapter(opened.canvas);
  }
  return {...opened,attempts,adapter,device};
}

async function checkNoAdapterFallback() {
  if (!window.GPU?.prototype) throw Error('WebGPU is required to verify forced fallback');
  const original = GPU.prototype.requestAdapter;
  GPU.prototype.requestAdapter = async () => null;
  try {
    const auto = await createRenderer('auto');
    const summary = {backend:auto.renderer.backend,fallback:auto.fallback?.message};
    auto.renderer.dispose();
    const forced = await rejects(() => createRenderer('webgpu'),/WebGPU is unavailable/);
    return {...summary,forcedRejection:forced};
  } finally {
    GPU.prototype.requestAdapter = original;
  }
}

export async function open(mode) {
  startupMode = mode;
  let noAdapterFallback, forcedWebgpuRejection;
  if (mode === 'fallback') noAdapterFallback = await checkNoAdapterFallback();
  if (mode === 'webgpu') {
    forcedWebgpuRejection = await rejects(
      () => createRenderer('webgpu',() => ({getContext:() => null})),
      /cannot draw/,
    );
  }
  session = openScene(Uint8Array.from(atob(WASM),c => c.charCodeAt(0)));
  const opened = await openRenderer(mode);
  canvas = opened.canvas;
  renderer = opened.renderer;
  activeDevice = opened.device;
  activeAdapter = opened.adapter;
  Object.assign(canvas,{width,height});
  document.body.append(canvas);
  return {
    mode,
    backend:renderer.backend,
    attempts:opened.attempts,
    fallback:opened.fallback?.message,
    noAdapterFallback,
    forcedWebgpuRejection,
    adapter:activeAdapter,
    environment:{
      canvas:{width,height},
      viewport:{width:window.innerWidth,height:window.innerHeight},
      dpr:window.devicePixelRatio,
      reducedMotion:matchMedia('(prefers-reduced-motion: reduce)').matches,
      userAgent:navigator.userAgent,
      webgpu:Boolean(navigator.gpu),
    },
  };
}

function buildFrame(registry) {
  return directFrame(registry,width,height,renderer.backend,{shading:'pbr',
    shadow:{casters:deer,bounds:{center:registry.camera.target,radius:2},size:1024}});
}

function pixels(frame) {
  renderer.draw(frame);
  copy.drawImage(canvas,0,0);
  return copy.getImageData(0,0,width,height).data;
}

function changed(a,b,threshold=8,mask) {
  if (!b) return 0;
  let count = 0;
  for (let i=0;i<a.length;i+=4) {
    // For ground shadows count only pixels outside the isolated deer.
    if (mask && (mask[i] !== mask[0] || mask[i+1] !== mask[1] || mask[i+2] !== mask[2])) continue;
    if (Math.abs(a[i]-b[i])+Math.abs(a[i+1]-b[i+1])+Math.abs(a[i+2]-b[i+2]) > threshold) count++;
  }
  return count;
}

function diffStats(a,b) {
  let visible = 0, any = 0, maxDiff = 0;
  for (let i=0;i<a.length;i+=4) {
    const dr = Math.abs(a[i]-b[i]), dg = Math.abs(a[i+1]-b[i+1]), db = Math.abs(a[i+2]-b[i+2]);
    const peak = Math.max(dr,dg,db);
    if (peak > maxDiff) maxDiff = peak;
    if (peak > 0) any++;
    if (dr+dg+db > 8) visible++;
  }
  return {visible,any,maxDiff};
}

function encodeRgb(rgba) {
  const rgb = new Uint8Array((rgba.length/4)*3);
  for (let i=0,j=0;i<rgba.length;i+=4,j+=3) {
    rgb[j] = rgba[i];
    rgb[j+1] = rgba[i+1];
    rgb[j+2] = rgba[i+2];
  }
  let text = '';
  const chunk = 0x8000;
  for (let i=0;i<rgb.length;i+=chunk) {
    text += String.fromCharCode(...rgb.subarray(i,i+chunk));
  }
  return btoa(text);
}

function probePicks(registry) {
  return Object.fromEntries(Object.entries(PROBES).map(([name,[x,y]]) => [
    name,
    pick(registry,width,height,x,y),
  ]));
}

function snapshotRegistry(registry) {
  const entries = [...registry.objects.entries()];
  const meshes = deer.map(id => {
    const node = registry.objects.get(id);
    const geometry = registry.objects.get(node.geometry);
    return {id,geometry,vertices:geometry.vertices.slice()};
  });
  return {
    registry,
    objects:registry.objects,
    camera:registry.camera,
    retainedBytes:registry.retainedBytes,
    entries,
    meshes,
    z:registry.objects.get(1).transform.translation[2],
  };
}

function registryUnchanged(snap, registry) {
  if (registry !== snap.registry) return false;
  if (registry.objects !== snap.objects) return false;
  if (registry.camera !== snap.camera) return false;
  if (registry.retainedBytes !== snap.retainedBytes) return false;
  if (registry.objects.size !== snap.entries.length) return false;
  for (const [id,record] of snap.entries) {
    if (registry.objects.get(id) !== record) return false;
  }
  for (const {id,geometry,vertices} of snap.meshes) {
    const node = registry.objects.get(id);
    const current = registry.objects.get(node.geometry);
    if (current !== geometry) return false;
    if (current.vertices.length !== vertices.length) return false;
    for (let i=0;i<vertices.length;i++) if (current.vertices[i] !== vertices[i]) return false;
  }
  return registry.objects.get(1).transform.translation[2] === snap.z;
}

export function pose(ticks,action,capture,withRgb) {
  const {registry} = session;
  const hit = action === 'replay' ? pick(registry,width,height,...PROBES.center)
    : action === 'miss' ? pick(registry,width,height,...PROBES.miss)
    : undefined;
  let bytes;
  for (let i=0;i<Math.max(1,ticks);i++) {
    const frame = session.step({width,height,delta:ticks ? 0.1 : 0,pick:hit,
      eye:registry.camera?.eye,target:registry.camera?.target});
    frame.commit();
    bytes = frame.bytes;
  }
  const frame = buildFrame(registry);
  // The tracking camera cancels actor translation. Remove scenery and shadows
  // so neither parallax nor a moving shadow can substitute for skin deformation.
  const plain = {...frame,shadow:undefined};
  const draws = frame.draws.filter(d => deer.includes(d.node.id));
  if (draws.length !== deer.length) throw Error('Missing wildlife mesh');
  initialMeshes ??= draws.map(d => d.geometry.vertices.slice());
  if (action === 'replay' && draws.some(({geometry},i) => {
    const start = initialMeshes[i];
    return start.length !== geometry.vertices.length || start.some((v,j) => v !== geometry.vertices[j]);
  })) throw Error('Pick did not restore the five setup meshes');
  const isolated = pixels({...plain,draws});
  const lit = pixels(plain);
  const picture = pixels(frame);
  first ??= picture;
  const picks = probePicks(registry);
  const result = {
    z:registry.objects.get(1).transform.translation[2],
    bytes,
    hit,
    picks,
    changed:changed(isolated,actor),
    shadow:changed(lit,picture),
    groundShadow:frame.draws.length > deer.length ? changed(lit,picture,8,isolated) : undefined,
    different:changed(picture,previous,0),
    fromSetup:action === 'replay' ? changed(picture,first) : undefined,
    png:capture ? canvas.toDataURL() : undefined,
    rgb:withRgb ? encodeRgb(picture) : undefined,
  };
  lastFrame = frame;
  lastPixels = {isolated,lit,picture};
  previous = picture;
  actor = isolated;
  return result;
}

export async function recover(capture,withRgb) {
  const {registry} = session;
  const before = snapshotRegistry(registry);
  const beforePicks = probePicks(registry);
  const beforePixels = lastPixels;
  const oldRenderer = renderer;
  const oldCanvas = canvas;
  const oldDevice = activeDevice;
  const backend = oldRenderer.backend;

  let lossReason;
  if (backend === 'webgl2') {
    const gl = oldCanvas.getContext('webgl2');
    const ext = gl.getExtension('WEBGL_lose_context');
    if (!ext) throw Error('WEBGL_lose_context is unavailable');
    const lost = new Promise(resolve => oldCanvas.addEventListener('webglcontextlost',resolve,{once:true}));
    ext.loseContext();
    await lost;
    lossReason = oldRenderer.failure?.message;
  } else {
    if (!oldDevice) throw Error('Missing active WebGPU device');
    const lost = oldDevice.lost;
    oldDevice.destroy();
    await lost;
    await Promise.resolve();
    lossReason = oldRenderer.failure?.message;
  }

  let drawAfterLoss;
  try {
    oldRenderer.draw(lastFrame);
  } catch (error) {
    drawAfterLoss = error.message;
  }
  const unchangedWhileLost = registryUnchanged(before,session.registry);
  const lostPicks = probePicks(session.registry);

  oldRenderer.dispose();
  oldCanvas.remove();

  // Recreate a fresh renderer and redraw from the unchanged committed registry
  // before advancing the Wasm session.
  const opened = await openRenderer(startupMode);
  canvas = opened.canvas;
  renderer = opened.renderer;
  activeDevice = opened.device;
  activeAdapter = opened.adapter;
  Object.assign(canvas,{width,height});
  document.body.append(canvas);

  const unchangedAfterRecover = registryUnchanged(before,session.registry);
  const frame = buildFrame(session.registry);
  const plain = {...frame,shadow:undefined};
  const draws = frame.draws.filter(d => deer.includes(d.node.id));
  const isolated = pixels({...plain,draws});
  const lit = pixels(plain);
  const picture = pixels(frame);
  const afterPicks = probePicks(session.registry);

  lastFrame = frame;
  lastPixels = {isolated,lit,picture};
  previous = picture;
  actor = isolated;

  return {
    backend:renderer.backend,
    previousBackend:backend,
    adapter:activeAdapter,
    fallback:opened.fallback?.message,
    attempts:opened.attempts,
    lossReason,
    drawAfterLoss,
    freshRenderer:renderer !== oldRenderer,
    freshCanvas:canvas !== oldCanvas,
    freshDevice:backend === 'webgpu' ? activeDevice !== oldDevice : undefined,
    unchangedWhileLost,
    unchangedAfterRecover,
    retainedBytes:session.registry.retainedBytes,
    z:session.registry.objects.get(1).transform.translation[2],
    beforePicks,
    lostPicks,
    afterPicks,
    shadow:changed(lit,picture),
    groundShadow:frame.draws.length > deer.length ? changed(lit,picture,8,isolated) : undefined,
    pictureDiff:diffStats(beforePixels.picture,picture),
    isolatedDiff:diffStats(beforePixels.isolated,isolated),
    litDiff:diffStats(beforePixels.lit,lit),
    png:capture ? canvas.toDataURL() : undefined,
    rgb:withRgb ? encodeRgb(picture) : undefined,
  };
}

export function dispose() {
  renderer?.dispose();
  canvas?.remove();
  session?.dispose();
}
