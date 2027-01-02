import {bakeWakes, sampleWakes} from '../render/wakes/index.mjs';
import {cameraResponse} from '../render/optics/index.mjs';
import {signatures as weatherTypes, weatherMap, weatheredConcrete} from '../render/weathering/index.mjs';
import weatherBytes from '../render/weathering/kern.mod';
import {damSpans, mirrorLevel, poolLevel, pierFootprint} from './waterline.mjs';
import {openForest} from './forest.mjs';
import {configureRender} from './render-modes.mjs';
import {temporalPipeline} from '../render/temporal/index.mjs';
import {signatures} from '../render/temporal/policy.mjs';
import {renderLibrary} from '../render/runtime.mjs';
import temporalBytes from '../render/temporal/kern.mod';
import forestBytes from './forest/kern.mod';
import * as T from 'three/webgpu';
import {
  attribute,
  atan,
  fwidth,
  transformNormalToView,
  cameraPosition,
  instanceIndex,
  equirectUV,
  float,
  fog,
  normalLocal,
  normalViewGeometry,
  normalWorldGeometry,
  normalWorld,
  pass,
  vec4,
  varying,
  vertexIndex,
  mix,
  positionLocal,
  positionView,
  positionWorldDirection,
  positionWorld as world,
  referenceAttribute,
  reflector,
  reflectVector,
  screenUV,
  smoothstep,
  texture,
  uniform,
  vec2,
  vec3,
} from 'three/tsl';
import {HDRLoader} from 'three/addons/loaders/HDRLoader.js';
import {openScene} from '../scene-session.mjs';
import {createSceneView} from '../scene-view.mjs';
import {selectRenderer} from '../renderer.mjs';
import {decode} from '../scene-host.mjs';

import {ao} from 'three/addons/tsl/display/GTAONode.js';
import {bloom} from 'three/addons/tsl/display/BloomNode.js';

const query = new URLSearchParams(location.search);
const $ = (id) => document.getElementById(id);
const status = $('status');
const time = uniform(0);
const bytes = (data) => (Uint8Array.fromBase64 ? Uint8Array.fromBase64(data) : decode(data));

// Two indexed GIS layers. Signed decimetres preserve survey precision
// while keeping the offline file small enough to open without a server.
async function survey() {
  const data = new Blob([bytes(MAP_BYTES)]).stream().pipeThrough(new DecompressionStream('gzip'));
  const buf = await new Response(data).arrayBuffer();
  let offset = 0;
  function geometry(stride) {
    const [vertices, indices] = new Uint32Array(buf, offset, 2);
    offset += 8;
    const packed = new Int16Array(buf, offset, stride * vertices);
    offset += packed.byteLength;
    const floats = new T.InterleavedBuffer(
      Float32Array.from(packed, (x) => x / 10),
      stride,
    );
    const geo = new T.BufferGeometry();
    geo.setAttribute('position', new T.InterleavedBufferAttribute(floats, 3, 0));
    if (stride === 6) geo.setAttribute('facade', new T.InterleavedBufferAttribute(floats, 3, 3));
    geo.setIndex(new T.BufferAttribute(new Uint32Array(buf, offset, indices), 1));
    offset += indices * 4;
    geo.computeVertexNormals();
    return geo;
  }
  const group = new T.Group();
  group.add(new T.Mesh(geometry(3)), new T.Mesh(geometry(6)));
  if (offset !== buf.byteLength) throw Error('Unexpected GIS payload');
  return group;
}

function panorama() {
  const src = new HDRLoader().parse(bytes(SKY_BYTES).buffer);
  const sky = new T.DataTexture(src.data, src.width, src.height, T.RGBAFormat, src.type);
  sky.flipY = src.flipY;
  sky.colorSpace = src.colorSpace;
  sky.mapping = T.EquirectangularReflectionMapping;
  sky.minFilter = sky.magFilter = T.LinearFilter;
  sky.needsUpdate = true;
  return sky;
}

function grainMap() {
  const pixels = new Uint8Array(512 * 512 * 4);
  let seed = 937;
  for (let i = 0; i < pixels.length; i++) {
    seed = (Math.imul(1664525, seed) + 1013904223) >>> 0;
    pixels[i] = seed >>> 24;
  }
  const grain = new T.DataTexture(pixels, 512, 512);
  grain.wrapS = grain.wrapT = T.RepeatWrapping;
  grain.magFilter = T.LinearFilter;
  grain.minFilter = T.LinearMipmapLinearFilter;
  grain.generateMipmaps = grain.needsUpdate = true;
  return grain;
}

// Pack albedo and roughness together so all four architecture families
// cost one filtered texture lookup, even on the WebGL 2 fallback.
async function elevations() {
  const loader = new T.ImageLoader();
  const size = 1024,
    stride = size * size * 4;
  const pixels = new Uint8Array(stride * FACADES.length);
  const ctx = document.createElement('canvas').getContext('2d', {willReadFrequently: true});
  ctx.canvas.width = ctx.canvas.height = size;
  await Promise.all(
    FACADES.map(async (pair, i) => {
      const [paint, rough] = await Promise.all(pair.map((file) => loader.loadAsync(file)));
      ctx.drawImage(paint, 0, 0);
      pixels.set(ctx.getImageData(0, 0, size, size).data, i * stride);
      ctx.drawImage(rough, 0, 0);
      const alpha = ctx.getImageData(0, 0, size, size).data;
      for (let j = 0; j < stride; j += 4) pixels[i * stride + j + 3] = alpha[j];
    }),
  );
  const map = new T.DataArrayTexture(pixels, size, size, FACADES.length);
  map.wrapS = map.wrapT = T.RepeatWrapping;
  map.magFilter = T.LinearFilter;
  map.minFilter = T.LinearMipmapLinearFilter;
  map.anisotropy = 4;
  map.generateMipmaps = map.needsUpdate = true;
  return map;
}

// A mipmapped spray of leaves. Each group has a shared exposure and
// individual translucent tips. The same alpha silhouette casts shadows.
function leafTexture() {
  const canvas = document.createElement('canvas');
  canvas.width = canvas.height = 256;
  const stamp = canvas.getContext('2d');
  let seed = 712;
  const rnd = () => (seed = Math.imul(48271, seed) >>> 0) / 4294967296;
  for (let i = 0; i < 92; i++) {
    const angle = rnd() * Math.PI * 2;
    const radius = Math.sqrt(rnd()) * 97;
    const x = 128 + radius * Math.cos(angle),
      y = 128 + radius * Math.sin(angle);
    const shade = 0.32 + 0.46 * rnd() + 0.19 * (1 - radius / 100);
    for (let j = 0; j < 30; j++) {
      const a = rnd() * Math.PI * 2,
        r = Math.sqrt(rnd()) * (13 + 15 * rnd());
      const light = Math.round(255 * Math.min(1, shade * (0.47 + 0.73 * rnd())));
      stamp.fillStyle = 'rgb(' + light + ',' + light + ',' + light + ')';
      stamp.beginPath();
      stamp.ellipse(
        x + r * Math.cos(a),
        y + r * Math.sin(a),
        2 + rnd() * 4,
        1 + rnd() * 1.65,
        a,
        0,
        Math.PI * 2,
      );
      stamp.fill();
    }
  }
  const map = new T.CanvasTexture(canvas);
  map.anisotropy = 2;
  return map;
}

// Approximate the reflected streetscape in three layers. Project the
// downward ray into the aerial mosaic, use the non-801 portions of the
// skyline near the horizon and sample the HDR sky above the roof line.
function cityReflection(sky, photo, closeup, warp) {
  const ray = reflectVector.add(warp).normalize();
  const horizontal = ray.x.div(ray.xz.length().max(0.01));
  const range = world.y.sub(11).max(1).div(ray.y.negate().max(0.05)).min(430);
  const hit = world.xz.add(ray.xz.mul(range));
  const ground = texture(closeup, vec2(hit.x.add(1344).div(3072), float(608).sub(hit.y).div(1536))).rgb;
  const offset = horizontal.abs();
  const row = ray.y.mul(0.64).add(world.y.mul(0.0031)).add(0.231);
  const v = row.clamp(0.233, 0.742);
  const skyline = mix(
    texture(photo, vec2(offset.mul(-0.399).add(0.962), v)).rgb,
    texture(photo, vec2(offset.mul(0.37).add(0.04), v)).rgb,
    smoothstep(-0.13, 0.13, horizontal),
  );
  const blue = vec3(0.49, 0.68, 0.87);
  const above = texture(sky, equirectUV(ray)).rgb.min(2.55);
  const buildings = skyline
    .pow(2.2)
    .mul(vec3(0.86, 0.98, 1.07))
    .add(0.021);
  const horizon = mix(ground.mul(blue).mul(0.8).add(0.024), buildings, smoothstep(0.202, 0.297, row));
  return mix(horizon, above, smoothstep(0.49, 0.7, row).max(smoothstep(0.49, 0.69, skyline.r)));
}

// Fade fine joints before a pixel covers more than a third of a panel.
function jointMask(coordinate, width) {
  const edge = coordinate.fract().sub(0.5).abs().negate().add(0.5);
  const pixel = fwidth(coordinate).max(0.0001);
  return smoothstep(0, width, edge)
    .oneMinus()
    .mul(smoothstep(0.08, 0.39, pixel).oneMinus());
}

function grand(view, photo, sky, grain, closeup) {
  const tangent = world.x.mul(normalWorldGeometry.z).sub(world.z.mul(normalWorldGeometry.x));
  const surface = vec2(tangent, world.y);
  const uv = surface.div(vec2(1.7, 0.9775));
  const fleck = texture(grain, surface.mul(0.077)).rgb;
  const crystals = texture(grain, surface.mul(0.019)).rgb;
  const panel = texture(grain, uv.floor().add(0.5).div(512)).rg;
  const seams = jointMask(uv.x, 0.008).max(jointMask(uv.y, 0.01));
  const pores = fleck.x.mul(0.54).add(crystals.y.mul(0.29)).add(0.584);
  const granite = new T.MeshStandardNodeMaterial();
  const rock = mix(vec3(0.302, 0.196, 0.132), vec3(0.465, 0.343, 0.247), panel.g.mul(0.47).add(0.22));
  granite.colorNode = rock.mul(pores).mul(seams.mul(-0.47).add(1));
  granite.roughnessNode = crystals.r.mul(0.16).add(0.36);
  granite.normalNode = normalViewGeometry.add(fleck.sub(0.5).mul(0.099)).normalize();

  const local = varying(attribute('position', 'vec3'));
  const seed = varying(float(instanceIndex).mul(0.618034).fract());
  const paneUV = vec2(local.x.add(0.5), local.y.add(0.5));
  const gasket = smoothstep(0.45, 0.487, local.x.abs().max(local.y.abs()));
  const viewRay = world.sub(cameraPosition).normalize();
  const facing = viewRay.dot(normalWorldGeometry).abs();
  const frost = facing.oneMinus().pow(4);
  const bow = paneUV
    .mul(Math.PI * 2)
    .sin()
    .mul(0.004);
  const warp = vec3(bow.x, bow.y, bow.x.negate()).add(seed.sub(0.5).mul(0.012));
  const glint = cityReflection(sky, photo, closeup, warp);
  const pane = new T.MeshStandardNodeMaterial();
  // A shade belongs to a window and stays fixed as the camera moves.
  const drop = seed.mul(7.83).fract().pow(3).mul(0.97);
  const shade = smoothstep(0.977, 1.016, paneUV.y.add(drop));
  const louvers = jointMask(paneUV.y.mul(32), 0.18);
  const recess = paneUV.min(paneUV.oneMinus());
  const edge = smoothstep(0, 0.163, recess.x.min(recess.y)).mul(0.42).add(0.58);
  const interior = mix(
    vec3(0.012, 0.021, 0.031),
    vec3(0.111, 0.123, 0.13).mul(louvers.mul(-0.39).add(1)),
    shade,
  );
  pane.colorNode = interior.mul(edge).mul(seed.mul(0.4).add(0.66));
  pane.emissiveNode = glint
    .mul(vec3(0.8, 0.94, 1.05))
    .mul(frost.mul(0.32).add(0.144))
    .mul(gasket.mul(-0.87).add(1))
    .mul(edge);
  pane.roughnessNode = shade.mul(0.08).add(0.175);
  pane.metalness = 0.44;
  const curtain = new T.MeshStandardNodeMaterial();
  const grid = surface.div(vec2(1.71, 3.91));
  const mullion = jointMask(grid.x, 0.031).max(jointMask(grid.y, 0.014));
  const strip = smoothstep(0.19, 0.22, grid.y.fract());
  const spandrel = texture(grain, grid.floor().add(0.5).div(512)).r;
  const cap = smoothstep(170.4, 171.7, world.y);
  const belt = smoothstep(176.8, 177, world.y).mul(smoothstep(178.6, 178.9, world.y).oneMinus());
  curtain.colorNode = mix(
    vec3(0.015, 0.028, 0.042).mul(spandrel.add(0.67)),
    rock,
    belt.max(mullion.mul(cap.mul(0.39).add(0.064))),
  );
  curtain.emissiveNode = cityReflection(sky, photo, closeup, vec3(spandrel.sub(0.5).mul(0.012)))
    .mul(frost.mul(0.29).add(0.23))
    .mul(strip.mul(0.52).add(0.48))
    .mul(belt.max(mullion).oneMinus());
  curtain.metalness = 0.38;
  curtain.roughnessNode = mullion.mul(0.23).add(0.204);
  const source = view.get(12);
  view.get(38).traverse((node) => {
    if (node.material === source) node.material = pane;
  });
  view.get(30).traverse((node) => {
    if (node.material === source) node.material = curtain;
    if (node.material === view.get(10)) node.material = granite;
  });
}

