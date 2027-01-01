// Browser half of normal-pixels.browser.mjs. It renders the Kern scene, then a
// reference without any normal map: one quad per pixel, whose vertex normals
// come from the height formula in normal-scene/main.kern. No byte of a Kern
// texture reaches the reference, so the lighting must agree pixel by pixel.
import * as T from 'three/webgpu';
import {openScene} from '../../examples/web-graphics/scene-session.mjs';
import {createSceneView} from '../../examples/web-graphics/scene-view.mjs';
import {selectRenderer} from '../../examples/web-graphics/renderer.mjs';

const size = 128, TOLERANCE = 4, VISIBLE = 2*TOLERANCE;
const FINISH = 2, MESH = 3;
const lights = {right: [.8,0,.6], left: [-.8,0,.6], up: [0,.8,.6], down: [0,-.8,.6]};

// ---- Expected normals. Row 0 is the top of the picture. ----

const grid = (width, height, at) => ({width, height,
  data: Array.from({length: width*height}, (_, i) => at(i % width, Math.floor(i / width)))});
const quantize = v => {
  const n = Math.hypot(...v);
  return v.map(c => Math.floor(128 + 127.5*c/n) * 2/255 - 1);
};
function relief(width, height, strength, tile) {
  const h = (x, y) => (x*x*23 + y*y*5 + y*41 + x*y*17) & 255;
  const slope = (at, i, n) => {
    if (tile) return (at((i+1) % n) - at((i+n-1) % n)) / 2;
    const lo = Math.max(i-1, 0), hi = Math.min(i+1, n-1);
    return hi > lo ? (at(hi) - at(lo)) / (hi - lo) : 0;
  };
  return grid(width, height, (x, y) => quantize([
    -strength/255 * slope(i => h(i, y), x, width),
    strength/255 * slope(i => h(x, i), y, height), 1])); // rows go down, +Y up
}
// The next mip level: each texel averages the area it covers, then normalizes.
function halve(map) {
  const w = Math.max(1, map.width >> 1), h = Math.max(1, map.height >> 1);
  const cover = (s, i, n, d) => Math.max(0, Math.min(s+1, (i+1)*n/d) - Math.max(s, i*n/d));
  return grid(w, h, (x, y) => quantize([0,1,2].map(c => map.data.reduce((sum, v, i) => sum +
    v[c] * cover(i % map.width, x, map.width, w) * cover(Math.floor(i / map.width), y, map.height, h), 0))));
}
function bilinear({width, height, data}, u, v) {
  const x = u*width - .5, y = v*height - .5, i = Math.floor(x), j = Math.floor(y);
  const at = (i, j) => data[((j + height) % height)*width + (i + width) % width];
  return [0,1,2].map(c => T.MathUtils.lerp(
    T.MathUtils.lerp(at(i,j)[c], at(i+1,j)[c], x-i), T.MathUtils.lerp(at(i,j+1)[c], at(i+1,j+1)[c], x-i), y-j));
}
const maps = {
  original: relief(7, 5, 3, true),
  swapped: relief(13, 3, -1.5, false),
  restored: relief(1, 7, .75, false),
};
const FLAT = grid(1, 1, () => [0,0,1]);

// Mistakes that the comparison must be able to see.
const mirror = {
  'flipped rows': m => grid(m.width, m.height, (x, y) => m.data[(m.height-1-y)*m.width + x]),
  'flipped columns': m => grid(m.width, m.height, (x, y) => m.data[y*m.width + m.width-1-x]),
  'negated X': m => grid(m.width, m.height, (x, y) => m.data[y*m.width + x].map((c, k) => k === 0 ? -c : c)),
  'negated Y': m => grid(m.width, m.height, (x, y) => m.data[y*m.width + x].map((c, k) => k === 1 ? -c : c)),
  'no map': () => FLAT,
};

