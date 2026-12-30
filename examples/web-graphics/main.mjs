import * as T from 'three/webgpu';
import {WebGLRenderer} from 'three';
import {OrbitControls} from 'three/addons/controls/OrbitControls.js';
import {openLibrary} from '../wasm64/host.mjs';
import {attachKnot, knotSignatures} from './knot.mjs';
import {selectRenderer} from './renderer.mjs';

const $ = id => document.getElementById(id);
const bytes = Uint8Array.from(atob(KNOT_BYTES), c => c.charCodeAt(0));
const modes = new URLSearchParams(location.search);
const mode = modes.get('renderer') || 'auto';

async function main() {
  const geometry = new T.BufferGeometry();
  const knot = attachKnot(T, openLibrary(bytes, knotSignatures, KNOT_TARGET, {mesh_bytes:'usize',knot_mesh:'i32'}), geometry);
  let q = 3;
  function update() {
    const result = knot.update(q, Number($('radius').value) / 100);
    $('value').value = result.radius.toFixed(2);
    $('info').textContent = result.vertices.toLocaleString('en-US') + ' vertices  ·  '
      + result.triangles.toLocaleString('en-US') + ' triangles';
    $('stats').textContent = knot.stats.meshCalls + ' mesh builds  /  '
      + knot.stats.copiedBytes / 1024 + ' KiB copied';
  }
  update();

  const {renderer, backend, reason} = TESTING && mode === 'legacy'
    ? {renderer: new WebGLRenderer({alpha:true, antialias:true}), backend:'legacy'}
    : await selectRenderer(mode, forceWebGL => new T.WebGPURenderer({forceWebGL, alpha:true, antialias:true}));
  const canvas = renderer.domElement;
  $('stage').append(canvas);
  canvas.setAttribute('aria-label', 'Interactive three-dimensional knot');
  $('status').title = reason || '';
  const scene = new T.Scene();
  const camera = new T.PerspectiveCamera(39, 1, .1, 60);
  camera.position.set(0, 0, 5.4);
  const controls = new OrbitControls(camera, canvas);
  controls.minDistance = 3.2;
  controls.maxDistance = 10;
  controls.enablePan = false;
  const material = new T.MeshStandardMaterial({metalness:.34, roughness:.28});
  function finish() {
    material.color.setHex([0x1abca0, 0xe0804d, 0xf6f1ea][$('finish').selectedIndex]);
  }
  $('finish').onchange = finish;
  finish();
  const mesh = new T.Mesh(geometry, material);
  mesh.rotation.set(.32, .04, -.52);
  scene.add(mesh, new T.HemisphereLight(0xfff8ea, 0x3c4666, 1.45));
  for (const [color, intensity, x, y, z] of [
    [0xfff1dc, 3.8, -3, 5, 4], [0xb7e4ff, 4, 3, 1, -3], [0xffc481, 2, -4, -3, -2],
  ]) {
    const light = new T.DirectionalLight(color, intensity);
    light.position.set(x,y,z);
    scene.add(light);
  }

  function resize() {
    const w = canvas.clientWidth, h = canvas.clientHeight;
    if (!w || !h) return;
    renderer.setPixelRatio(Math.min(2, devicePixelRatio));
    renderer.setSize(w, h, false);
    camera.aspect = w / h;
    camera.zoom = Math.min(1, camera.aspect);
    camera.updateProjectionMatrix();
  }
  const observer = new ResizeObserver(() => { resize(); if (TESTING) draw(); });
  observer.observe($('stage'));
  resize();
  const ray = new T.Raycaster();
  let start;
  function pick(x, y) {
    ray.setFromCamera({x, y}, camera);
    return ray.intersectObject(mesh).length !== 0;
  }
  canvas.addEventListener('pointerdown', e => { start = e.isPrimary ? e : null; });
  canvas.addEventListener('pointerup', e => {
    const b = canvas.getBoundingClientRect();
    if (start && start.pointerId === e.pointerId &&
        Math.hypot(start.clientX-e.clientX, start.clientY-e.clientY) <= 4 &&
        pick((e.clientX-b.left)/b.width*2-1, 1-(e.clientY-b.top)/b.height*2)) {
      $('finish').selectedIndex = ($('finish').selectedIndex + 1) % 3;
      finish();
    }
    start = null;
  });
  for (const button of document.querySelectorAll('[data-q]')) button.onclick = () => {
    q = Number(button.dataset.q);
    for (const b of document.querySelectorAll('[data-q]')) b.setAttribute('aria-pressed', b === button);
    update();
  };
  $('radius').oninput = update;
  let spinning = !TESTING && !matchMedia('(prefers-reduced-motion: reduce)').matches;
  function spin(enabled) {
    spinning = enabled;
    $('spin').textContent = spinning ? 'Pause' : 'Spin';
  }
  spin(spinning);
  controls.addEventListener('start', () => spin(false));
  $('spin').onclick = () => spin(!spinning);
  $('reset').onclick = () => { controls.reset(); mesh.rotation.set(.32,.04,-.52); resize(); };

  let frames = 0, last = 0, raf, disposed = false;
  function draw() {
    controls.update();
    renderer.render(scene, camera);
    frames++;
  }
  function tick(time) {
    if (spinning && last) mesh.rotation.z += Math.min(50, time-last)*.00032;
    last = time;
    draw();
    if (spinning || !TESTING) raf = requestAnimationFrame(tick);
  }
  function dispose() {
    if (disposed) return;
    disposed = true;
    cancelAnimationFrame(raf);
    observer.disconnect();
    controls.dispose();
    knot.dispose();
    geometry.dispose();
    material.dispose();
    renderer.dispose();
    canvas.remove();
  }
  addEventListener('pagehide', e => { if (!e.persisted) dispose(); });
  draw();
  $('status').textContent = '● ' + backend.toUpperCase() + '  /  ' + KNOT_TARGET;
  if (!TESTING) raf = requestAnimationFrame(tick);
  if (TESTING) window.preview = {
    backend, pick, dispose, draw,
    stats: () => ({...knot.stats, frames, vertex:geometry.attributes.position.data.version,
      index:geometry.index.version, count:geometry.index.count, disposed}),
    orbit() {
      for (let i = 1; i <= 120; i++) {
        const a = i * Math.PI / 60;
        camera.position.set(5.4*Math.sin(a),0,5.4*Math.cos(a));
        draw();
      }
    },
  };
}

main().catch(e => {
  $('error').textContent = e.message;
  $('status').textContent = 'Unavailable';
  console.error(e);
});