// A small local atlas of fictional plates. Keep a border on each row
// so that the next registration does not bleed into a distant car.
function registrations() {
  const canvas = document.createElement('canvas');
  canvas.width = 256;
  canvas.height = 128 * 27;
  const ctx = canvas.getContext('2d');
  ctx.textAlign = 'center';
  for (let i = 0; i < 27; i++) {
    ctx.fillStyle = '#e7eef0';
    ctx.fillRect(0, 0, 256, 128);
    ctx.fillStyle = '#a5c9da';
    ctx.fillRect(0, 0, 256, 30);
    ctx.fillStyle = '#62826c';
    ctx.fillRect(0, 110, 256, 18);
    ctx.fillStyle = '#182329';
    ctx.font = 'bold 23px Arial';
    ctx.fillText('IOWA', 128, 25);
    ctx.font = 'bold 76px Arial';
    ctx.fillText(['KRN', 'DSM', 'FLY'][i % 3] + ' ' + (143 + i * 31), 128, 97, 226);
    ctx.translate(0, 128);
  }
  const atlas = new T.CanvasTexture(canvas);
  atlas.colorSpace = T.SRGBColorSpace;
  return atlas;
}

// Position before instancing stays in vehicle metres. These masks are
// anchored to the panels, even as a car turns or changes wheelbase.
function trafficMaterials(view, sky) {
  const plates = registrations();
  const p = varying(attribute('position', 'vec3'));
  const {x, y, z} = p;
  const w = z.abs();
  const band = (v, lo, hi, fade = 0.009) =>
    smoothstep(lo - fade, lo, v).mul(smoothstep(hi, hi + fade, v).oneMinus());
  const reflection = texture(sky, equirectUV(reflectVector)).rgb.min(2.5);
  const panel = varying(
    float(vertexIndex)
      .lessThan(21 * 24 + 50)
      .select(1, 0),
  );
  const paints = [
    [0.214, 0.016, 0.023],
    [0.027, 0.059, 0.105],
    [0.13, 0.15, 0.16],
    [0.035, 0.031, 0.028],
    [0.69, 0.66, 0.61],
    [0.421, 0.426, 0.44],
    [0.056, 0.08, 0.084],
    [0.32, 0.35, 0.365],
    [0.14, 0.105, 0.082],
  ];
  for (let type = 0; type < 3; type++) {
    const suv = type === 1;
    const fast = type === 2;
    const paintId = float(instanceIndex)
      .mul(5)
      .add(type * 4 + 1)
      .mod(paints.length);
    let paint = vec3(...paints[0]);
    for (let i = 1; i < paints.length; i++) paint = paintId.equal(i).select(vec3(...paints[i]), paint);

    const car = new T.MeshStandardNodeMaterial();
    const arch = vec2(x.abs().sub(1.43), y.sub(0.336)).length();
    const side = smoothstep(0.71, 0.81, w);
    car.opacityNode = smoothstep(0.344, 0.354, arch).max(side.oneMinus());
    car.alphaTest = 0.5;
    const belt = y.add(x.mul(0.032));
    const roof = suv ? 1.685 : fast ? 1.408 : 1.455;
    const windowBase = band(belt, suv ? 0.944 : 0.905, roof + 0.1);
    const rearCorner = suv ? -1.97 : fast ? -1.59 : -1.51;
    const aft = x.sub(y.sub(0.935).mul(suv ? 0.32 : 1.27));
    const fore = x.add(y.sub(0.925).mul(suv ? 1.09 : 1.5));
    const surround = band(aft, rearCorner, 2)
      .mul(band(fore, -3, 0.965))
      .mul(windowBase);
    const roofEdge = suv ? 0.562 : 0.63;
    const glassSide = surround
      .mul(band(y, 0.89, roof - 0.056))
      .mul(smoothstep(roofEdge, roofEdge + 0.042, w));
    const pillar = band(x.add(y.mul(0.115)), -0.106, 0.005).max(
      band(x, suv ? -1.178 : -1.067, suv ? -1.08 : -1.012),
    );
    const seal = band(belt, suv ? 0.969 : 0.933, roof + 0.1)
      .mul(band(aft, rearCorner + 0.065, 2))
      .mul(band(fore, -3, 0.901));
    const screen = band(w, -1, roofEdge - 0.022)
      .mul(
        band(x, 0.24, 0.997).max(
          band(x, suv ? -2.278 : fast ? -1.739 : -1.647, suv ? -2.058 : fast ? -0.876 : -0.927),
        ),
      )
      .mul(band(y, suv ? 1.03 : 0.97, roof));
    const windows = glassSide.mul(pillar.oneMinus()).mul(seal).max(screen).mul(panel);
    const chrome = glassSide.mul(band(belt, suv ? 0.94 : 0.9, suv ? 0.963 : 0.923));
    const rear = smoothstep(2.04, 2.25, x.negate());
    const front = smoothstep(2.02, 2.22, x);
    const end = front.max(rear);
    const plate = end.mul(band(w, -1, 0.159)).mul(band(y, 0.479, 0.631));
    const recess = rear.mul(band(y, 0.445, 0.649)).mul(band(w, -1, 0.25));
    const grille = front.mul(band(w, -1, 0.47)).mul(band(y, 0.298, 0.673));
    const hoodLine = band(w, 0.58, 0.592, 0.006)
      .mul(band(x, 1.09, 2.21))
      .mul(smoothstep(0.72, 0.79, y));
    const seam = band(x.add(y.mul(0.079)), -0.058, -0.048, 0.004)
      .max(band(x, 0.951, 0.958, 0.004))
      .max(band(x, -1.094, -1.086, 0.004))
      .mul(band(y, 0.3, 0.842))
      .mul(side);
    const skirt = smoothstep(0.259, suv ? 0.36 : 0.288, y).oneMinus();
    const lip = band(arch, 0.35, suv ? 0.405 : 0.369).mul(side);
    const trim = grille
      .max(recess)
      .max(skirt)
      .max(lip)
      .max(glassSide)
      .max(y.greaterThan(1.71).select(1, 0));
    // Distinct rear optics, liftgate and bumper treatment for each body.
    const tailHeight = y.sub(w.mul(fast ? 0.113 : 0.048));
    const housing = smoothstep(1.99, 2.14, x.negate());
    const lens = band(w, suv ? 0.486 : fast ? 0 : 0.342, 0.932);
    const rearLens = housing.mul(lens).mul(band(tailHeight, fast ? 0.631 : 0.624, suv ? 0.84 : 0.756));
    const signature = suv
      ? band(w, 0.68, 0.813).max(band(tailHeight, 0.755, 0.808))
      : fast
        ? band(tailHeight, 0.674, 0.696).max(band(w, 0.57, 0.81).mul(band(tailHeight, 0.64, 0.724)))
        : band(tailHeight, 0.709, 0.746)
            .max(band(w, 0.677, 0.718))
            .max(band(tailHeight, 0.636, 0.654));
    const led = rearLens.mul(signature);
    const reflector = housing.mul(band(w, 0.558, 0.752)).mul(band(y, 0.31, 0.352));
    const bumperTrim = housing
      .mul(band(y, 0.387, 0.42))
      .max(rear.mul(band(y, 0.814, 0.833)).mul(band(w, 0, 0.647)));
    const edge = rear.mul(band(w, 0.554, 0.565)).mul(band(y, 0.419, 0.86));
    const defroster = screen
      .mul(smoothstep(0.88, 0.99, y.mul(128).cos()))
      .mul(smoothstep(0.88, 1.07, x.negate()));
    const wiper = suv
      ? screen.mul(band(y.add(z.mul(0.13)), 1.155, 1.177)).mul(band(z, -0.12, 0.48))
      : float(0);
    const head = smoothstep(1.931, 2.08, x)
      .mul(band(w, 0.492, 0.946))
      .mul(band(y, 0.543, 0.672));
    const lit = head.mul(band(y, 0.621, 0.663).max(band(w, 0.546, 0.608)));
    const stamp = band(w, -1, 0.047)
      .mul(band(y, 0.695, 0.739))
      .mul(rear);
    const badge = stamp
      .max(bumperTrim.mul(0.53))
      .max(chrome)
      .max(
        band(y, 0.34, 0.362)
          .mul(side)
          .mul(band(x, -1, 1)),
      );
    const plateRow = float(instanceIndex).mod(9).mul(3).add(type);
    const registration = texture(
      plates,
      vec2(
        z.mul(rear.mul(2).sub(1)).div(0.32).add(0.5),
        float(1).sub(plateRow.add(float(0.632).sub(y).div(0.156)).div(27)),
      ),
    ).rgb;
    let color = mix(paint, vec3(0.013, 0.014, 0.016), trim);
    color = mix(color, vec3(0.01, 0.023, 0.033), windows);
    color = mix(color, vec3(0.42, 0.47, 0.49), badge);
    color = mix(color, registration.mul(0.72), plate);
    color = mix(color, vec3(0.093, 0.002, 0.003), rearLens.max(reflector));
    color = mix(color, vec3(0.13, 0.145, 0.15), head);
    car.colorNode = color.mul(hoodLine.max(edge).max(seam).mul(-0.81).add(1));
    // Reflect a dark street canyon below the sky. Narrow bands of bright
    // windows move across the side glass as the camera overtakes.
    const facing = reflectVector;
    const skyline = smoothstep(0.38, 0.62, facing.y);
    const strip = smoothstep(0.79, 0.98, facing.x.mul(32).add(facing.z.mul(47)).sin());
    const env = reflection.mul(skyline.mul(0.75).add(0.09).add(strip.mul(0.25)));
    const sheen = windows
      .mul(0.176)
      .add(trim.oneMinus().mul(0.071))
      .add(badge.mul(0.31))
      .mul(defroster.mul(-0.3).add(1))
      .mul(wiper.oneMinus());
    car.emissiveNode = env
      .mul(sheen)
      .add(vec3(1, 0.011, 0.004).mul(led.mul(0.98).add(rearLens.mul(0.068).add(reflector.mul(0.16)))))
      .add(vec3(1.27, 1.18, 1.01).mul(lit));
    car.roughnessNode = mix(float(0.325), float(0.22), windows.max(badge));
    car.metalnessNode = mix(float(0.35), float(0.5), badge.max(windows));
    view.get(85 + type).material = car;
    const parked = car.clone();
    parked.emissiveNode = env.mul(sheen).add(vec3(0.047, 0.001, 0.001).mul(rearLens));
    view.get(851 + type).material = parked;
    if (!type) for (let id = 80; id < 85; id++) view.get(id).material = car;
  }
  const wheels = new T.MeshStandardNodeMaterial();
  const r = p.xz.length();
  const angle = atan(p.z, p.x);
  const rim = band(r, 0.196, 0.217, 0.004);
  const spokes = smoothstep(
    0.46,
    0.68,
    angle.mul(float(instanceIndex).div(4).floor().mod(3).add(5)).cos(),
  ).mul(band(r, 0, 0.2));
  const alloy = spokes.max(rim).max(band(r, 0, 0.066));
  wheels.colorNode = mix(
    vec3(0.009, 0.009, 0.01).add(band(r, 0.075, 0.184).mul(0.025)),
    vec3(0.29, 0.295, 0.3),
    alloy,
  );
  wheels.metalnessNode = alloy.mul(0.66);
  wheels.roughnessNode = alloy.mul(-0.5).add(0.78);
  wheels.emissiveNode = alloy.mul(0.048);
  view.get(854).material = view.get(88).material = wheels;
  // Local contact stays with each moving chassis. The city shadow atlas
  // is baked once and cannot represent moving geometry at this scale.
  const shadow = new T.MeshBasicNodeMaterial({transparent: true, depthWrite: false});
  shadow.color.set(0x030306);
  const footprint = p.xz.abs().sub(vec2(0.28, 0.19)).max(0).length();
  shadow.opacityNode = smoothstep(0.022, 0.218, footprint).oneMinus().mul(0.91);
  view.get(855).material = view.get(703).material = shadow;
}

// Skylight occlusion under the park trees. Accumulate soft footprints in
// the ground texture's projection once, using the actual Kern transforms.
// The directional shadow map separately resolves sunlit gaps and branches.
function undergrowth(view) {
  const layer = document.createElement('canvas');
  layer.width = 2304;
  layer.height = 1152;
  const ctx = layer.getContext('2d');
  ctx.fillStyle = 'white';
  ctx.fillRect(0, 0, layer.width, layer.height);
  ctx.setTransform(4, 0, 0, 4, 384 * 4, 124 * 4);
  for (let id = 870; id < 878; id += 2) {
    const trees = view.get(id);
    if (!trees) continue;
    const m = trees.instanceMatrix.array;
    for (let j = 0; j < m.length; j += 16) {
      const x = m[j + 12],
        z = m[j + 14];
      const reach = Math.hypot(m[j], m[j + 2]) * 5.8;
      const shade = ctx.createRadialGradient(x, z, 0, x, z, reach);
      shade.addColorStop(0, 'rgba(0,0,0,0.84)');
      shade.addColorStop(0.09, 'rgba(0,0,0,0.56)');
      shade.addColorStop(0.38, 'rgba(0,0,0,0.32)');
      shade.addColorStop(1, 'rgba(0,0,0,0)');
      ctx.fillStyle = shade;
      ctx.fillRect(x - reach, z - reach, 2 * reach, 2 * reach);
    }
  }
  return new T.CanvasTexture(layer);
}

