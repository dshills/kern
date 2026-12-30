// Browser-only benchmark. Bundle separately from both example applications.
import * as THREE from 'three/webgpu';
import {openLibrary} from '../../wasm64/host.mjs';
import {attachKnot, knotSignatures, rings, sides} from '../knot.mjs';
import {selectRenderer} from '../renderer.mjs';
import {renderer as rawRenderer} from '../../../tools/kern-wasm/webgl/raw-renderer.mjs';

const size = 24 * rings * sides;
const nextFrame = () => new Promise(requestAnimationFrame);
const now = () => performance.now();

function summarize(data) {
  data.sort((a,b) => a-b);
  const percentile = p => +data[Math.ceil(data.length*p)-1].toFixed(3);
  return {p50:percentile(.5), p95:percentile(.95)};
}

// Intercept actual GPU API uploads only during the separate transfer replay.
// Ignore uniforms and internal targets. The count is vertex + index bytes.
function observe(backend, gl) {
  const counts = {vertexBytes:0, indexBytes:0, vertexUploads:0, indexUploads:0};
  function record(index, bytes) {
    if (index) {
      counts.indexBytes += bytes;
      counts.indexUploads++;
    } else {
      counts.vertexBytes += bytes;
      counts.vertexUploads++;
    }
  }
  if (backend === 'webgpu') {
    const proto = GPUQueue.prototype;
    const original = proto.writeBuffer;
    proto.writeBuffer = function(buffer, offset, data, start = 0, length) {
      if (buffer.usage & (GPUBufferUsage.VERTEX | GPUBufferUsage.INDEX)) {
        const stride = data.BYTES_PER_ELEMENT ?? 1;
        record(buffer.usage & GPUBufferUsage.INDEX,
          length === undefined ? data.byteLength - start*stride : length*stride);
      }
      return original.apply(this, arguments);
    };
  } else {
    for (const name of ['bufferData','bufferSubData']) {
      const original = gl[name];
      gl[name] = function(target, ...args) {
        if (target === gl.ARRAY_BUFFER || target === gl.ELEMENT_ARRAY_BUFFER) {
          const data = args[name === 'bufferData' ? 0 : 1];
          if (typeof data !== 'number') {
            const stride = data.BYTES_PER_ELEMENT ?? 1;
            record(target === gl.ELEMENT_ARRAY_BUFFER,
              args[3] ? args[3]*stride : data.byteLength - (args[2] ?? 0)*stride);
          }
        }
        return original.apply(this, arguments);
      };
    }
  }
  return counts;
}

function raw(canvas, library) {
  const gl = canvas.getContext('webgl2', {antialias:true});
  if (!gl) throw Error('WebGL 2 unavailable');
  const resources = {buffers:0,programs:0};
  for (const [name, key] of [['createBuffer','buffers'],['createProgram','programs']]) {
    const original = gl[name];
    gl[name] = function() {
      const result = original.apply(this, arguments);
      if (result) resources[key]++;
      return result;
    };
  }
  const draw = rawRenderer(gl);
  if (library.call('mesh_bytes') !== size) throw Error('Unexpected raw mesh size');
  const ptr = library.reserve(size);
  let vertices, calls = 0, draws = 0;
  return {
    backend:'webgl2', context:gl,
    resources:() => ({...resources}),
    counts:() => ({calls, copies:0, draws}),
    edit(q, radius) {
      if (![3,5,7].includes(q) || !(radius >= .04 && radius <= .24)) throw Error('Bad edit');
      if (library.call('knot_mesh', ptr, size, q, radius) !== rings*sides) throw Error('Raw mesh failed');
      const bytes = library.view(ptr, size, 4);
      vertices = new Float32Array(bytes.buffer, bytes.byteOffset, size/4);
      calls++;
    },
    submit(yaw, tilt) {
      draw(yaw, tilt, vertices);
      vertices = null;
      draws++;
    },
  };
}

