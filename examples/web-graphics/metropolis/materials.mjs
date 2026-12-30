// Render the Kern scene with Three's common WebGPU / WebGL 2 node materials.
// All time-dependent inputs come from committed scene transforms and colors.
import * as T from 'three/webgpu';
import {cameraPosition, dot, float, hash, instanceIndex, mix, modelPosition, positionWorld as world, positionWorldDirection,
  positionGeometry, reflectVector, reflector, screenUV, smoothstep, texture, uniform, varying, vec2, vec3, vertexIndex} from 'three/tsl';

function grainMap() {
  const data = new Uint8Array(256*256*4);
  let state = 921;
  for (let i=0; i<data.length; i++) {
    state = (Math.imul(state,1664525) + 1013904223) >>> 0;
    data[i] = state >>> 24;
  }
  const grain = new T.DataTexture(data,256,256);
  grain.wrapS = grain.wrapT = T.RepeatWrapping;
  grain.magFilter = T.LinearFilter;
  grain.minFilter = T.LinearMipmapLinearFilter;
  grain.generateMipmaps = grain.needsUpdate = true;
  return grain;
}

// The registry owns the original finish and disposes it with the session.
// Tie the additional GPU resources to that same lifetime across device loss.
function finish(view, id, material, cleanup) {
  const original = view.get(id);
  view.scene.traverse(node=>{
    if (node.material===original) node.material = material;
  });
  original.addEventListener('dispose',()=>{
    cleanup?.();
    material.dispose();
  });
}

function river(view, sky, sun, grain) {
  const surface = view.get(2407);
  const box = new T.Matrix4();
  surface.getMatrixAt(0,box);
  // Leave the reflector on per-render updates. A paused camera jump can
  // share an animation frame with setup and still needs a fresh reflection.
  const mirror = reflector({resolutionScale:0.5});
  mirror.target.rotation.x = -Math.PI/2;
  mirror.target.position.y = box.elements[13] + box.elements[5]/2;
  view.scene.add(mirror.target);

  // Two oblique trains of short waves ride a broader swell. Integer ratios
  // make all samples meet at the 256 m wrap of the Kern current.
  const current = modelPosition.z;
  const swell = texture(grain,vec2(world.x.mul(.15),world.z.mul(.5).sub(current)).div(256)).xy.sub(.5);
  const cross = texture(grain,vec2(world.x.mul(.48).add(current),
    world.z.mul(2).add(world.x.mul(.56)).sub(current)).div(256)).zw.sub(.5);
  const ripples = texture(grain,vec2(world.x.mul(.84).sub(current),
    world.z.mul(6).sub(world.x.mul(1.2)).sub(current.mul(4))).div(256)).xy.sub(.5);
  const slope = swell.mul(.47).add(cross).add(ripples.mul(.75));
  const eye = cameraPosition.sub(world).normalize();
  const normal = vec3(slope.x.mul(.069),1,slope.y.mul(.115)).normalize();
  const grazing = dot(eye,normal).clamp().oneMinus().pow(3);
  mirror.uvNode = screenUV.flipX().add(slope.mul(vec2(.009,.044)));

  const edge = smoothstep(29,42,world.x.abs().add(swell.x.mul(2)));
  const deep = uniform(view.get(1107).color), shallow = uniform(view.get(1108).color);
  const scatter = mix(deep,shallow,edge).mul(sky.b.mul(1.35).add(.24));
  const sheen = mix(.32,.9,grazing);
  const glint = dot(normal,eye.add(uniform(sun.position).normalize()).normalize()).clamp().pow(290);
  const water = new T.MeshBasicNodeMaterial();
  water.colorNode = mix(scatter,mirror.rgb,sheen)
    .add(glint.mul(uniform(sun.color)).mul(1.2)).add(slope.y.mul(.008));
  finish(view,1107,water,()=>{
    grain.dispose();
    mirror.dispose();
    mirror.target.removeFromParent();
  });
}

// The geometry is authored in vehicle coordinates, with +X at the nose.
// Shade all 2,048 sets of trim and lamps without another matrix stream.
function fleet(view, sky) {
  const {x,y,z} = positionGeometry;
  const chrome = z.abs().greaterThan(1.02).or(x.abs().greaterThan(2.16).and(y.lessThan(.5)));
  const glass = y.greaterThan(.8);
  const trim = new T.MeshStandardNodeMaterial();
  const rubber = vec3(.009,.012,.019);
  trim.colorNode = y.lessThan(0).select(vec3(.004,.006,.01),
    glass.select(vec3(.014,.037,.059),chrome.select(vec3(.53,.61,.71),rubber)));
  trim.roughnessNode = glass.or(chrome).select(.21,.92);
  trim.emissiveNode = glass.select(sky.mul(smoothstep(-.22,.85,reflectVector.y)).mul(.52),vec3(0));
  finish(view,30,trim);

  const lenses = new T.MeshBasicNodeMaterial();
  lenses.colorNode = x.greaterThan(0).select(vec3(1,.91,.63),vec3(1,.009,.002));
  finish(view,25,lenses);

  for (let id=20;id<24;id++) {
    const paint = view.get(id);
    paint.metalness = .23;
    paint.roughness = .25;
  }
}