// Stamp the city batches once in survey coordinates. A reused gradient
// keeps startup independent of the pixel area of individual crowns.
function woodlandShade(view) {
  const dim = 64;
  const stamp = document.createElement('canvas');
  stamp.width = stamp.height = dim;
  const brush = stamp.getContext('2d');
  const g = brush.createRadialGradient(32, 32, 0, 32, 32, 32);
  g.addColorStop(0, 'rgba(0,0,0,0.75)');
  g.addColorStop(0.28, 'rgba(0,0,0,0.4)');
  g.addColorStop(1, 'rgba(0,0,0,0)');
  brush.fillStyle = g;
  brush.fillRect(0, 0, dim, dim);
  const layer = document.createElement('canvas');
  layer.width = 3072;
  layer.height = 2048;
  const ctx = layer.getContext('2d');
  ctx.fillStyle = 'white';
  ctx.fillRect(0, 0, layer.width, layer.height);
  ctx.setTransform(0.5, 0, 0, 0.5, 1536, 1024);
  for (let id = 1000; view.get(id); id += 2) {
    const m = view.get(id).instanceMatrix.array;
    for (let j = 0; j < m.length; j += 16) {
      const r = Math.hypot(m[j], m[j + 2]) * 5.8;
      ctx.drawImage(stamp, m[j + 12] - r, m[j + 14] - r, r * 2, r * 2);
    }
  }
  return new T.CanvasTexture(layer);
}

function city(view, ortho, infrared, grain, sky, facades, closeup, photo, grounds) {
  const [terrain, buildings] = view.get(2).children[0].children;
  const uv = vec2(world.x.div(6144).add(0.5), float(0.5).sub(world.z.div(4096)));
  const coreUV = vec2(world.x.add(1344).div(3072), float(608).sub(world.z).div(1536));
  const weight = smoothstep(0.0, 0.055, coreUV.min(coreUV.oneMinus()));
  const local = texture(closeup, coreUV).rgb;
  const aerial = mix(texture(ortho, uv).rgb, local.mul(vec3(1, 0.89, 0.94)), weight.x.mul(weight.y));
  const dirt = texture(grain, world.xz.mul(0.011)).r;
  const soil = new T.MeshStandardNodeMaterial();
  // Use the near-infrared survey band to distinguish lawns from concrete.
  const red = texture(ortho, uv).r.pow(1 / 2.2);
  const infraredValue = texture(infrared, uv).r;
  const vegetation = smoothstep(0.025, 0.19, infraredValue.sub(red));
  const grade = aerial
    .sub(0.07)
    .max(0.012)
    .pow(1.25)
    .mul(vec3(0.59, 0.63, 0.69));
  const freckles = texture(grain, world.xz.mul(0.0033)).rg;
  const lawn = grade
    .mul(vec3(0.285, 0.47, 0.112))
    .add(vec3(0.018, 0.031, 0.004))
    .mul(freckles.y.mul(0.36).add(0.81));
  // Replace photographed vehicles and baked-in shadows where the campus
  // is modeled. Map the artwork onto the surveyed hill in Capitol metres.
  const east = world.x.sub(1354).mul(0.96748).sub(world.z.add(406).mul(0.25294752));
  const south = world.x.sub(1354).mul(0.25294752).add(world.z.add(406).mul(0.96748));
  const campusUV = vec2(east.add(384).div(576), float(164).sub(south).div(288));
  const site = texture(grounds, campusUV);
  const campusEdge = smoothstep(0, 18, campusUV.min(campusUV.oneMinus()).mul(vec2(576, 288)));
  const grass = smoothstep(0.013, 0.052, site.g.sub(site.r));
  const mottling = texture(grain, world.xz.mul(0.000126)).r;
  const cut = east.add(south.mul(0.32)).mul(1.45).add(mottling.mul(0.37)).sin();
  const weather = mottling.mul(0.24).add(freckles.x.mul(0.22)).add(dirt.mul(0.35)).add(0.595);
  const canopyShade = texture(undergrowth(view), campusUV).r;
  const campus = site.rgb
    .mul(canopyShade)
    .mul(weather)
    .mul(
      mix(
        vec3(0.66, 0.68, 0.73),
        vec3(0.49, 0.56, 0.38).mul(
          cut.mul(0.105).add(freckles.y.mul(0.47)).add(mottling.mul(0.76)).add(0.385),
        ),
        grass,
      ),
    );
  soil.colorNode = mix(
    mix(grade, lawn, vegetation)
      .mul(dirt.mul(0.46).add(0.78))
      .mul(texture(woodlandShade(view), uv).r),
    campus,
    site.a.mul(campusEdge.x).mul(campusEdge.y),
  );
  terrain.material = soil;
  terrain.receiveShadow = true;

  const wall = attribute('facade', 'vec3');
  const style = wall.z.greaterThan(20).select(wall.z.sub(20), wall.z).round();
  const office = style.greaterThan(6);
  const layer = style
    .equal(8)
    .or(style.equal(7))
    .select(
      2,
      style
        .equal(9)
        .or(style.equal(12))
        .or(style.equal(5))
        .select(3, style.equal(4).or(style.equal(6)).select(1, 0)),
    );
  const bays = layer.equal(2).select(22.5, layer.equal(3).select(27, 20));
  const levels = layer.equal(2).select(12, layer.equal(3).select(8, 6));
  const uvWall = vec2(
    wall.x.div(bays),
    wall.y
      .div(levels.mul(office.select(3.87, 3.47)))
      .negate()
      .add(0.082),
  );
  const material = texture(facades, uvWall).depth(layer);
  // Trace the final 17 cm through the opening to the glass. At a
  // grazing angle the near jamb occludes part of the recessed pane.
  const eye = world.sub(cameraPosition).normalize();
  const incidenceCos = eye.dot(normalWorldGeometry).abs();
  const toGlass = vec2(
    eye.z.mul(normalWorldGeometry.x).sub(eye.x.mul(normalWorldGeometry.z)),
    eye.y,
  ).mul(float(0.17).div(incidenceCos.max(0.19)));
  const inset = uvWall.add(toGlass.div(vec2(bays, levels.mul(office.select(-3.87, -3.47)))));
  const front = smoothstep(0.035, 0.29, material.a).oneMinus();
  const through = smoothstep(0.035, 0.29, texture(facades, inset).depth(layer).a).oneMinus();
  const pane = front.mul(through);
  const windowSize = vec2(bays.div(layer.lessThan(2).select(6, 16)), office.select(3.87, 3.47));
  const code = wall.z.round();
  const highrise = code.greaterThanEqual(14).and(code.lessThanEqual(18));
  const limestone = code.equal(17);
  const bronze = code.equal(14);
  const cell = vec2(limestone.select(3.5, bronze.select(1.66, 2.24)), limestone.select(3.9, 3.84));
  const windowID = wall.xy.add(toGlass).div(highrise.select(cell, windowSize));
  const shade = texture(grain, windowID.floor().add(0.5).div(512)).rgb;
  const blind = smoothstep(0.71, 0.84, shade.r).mul(
    smoothstep(shade.g.mul(0.77), shade.g.mul(0.77).add(0.029), windowID.y.fract()),
  );
  const blindColor = vec3(0.148, 0.133, 0.107).mul(blind);
  const colors = [
    0xababab, 0xe6dfcb, 0x926c5a, 0x9c523c, 0xe9e6dd, 0x7592a6, 0xbea994, 0xcac1ac, 0x754332, 0x579797,
    0xb19479, 0x95533a, 0x606b7a,
  ];
  let tintStone = vec3(1);
  for (let i = 1; i < colors.length; i++) {
    tintStone = style.equal(i).select(vec3(...new T.Color(colors[i]).toArray()), tintStone);
  }
  const faceNoise = texture(grain, vec2(world.x.add(world.z), world.y).mul(vec2(0.00031, 0.000054))).rgb;
  const wear = faceNoise.r.mul(0.26).add(0.85);
  const albedo = material.rgb.pow(2.2);
  const masonry = albedo
    .mul(mix(tintStone, vec3(0.56, 0.5, 0.437), 0.27))
    .mul(layer.equal(3).select(2.56, 1.38))
    .mul(wear);
  const plaster = mix(masonry, masonry.mul(0.18).add(0.007), front);
  const glazing = albedo.mul(vec3(0.29, 0.39, 0.47)).mul(faceNoise.g.mul(0.9).add(0.4));
  const microWarp = shade.sub(0.5).mul(0.015);
  const skyLight = cityReflection(sky, photo, closeup, microWarp);
  const above = smoothstep(1, 65, wall.y);
  const rim = incidenceCos.oneMinus().pow(3);
  const reflected = skyLight
    .mul(above.mul(0.145).add(0.083).add(rim.mul(0.38)))
    .mul(faceNoise.b.mul(0.68).add(0.58));
  // For the reconstructed decks, wall.xy contains the relief displacement
  // into the 2023 orthomosaic instead of a repeated wall coordinate.
  const roofUV = coreUV.add(wall.xy.div(vec2(3072, -1536)));
  const captured = texture(closeup, roofUV).rgb;
  const seam = world.x.mul(0.966).sub(world.z.mul(0.258)).div(2.35);
  const tar = smoothstep(0.35, 0.5, seam.fract().sub(0.5).abs()).mul(
    smoothstep(0.1, 0.66, fwidth(seam)).oneMinus(),
  );
  const roof = style
    .lessThan(0)
    .select(
      captured
        .mul(vec3(0.47, 0.45, 0.44))
        .add(0.012)
        .mul(tar.mul(-0.2).add(1)),
      mix(vec3(0.104, 0.105, 0.109), grade, 0.86),
    )
    .mul(dirt.mul(0.34).add(0.76));
  const mat = new T.MeshStandardNodeMaterial();
  const metal = world.y.mul(0.92).fract();
  const cladding = mix(vec3(0.21, 0.212, 0.195), vec3(0.33, 0.32, 0.31), faceNoise.r).mul(
    smoothstep(0.0, 0.12, metal).mul(0.22).add(0.78),
  );
  const strip = smoothstep(6, 7, wall.y).mul(smoothstep(13, 14, wall.y).oneMinus());
  const arena = mix(cladding, glazing, strip);
  const isWall = style.greaterThan(0.5);
  const face = style.equal(10).select(arena, mix(plaster, glazing.mul(0.75).add(blindColor), pane));

  // Rectified strips of the other towers visible in the east skyline.
  // Fit both endpoints of the roof edge and keep floor spacing in metres.
  let elevation = vec2(0);
  for (const [id, left, right, top, tilt, height, width, metres] of [
    [14, 2762, 3001, 990, 17, 348, 33.2, 44],
    [15, 1351, 1703, 1151, 10, 284, 33.5, 31],
    [16, 1734, 1901, 1374, -5, 157, 20, 15.6],
    [17, 2067, 2167, 959, 0, 178, 14, 23.5],
    [18, 3863, 4000, 1356, -6, 289, 12, 23],
  ]) {
    const a = wall.x.div(width).fract();
    const b = wall.y.div(metres).negate().fract();
    elevation = code
      .equal(id)
      .select(vec2(a.mul(right - left).add(left), a.mul(tilt).add(top).add(b.mul(height))), elevation);
  }
  const measured = texture(photo, elevation.div(vec2(4395, -2664)).add(vec2(0, 1))).rgb;
  const gray = measured.r.mul(0.49).add(measured.g.mul(0.42)).add(measured.b.mul(0.09));
  const frame = smoothstep(0.273, 0.568, gray);
  const bayColor = code
    .equal(18)
    .or(code.equal(16))
    .select(
      vec3(0.46, 0.22, 0.164),
      code.equal(14).select(vec3(0.175, 0.119, 0.104), vec3(0.37, 0.375, 0.343)),
    );
  // The slender limestone mullions occupy less than a pixel on the wide pass.
  const aa = smoothstep(0.32, 1.35, fwidth(wall.x)).mul(0.63);
  const visible = code.equal(15).select(mix(frame, float(0.34), aa), frame);
  const grid = vec2(wall.x.div(2.45), wall.y.div(3.88));
  const shades = texture(grain, grid.floor().add(0.5).div(512)).rg;
  const band = smoothstep(0.065, 0.16, grid.y.fract()).mul(
    smoothstep(0.75, 0.9, grid.y.fract()).oneMinus(),
  );
  const modulation = mix(
    float(1),
    band.mul(shades.r.mul(0.52).add(0.18)).add(0.61),
    smoothstep(0.13, 0.47, fwidth(grid.y)).oneMinus(),
  );
  const tower = mix(vec3(0.014, 0.032, 0.049), bayColor, visible)
    .mul(wear)
    .mul(modulation);
  // Only the west-facing walls have a useful incidence angle in the
  // aerials. Blend their observed colour with finer window structure.
  const h = wall.y.max(0);
  const correction = vec2(world.x.mul(0.00019).add(0.38), world.z.mul(0.0001).sub(0.05))
    .mul(h)
    .add(vec2(1.6, 0.4));
  const sample = texture(closeup, coreUV.add(correction.div(vec2(3072, -1536)))).rgb;
  const incidence = smoothstep(0.58, 0.94, normalWorld.x.negate()).mul(smoothstep(2, 12, h));
  // Beyond the street pass the measured elevation is the better
  // silhouette. Resolve its bays, reveals and frames in metres up close.
  const close = smoothstep(80, 203, positionView.length()).oneMinus();
  const opening = vec2(
    limestone.select(0.388, bronze.select(0.468, 0.363)),
    bronze.select(0.382, 0.324),
  );
  const farEdge = windowID;
  const edge = opening.sub(wall.xy.div(cell).fract().sub(0.5).abs());
  const inner = opening.sub(farEdge.fract().sub(0.5).abs());
  const margin = inner.min(edge).mul(cell);
  const reveal = smoothstep(-0.026, 0.014, edge.x.min(edge.y));
  const frameInset = smoothstep(0.025, 0.091, margin.x.min(margin.y));
  const rail = jointMask(farEdge.x.add(0.5), 0.022).max(jointMask(farEdge.y.add(0.33), 0.014));
  const clear = frameInset.mul(rail.oneMinus());
  const courses = jointMask(wall.y.div(cell.y).mul(3), 0.024).max(jointMask(wall.x.div(cell.x), 0.013));
  const flecks = texture(grain, wall.xy.mul(0.035)).r;
  const stonePanel = bayColor.mul(wear).mul(flecks.mul(0.28).add(0.84)).mul(courses.mul(-0.42).add(1));
  const depthShade = smoothstep(0.032, 0.38, margin.y).mul(0.55).add(0.45);
  const window = mix(vec3(0.017, 0.03, 0.049), vec3(0.062, 0.081, 0.091), shade.g)
    .add(blindColor)
    .mul(depthShade);
  const resolved = mix(mix(stonePanel, vec3(0.028, 0.023, 0.021), reveal), window, clear);
  const base = highrise.select(
    mix(tower, resolved, close),
    code.equal(13).select(cladding.mul(0.56), face),
  );
  const anchored = mix(
    base,
    sample.mul(vec3(0.79, 0.69, 0.63)).add(0.018),
    incidence.mul(code.greaterThan(13).select(0.38, 0)).mul(close.oneMinus()),
  );
  mat.colorNode = isWall.select(anchored.mul(smoothstep(-1, 8, wall.y).mul(0.47).add(0.53)), roof);
  const gloss = highrise
    .select(mix(visible.oneMinus(), clear, close), style.equal(10).select(strip, pane))
    .mul(isWall.and(code.notEqual(13)).select(1, 0));
  mat.emissiveNode = reflected
    .mul(gloss)
    .mul(highrise.select(mix(modulation.mul(0.84), float(1), close), 1));
  mat.roughnessNode = mix(0.86, 0.215, gloss);
  buildings.material = mat;
  buildings.castShadow = buildings.receiveShadow = true;

  trafficMaterials(view, sky);

  // Raised copper joints, weathering and horizontal courses on the crown.
  const copper = new T.MeshStandardNodeMaterial();
  const joint = atan(positionLocal.z, positionLocal.x)
    .mul(128 / (Math.PI * 2))
    .fract();
  const patina = texture(grain, positionLocal.xz.mul(0.006)).r;
  copper.colorNode = vec3(0.037, 0.128, 0.121)
    .mul(patina.mul(0.52).add(0.69))
    .mul(smoothstep(0.025, 0.152, joint).mul(0.46).add(0.54));
  copper.metalness = 0.56;
  copper.roughness = 0.48;
  view.get(43).material = copper;

  const foliage = new T.MeshStandardNodeMaterial();
  const idx = float(vertexIndex);
  const localUV = varying(vec2(idx.mod(2), idx.div(2).floor().mod(2)));
  const trunk = varying(idx.greaterThanEqual(192).select(float(1), float(0)));
  const spray = texture(leafTexture(), localUV);
  const foliageDepth = smoothstep(0.21, 1.02, positionLocal.y);
  const tint = texture(grain, world.xz.mul(0.000129)).rg;
  const chlorophyll = mix(vec3(0.021, 0.048, 0.018), vec3(0.111, 0.133, 0.03), tint.x.pow(2));
  const brightness = spray.x.pow(1.35).mul(1.98).add(0.26);
  const broken = texture(grain, world.xz.add(world.y.mul(0.51)).mul(0.0025)).r;
  const treeLight = chlorophyll
    .mul(brightness)
    .mul(broken.mul(1.42).add(0.32))
    .mul(foliageDepth.mul(1.05).add(0.48));
  foliage.colorNode = mix(treeLight, vec3(0.065, 0.039, 0.024), trunk);
  const gaps = texture(grain, world.xz.add(world.y.mul(0.77)).mul(0.008)).r;
  foliage.opacityNode = spray.a.mul(gaps.mul(1.24).add(0.33)).add(trunk);
  foliage.alphaTest = 0.32;
  const detail = texture(grain, world.xz.add(world.y.mul(0.67)).mul(0.006)).xyz.sub(0.5);
  foliage.normalNode = normalViewGeometry.add(detail.mul(0.95)).normalize();
  const back = world
    .sub(cameraPosition)
    .normalize()
    .dot(vec3(...view.get(7).position.toArray()))
    .clamp();
  foliage.emissiveNode = treeLight.mul(back.pow(3).mul(0.15).add(0.025)).mul(trunk.oneMinus());
  foliage.side = T.DoubleSide;
  foliage.roughness = 0.94;
  const bark = new T.MeshStandardNodeMaterial();
  const barkUV = vec2(world.x.add(world.z), world.y);
  const furrows = texture(grain, barkUV.mul(vec2(0.068, 0.007))).x;
  bark.colorNode = vec3(0.103, 0.076, 0.052).mul(furrows.mul(0.95).add(0.43));
  bark.roughness = 0.91;
  // Shade the four habits consistently across every level of detail.
  const treeShadow = new T.MeshBasicNodeMaterial({transparent: true, depthWrite: false});
  treeShadow.color.set(0x090b07);
  treeShadow.opacityNode = smoothstep(0.0, 0.5, positionLocal.xz.length()).oneMinus().mul(0.56);
  view.get(918).material = treeShadow;
  const crown = new T.MeshStandardNodeMaterial();
  const height = smoothstep(2.3, 10.2, positionLocal.y);
  const tuft = varying(idx.div(32).floor().mul(0.381966).fract());
  const glow = normalWorldGeometry
    .dot(vec3(...view.get(7).position.toArray()))
    .mul(0.5)
    .add(0.5);
  // A tree keeps its pigment from its index within its batch.
  function pigmented(material, index) {
    const species = index.mul(0.618034).fract().mul(0.78).add(tint.x.mul(0.22));
    const pigment = mix(vec3(0.032, 0.063, 0.024), vec3(0.103, 0.125, 0.027), species);
    const scatter = pigment
      .mul(spray.r.mul(1.65).add(0.36))
      .mul(broken.mul(1.18).add(0.49))
      .mul(tuft.mul(0.49).add(0.78))
      .mul(height.mul(1.04).add(0.38));
    material.colorNode = scatter;
    material.emissiveNode = scatter.mul(back.pow(3).mul(0.31).add(0.035)).add(
      scatter
        .mul(vec3(0.62, 0.49, 0.14))
        .mul(glow.pow(3))
        .mul(height),
    );
    return material;
  }
  pigmented(crown, float(instanceIndex));
  crown.opacityNode = spray.a.mul(gaps.mul(0.7).add(0.69));
  crown.alphaTest = 0.29;
  crown.normalNode = normalViewGeometry.add(detail.mul(0.63)).normalize();
  crown.roughness = 0.91;
  crown.side = T.DoubleSide;
  function assignTree(id) {
    view.get(id).material = bark;
    view.get(id + 1).material = crown;
  }
  for (let id = 870; id < 878; id += 2) if (view.get(id)) assignTree(id);
  for (let id = 910; id < 918; id += 2) assignTree(id);
  for (let id = 1000; view.get(id); id += 2) assignTree(id);
  view.get(497).material = foliage;
  view.get(96).material = crown;
  // Culling moves instances within their buffers, so the crowns it draws
  // read the original index that forest.mjs stores in the matrix.
  const order = varying(referenceAttribute('instanceMatrix', 'mat4').element(0).w, 'vTreeIndex');
  return {
    trees: {bark, crown: pigmented(crown.clone(), order.setInterpolation('flat'))},
    surfaces: {buildings: mat, copper, glass: gloss, geometry: buildings.geometry, colors},
  };
}

