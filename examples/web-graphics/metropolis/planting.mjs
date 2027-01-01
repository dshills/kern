// Small, repeatable cutout textures. Kern supplies the branch structure,
// placement and orientation of every leaf cluster and tuft.
import * as T from 'three/webgpu';
import {cameraPosition, cameraViewMatrix, float, hash, instanceIndex, mix, normalViewGeometry,
  positionGeometry as local, positionWorld as world, smoothstep, texture,
  transformNormalByViewMatrix, uniform, varying, vec2, vec3, vertexIndex} from 'three/tsl';

function cutout(width, height, draw) {
  const canvas = document.createElement('canvas');
  canvas.width = width;
  canvas.height = height;
  const ctx = canvas.getContext('2d');
  let seed = 86297;
  const random = ()=>((seed = (Math.imul(seed,1664525)+1013904223)>>>0)/4294967296);
  draw(ctx,random);
  return new T.CanvasTexture(canvas);
}

// Red holds brightness, alpha describes the outline. Paint the twigs
// first, then groups of leaves that get smaller toward the outside.
function leaves(ctx, random) {
  const sprigs = [];
  function twig(x,y,a,length,depth) {
    const u = x+Math.sin(a)*length, v = y-Math.cos(a)*length;
    ctx.beginPath();
    ctx.moveTo(x,y);
    ctx.lineTo(u,v);
    ctx.strokeStyle = '#422c16';
    ctx.lineWidth = .65+depth*.58;
    ctx.stroke();
    if (depth<3) sprigs.push([u,v,a,depth]);
    if (!depth) return;
    for (const side of [-1,0,1]) {
      const spread = side*(.39+random()*.66)+(random()-.5)*.45;
      twig(u,v,a+spread,length*(.52+random()*.32),depth-1);
    }
  }
  for (const a of [-.93,-.47,0,.51,.96]) twig(128,216,a,50+random()*18,3);
  for (const [x,y,a,d] of sprigs) {
    const brightness = random()*.44+.33+(220-y)*.0012;
    for (let i=0;i<7;i++) {
      const size = 2.9+random()*3.6+d;
      const r = Math.floor(Math.min(255,255*(brightness+random()*.3)));
      ctx.fillStyle = 'rgb('+r+',0,0)';
      ctx.beginPath();
      ctx.ellipse(x+(random()-.5)*34,y+(random()-.5)*26,
        size*.49,size,a+random()*2.4-1.2,0,Math.PI*2);
      ctx.fill();
    }
  }
}

function blades(ctx, random) {
  for (let i=0;i<145;i++) {
    const x = random()*256;
    const tip = x+random()*34-13, y = 126-random()*103*(.6+Math.sin(x/81)*.4);
    ctx.fillStyle = 'rgb('+Math.floor(90+random()*165)+',0,0)';
    ctx.beginPath();
    ctx.moveTo(x-2,128);
    ctx.quadraticCurveTo(x-3,y+18,tip,y);
    ctx.lineTo(x+2,128);
    ctx.fill();
  }
}

// Quads arrive with the two lower vertices first. Bake the coordinates
// into a varying so instanced leaves need no additional attribute uploads.
function stripUV() {
  const corner = vertexIndex.mod(4);
  return varying(vec2(float(corner.equal(1).or(corner.equal(2))),float(corner.greaterThanEqual(2))));
}

function cutoutMaterial(sample) {
  const m = new T.MeshStandardNodeMaterial();
  m.side = T.DoubleSide;
  m.roughness = .95;
  m.alphaTest = .34;
  m.opacityNode = sample.a;
  return m;
}

export function planting(view, grain, finish, chunked) {
  // A culled chunk starts at instance zero. Add its offset in the full
  // batch, so every tree keeps its color whichever mesh draws it.
  const tree = chunked ? instanceIndex.add(uniform(0,'uint').onObjectUpdate(({object})=>object.userData.first ?? 0)) : instanceIndex;
  const canopy = cutout(256,256,leaves), turf = cutout(256,128,blades);
  const uv = stripUV();
  const leaf = texture(canopy,uv), blade = texture(turf,uv);
  const variation = varying(hash(tree.add(811)));
  const cluster = varying(hash(vertexIndex.div(4).add(tree.mul(151))));
  const up = transformNormalByViewMatrix(vec3(0,1,0),cameraViewMatrix);
  const height = smoothstep(.27,1,local.y);
  const flecks = texture(grain,world.xz.add(world.y).div(17)).x;
  const greens = [vec3(.066,.19,.046),vec3(.196,.31,.065),vec3(.465,.233,.042)];
  for (let i=0;i<3;i++) {
    const tone = greens[i].mul(variation.mul(.46).add(.75));
    const m = cutoutMaterial(leaf);
    m.colorNode = tone.mul(leaf.r.mul(1.4).add(.16))
      .mul(cluster.mul(.47).add(.73)).mul(height.mul(.92).add(.48));
    m.maskShadowNode = leaf.a.greaterThan(.41);
    m.normalNode = normalViewGeometry.add(up.mul(1.2)).normalize();
    m.emissiveNode = tone.mul(height).mul(.09);
    finish(view,1125+i,m,i===0 ? ()=>canopy.dispose() : undefined);

    const inner = new T.MeshStandardNodeMaterial();
    inner.colorNode = tone.mul(height.mul(.41).add(.23)).mul(flecks.add(.54));
    finish(view,1151+i,inner);
  }

  const trunk = new T.MeshStandardNodeMaterial();
  const bark = texture(grain,world.xz.mul(1.1).add(world.y.mul(.08)).div(6)).rg;
  trunk.colorNode = vec3(.106,.068,.042).mul(bark.x.add(bark.y).mul(.74).add(.24));
  finish(view,1148,trunk);

  const contact = new T.MeshBasicNodeMaterial();
  contact.transparent = true;
  contact.depthWrite = false;
  contact.colorNode = vec3(.006,.011,.006);
  contact.opacityNode = smoothstep(.02,.45,local.xz.length()).oneMinus().mul(.68);
  finish(view,1135,contact);

  // Keep ground colour and tuft roots continuous across the whole park.
  // Mip-filtered detail and broad damp/dry patches survive different zooms.
  const damp = texture(grain,world.xz.div(1230)).x;
  const worn = texture(grain,world.xz.div(230)).y;
  const grit = texture(grain,world.xz.div(8)).z;
  const cover = mix(vec3(.196,.25,.051),vec3(.034,.150,.024),damp.mul(.68).add(worn.mul(.32)))
    .mul(flecks.mul(.41).add(grit.mul(.86)).add(.35));
  const mown = new T.MeshStandardNodeMaterial();
  const edge = smoothstep(.46,.50,local.x.abs().max(local.z.abs()).add(worn.mul(.035)).sub(.0175));
  mown.colorNode = mix(cover,vec3(.13,.10,.05),edge.mul(.6));
  finish(view,1122,mown);
  const border = new T.MeshStandardNodeMaterial();
  border.colorNode = cover.mul(.72);
  finish(view,1121,border);

  const grass = cutoutMaterial(blade);
  grass.normalNode = up;
  grass.colorNode = cover.mul(blade.r.mul(.73).add(.64)).mul(uv.y.mul(1.38).add(.53));
  grass.opacityNode = blade.a.mul(smoothstep(35,90,cameraPosition.sub(world).length()).oneMinus());
  finish(view,1154,grass,()=>turf.dispose());
}