async function three(canvas, library, mode, times) {
  const {renderer,backend} = await selectRenderer(mode, forceWebGL =>
    new THREE.WebGPURenderer({canvas,forceWebGL,alpha:true,antialias:true}));
  renderer.setSize(innerWidth, innerHeight, false);
  renderer.info.autoReset = false;
  const scene = new THREE.Scene();
  const geometry = new THREE.BufferGeometry();
  const knot = attachKnot(THREE, library, geometry);
  const material = new THREE.MeshStandardMaterial({color:0x1abca0,metalness:.34,roughness:.28});
  const mesh = new THREE.Mesh(geometry, material);
  const key = new THREE.DirectionalLight(0xfff1dc, 3.8);
  key.position.set(-3,5,4);
  scene.add(mesh, key, new THREE.HemisphereLight(0xfff8ea,0x3c4666,1.45));
  // Match raw's clip-space scale, near/far and z-then-x turn.
  const unit = 1.82 / Math.min(innerWidth, innerHeight);
  const w = unit*innerWidth, h = unit*innerHeight;
  const camera = new THREE.OrthographicCamera(-w,w,h,-h,1,9);
  const view = new THREE.Euler();
  return {
    backend, context:renderer.getContext(),
    resources:() => ({...renderer.info.memory}),
    counts:() => ({calls:knot.stats.meshCalls, copies:knot.stats.copiedBytes,
      draws:renderer.info.render.drawCalls}),
    edit:knot.update,
    timeCopies() {
      const data = geometry.attributes.position.data.array;
      data.set = function(source) {
        const start = now();
        Float32Array.prototype.set.call(this, source);
        times.copy = now() - start;
      };
    },
    submit(yaw, tilt) {
      camera.quaternion.setFromEuler(view.set(tilt,0,yaw)).invert();
      camera.position.set(0,0,5).applyQuaternion(camera.quaternion);
      renderer.render(scene, camera);
    },
    dispose() {
      knot.dispose();
      geometry.dispose();
      material.dispose();
      renderer.dispose();
    },
  };
}

// Fixed inputs and one submission per animation callback. Shader costs differ
// deliberately. Raw uses the original demo shader, Three uses a standard material.
window.benchmarkKnot = async function({bytes, mode, workload, warmup, frames}) {
  const canvas = document.body.appendChild(document.createElement('canvas'));
  canvas.style.cssText = 'position:fixed;inset:0;width:100vw;height:100vh';
  const module = Uint8Array.from(atob(bytes), c => c.charCodeAt(0));
  const library = openLibrary(module, knotSignatures, 'wasm32', {mesh_bytes:'usize',knot_mesh:'i32'});
  const times = {generation:0, copy:0};
  const timedLibrary = {...library, call(name,...args) {
    const start = now();
    const value = library.call(name,...args);
    times.generation = now() - start;
    return value;
  }};
  const app = mode === 'raw' ? raw(canvas, timedLibrary) : await three(canvas, timedLibrary, mode, times);
  const {backend, context} = app;
  let gpu;
  if (backend === 'webgl2') {
    const ext = context.getExtension('WEBGL_debug_renderer_info');
    gpu = context.getParameter(ext ? ext.UNMASKED_RENDERER_WEBGL : context.RENDERER);
  } else {
    const info = context.getConfiguration()?.device.adapterInfo;
    if (info) gpu = [info.vendor,info.architecture,info.device,info.description].filter(Boolean).join(' ');
  }
  app.edit(3,.14);
  app.submit(-.52,.38);
  app.timeCopies?.();
  const edits = workload === 'edits';
  const samples = [];
  function step(i, interval, timed) {
    const angle = Math.PI*2*(i%120)/120;
    const yaw = edits ? -.52 : angle-.52;
    const tilt = edits ? .38 : .38 + .42*Math.sin(angle);
    const q = [3,5,7][Math.floor(i/30)%3], radius = (4 + i%21)/100;
    times.generation = times.copy = 0;
    const start = now();
    if (edits) app.edit(q, radius);
    const submit = edits ? now() : start;
    app.submit(yaw, tilt);
    const end = now();
    if (timed) samples.push({interval, generation:times.generation, copy:times.copy,
      validationAndBounds:Math.max(0,submit-start-times.generation-times.copy),
      submission:end-submit, total:end-start});
  }
  let last = await nextFrame();
  for (let i = 0; i < warmup; i++) {
    last = await nextFrame();
    step(i, 0, false);
  }
  const before = app.counts(), initial = app.resources();
  for (let i = 0; i < frames; i++) {
    const time = await nextFrame();
    step(i+warmup, time-last, true);
    last = time;
  }
  const after = app.counts(), resources = app.resources();
  if (JSON.stringify(initial) !== JSON.stringify(resources)) throw Error('Resource counts changed');

  // Replay the same edits without the timing budget, on an already warm mesh.
  // Reset the shape first to guarantee the same cache hit/miss at frame zero.
  if (edits) step(warmup-1, 0, false);
  const uploads = observe(backend, context);
  for (let i = 0; i < frames; i++) {
    if (i%10 === 0) await nextFrame();
    step(i+warmup, 0, false);
  }
  const result = {mode,backend,workload,warmup,frames,gpu,
    width:canvas.width,height:canvas.height,dpr:devicePixelRatio,
    isolated:crossOriginIsolated,meshCalls:after.calls-before.calls,
    copiedBytes:after.copies-before.copies,drawsPerFrame:(after.draws-before.draws)/frames,
    replay:uploads,resources,
    ms:Object.fromEntries(Object.keys(samples[0]).map(k => [k,summarize(samples.map(s => s[k]))]))};
  app.dispose?.();
  return result;
};