// Draw the city trees from per-camera lists made by std/cull. The original
// batches stay in the scene for picking and for the sun's shadow map, which
// needs trees outside the view. Layers decide which pass sees which copy.
// With lod on, std/lod also replaces the mesh of a small tree by a coarser one.
// The originals keep their meshes, so shadows and picks do not change.
const treeLayers = {source: 1, view: 2, mirror: 3};
function cullForest(view, mirror, materials, lod) {
  const {scene, camera} = view;
  const kinds = new Map();
  // Kern emits four variants at each of three levels, the finest first.
  const shapes = new Map();
  for (let i = 0; i < 12; i++) shapes.set(view.get(880 + 2 * i), {level: i >> 2, variant: i % 4});
  for (let id = 1000; view.get(id); id += 2) {
    const trunk = view.get(id),
      crown = view.get(id + 1);
    if (!kinds.has(trunk.geometry)) kinds.set(trunk.geometry, {crown: crown.geometry, batches: []});
    kinds.get(trunk.geometry).batches.push(trunk.instanceMatrix.array);
    trunk.layers.set(treeLayers.source);
    crown.layers.set(treeLayers.source);
  }
  // Each light needs its own upload buffer, just like the river reflection.
  // Shadow cameras are created lazily by Three during pipeline setup.
  const csm = view.get(7).shadow.shadowNode;
  const names = ['view', 'mirror'];
  for (let i = 0; i < (csm?.cascades ?? 0); i++) names.push('shadow' + i);
  const forest = openForest(
    forestBytes,
    Array.from(kinds, ([trunk, {crown, batches}]) => {
      const box = trunk.boundingBox.clone().union(crown.boundingBox);
      return {bounds: [...box.min.toArray(), ...box.max.toArray()], batches, ...shapes.get(trunk)};
    }),
    names.length,
    lod,
  );
  const mirrored = mirror.getVirtualCamera(camera);
  camera.layers.enable(treeLayers.view);
  mirrored.layers.set(0);
  mirrored.layers.enable(treeLayers.mirror);
  const sun = view.get(7).shadow.camera;
  sun.layers.set(0);
  sun.layers.enable(treeLayers.source);

  const clip = new T.Matrix4();
  let updates = 0;
  const passes = names.map((name, i) => {
    const shadow = i >= 2;
    const layer = shadow ? treeLayers.mirror + i - 1 : treeLayers[name];
    const source = forest.cameras[i];
    const batches = Array.from(kinds, ([trunk, {crown}], k) => {
      // The trunk and crown share one buffer, over the Wasm memory itself.
      const matrices = new T.InstancedBufferAttribute(source.poses[k], 16);
      matrices.setUsage(T.DynamicDrawUsage);
      const meshes = [
        [trunk, materials.bark],
        [crown, materials.crown],
      ].map(([geometry, material]) => {
        const mesh = new T.InstancedMesh(geometry, material, 0);
        mesh.instanceMatrix = matrices;
        mesh.frustumCulled = false;
        mesh.receiveShadow = true;
        mesh.castShadow = shadow;
        mesh.layers.set(layer);
        scene.add(mesh);
        return mesh;
      });
      return {matrices, meshes};
    });
    const stats = {queries: 0, count: 0, groups: 0, objects: 0, levels: [0, 0, 0], ms: 0, fallbacks: 0};
    const last = new T.Matrix4();
    let fresh = true,
      seen = 0;
    return {
      name,
      get camera() {
        return shadow ? csm.lights[i - 2]?.shadow.camera : i ? mirrored : camera;
      },
      stats,
      // The next update must not depend on earlier ones.
      cut() {
        fresh = true;
      },
      update(pose) {
        // ShadowNode restores the mask after every draw, even on a cache hit.
        if (shadow) {
          pose.layers.disable(treeLayers.source);
          pose.layers.enable(layer);
        }
        // The main pass comes first. A reflection that skipped one starts over.
        if (!i) updates++;
        if (updates - seen > 1) fresh = true;
        seen = updates;
        clip.multiplyMatrices(pose.projectionMatrix, pose.matrixWorldInverse);
        if (!fresh && clip.equals(last)) return;
        last.copy(clip);
        const start = performance.now();
        if (fresh) source.cut();
        fresh = false;
        const found = source.query(
          {
            clip: clip.elements,
            view: pose.matrixWorldInverse.elements,
            projection: pose.projectionMatrix.elements,
            near: pose.near,
          },
          pose.coordinateSystem === T.WebGPUCoordinateSystem,
          !shadow,
        );
        stats.ms = performance.now() - start;
        stats.queries++;
        stats.fallbacks += found.fallback ? 1 : 0;
        stats.levels = found.levels;
        stats.count = found.count;
        stats.groups = found.groups;
        stats.objects = found.objects;
        batches.forEach(({matrices, meshes}, k) => {
          const count = source.counts[k];
          for (const mesh of meshes) {
            mesh.count = count;
            mesh.visible = count > 0;
          }
          if (!count) return;
          matrices.clearUpdateRanges();
          matrices.addUpdateRange(0, count * 16);
          matrices.needsUpdate = true;
        });
      },
    };
  });
  // Runs once a render has settled its camera and before it lists objects.
  // The reflection arrives here with its own oblique projection.
  scene.onBeforeRender = (_renderer, _scene, active) => {
    passes.find((pass) => pass.camera === active)?.update(active);
  };
  return {
    trees: forest.count,
    lod,
    cut() {
      for (const pass of passes) pass.cut();
    },
    get stats() {
      return Object.fromEntries(passes.map(({name, stats}) => [name, {...stats}]));
    },
  };
}

