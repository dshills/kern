import * as T from 'three/webgpu';
import {pass, screenUV, vec2, vec3, vec4, uniform, texture, reflector, mix, smoothstep, fog, positionWorld as world, positionView, reflectVector, normalWorld} from 'three/tsl';
import {bloom} from 'three/addons/tsl/display/BloomNode.js';
import {openScene} from '../scene-session.mjs';
import {createSceneView} from '../scene-view.mjs';
import {selectRenderer} from '../renderer.mjs';
import {decode} from '../scene-host.mjs';

const status = document.querySelector('#status');
const query = new URLSearchParams(location.search);
const capture = query.has('capture');
const view = createSceneView();
const {scene, camera} = view;
const session = openScene(decode(SCENE_BYTES));
const travel = uniform(0), driver = uniform(0);

function asphalt() {
  // Two tileable noise bands give puddles and fine transverse ripples.
  const pixels = new Uint8Array(512 * 512 * 4);
  let n = 173;
  for (let i = 0; i < pixels.length; i++) {
    n = (Math.imul(1664525, n) + 1013904223) >>> 0;
    pixels[i] = n >>> 24;
  }
  const grain = new T.DataTexture(pixels, 512, 512);
  grain.wrapS = grain.wrapT = T.RepeatWrapping;
  grain.magFilter = T.LinearFilter;
  grain.minFilter = T.LinearMipmapLinearFilter;
  grain.generateMipmaps = grain.needsUpdate = true;
  const pos = vec2(world.x, world.z.sub(travel));
  const rough = texture(grain, pos.mul(vec2(.032, .125))).xy.sub(.5);
  const fine = texture(grain, pos.mul(vec2(.26, .5))).xy.sub(.5);
  const pool = texture(grain, pos.mul(vec2(.004, .0078125))).x;
  const mirror = reflector({resolutionScale: 0.75, bounces: false});
  mirror.target.rotation.x = -Math.PI / 2;
  scene.add(mirror.target);
  mirror.uvNode =
      screenUV.flipX().add(rough.add(fine.mul(.85)).mul(vec2(.013, .135)).mul(pool.add(.26)));
  const mat = new T.MeshBasicNodeMaterial();
  const wet = mix(.14, .7, smoothstep(.24, .7, pool.add(fine.x.mul(.72))));
  const road = mirror.rgb.mul(wet).add(vec3(.018, .026, .055).mul(fine.x.add(.65)));
  // Deep pools of reflected light under the wheel wells.
  const under = world.x.sub(driver).mul(.72).pow(2).add(world.z.sub(1.35).mul(.66).pow(2));
  mat.colorNode = road.mul(under.mul(2).clamp(.13, 1))
                      .add(vec3(.003, .23, .59).mul(under.mul(-1.9).exp()).mul(fine.x.add(.81)));
  view.get(32).material = mat;
}

function atmosphere() {
  // The sky is a surface in the Kern scene, well beyond the final towers.
  const p = world.xy.div(295);
  const r = p.sub(vec2(0, .258)).length();
  const sky = mix(vec3(1.35, .011, .092), vec3(.017, .014, .13), smoothstep(.0, .51, p.y));
  const glow = r.mul(-7.2).exp();
  const rim = smoothstep(.198, .199, r).oneMinus();
  const lines = smoothstep(.08, .36, p.y).mul(.75).add(.32);
  const phase = p.y.mul(38).fract().sub(.5).abs();
  const cuts = smoothstep(lines.mul(.5).sub(.026), lines.mul(.5).add(.026), phase).oneMinus();
  const sun = mix(vec3(2.9, .015, .18), vec3(3.8, 1.95, .3), smoothstep(.15, .48, p.y));
  const mat = new T.MeshBasicNodeMaterial();
  mat.fog = false;
  mat.colorNode = mix(sky.add(vec3(.82, .054, .012).mul(glow)), sun, rim.mul(cuts));
  view.get(33).material = mat;
  const depth = positionView.z.negate();
  const haze = mix(vec3(.034, .048, .226), vec3(.58, .039, .23), smoothstep(37, 228, depth));
  scene.fogNode = fog(haze, depth.mul(-.0098).exp().oneMinus().pow(1.57));
}

// Anisotropic light bands on the clear coat and tinted rear glass.
function lacquer() {
  const v = reflectVector;
  const sign = mix(vec3(.002, .56, 1.0), vec3(1.0, .002, .27), smoothstep(-.2, .2, v.x));
  const stripe = v.z.mul(13).add(world.z.sub(travel).mul(2 * Math.PI / 16)).sin().mul(.5).add(.5);
  const grazing = normalWorld.z.abs().oneMinus();
  const coat = sign.mul(v.x.abs().mul(.48).add(.06)).mul(stripe.pow(6).mul(.94).add(.15));
  for (const id of [12, 13]) {
    const original = view.get(id);
    const m = new T.MeshStandardNodeMaterial();
    m.color = original.color;
    m.roughness = id === 12 ? .48 : .27;
    m.metalness = id === 12 ? .94 : .49;
    m.emissiveNode = coat.mul(grazing.add(.22)).add(vec3(.08, .056, .26).mul(v.y.clamp().pow(4)));
    scene.traverse(item => {
      if (item.material === original) item.material = m;
    });
  }
}