function facades(view, sky, grain) {
  // Each Kern window is a quad with its lower edge first. Keep the tint
  // stable per room and let the upper edge pick up more light.
  const room = varying(hash(vertexIndex.div(4).add(instanceIndex.mul(257))));
  const height = varying(float(vertexIndex.mod(4).greaterThanEqual(2)));
  const light = room.mul(.52).add(.58).mul(height.mul(.35).add(.76));
  const reflected = sky.mul(smoothstep(-.35,.6,reflectVector.y)).mul(.32);
  for (const id of [1128,1129,1130,1131]) {
    const original = view.get(id);
    const glass = new T.MeshStandardNodeMaterial();
    const tint = uniform(original.color).mul(light);
    glass.colorNode = tint;
    glass.roughness = original.roughness;
    glass.emissiveNode = id%2 ? tint.mul(.73) : reflected.mul(light);
    finish(view,id,glass);
  }

  // Oblique world coordinates keep the texture continuous around corners
  // without stretching it on the taller buildings. Mips soften distant grain.
  const uv = world.xz.add(world.y.mul(vec2(.47,.89)));
  const fine = texture(grain,uv.div(36)).x.sub(.5).mul(.24);
  const broad = texture(grain,uv.div(730)).z.sub(.5).mul(.15);
  const stone = fine.add(broad).add(1).mul(mix(.64,1,smoothstep(0,9,world.y)));
  for (const id of [1100,1103,1104,1105,1112,1113,1114,1118,1119,1120,1132]) {
    const original = view.get(id);
    const wall = new T.MeshStandardNodeMaterial();
    wall.colorNode = uniform(original.color).mul(stone);
    wall.roughness = original.roughness;
    finish(view,id,wall);
  }
}

function daylight(view, sky, sun) {
  const altitude = positionWorldDirection.y.clamp();
  const sunset = uniform(sun.color).mul(sky.b).mul(.67);
  const horizon = sky.add(sunset);
  view.scene.backgroundNode = mix(horizon,sky.mul(vec3(.25,.45,.82)),smoothstep(0,.52,altitude));
  // A single cached orthographic shadow covers the 1.8 km grid. The light
  // stays on the unit sphere as specified by the scene protocol.
  const shadow = sun.shadow;
  sun.castShadow = true;
  shadow.autoUpdate = false;
  shadow.mapSize.set(2048,2048);
  Object.assign(shadow.camera,{left:-1180,right:1180,top:995,bottom:-995,near:-1300,far:1300});
  shadow.camera.updateProjectionMatrix();
  shadow.bias = -.00015;
  shadow.normalBias = .38;
  shadow.intensity = .78;
  shadow.radius = 1.4;
  const direction = new T.Vector3();
  let active;
  view.scene.onBeforeRender = renderer=>{
    if (active!==renderer) {
      renderer.shadowMap.enabled = true;
      renderer.shadowMap.type = T.PCFShadowMap;
      active = renderer;
      shadow.needsUpdate = true;
    }
    if (!direction.equals(sun.position)) {
      direction.copy(sun.position);
      shadow.needsUpdate = true;
    }
  };
  // Static massing casts shadows. Leave luminous panes and the moving
  // fleet out of the cached pass so the result never freezes a ghost car.
  for (let id=2000;id<2700;id++) {
    const mesh = view.get(id);
    if (!mesh) continue;
    mesh.castShadow = id>=2100 && [0,4,5,12,13,14,15,16,17,18,19,20,23,24,25,26,27,32,33].includes(id%100);
    mesh.receiveShadow = id!==2407;
  }
  for (let id=60;id<65;id++) view.get(id).receiveShadow = true;
}

export function paint(view) {
  view.scene.fog = new T.Fog(0,630,1910);
  view.scene.fog.color = view.get(1199).color;
  const sky = uniform(view.scene.fog.color);
  const sun = view.get(1201);
  daylight(view,sky,sun);
  const grain = grainMap();
  river(view,sky,sun,grain);
  facades(view,sky,grain);
  fleet(view,sky);
  for (const id of [24,26,27,28,29,1110,1111,1134]) {
    const m = view.get(id);
    m.emissive = m.color;
    m.emissiveIntensity = id<30 ? 1.65 : 0.66;
  }
}