// World-space stone courses stay aligned across the individually
// instanced cornices, capitals and bridge abutments.
// One row per entrance in Kern traversal order. Each pair shares a
// palette and typeface, with short lettering facing oncoming traffic.
function shopSigns() {
  const tenants = [
    'Lincoln Press',
    'The Exchange',
    'State Optical',
    'Orchard Books',
    'Iowa Mercantile',
    'Wilson & Co.',
    'Broadway Deli',
    'Hotel Linden',
    'Walnut Street',
    'Roast House',
    'Grand Florist',
    'City Pharmacy',
    'Prairie Bank',
    'Iowa Books',
    'The Savery Room',
    'Atlas Coffee',
    'River Bend',
    'Central Market',
    'Hotel Monroe',
    'Grand Cinema',
    'The Bindery',
    'Park Garage',
    'Field & Finch',
    'Union Bakery',
    'Capital Bank',
    'Locust Café',
    'The Foundry',
    'Civic Theater',
    'Market Hall',
    'North Star',
    'Fifth Avenue',
    'Paper & Ink',
  ];
  const palette = [
    ['#133d36', '#f2dbac'],
    ['#f5eada', '#252626'],
    ['#782c25', '#fff4dc'],
    ['#15263a', '#f1ce85'],
    ['#222324', '#fffcf1'],
    ['#154d56', '#fffce7'],
  ];
  const ctx = document.createElement('canvas').getContext('2d');
  ctx.canvas.width = 1152;
  ctx.canvas.height = 128 * tenants.length;
  ctx.textAlign = 'center';
  ctx.textBaseline = 'middle';
  tenants.forEach((name, i) => {
    const [paint, ink] = palette[i % palette.length];
    const serif = i % 3 === 0;
    const family = serif ? 'Georgia,serif' : 'Arial,sans-serif';
    const y = i * 128;
    ctx.fillStyle = paint;
    ctx.fillRect(0, y, 1152, 128);
    ctx.fillStyle = ctx.strokeStyle = ink;
    if (i % 2 === 0) ctx.strokeRect(13, y + 10, 998, 108);
    ctx.font = 'bold 76px ' + family;
    ctx.letterSpacing = serif ? '4px' : '9px';
    ctx.fillText(serif ? name : name.toUpperCase(), 512, y + 68, 914);
    ctx.letterSpacing = '0px';
    const mark =
      name === 'Park Garage'
        ? 'P'
        : name
            .split(' ')
            .filter((w) => w !== 'The' && w !== '&')
            .map((w) => w[0])
            .join('');
    ctx.font = 'bold ' + (mark.length === 1 ? 86 : 60) + 'px ' + family;
    ctx.save();
    ctx.translate(1088, y + 64);
    if (/Books|Bindery|Press/.test(name)) {
      ctx.fill(
        new Path2D(
          'M-42 -32 Q-18 -34 -3 -24 V35 Q-18 25 -42 25 Z M42 -32 Q18 -34 3 -24 V35 Q18 25 42 25 Z',
        ),
      );
    } else if (/Roast|Coffee|Café/.test(name)) {
      ctx.fill(new Path2D('M-35 -11 H26 V0 Q26 26 -4 26 Q-35 26 -35 0 Z M-40 30 H35 V36 H-40 Z'));
      ctx.lineWidth = 6;
      ctx.stroke(
        new Path2D(
          'M24 -6 C48 -10 44 14 19 13 M-15 -18 C-24 -30 -9 -29 -14 -40 M4 -18 C-5 -30 10 -29 5 -40',
        ),
      );
    } else if (/Market|Bakery|Deli/.test(name)) {
      ctx.fill(new Path2D('M-45 -10 H45 L33 31 H-33 Z'));
      ctx.lineWidth = 7;
      ctx.stroke(new Path2D('M-28 -9 L-8 -36 M28 -9 L8 -36'));
      ctx.fillStyle = paint;
      for (const x of [-16, 0, 16]) ctx.fillRect(x - 3, 0, 6, 21);
    } else if (/Florist/.test(name)) {
      for (let j = 0; j < 8; j++) {
        ctx.rotate(Math.PI / 4);
        ctx.beginPath();
        ctx.ellipse(0, 26, 8, 16, 0, 0, 2 * Math.PI);
        ctx.fill();
      }
    } else if (/Pharmacy/.test(name)) {
      ctx.fillRect(-12, -38, 24, 76);
      ctx.fillRect(-38, -12, 76, 24);
    } else if (/Star|Cinema|Theater/.test(name)) {
      ctx.fill(
        new Path2D('M0 -45 L11 -13 L44 -13 L17 7 L27 39 L0 19 L-27 39 L-17 7 L-44 -13 L-11 -13 Z'),
      );
    } else ctx.fillText(mark, 0, 4, 98);
    ctx.restore();
    ctx.lineWidth = 2;
    ctx.strokeRect(1031, y + 7, 114, 114);
  });
  const atlas = new T.CanvasTexture(ctx.canvas);
  atlas.colorSpace = T.SRGBColorSpace;
  atlas.anisotropy = 8;
  const p = varying(attribute('position', 'vec3'));
  const n = varying(attribute('normal', 'vec3'));
  const id = varying(float(instanceIndex));
  const blade = id.mod(2).greaterThan(0.5);
  const u = blade.select(p.z.mul(n.x).negate(), p.x.mul(n.z)).add(0.5);
  const x = blade.select(u.mul(124).add(1026), u.mul(1020).add(2));
  const y = id.mul(0.5).floor().mul(128).add(64).sub(p.y.mul(124));
  const color = texture(atlas, vec2(x.div(1152), y.div(ctx.canvas.height).oneMinus())).rgb;
  const front = blade.select(n.x.abs(), n.z.abs());
  const sign = new T.MeshStandardNodeMaterial();
  sign.colorNode = mix(vec3(0.028), color, front);
  sign.emissiveNode = color.mul(front).mul(blade.select(0.62, 0.29));
  sign.roughness = 0.49;
  return sign;
}

// Project the view ray onto a recessed shop wall and a ceiling plane.
// Keeping the lights in street coordinates lets them slide behind the
// physical frames as the camera passes, even through the transoms.
function storefronts(view, grain, sky, photo, closeup) {
  const along = world.x.add(645).mul(0.964).sub(world.z.sub(19).mul(0.266));
  const y = world.y.sub(10.65);
  const ray = world.sub(cameraPosition).normalize();
  const slope = ray.x.mul(0.964).sub(ray.z.mul(0.266));
  const incidence = ray.dot(normalWorldGeometry).abs();
  const travel = float(3.8).div(incidence.max(0.17));
  const back = vec2(along.add(slope.mul(travel)), y.add(ray.y.mul(travel)));
  const inside = texture(grain, back.mul(vec2(1.3, 0.43)).floor().add(0.5).div(512));
  const fluting = jointMask(back.x.mul(3.1), 0.16);
  const warm = vec3(0.38, 0.216, 0.103);
  const ceiling = float(3.46).sub(y).div(ray.y.max(0.005));
  const row = ceiling.mul(incidence);
  const fixture = vec2(along.add(slope.mul(ceiling)).div(2.1), row.div(1.74))
    .fract()
    .sub(0.5)
    .abs();
  const lamps = smoothstep(0.066, 0.12, fixture.y)
    .oneMinus()
    .mul(smoothstep(0.12, 0.185, fixture.x).oneMinus())
    .mul(smoothstep(0.21, 0.28, row))
    .mul(smoothstep(3.7, 4.1, row).oneMinus())
    .mul(smoothstep(0, 0.04, ray.y));
  const occupied = texture(grain, vec2(along.div(9.9).floor(), float(2)).add(0.5).div(512)).g;
  const shop = warm
    .mul(inside.r.pow(3).mul(0.37).add(0.048))
    .mul(fluting.mul(-0.5).add(1))
    .mul(smoothstep(0, 0.55, back.y))
    .mul(smoothstep(2.8, 3.61, back.y).oneMinus())
    .add(vec3(1.8, 1.31, 0.85).mul(lamps))
    .mul(occupied.mul(0.87).add(0.13));
  const seed = varying(float(instanceIndex).mul(0.754878).fract());
  const local = varying(attribute('position', 'vec3'));
  const highlights = cityReflection(sky, photo, closeup, vec3(seed.sub(0.5).mul(0.018)));
  const gasket = smoothstep(0.46, 0.5, local.x.abs().max(local.y.abs()));
  const fresnel = incidence.oneMinus().pow(4);
  const pane = new T.MeshStandardNodeMaterial();
  pane.colorNode = vec3(0.015, 0.025, 0.031);
  pane.emissiveNode = highlights
    .mul(fresnel.mul(0.55).add(0.24))
    .add(shop.mul(fresnel.oneMinus()))
    .mul(gasket.oneMinus());
  pane.metalness = 0.49;
  pane.roughness = 0.22;
  const source = view.get(12);
  const signage = shopSigns();
  view.get(39).traverse((obj) => {
    if (obj.material === view.get(24)) obj.material = signage;
    if (obj.material === source) obj.material = pane;
  });
  // The skywalk has two real skins. Keep depth testing against the
  // interior columns, but let the opposite elevation show through.
  const bridge = new T.MeshStandardNodeMaterial();
  bridge.colorNode = vec3(0.021, 0.047, 0.067);
  bridge.emissiveNode = highlights.mul(0.48);
  bridge.transparent = true;
  bridge.opacity = 0.63;
  bridge.depthWrite = false;
  bridge.metalness = 0.48;
  bridge.roughness = 0.15;
  view.get(37).traverse((obj) => {
    if (obj.material === source) {
      obj.material = bridge;
      obj.castShadow = false;
    }
  });
}

// Printed faces for the transit and parking hardware emitted by Kern.
function streetPanel(kind) {
  const ctx = document.createElement('canvas').getContext('2d');
  ctx.canvas.width = 256;
  ctx.canvas.height = 384;
  ctx.fillStyle = '#f4f2dd';
  ctx.fillRect(0, 0, 256, 384);
  ctx.fillStyle = '#114570';
  ctx.fillRect(0, 0, 256, kind === 'bus' ? 249 : 55);
  ctx.textAlign = 'center';
  ctx.fillStyle = 'white';
  if (kind === 'parking') {
    ctx.fillStyle = '#154d89';
    ctx.fillRect(0, 0, 256, 384);
    ctx.fillStyle = 'white';
    ctx.font = 'bold 242px Arial';
    ctx.fillText('P', 128, 244);
    ctx.font = 'bold 42px Arial';
    ctx.fillText('PAY HERE', 128, 334);
  } else if (kind === 'bus') {
    ctx.beginPath();
    ctx.roundRect(54, 31, 148, 151, 21);
    ctx.fill();
    ctx.fillRect(65, 167, 22, 31);
    ctx.fillRect(169, 167, 22, 31);
    ctx.fillStyle = '#114570';
    ctx.fillRect(66, 62, 124, 64);
    for (const x of [83, 173]) {
      ctx.beginPath();
      ctx.arc(x, 154, 10, 0, Math.PI * 2);
      ctx.fill();
    }
    ctx.fillStyle = '#6ec5b3';
    ctx.fillRect(0, 233, 256, 16);
    ctx.fillStyle = '#103350';
    ctx.font = 'bold 60px Arial';
    ctx.fillText('BUS', 128, 312);
    ctx.font = 'bold 28px Arial';
    ctx.fillText('GRAND AVE', 128, 357);
  } else {
    ctx.font = 'bold 26px Arial';
    ctx.fillText('GRAND AVE', 128, 36);
    for (let j = 0; j < 14; j++) {
      ctx.fillStyle = j % 4 === 0 ? '#268b8b' : '#4d5c65';
      ctx.fillRect(18, 78 + j * 21, j % 4 === 0 ? 220 : 155, 7);
    }
  }
  const map = new T.CanvasTexture(ctx.canvas);
  map.colorSpace = T.SRGBColorSpace;
  map.anisotropy = 8;
  const p = varying(attribute('position', 'vec3'));
  const paint = texture(map, vec2(p.z.negate().add(0.5), p.y.add(0.5))).rgb;
  const panel = new T.MeshStandardNodeMaterial();
  panel.colorNode = paint;
  panel.emissiveNode = paint.mul(0.19);
  return panel;
}

function streetFurniture(view, grain) {
  const slats = new T.MeshStandardNodeMaterial();
  const streak = texture(
    grain,
    vec2(world.x.mul(0.002), world.y.add(world.z).add(world.x.mul(0.276)).mul(0.078)),
  ).r;
  const tone = varying(float(instanceIndex).mul(0.618).fract());
  slats.colorNode = vec3(0.42, 0.158, 0.056)
    .mul(streak.mul(0.44).add(0.61))
    .mul(tone.mul(0.48).add(0.76));
  slats.roughness = 0.64;
  const shade = new T.MeshBasicNodeMaterial({transparent: true, depthWrite: false});
  shade.color.set(0x100f0c);
  shade.opacityNode = smoothstep(0.1, 0.5, positionLocal.xz.length()).oneMinus().mul(0.74);
  const finishes = new Map([
    [view.get(11), slats],
    [view.get(21), shade],
    [view.get(20), streetPanel('bus')],
    [view.get(18), streetPanel('schedule')],
    [view.get(12), streetPanel('parking')],
  ]);
  view.get(930).traverse((obj) => {
    if (finishes.has(obj.material)) obj.material = finishes.get(obj.material);
  });
}