async function signs() {
  const geo = view.get(1);
  const xyz = geo.attributes.position;
  const coords = [];
  for (let i = 0; i < xyz.count; i++) coords.push(xyz.getX(i) + .5, xyz.getY(i) + .5);
  geo.setAttribute('uv', new T.Float32BufferAttribute(coords, 2));
  for (const [id, vertical] of [[22, false], [23, true]]) {
    const c = document.createElement('canvas');
    c.width = vertical ? 192 : 768;
    c.height = vertical ? 768 : 236;
    const ctx = c.getContext('2d');
    ctx.fillStyle = '#060518';
    ctx.fillRect(0, 0, c.width, c.height);
    if (vertical) {
      ctx.strokeStyle = '#fd1076';
      ctx.lineWidth = 6;
      ctx.strokeRect(8, 8, 176, 752);
      ctx.fillStyle = '#ffc1e9';
      ctx.font = '900 132px sans-serif';
      ctx.textAlign = 'center';
      [...'電脳都市'].forEach((ch, i) => ctx.fillText(ch, 96, 163 + 174 * i));
    } else {
      const img = new Image();
      img.src = LOGO;
      await img.decode();
      ctx.drawImage(img, 30, 18, 708, 200);
    }
    const map = new T.CanvasTexture(c);
    map.colorSpace = T.SRGBColorSpace;
    const m = view.get(id);
    m.color.setScalar(0);
    m.emissiveMap = map;
    m.emissive.setScalar(vertical ? 2.15 : 1.4);
  }
}

async function start() {
  const {renderer, backend} = await selectRenderer(
      query.get('renderer') || 'auto',
      forceWebGL => new T.WebGPURenderer({forceWebGL, antialias: true, alpha: false}));
  const canvas = renderer.domElement;
  const width =
      capture ? window.innerWidth : Math.min(1920, Math.round(window.innerWidth * devicePixelRatio));
  const height = Math.round(width / 2.4);
  renderer.setSize(width, height, false);
  camera.aspect = width / height;
  document.querySelector('main').append(canvas);
  function step(delta, pick) {
    const frame = session.step({width, height, delta, pick});
    view.apply(frame.records);
    frame.commit();
    travel.value = view.get(51).position.z;
    driver.value = view.get(50).position.x;
  }
  step(0);
  for (const [id, level] of [
           [14, 2.8], [15, 3.1], [16, 3], [17, 8], [18, 4], [19, 2.1], [20, .62], [21, .82], [25, 4]]) {
    const m = view.get(id);
    m.emissive.copy(m.color).multiplyScalar(level);
  }
  const rain = view.get(70);
  rain.transparent = true;
  rain.opacity = .18;
  rain.depthWrite = false;
  rain.blending = T.AdditiveBlending;
  view.get(71).raycast = () => {};
  atmosphere();
  lacquer();
  asphalt();
  await signs();
  const pipeline = new T.RenderPipeline(renderer);
  const color = pass(scene, camera).getTextureNode('output');
  const light = color.rgb.add(bloom(color, .27, .29, .55).rgb);
  const vignette = screenUV.sub(.5).length().pow(2).mul(-.91).add(1.07);
  const exposed = light.mul(vignette);
  pipeline.outputNode = vec4(exposed.div(exposed.add(.64)).pow(1.68), 1);
  const render = () => pipeline.render();
  render();
  status.textContent = backend.toUpperCase() + ' / wasm32';
  if (capture) {
    window.shoot = dt => {
      if (dt) step(dt);
      render();
      return canvas.toDataURL('image/png').split(',')[1];
    };
    return;
  }
  const play = document.querySelector('#play');
  let paused = matchMedia('(prefers-reduced-motion: reduce)').matches;
  let last = 0, pending = 0;
  function frame(now) {
    if (paused) return;
    step(last ? Math.min(.1, (now - last) / 1000) : 0);
    last = now;
    render();
    pending = requestAnimationFrame(frame);
  }
  function sync() {
    play.textContent = paused ? 'Play' : 'Pause';
    if (paused)
      cancelAnimationFrame(pending);
    else {
      last = 0;
      pending = requestAnimationFrame(frame);
    }
  }
  play.onclick = () => {
    paused = !paused;
    sync();
  };
  canvas.onclick = e => {
    const b = canvas.getBoundingClientRect();
    const hit =
        view.pick((e.clientX - b.left) * 2 / b.width - 1, 1 - (e.clientY - b.top) * 2 / b.height);
    if (hit.id) {
      step(0, hit);
      render();
    }
  };
  sync();
}
start().catch(e => {
  status.textContent = 'Error: ' + e.message;
  console.error(e);
});