export async function kernNormals(mode, base64) {
  const bytes = Uint8Array.from(atob(base64), c => c.charCodeAt(0));
  const session = openScene(await WebAssembly.compile(bytes)), view = createSceneView();
  const {renderer, backend} = await selectRenderer(mode, forceWebGL => new T.WebGPURenderer({forceWebGL, antialias: false}));
  const target = new T.RenderTarget(size, size, {samples: 0});
  const light = new T.DirectionalLight(0xffffff, Math.PI);
  const reference = new T.Mesh(new T.BufferGeometry(), new T.MeshStandardMaterial());
  const stage = new T.Scene();
  stage.add(reference);
  const report = {backend, pixels: 0, worst: 0, weakest: {share: 1}};

  function next() {
    const tx = session.step({width: 960, height: 540});
    view.apply(tx.records);
    tx.commit();
  }
  // Kern's own camera, zoomed until the panel spans sx by sy pixels. Uneven
  // spans minify one axis alone, which selects a mip level exactly.
  function zoom([sx, sy]) {
    const {camera} = view;
    camera.zoom = sy/size * camera.position.z * Math.tan(T.MathUtils.degToRad(camera.fov)/2);
    camera.aspect = sy/sx;
    camera.updateProjectionMatrix();
  }
  // Four pictures, one per light, as rows from the top.
  async function shoot(scene) {
    const shots = [];
    scene.add(light);
    for (const from of Object.values(lights)) {
      light.position.fromArray(from);
      renderer.render(scene, view.camera);
      const raw = await renderer.readRenderTargetPixelsAsync(target, 0, 0, size, size);
      const rows = Array.from({length: size}, (_, y) => raw.slice(4*size*y, 4*size*(y+1)));
      shots.push(backend === 'webgl2' ? rows.reverse() : rows); // WebGL reads from the bottom
    }
    light.removeFromParent();
    return shots;
  }
  async function shootReference(map, [sx, sy], roughness) {
    const left = (size-sx)/2, top = (size-sy)/2;
    const position = [], normal = [], index = [];
    const inside = (start, span) => [...Array(size).keys()].filter(i => i+.5 > start && i+.5 < start+span);
    for (const y of inside(top, sy)) for (const x of inside(left, sx)) {
      const n = new T.Vector3(...bilinear(map, (x+.5-left)/sx, (y+.5-top)/sy)).normalize();
      const k = position.length/3;
      for (const [i, j] of [[0,1],[1,1],[1,0],[0,0]]) {
        position.push(2*(x+i-left)/sx - 1, 1 - 2*(y+j-top)/sy, 0);
        normal.push(n.x, n.y, n.z);
      }
      index.push(k, k+1, k+2, k, k+2, k+3);
    }
    reference.geometry.dispose();
    reference.geometry = new T.BufferGeometry();
    reference.geometry.setAttribute('position', new T.Float32BufferAttribute(position, 3));
    reference.geometry.setAttribute('normal', new T.Float32BufferAttribute(normal, 3));
    reference.geometry.setIndex(index);
    reference.material.color.setRGB(1, .5, .25);
    reference.material.roughness = roughness;
    reference.material.metalness = .5;
    return {shots: await shoot(stage), covered: position.length/12};
  }
  // The largest difference, where it is, and how many pixels differ visibly.
  function compare(a, b) {
    let worst = 0, where = '';
    const visible = new Set();
    Object.keys(lights).forEach((side, s) => {
      for (let y = 0; y < size; y++) for (let x = 0; x < 4*size; x++) {
        const d = Math.abs(a[s][y][x] - b[s][y][x]), pixel = x >> 2;
        if (d > worst) {
          worst = d;
          where = `light from ${side}, pixel ${pixel},${y}, channel ${x & 3}: ${a[s][y][x]} against ${b[s][y][x]}`;
        }
        if (d > VISIBLE) visible.add(y*size + pixel);
      }
    });
    return {worst, where, visible: visible.size};
  }
  async function check(name, map, span, roughness, mistakes = {}) {
    zoom(span);
    const actual = await shoot(view.scene);
    const {shots, covered} = await shootReference(map, span, roughness);
    const {worst, where} = compare(actual, shots);
    if (!covered || worst > TOLERANCE) throw Error(`${name}: ${where}`);
    report.pixels += covered * actual.length;
    report.worst = Math.max(report.worst, worst);
    for (const [mistake, wrong] of Object.entries(mistakes)) {
      const share = compare(actual, (await shootReference(wrong, span, roughness)).shots).visible / covered;
      if (share < .2) throw Error(`${name}: ${mistake} would change only ${share} of the pixels`);
      if (share < report.weakest.share) report.weakest = {name, mistake, share};
    }
    return actual;
  }
  async function checkMap(name, roughness) {
    const map = maps[name], {width, height} = map, full = [size, size];
    const mistakes = Object.fromEntries(Object.entries(mirror)
      .filter(([k]) => width > 1 || !['flipped columns','negated X'].includes(k)).map(([k, f]) => [k, f(map)]));
    const actual = await check(name, map, full, roughness, mistakes);
    // Halve the long axis per level; the short one stays magnified.
    for (let level = 1, above = map; above.width > 1 || above.height > 1; level++) {
      const next = halve(above);
      const span = width > height ? [width / 2**level, size] : [size, height / 2**level];
      await check(`${name}, level ${level} (${next.width}x${next.height})`, next, span, roughness, {'the level above': above});
      above = next;
    }
    return actual;
  }
  const same = (name, a, b) => {
    const {worst, where} = compare(a, b);
    if (worst) throw Error(`${name}: ${where}`);
  };
  const differ = (name, a, b) => {
    const share = compare(a, b).visible / size**2;
    if (share < .2) throw Error(`${name} changed only ${share} of the pixels`);
  };

  try {
    renderer.setSize(size, size);
    renderer.setClearColor(0x000000, 1);
    renderer.toneMapping = T.NoToneMapping;
    renderer.setRenderTarget(target);

    next();
    const original = await checkMap('original', .25);
    next();
    const swapped = await checkMap('swapped', .75);
    differ('Swapping', original, swapped);
    next(); // drops the original map, which no material uses
    zoom([size, size]);
    same('Removing the unused map', swapped, await shoot(view.scene));
    next();
    const cleared = await check('cleared', FLAT, [size, size], .75);
    differ('Clearing', swapped, cleared);
    next();
    const restored = await checkMap('restored', .75);
    differ('Restoring', cleared, restored);
    if (view.get(MESH).material !== view.get(FINISH)) throw Error('The mesh lost its Kern material');
    return report;
  } finally {
    renderer.setRenderTarget(null);
    reference.geometry.dispose();
    reference.material.dispose();
    target.dispose();
    view.dispose();
    session.dispose();
    await renderer.dispose();
  }
}