// Paint in millimetres on the frontal plane of each head. Separate array
// layers keep the eyes, lips and neighbouring complexions from bleeding
// across faces when the entire head covers only a handful of pixels.
function complexions(tones, hairColors) {
  const ctx = document.createElement('canvas').getContext('2d', {willReadFrequently: true});
  const w = 192,
    h = 256,
    layers = 36;
  ctx.canvas.width = w;
  ctx.canvas.height = h;
  const pixels = new Uint8Array(w * h * 4 * layers);
  const hex = (n) => '#' + n.toString(16).padStart(6, '0');
  function wash(x, y, rx, ry, tint, opacity) {
    ctx.save();
    ctx.translate(x, y);
    ctx.scale(rx, ry);
    ctx.globalAlpha = opacity;
    const grad = ctx.createRadialGradient(0, 0, 0, 0, 0, 1);
    grad.addColorStop(0, tint);
    grad.addColorStop(1, tint + '00');
    ctx.fillStyle = grad;
    ctx.fillRect(-1, -1, 2, 2);
    ctx.restore();
  }
  function paint(path, tint, alpha = 1) {
    ctx.save();
    ctx.globalAlpha = alpha;
    ctx.fillStyle = tint;
    ctx.fill(new Path2D(path));
    ctx.restore();
  }
  for (let i = 0; i < layers; i++) {
    ctx.setTransform(1, 0, 0, -1, w / 2, 288);
    const hair = hex(hairColors[i % hairColors.length]);
    ctx.fillStyle = hex(tones[i % tones.length]);
    ctx.fillRect(-96, 32, w, h);
    wash(0, 219, 60, 61, '#ffd59e', 0.23);
    wash(0, 86, 27, 13, '#ffddbb', 0.24);
    wash(0, 133, 24, 7, '#592219', 0.55);
    wash(0, 157, 7, 30, '#ffe4c7', 0.31);
    wash(0, 147, 6, 4, '#ffe3ce', 0.56);
    for (const side of [-1, 1]) {
      ctx.save();
      ctx.scale(side, 1);
      wash(42, 150, 34, 28, '#ce5144', 0.29);
      wash(36, 159, 30, 14, '#ffdcac', 0.135);
      wash(49, 115, 18, 38, '#672f25', 0.28);
      wash(13, 158, 8, 24, '#623322', 0.35);
      wash(10, 139, 6, 3, '#230e0d', 0.89);
      if (i % 4 === 2 || i % 9 === 0) {
        wash(35, 89, 38, 38, hair, 0.62);
        wash(55, 120, 15, 39, hair, 0.45);
        wash(10, 124, 14, 6, hair, 0.54);
      }
      ctx.translate(31 + 1.8 * Math.sin(i * 3), 177 + Math.cos(i));
      ctx.rotate(0.07 * Math.sin(i * 4));
      wash(0, 2, 28, 19, '#32181a', 0.53);
      wash(0, -6, 19, 4, '#ffe0b8', 0.26);
      paint('M-15 -1 Q-3 10 15 1 Q2 -7 -15 -1', '#d1b19b', 0.94);
      wash(-1, 0, 7, 6, '#281919', 1);
      ctx.fillStyle = i % 4 === 1 ? '#414b45' : '#41271d';
      ctx.beginPath();
      ctx.arc(-1, 0, 4.6, 0, Math.PI * 2);
      ctx.fill();
      wash(-1, 0, 4, 4, '#090606', 1);
      paint('M-16 -1 Q-2 12 17 1 Q2 6 -16 -1', '#291518');
      wash(-1 + side * 1.4, 1.5, 1.4, 1.4, '#fff6e9', 0.94);
      ctx.translate(0, (i % 3) - 1);
      paint('M-18 11 Q-18 17 0 18 Q14 18 22 9 Q11 15 0 14 L-16 10 Z', hair, 0.9);
      wash(0, 13, 24, 5, '#2e1917', 0.34);
      ctx.restore();
    }
    ctx.save();
    ctx.translate(0, 113);
    ctx.scale(0.92 + 0.11 * Math.cos(i), 0.82 + 0.16 * (i % 3));
    const corner = i % 3 === 1 ? 3 : 0;
    paint('M-23 ' + corner + ' Q-7 7 0 4 Q7 7 23 ' + corner + ' Q0 -16 -23 ' + corner, '#8f3838', 0.67);
    paint('M-24 ' + corner + ' Q0 -2 24 ' + corner + ' Q0 -6 -24 ' + corner, '#43181b', 0.85);
    wash(0, -4, 13, 3, '#ffc4a5', 0.46);
    ctx.restore();
    pixels.set(ctx.getImageData(0, 0, w, h).data, i * w * h * 4);
  }
  const map = new T.DataArrayTexture(pixels, w, h, layers);
  map.colorSpace = T.SRGBColorSpace;
  map.minFilter = T.LinearMipmapLinearFilter;
  map.magFilter = T.LinearFilter;
  map.generateMipmaps = map.needsUpdate = true;
  return map;
}

// Pair the left and right limbs with the same wardrobe as their torso.
// All seams and facial features stay in the local space of the moving part.
function pedestrians(view, grain) {
  const tones = [0xb07150, 0xe7a783, 0x754637, 0xce9065, 0xe4b190, 0x925940, 0xd69b7c];
  const hairColors = [
    0x271f1b, 0x69432b, 0x221b18, 0x3c2a20, 0xad7d49, 0x211d1c, 0x847771, 0x382624, 0x251b15,
  ];
  const faces = complexions(tones, hairColors);
  const p = varying(attribute('position', 'vec3'));
  const index = varying(float(instanceIndex));
  const swatch = (id, colors) => {
    let result = vec3(...new T.Color(colors[0]).toArray());
    for (let i = 1; i < colors.length; i++)
      result = id
        .mod(colors.length)
        .equal(i)
        .select(vec3(...new T.Color(colors[i]).toArray()), result);
    return result;
  };
  const dye = texture(grain, vec2(p.x.add(p.z), p.y).mul(0.061))
    .r.mul(0.21)
    .add(0.88);
  const seam = (v, w) => smoothstep(w * 0.4, w, v.abs()).oneMinus();
  for (const part of [0, 1, 2, 3, 4, 5, 6, 7, 8, 10]) {
    const id =
      part === 10
        ? index.mul(3).add(1)
        : part === 8
          ? index.mul(3)
          : part >= 2
            ? index.mul(0.5).floor()
            : index;
    const skin = swatch(id, tones);
    const hair = swatch(id, hairColors);
    const coat = swatch(
      id,
      [
        0xb1b9b8, 0x2d4755, 0xc18d49, 0x963829, 0xd8ccc0, 0x313541, 0x597464, 0x886960, 0x9caebb,
        0x27394e, 0x77403c, 0xe7dfce, 0x447783,
      ],
    );
    const pants = swatch(
      id,
      [0x27323c, 0x405569, 0x232128, 0x5b5147, 0x343733, 0x2e4258, 0x63676c, 0x917858],
    );
    const short = id.mod(5).lessThan(2);
    const strandUV = vec2(
      p.z.add(p.x.mul(0.62)).add(p.y.mul(0.38)).add(p.y.mul(31).sin().mul(0.011)),
      p.y,
    );
    const strand = texture(grain, strandUV.mul(vec2(0.72, 0.045))).r;
    const locks = hair.mul(strand.mul(0.79).add(0.61));
    let color = part === 10 ? locks : skin;
    if (part === 0) {
      const center = p.z.abs();
      const front = smoothstep(0.04, 0.1, p.x);
      const open = front.mul(
        smoothstep(0.013, 0.024, center.sub(p.y.sub(0.25).max(0).mul(0.29))).oneMinus(),
      );
      const straps = seam(center.sub(0.128), 0.024)
        .mul(front)
        .mul(smoothstep(0.135, 0.26, p.y));
      const folds = p.y.mul(73).add(p.z.mul(16)).sin().mul(0.058).add(0.94);
      color = mix(coat, vec3(0.67, 0.64, 0.56), open.mul(short.select(0, 0.74)))
        .mul(id.mod(3).equal(0).and(id.lessThan(32)).select(straps.mul(-0.88).add(1), 1))
        .mul(folds)
        .mul(smoothstep(0.45, 0.56, p.y).mul(-0.36).add(1));
    }
    if (part === 1) {
      const uv = vec2(p.z.div(0.192).add(0.5), float(0.288).sub(p.y).div(0.256));
      const features = texture(faces, uv).depth(id.round()).rgb;
      const face = mix(skin, features, smoothstep(0.032, 0.079, p.x)).mul(
        smoothstep(0.056, 0.106, p.y).mul(0.39).add(0.61),
      );
      const ear = smoothstep(0.078, 0.086, p.z.abs()).mul(seam(p.y.sub(0.164), 0.034));
      const hairline = smoothstep(-0.085, 0.088, p.x)
        .mul(0.132)
        .add(0.099)
        .add(id.mod(3).mul(0.009))
        .add(p.z.mul(63).add(id).sin().mul(0.005));
      const fade = fwidth(p.y).mul(0.48).add(0.006);
      const scalp = smoothstep(
        fade.negate(),
        fade,
        p.y.sub(hairline).add(strand.sub(0.5).mul(0.012)),
      ).mul(ear.oneMinus());
      color = mix(face.mul(ear.mul(-0.23).add(1)), locks, scalp);
    }
    if (part === 2 || part === 3)
      color = pants.mul(p.y.mul(83).add(p.z.mul(29)).sin().mul(0.081).add(0.93));
    if (part === 4)
      color = mix(
        vec3(0.38, 0.356, 0.314),
        swatch(id, [0x211e1c, 0x604336, 0xe0dcd1, 0x222934]),
        smoothstep(0.016, 0.025, p.y),
      );
    if (part === 5) color = short.and(p.y.lessThan(0.128)).select(skin, coat);
    if (part === 6)
      color = short.select(skin, coat.mul(smoothstep(0.026, 0.041, p.y).mul(0.37).add(0.63)));
    if (part === 8) color = vec3(0.027, 0.033, 0.039).mul(seam(p.y.sub(0.168), 0.009).mul(2).add(1));
    const mat = new T.MeshStandardNodeMaterial();
    mat.colorNode = color.mul(dye);
    mat.roughness = 0.82;
    view.get(960 + part).material = mat;
  }
  view.get(969).material = view.get(918).material;
  view.get(971).material = view.get(918).material;
}

const crossings = [32, 70, 71, 72, 73, 74, 75, 76, 77];

function bridgePiers(view) {
  const piers = [];
  const matrix = new T.Matrix4();
  for (const id of crossings) {
    const group = view.get(id);
    group.updateWorldMatrix(true, true);
    for (const mesh of group.children) {
      if (!mesh.isInstancedMesh || mesh.material !== view.get(16) || mesh.geometry !== view.get(1)) continue;
      for (let i = 0; i < mesh.count; i++) {
        mesh.getMatrixAt(i, matrix);
        const pier = pierFootprint(matrix.premultiply(mesh.matrixWorld));
        if (pier) piers.push(pier);
      }
    }
  }
  return piers;
}

function bridgeConcrete(view) {
  const map = weatherMap(renderLibrary(weatherBytes, weatherTypes));
  // Only the concrete batches get runoff. The rest of the city shares
  // the same source materials, including the Capitol limestone.
  for (const level of [0, poolLevel]) {
    const concrete = new Map();
    for (const id of [15, 16]) {
      const source = view.get(id);
      const mat = new T.MeshStandardNodeMaterial();
      const base = vec3(...source.color.toArray()).mul(vec3(0.91, 0.86, 0.74));
      mat.colorNode = weatheredConcrete(map, base, world, normalWorldGeometry, float(level));
      mat.roughnessNode = smoothstep(0.06, 0.55, world.y.sub(level)).mul(0.46).add(0.32);
      concrete.set(source, mat);
    }
    for (const id of crossings) {
      if (mirrorLevel(view.get(id).position) !== level) continue;
      view.get(id).traverse(obj => {
        if (concrete.has(obj.material)) obj.material = concrete.get(obj.material);
      });
    }
  }
}

