// Render the Kern scene with Three's common WebGPU / WebGL 2 node materials.
// All time-dependent inputs come from committed scene transforms and colors.
import * as T from 'three/webgpu';
import {planting} from './planting.mjs';
import {atan, normalWorld, cameraPosition, dot, float, hash, instanceIndex, mix, modelPosition, positionWorld as world, positionWorldDirection,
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

// Vehicles face +X. Each indexed surface has a single finish, assigned
// at its vertices so all four body shapes can share this shading model.
function fleet(view, sky, grain) {
  const {x,y,z} = positionGeometry;
  const glass = varying(float(vertexIndex.lessThan(40)));
  const variant = varying(hash(instanceIndex.add(127)));
  const eye = cameraPosition.sub(world).normalize();
  const rim = dot(normalWorld,eye).clamp().oneMinus().pow(4);
  // A cool sky and a thin, warmer horizon reflected in the clear coat.
  const elevation = reflectVector.y;
  const horizon = smoothstep(0,.17,elevation.sub(.12).abs()).oneMinus();
  const streaks = texture(grain,reflectVector.xz.mul(.074).add(world.xz.div(680))).r;
  const reflected = sky.mul(smoothstep(-.13,.58,elevation)).mul(.61)
    .add(sky.b.mul(horizon).mul(vec3(.69,.51,.36)))
    .mul(streaks.mul(.71).add(.60));
  // A dark dashboard under the windscreen and the sky reflected above.
  const windshield = smoothstep(.86,1.28,y);
  // The first six quads form two curved screens, three panels each.
  // Treat the joints as continuous glass, with a seal at the outer edges.
  const corner = vertexIndex.mod(4);
  const u = float(corner.equal(1).or(corner.equal(2)));
  const paneX = vertexIndex.lessThan(24).select(float(vertexIndex.div(4).mod(3)).add(u).div(3),u);
  const paneUV = varying(vec2(paneX,float(corner.greaterThanEqual(2))));
  const edge = paneUV.min(paneUV.oneMinus());
  const clear = smoothstep(.009,.028,edge.x).mul(smoothstep(.03,.075,edge.y));
  const glazing = reflected.mul(windshield.mul(.51).add(.055)).add(rim.mul(.18)).mul(clear);
  const clearcoat = reflected.mul(rim.mul(.58).add(.135));
  for (let id=20;id<24;id++) {
    const body = new T.MeshStandardNodeMaterial();
    const color = uniform(view.get(id).color);
    const factory = color.mul(variant.mul(.84).add(.22));
    const neutral = mix(vec3(.029,.036,.046),vec3(.45,.49,.51),variant.mul(2.5).pow(2));
    const paint = id===23 ? factory : variant.lessThan(.4).select(neutral,factory);
    const shade = smoothstep(.13,.66,y).mul(.56).add(.44);
    const pane = vec3(.012,.025,.035).mul(clear);
    body.colorNode = mix(paint.mul(shade),pane,glass);
    body.roughnessNode = mix(.27,.14,glass);
    body.metalnessNode = mix(.28,.08,glass);
    const reflection = mix(clearcoat,glazing,glass).mul(shade);
    body.emissiveNode = id===23 ? y.greaterThan(1.45).select(vec3(.96,.72,.32),reflection) : reflection;
    finish(view,id,body);
  }

  // See Coachwork.trim in vehicles.kern. The alloy pattern is evaluated
  // on each tyre face around its own axle, with no extra moving batches.
  const wheel = varying(float(vertexIndex.lessThan(64)));
  const plate = varying(float(vertexIndex.greaterThanEqual(64).and(vertexIndex.lessThan(72))));
  const bright = varying(float(vertexIndex.greaterThanEqual(72).and(vertexIndex.lessThan(104))));
  const axle = vec2(x.abs().sub(1.39),y.sub(.305));
  const radius = axle.length();
  const spokes = atan(axle.y,axle.x).mul(6).cos().mul(radius);
  const alloy = smoothstep(.012,.024,spokes.abs()).oneMinus()
    .max(smoothstep(.166,.186,radius)).max(smoothstep(.045,.063,radius).oneMinus())
    .mul(smoothstep(.196,.213,radius).oneMinus());
  const chrome = bright.max(wheel.mul(alloy));
  const rubber = vec3(.009,.011,.014);
  const trim = new T.MeshStandardNodeMaterial();
  const detail = mix(rubber,vec3(.44,.49,.57),chrome);
  const plateY = x.greaterThan(0).select(.378,.519);
  const ink = smoothstep(.022,.034,y.sub(plateY).abs()).oneMinus()
    .mul(smoothstep(.14,.17,z.abs()).oneMinus()).mul(z.mul(137).cos().mul(.32).add(.42));
  const enamel = vec3(.71,.70,.65).mul(ink.oneMinus());
  trim.colorNode = varying(float(vertexIndex.greaterThanEqual(464))).greaterThan(.5)
    .select(vec3(.004,.005,.008),mix(detail,enamel,plate));
  trim.roughnessNode = mix(.88,.24,chrome);
  trim.emissiveNode = chrome.mul(reflected.add(.08));
  finish(view,30,trim);

  const lenses = new T.MeshBasicNodeMaterial();
  const projector = smoothstep(.015,.077,z.abs().sub(.565).abs()).oneMinus();
  const front = mix(vec3(.65,.66,.58),vec3(1.4,1.25,1),projector);
  lenses.colorNode = x.greaterThan(0).select(front,vec3(.68,.009,.004).mul(projector.mul(.49).add(.83)));
  finish(view,25,lenses);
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
  Object.assign(shadow.camera,{near:-1300,far:1300});
  shadow.intensity = .88;
  shadow.radius = 1.4;
  const direction = new T.Vector3(), center = new T.Vector3();
  const lawns = [view.get(2554),view.get(2654)];
  const c = shadow.camera;
  let active;
  view.scene.onBeforeRender = (renderer,scene,camera)=>{
    if (camera!==view.camera) return;
    if (active!==renderer) {
      renderer.shadowMap.enabled = true;
      renderer.shadowMap.type = T.PCFShadowMap;
      active = renderer;
      shadow.needsUpdate = true;
    }
    const h = camera.position.y;
    for (const turf of lawns) turf.visible = h<92;
    // Focus the same map on the streets when zoomed in. Quantizing
    // the center avoids a shadow pass for each tiny movement of the eye.
    const radius = h<60 ? 152 : h<160 ? 460 : 1180;
    if (!direction.equals(sun.position)) {
      direction.copy(sun.position);
      shadow.updateMatrices(sun);
      shadow.needsUpdate = true;
    }
    let x = 0, y = 0;
    if (radius<1180) {
      camera.getWorldDirection(center);
      center.multiplyScalar(Math.min(radius*.42,h/Math.max(.1,-center.y)))
        .add(camera.position).applyMatrix4(c.matrixWorldInverse);
      x = Math.round(center.x/16)*16;
      y = Math.round(center.y/16)*16;
    }
    if (c.left!==x-radius || c.top!==y+radius) {
      Object.assign(c,{left:x-radius,right:x+radius,bottom:y-radius,top:y+radius});
      shadow.bias = -.00013*radius/1180;
      shadow.normalBias = .41*radius/1180;
      c.updateProjectionMatrix();
      shadow.needsUpdate = true;
    }
  };
  // Static massing casts shadows. Leave luminous panes and the moving
  // fleet out of the cached pass so the result never freezes a ghost car.
  for (let id=2000;id<2700;id++) {
    const mesh = view.get(id);
    if (!mesh) continue;
    mesh.castShadow = id>=2100 && [0,4,5,12,13,14,15,16,17,18,19,20,23,24,25,26,27,32,33,48,49,50,51,52,53].includes(id%100);
    mesh.receiveShadow = id!==2407;
  }
  for (let id=60;id<65;id++) view.get(id).receiveShadow = true;
}

export function paint(view, chunked = false) {
  view.scene.fog = new T.Fog(0,630,1910);
  view.scene.fog.color = view.get(1199).color;
  const sky = uniform(view.scene.fog.color);
  const sun = view.get(1201);
  daylight(view,sky,sun);
  const grain = grainMap();
  river(view,sky,sun,grain);
  facades(view,sky,grain);
  planting(view,grain,finish,chunked);
  fleet(view,sky,grain);
  for (const id of [24,26,27,28,29,1110,1111,1134]) {
    const m = view.get(id);
    m.emissive = m.color;
    m.emissiveIntensity = id<30 ? 1.65 : 0.66;
  }
}