function architecture(view, grain, sky) {
  const coords = vec2(world.x.add(world.z), world.y);
  const stain = texture(grain, coords.mul(vec2(0.0019, 0.00034))).r;
  const fleck = texture(grain, coords.mul(0.016)).r;
  const p = coords.mul(vec2(0.76, 1.63));
  const joints = p.add(vec2(p.y.floor().mul(0.5), 0)).fract();
  const mortar = smoothstep(0.025, 0.07, joints.x).mul(smoothstep(0.027, 0.085, joints.y));
  const aa = smoothstep(0.18, 0.8, fwidth(p.y));
  const textureStone = mix(mortar, float(0.83), aa)
    .mul(0.22)
    .add(0.78)
    .mul(stain.mul(0.33).add(0.79))
    .mul(fleck.mul(0.23).add(0.86));
  const materials = new Map();
  for (const id of [10, 11, 15, 16, 17, 18]) {
    const source = view.get(id);
    const mat = new T.MeshStandardNodeMaterial();
    const tone = vec3(...source.color.toArray());
    mat.colorNode = tone
      .mul(textureStone)
      .mul(id === 18 ? vec3(0.72, 0.62, 0.48) : vec3(0.91, 0.86, 0.74));
    mat.roughness = 0.73;
    materials.set(source, mat);
  }
  const glass = new T.MeshStandardNodeMaterial();
  const reflection = texture(sky, equirectUV(reflectVector)).rgb.min(2);
  const bay = coords.div(vec2(2.28, 3.94)).floor();
  const blinds = texture(grain, bay.add(0.5).div(512)).r;
  glass.colorNode = mix(vec3(0.008, 0.019, 0.027), vec3(0.19, 0.17, 0.137), blinds.pow(6));
  glass.emissiveNode = reflection.mul(blinds.mul(0.095).add(0.073));
  glass.metalness = 0.58;
  glass.roughness = 0.21;
  materials.set(view.get(12), glass);
  const road = new T.MeshStandardNodeMaterial();
  const grit = texture(grain, world.xz.mul(0.092)).r;
  const wear = texture(grain, world.xz.mul(0.003)).r;
  const cross = world.x.add(645).mul(0.266).add(world.z.sub(19).mul(0.964));
  // Break up the pavement along the three westbound lanes. Keep wear
  // in world space, including the tar repairs beside the tire paths.
  const along = world.x.add(645).mul(0.964).sub(world.z.sub(19).mul(0.266));
  const wearUV = vec2(along.mul(0.00034), cross.mul(0.0039));
  const streak = texture(grain, wearUV).r;
  const wheelPaths = cross.mul(3.597).cos().mul(0.058).add(streak.mul(0.19)).add(0.854);
  const join = cross.add(1.75).add(wear.mul(0.163)).add(grit.mul(0.031)).div(3.5).fract();
  const repair = join.sub(0.5).abs().mul(3.5);
  const tar = smoothstep(0.004, 0.027, repair).mul(0.42).add(0.58);
  const curb = smoothstep(7.46, 8, cross.abs()).mul(-0.33).add(1);
  road.colorNode = vec3(0.109, 0.102, 0.093)
    .mul(grit.mul(0.84).add(wear.mul(0.25)).add(0.455))
    .mul(wheelPaths)
    .mul(tar)
    .mul(curb);

  road.roughnessNode = grit.mul(0.2).add(0.58);
  materials.set(view.get(22), road);
  for (const id of [23, 25]) {
    const light = new T.MeshStandardNodeMaterial();
    light.emissive.copy(view.get(id).color);
    light.emissiveIntensity = id === 23 ? 4 : 1.4;
    light.color.set(0x282828);
    if (id === 23) {
      const radius = varying(attribute('position', 'vec3')).yz.length();
      light.opacityNode = smoothstep(0.41, 0.47, radius).oneMinus();
      light.alphaTest = 0.48;
    }
    materials.set(view.get(id), light);
  }
  for (const id of [30, 34, 35, 37, 97, ...crossings]) {
    view.get(id).traverse((obj) => {
      if (materials.has(obj.material)) obj.material = materials.get(obj.material);
    });
  }
  // Sandstone, limestone trim, painted lanterns and standing-seam roofs
  // are local to the Statehouse. Keep the street material library intact.
  const palace = new Map();
  const local = varying(attribute('position', 'vec3'));
  const direction = normalWorld;
  const stoneUV = vec2(world.x.add(world.z).mul(0.84), world.y.mul(1.87));
  const jointsCap = stoneUV.add(vec2(stoneUV.y.floor().mul(0.5), 0)).fract();
  const mortarCap = smoothstep(0.005, 0.055, jointsCap.x.min(jointsCap.y));
  const variety = texture(grain, stoneUV.floor().add(0.5).div(512)).x;
  const range = mix(mortarCap, float(0.9), smoothstep(0.18, 0.72, fwidth(stoneUV.y)))
    .mul(0.22)
    .add(0.78);
  const weather = range.mul(variety.mul(0.16).add(0.92)).mul(stain.mul(0.15).add(0.925));
  const patina = texture(grain, world.xz.add(world.y.mul(0.77)).mul(0.0027)).r;
  for (const [id, tone] of [
    [10, [0.48, 0.291, 0.136]],
    [11, [0.032, 0.027, 0.02]],
    [12, [0.014, 0.022, 0.03]],
    [13, [1, 0.61, 0.113]],
    [14, [0.059, 0.176, 0.139]],
    [15, [0.61, 0.416, 0.229]],
    [16, [0.394, 0.272, 0.175]],
    [17, [0.129, 0.128, 0.135]],
    [18, [0.79, 0.7, 0.55]],
    [19, [0.009, 0.012, 0.016]],
  ]) {
    const mat = new T.MeshStandardNodeMaterial();
    mat.colorNode = vec3(...tone).mul(weather);
    mat.roughness = 0.74;
    if (id === 12 || id === 19) {
      mat.emissiveNode = reflection.mul(id === 12 ? 0.074 : 0.017);
      mat.roughness = 0.31;
      mat.metalness = 0.24;
    } else if (id === 13 || id === 14) {
      mat.roughness = id === 13 ? 0.34 : 0.54;
      mat.metalness = id === 13 ? 0.76 : 0.38;
      mat.emissiveNode = vec3(...tone).mul(0.05);
    } else if (id === 17) {
      const rib = direction.x.abs().greaterThan(direction.z.abs()).select(local.z, local.x).mul(1.58);
      const line = smoothstep(0.37, 0.469, rib.fract().sub(0.5).abs());
      const roofRib = mix(line, float(0.14), smoothstep(0.25, 0.68, fwidth(rib)));
      mat.colorNode = vec3(...tone)
        .mul(roofRib.mul(0.49).add(0.76))
        .mul(patina.mul(0.36).add(0.87));
      mat.metalness = 0.26;
      mat.roughness = 0.61;
      mat.side = T.DoubleSide;
    }
    palace.set(view.get(id), mat);
  }
  view.get(31).traverse((obj) => {
    if (palace.has(obj.material)) obj.material = palace.get(obj.material);
  });
  // A bay faces the cardinal direction, with its raised seams halfway
  // between the projecting dormers. Only alternate corner bays have a window.
  const turn = atan(local.x, local.z).div(2 * Math.PI);
  const elevation = local.y;
  const panels = elevation.mul(1.57);
  const sheet = texture(grain, vec2(turn.mul(96).floor(), panels.floor()).add(0.5).div(512)).r;
  const gold = vec3(1, 0.54, 0.065);
  for (let j = 0; j < 5; j++) {
    const shell = new T.MeshStandardNodeMaterial();
    const column = turn.mul(j ? 16 : 12);
    const az = column.fract().sub(0.5);
    const raised = az.abs().mul(17.5).min(1);
    const edge = smoothstep(0.38, 0.83, raised);
    const seam = smoothstep(0.016, 0.07, panels.fract());
    const corrugation = mix(seam, float(0.92), smoothstep(0.21, 0.69, fwidth(panels)));
    const ripple = texture(grain, local.xz.add(elevation.mul(0.53)).mul(0.006)).r;
    const copper = mix(
      vec3(0.034, 0.104, 0.098),
      vec3(0.194, 0.392, 0.329),
      patina.mul(0.67).add(ripple.mul(0.33)),
    );
    const braid = smoothstep(0.04, 0.29, elevation.mul(1.7).add(az.mul(4)).fract());
    const trim = j ? mix(vec3(0.028, 0.047, 0.039), gold, braid.mul(0.74)) : gold;
    const fold = raised.sub(0.8).abs().mul(6.5).min(1).mul(0.27).add(0.73);
    const surface = mix(trim, j ? copper : gold, edge)
      .mul(fold)
      .mul(sheet.mul(0.129).add(0.931))
      .mul(corrugation.mul(0.16).add(0.84));
    shell.colorNode = surface;
    shell.metalnessNode = j ? mix(float(0.54), float(0.24), edge) : float(0.72);
    shell.roughnessNode = sheet.mul(0.095).add(j ? 0.455 : 0.267);
    shell.emissiveNode = surface.mul(j ? 0.052 : 0.103);
    const radial = local.xz.normalize();
    const slope = elevation.mul(0.055).add(elevation.div(15.2).pow(4).mul(0.541));
    const curl = az.mul(63).sin().mul(edge.oneMinus()).mul(0.81);
    const across = radial.mul(slope.cos()).add(vec2(radial.y, radial.x.negate()).mul(curl));
    const n = vec3(across.x, slope.sin().add(ripple.sub(0.5).mul(0.028)), across.y);
    shell.normalNode = transformNormalToView(n).normalize();
    view.get(51 + j * 3).material = shell;
  }
}

function river(view, grain, wakes) {
  const mirror = reflector({resolutionScale: 0.77, bounces: false});
  mirror.target.rotation.x = -Math.PI / 2;
  view.scene.add(mirror.target);
  const p = world.xz;
  const drift = vec2(time.mul(0.00031), time.mul(-0.0011));
  const wind = texture(grain, p.mul(vec2(0.0012, 0.0032)).add(drift)).rg.sub(0.5);
  const ripple = texture(grain, p.mul(vec2(0.007, 0.021)).sub(drift.mul(1.4))).rg.sub(0.5);
  const chop = texture(grain, p.mul(vec2(0.016, 0.068)).add(drift.mul(4.6))).rg.sub(0.5);
  const wake = sampleWakes(wakes, p, time, grain);
  const waves = wind.add(ripple.mul(0.83)).add(chop.mul(0.33));
  // The mirror displacement is in screen UV, while glints use physical
  // slopes. Keep the same disturbance in both and break up the foam.
  const disturbed = waves.add(wake.slope.mul(vec2(0.42 / 0.146, 0.42 / 0.131)));
  mirror.uvNode = screenUV.flipX().add(disturbed.mul(vec2(0.011, 0.075)));
  const water = new T.MeshBasicNodeMaterial();
  const cos = world.sub(cameraPosition).normalize().y.abs();
  const fresnel = cos.oneMinus().pow(3).mul(0.64).add(0.18);
  const body = vec3(0.027, 0.061, 0.064).mul(waves.x.mul(0.48).add(0.94));
  // Whitewater immediately downstream from the Center Street spillway.
  const damDistance = (at) =>
    damSpans.reduce((d, [a, w, k]) => d.add(at.x.sub(a).clamp(0, w).mul(k)), at.y.add(443));
  const crest = damDistance(p).add(wind.x.mul(2.2));
  const foam = smoothstep(-2.2, 0.5, crest)
    .mul(smoothstep(1, 21, crest).oneMinus())
    .mul(waves.y.add(0.62).clamp())
    .mul(smoothstep(82, 90, p.x))
    .mul(smoothstep(173, 181, p.x).oneMinus());
  const viewDir = cameraPosition.sub(world).normalize();
  const half = viewDir.add(vec3(...view.get(7).position.toArray())).normalize();
  const slope = vec3(disturbed.x.mul(0.146), 1, disturbed.y.mul(0.131)).normalize();
  const sun = slope.dot(half).clamp();
  const caustic = sun.pow(3620).mul(14).add(sun.pow(195).mul(0.33));
  const churn = texture(grain, p.mul(0.0044).add(drift.mul(1.76))).r;
  const reflectedWater = body
    .mul(churn.mul(0.19).add(0.78))
    .add(mirror.rgb.mul(fresnel.mul(0.76)))
    .add(foam.mul(churn.add(0.52)).mul(vec3(1, 1.08, 1.11)))
    .add(vec3(1, 0.675, 0.371).mul(caustic));
  // Sparse bubbles catch the light on breaking crests. Leave troughs
  // reflective even within the wake, particularly near the camera.
  const bubbles = smoothstep(0.02, 0.33, chop.x.add(ripple.y.mul(0.65)));
  const froth = wake.foam.mul(wake.foam).mul(bubbles.mul(0.5).add(0.065));
  water.colorNode = mix(reflectedWater, vec3(0.48, 0.55, 0.54), froth);
  view.get(6).material = view.get(92).material = water;
  const surge = new T.MeshStandardNodeMaterial();
  const run = texture(grain, vec2(p.x.mul(0.006), crest.sub(time.mul(2.5)).mul(0.003))).r;
  const fizz = texture(grain, p.mul(0.017).add(vec2(0, time.mul(-0.026)))).g;
  const white = smoothstep(-1.45, 2.4, crest).add(0.1).mul(run.add(fizz).mul(0.8)).clamp();
  surge.colorNode = mix(vec3(0.03, 0.095, 0.085), vec3(0.87, 0.93, 0.92), white);
  surge.emissiveNode = vec3(0.14, 0.17, 0.17).mul(white);
  surge.roughness = 0.38;
  // Heave grows with the ridges in Kern's spillway mesh: a thin skin over the
  // slab, none at the submerged edges. Each row is a smooth step from one
  // distance to another and the change in size. test.mjs reads both values.
  const swell = [
    [-3.6, -2.1, 0.12],
    [2.1, 3.7, 0.33],
    [3.7, 5.3, 0.55],
    [5.3, 12.6, -1],
  ];
  const heave = 0.34;
  const lift = (at) => {
    const d = damDistance(at);
    const size = swell.map(([a, b, k]) => smoothstep(a, b, d).mul(k)).reduce((a, b) => a.add(b));
    return texture(grain, at.mul(0.009).add(drift.mul(19)))
      .x.sub(0.5)
      .mul(size)
      .mul(heave);
  };
  const at = positionLocal.xz;
  surge.positionNode = positionLocal.add(vec3(0, lift(at), 0));
  // Tilt the mesh normal by the slope of the heave, about one quad across.
  const slopeAt = (step) => lift(at.add(step)).sub(lift(at.sub(step)));
  const tilt = vec3(slopeAt(vec2(0.5, 0)), 0, slopeAt(vec2(0, 0.5)));
  const facing = varying(normalLocal.sub(tilt.mul(normalLocal.y)).normalize());
  surge.normalNode = transformNormalToView(facing).normalize();
  view.get(95).material = surge;
  return mirror;
}

function classicOcclusion(depth, camera) {
  const contact = ao(depth, null, camera);
  contact.radius.value = 8;
  contact.thickness.value = 7;
  contact.samples.value = 12;
  contact.resolutionScale = 0.67;
  return contact.getTextureNode().r.mul(0.66).add(0.34);
}

function lighting(view, renderer, sky) {
  const {scene} = view;
  scene.environment = sky;
  const sun = view.get(7);
  const light = vec3(...sun.position.clone().normalize().toArray());
  const toward = positionWorldDirection.dot(light).clamp();
  const warmth = vec3(1, 0.675, 0.363);
  const air = vec3(0.453, 0.587, 0.78);
  const glow = warmth.mul(toward.pow(8).mul(0.42).add(toward.pow(96).mul(0.71)));
  // The horizon and the most distant geometry share the same air colour.
  const horizon = air.add(glow);
  const clouds = texture(sky, equirectUV(positionWorldDirection)).rgb.min(2.9);
  scene.backgroundNode = mix(
    horizon,
    clouds.mul(vec3(0.82, 0.9, 1)),
    smoothstep(-0.01, 0.27, positionWorldDirection.y),
  )
    .add(glow.mul(0.44))
    .add(warmth.mul(toward.pow(2200).mul(4.2).add(toward.pow(50000).mul(35))));
  scene.backgroundIntensity = 1;
  scene.environmentIntensity = 0.19;
  const distance = positionView.length();
  const facing = world.sub(cameraPosition).normalize().dot(light).clamp();
  const haze = mix(vec3(0.184, 0.258, 0.408), air, smoothstep(620, 2460, distance)).add(
    warmth.mul(facing.pow(8).mul(0.74).add(facing.pow(96).mul(1.09))),
  );
  const valley = smoothstep(5, 184, world.y).oneMinus();
  const density = valley.mul(0.00019).add(0.00032);
  const depth = distance.mul(density).pow(1.63).negate().exp().oneMinus();
  const edge = smoothstep(1540, 2040, world.z.abs()).max(smoothstep(2220, 3065, world.x.abs()));
  scene.fogNode = fog(haze, depth.max(edge));
  sun.position.multiplyScalar(3100);
  sun.castShadow = true;
  Object.assign(sun.shadow.camera, {
    left: -1880,
    right: 1880,
    top: 1450,
    bottom: -1450,
    near: 300,
    far: 5900,
  });
  sun.shadow.camera.updateProjectionMatrix();
  sun.shadow.mapSize.set(4096, 4096);
  sun.shadow.normalBias = 0.32;
  sun.shadow.bias = -0.00006;
  sun.shadow.autoUpdate = false;
  sun.shadow.needsUpdate = true;
  scene.traverse((node) => {
    if (node.isMesh && node !== view.get(6) && node !== view.get(92)) {
      node.receiveShadow = true;
      node.castShadow = true;
    }
  });
  for (const id of [80, 81, 82, 83, 84, 85, 86, 87, 88, 703]) view.get(id).castShadow = false;
  view.get(930).traverse((obj) => {
    if (obj.material?.transparent) obj.castShadow = obj.receiveShadow = false;
  });
  view.get(971).castShadow = view.get(971).receiveShadow = false;
  view.get(969).castShadow = view.get(969).receiveShadow = false;
  view.get(918).castShadow = view.get(918).receiveShadow = false;
  view.get(855).castShadow = view.get(855).receiveShadow = view.get(703).receiveShadow = false;
  renderer.shadowMap.enabled = true;
  renderer.shadowMap.type = T.PCFShadowMap;
  renderer.toneMapping = T.ACESFilmicToneMapping;
  renderer.toneMappingExposure = 0.88;
}

async function start() {
  const [{renderer, backend}, map, ortho, infrared, facades, closeup, photo, grounds] =
    await Promise.all([
      selectRenderer(
        query.get('renderer') || 'auto',
        (forceWebGL) => new T.WebGPURenderer({forceWebGL, antialias: true, alpha: false}),
      ),
      survey(),
      new T.TextureLoader().loadAsync(PHOTO),
      new T.TextureLoader().loadAsync(IR),
      elevations(),
      new T.TextureLoader().loadAsync(CORE),
      new T.TextureLoader().loadAsync(EAST),
      new T.TextureLoader().loadAsync(GROUNDS),
    ]);
  grounds.colorSpace = T.SRGBColorSpace;
  grounds.anisotropy = 12;
  ortho.colorSpace = T.SRGBColorSpace;
  ortho.anisotropy = 8;
  closeup.colorSpace = T.SRGBColorSpace;
  closeup.anisotropy = 12;
  const canvas = renderer.domElement;
  const view = createSceneView(new Map([[1, map]]));
  const session = openScene(bytes(SCENE_BYTES), {assets: [1]});
  const {scene, camera} = view;
  $('stage').append(canvas);
  let width,
    height,
    forest = null;
  function resize() {
    const ratio = query.has('capture')
      ? 1
      : Math.min(devicePixelRatio, 2048 / innerWidth, 1440 / innerHeight);
    width = Math.round(innerWidth * ratio);
    height = Math.round(innerHeight * ratio);
    renderer.setSize(width, height, false);
    camera.aspect = width / height;
  }
  function step(delta = 0, pointer, pick) {
    const frame = session.step({width, height, delta, pointer, pick});
    view.apply(frame.records);
    frame.commit();
    const before = time.value;
    time.value = view.get(4).position.x;
    // A seek must draw the same trees whatever came before it. So must the
    // start of a new loop, or a return after a long pause.
    if (pointer?.[0] >= 0 || Math.abs(time.value - before) > 1) forest?.cut();
    camera.rotateZ(view.get(36).position.x);
  }
  resize();
  step();
  const continuous = query.has('tour');
  const action = !continuous && !query.has('classic');
  const duration = action ? 60 : 136;
  if (!action) step(0, [-3, continuous ? 1 : 2]);
  $('seek').max = duration;
  const music = action && !query.has('capture') ? $('score') : null;
  if (music) {
    music.src = SCORE;
    $('sound').hidden = false;
    $('launch').hidden = query.has('pause') || query.has('t') || query.has('clean');
  }
  const cues = [
    [0, 'Freefall'],
    [7.5, 'The drop'],
    [13.125, 'Grand Avenue'],
    [20.625, '801 Grand'],
    [30, 'River dive'],
    [35.625, 'Des Moines River'],
    [46.875, 'Breakaway'],
    [50.625, 'Iowa State Capitol'],
  ];
  const state = view.get(4).position;
  const grain = grainMap(),
    sky = panorama();
  const {trees: treeMaterials, surfaces} = city(view, ortho, infrared, grain, sky, facades, closeup, photo, grounds);
  photo.anisotropy = 8;
  grand(view, photo, sky, grain, closeup);
  storefronts(view, grain, sky, photo, closeup);
  streetFurniture(view, grain);
  const wakes = bakeWakes(bridgePiers(view));
  bridgeConcrete(view);
  architecture(view, grain, sky);
  pedestrians(view, grain);
  const mirror = river(view, grain, wakes);
  const waterline = mirror.target;
  lighting(view, renderer, sky);
  const renderMode = query.get('render') || 'classic';
  const {contacts, scatter} = configureRender(view, renderer, sky, renderMode, surfaces, time);
  // ?cull=0 keeps the renderer's own culling of each whole batch. ?lod=1
  // adapts the detail of the trees that remain, so it needs culling.
  if (query.get('cull') !== '0')
    forest = cullForest(view, mirror.reflector, treeMaterials, query.get('lod') === '1');
  // Count every pass of a draw, including the nested reflection.
  renderer.info.autoReset = false;
  window.cityStats = () => {
    const {frameCalls, drawCalls, triangles} = renderer.info.render;
    return {
      renderMode,
      probes: surfaces.probes,
      taa: temporal?.stats,
      cull: !!forest,
      lod: !!forest?.lod,
      backend,
      ...(forest && {trees: forest.trees, ...forest.stats}),
      render: {calls: frameCalls, drawCalls, triangles},
    };
  };
  const pipeline = new T.RenderPipeline(renderer);
  const scenePass = pass(scene, camera);
  const color = scenePass.getTextureNode('output');
  const depth = scenePass.getTextureNode('depth');
  const occlusion = contacts ? contacts(depth, camera) : classicOcclusion(depth, camera);
  const glare = bloom(color, 0.17, 0.55, 1.02);
  const vignette = screenUV.sub(0.5).dot(screenUV.sub(0.5)).mul(-0.53).add(1.06);
  const surface = color.rgb.mul(occlusion);
  const radiance = scatter ? scatter(surface, camera, scenePass.getViewZNode()) : surface;
  // Meter the flight camera, never the mirror or fullscreen quad.
  const combined = radiance.add(glare.rgb.mul(scatter ? 0.65 : 1));
  const response = scatter ? cameraResponse(combined, camera, view.get(7).position.clone().normalize()) : combined;
  const exposed = response.mul(vignette);
  const film = exposed.mul(vec3(1.04, 1, 0.935)).add(vec3(0.003, 0.004, 0.007));
  pipeline.outputNode = vec4(film, 1);
  const temporal = query.get('taa') === '1'
    ? temporalPipeline(renderer, camera, film, scenePass.getViewZNode(), renderLibrary(temporalBytes, signatures))
    : null;
  let resetHistory = true;
  const draw = () => {
    waterline.position.y = mirrorLevel(camera.position);
    renderer.info.reset();
    if (temporal) temporal.render(state.x, resetHistory);
    else pipeline.render();
    resetHistory = false;
  };
  const clock = (s) => Math.floor(s / 60) + ':' + String(Math.floor(s % 60)).padStart(2, '0');
  $('end').textContent = clock(duration);
  function sync() {
    $('play').ariaLabel = state.y ? 'Play' : 'Pause';
    $('play').classList.toggle('paused', !!state.y);
    $('seek').value = state.x;
    $('seek').style.setProperty('--done', (100 * state.x) / duration + '%');
    $('time').textContent = clock(state.x);
    $('height').textContent = Math.round(camera.position.y) + ' M';
    $('chapter').textContent = action
      ? cues.findLast(([start]) => start <= state.x)[1]
      : !continuous
        ? [
            'Women of Achievement Bridge',
            'Center Street Dam',
            'Downtown',
            'Financial District',
            '801 Grand',
            'East Village',
            'Iowa State Capitol',
            'Capitol Hill',
          ][Math.floor(state.x / 17)]
        : state.x < 10
          ? 'Women of Achievement Bridge'
          : state.x < 32
            ? 'Des Moines River'
            : state.x < 49
              ? 'Downtown'
              : state.x < 75
                ? '801 Grand'
                : state.x < 94
                  ? 'East Village'
                  : state.x < 122
                    ? 'Iowa State Capitol'
                    : 'Capitol Hill';
    draw();
  }
  if (query.has('t')) step(0, [Number(query.get('t')), 0]);
  if (action || query.has('pause') || matchMedia('(prefers-reduced-motion: reduce)').matches)
    step(0, [-1, 0]);
  sync();
  status.textContent = backend.toUpperCase();
  document.body.classList.add('ready');
  if (query.has('capture')) {
    window.desMoinesBench = {renderer, view, backend};
    window.shoot = (t, raw = false, continued = false) => {
      resetHistory = !continued;
      step(0, [t, 0]);
      draw();
      return raw ? canvas : canvas.toDataURL('image/jpeg', 0.95).split(',')[1];
    };
    return;
  }
  let last, request, idleTimer;
  function showControls() {
    document.body.classList.remove('idle');
    clearTimeout(idleTimer);
    idleTimer = setTimeout(() => {
      if (!state.y && !document.querySelector('header :focus-visible, footer :focus-visible'))
        document.body.classList.add('idle');
    }, 3500);
  }
  for (const event of ['pointermove', 'pointerdown', 'keydown', 'focusin', 'focusout']) {
    addEventListener(event, showControls, {passive: true});
  }
  showControls();
  function frame(now) {
    request = 0;
    // Present the last seek on a fresh swap-chain image even when the
    // user pauses and scrubs within the same browser frame.
    if (state.y) {
      draw();
      return;
    }
    if (music && !music.paused) step(0, [-4, music.currentTime % duration]);
    else step(last ? (now - last) / 1000 : 0);
    last = now;
    sync();
    request = requestAnimationFrame(frame);
  }
  function command(pointer, pick) {
    if (pointer?.[0] >= 0 || pick) resetHistory = true;
    const wasPaused = state.y;
    step(0, pointer, pick);
    if (music) {
      if (pointer?.[0] >= 0 || !state.y) $('launch').hidden = true;
      if (pointer?.[0] >= 0 || (wasPaused && !state.y)) music.currentTime = state.x;
      if (state.y) music.pause();
      else if (wasPaused) {
        music.play().catch((error) => {
          if (error.name === 'AbortError') return;
          // Keep the silent flight available if the browser refuses audio.
          $('sound').disabled = true;
          $('sound').title = 'Audio unavailable';
          $('sound').setAttribute('aria-pressed', 'false');
          console.warn(error);
        });
      }
    }
    showControls();
    sync();
    if (!request) {
      last = 0;
      request = requestAnimationFrame(frame);
    }
  }
  if (!state.y) request = requestAnimationFrame(frame);
  $('play').onclick = () => command([-1, 0]);
  $('launch').onclick = () => $('play').click();
  if (music)
    $('sound').onclick = () => {
      music.muted = !music.muted;
      $('sound').setAttribute('aria-pressed', String(!music.muted));
      $('launch').textContent = music.muted ? '▶  Play muted' : '▶  Play with score';
    };
  $('seek').oninput = (e) => command([Number(e.target.value), 0]);
  $('full').onclick = () =>
    document.fullscreenElement
      ? document.exitFullscreen()
      : document.documentElement.requestFullscreen?.();
  $('hide').onclick = () => document.body.classList.toggle('clean');
  addEventListener('resize', () => {
    resize();
    command();
  });
  addEventListener('keydown', (e) => {
    if (e.key === 'h' || e.key === 'H') $('hide').click();
    if (e.key === 'm' || e.key === 'M') $('sound').click();
    if (e.code === 'Space') {
      e.preventDefault();
      $('play').click();
    }
    if (e.key === 'ArrowRight' || e.key === 'ArrowLeft') {
      e.preventDefault();
      command([(state.x + duration + (e.key === 'ArrowRight' ? 5 : -5)) % duration, 0]);
    }
  });
  let down;
  canvas.onpointerdown = (e) => {
    down = {x: e.clientX, y: e.clientY, look: state.z};
    canvas.setPointerCapture(e.pointerId);
  };
  canvas.onpointermove = (e) => {
    if (down && (state.z || Math.abs(e.clientX - down.x) > 3))
      command([-2, down.look + ((down.x - e.clientX) * 115) / innerWidth]);
  };
  canvas.onpointerup = (e) => {
    if (!down) return;
    if (
      document.body.classList.contains('clean') &&
      Math.hypot(e.clientX - down.x, e.clientY - down.y) < 4
    ) {
      document.body.classList.remove('clean');
    } else if (Math.hypot(e.clientX - down.x, e.clientY - down.y) < 4) {
      // Picks search the original batches, which the camera does not draw.
      if (forest) camera.layers.enable(treeLayers.source);
      const hit = view.pick((e.clientX * 2) / innerWidth - 1, 1 - (e.clientY * 2) / innerHeight);
      if (forest) camera.layers.disable(treeLayers.source);
      command(hit ? undefined : [-1, 0], hit);
    } else command([-2, 0]);
    down = null;
  };
  canvas.onpointercancel = () => {
    down = null;
    command([-2, 0]);
  };
}
start().catch((e) => {
  status.textContent = e.message;
  console.error(e);
});
