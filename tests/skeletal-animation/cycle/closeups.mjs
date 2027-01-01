// Cameras that follow one joint of the doe. Each joint is the centre of a
// ring of the deformed coat, so the view follows the skin that is drawn.
const GRADE = .08, COAT = 10, DARK = 12, HOOF = 244;

// Ring numbers are rows of front and rear in anatomy/anatomy.kern, span is
// the height of the view in metres. The link is the segment whose turning is
// reported: below a shoulder, knee or hock and above a fetlock. A shoulder is
// a pivot on the trunk, so it turns without travelling.
const joints = {
  'shoulder': {leg:'fore', ring:3, link:[3,7], span:.8},
  'knee': {leg:'fore', ring:12, link:[12,17], span:.5},
  'hock': {leg:'hind', ring:13, link:[13,19], span:.5},
  'fore-hoof': {leg:'fore', ring:17, link:[12,17], span:.4, ground:true},
  'hind-hoof': {leg:'hind', ring:19, link:[13,19], span:.4, ground:true},
};
const sides = {left:-1, right:1};
export const closeups = Object.entries(joints).flatMap(([joint,spec]) =>
  Object.entries(sides).map(([side,sign]) => ({name:`${joint}-${side}`,sign,...spec})));

const ground = z => -GRADE*z;

// Every leg is a separate shell: two poles and rings of 24 vertices. Find the
// first vertex of each by its size and side instead of trusting an offset.
let legs;
function findLegs({vertices,indices,stride}) {
  const parent = Uint32Array.from({length:vertices.length/stride},(_,i) => i);
  const root = i => { while (parent[i]!==i) i = parent[i] = parent[parent[i]]; return i; };
  for (let i = 0; i < indices.length; i += 3) for (const k of [1,2]) {
    const a = root(indices[i]), b = root(indices[i+k]);
    parent[Math.max(a,b)] = Math.min(a,b);
  }
  const sizes = new Map();
  parent.forEach((_,i) => sizes.set(root(i),(sizes.get(root(i)) ?? 0)+1));
  const found = {};
  for (const [leg,rings] of [['fore',20],['hind',22]]) {
    for (const [first,size] of sizes) if (size===2+24*rings) {
      const key = leg+(vertices[first*stride]<0 ? -1 : 1);
      if (found[key]!==undefined) throw Error('Two shells for '+key);
      found[key] = first;
    }
  }
  if (Object.keys(found).length!==4) throw Error('Expected four leg shells');
  return found;
}

function centre({vertices,stride}, first, count, actor) {
  const sum = [0,0,0];
  for (let i = first; i < first+count; i++) for (let k = 0; k < 3; k++) sum[k] += vertices[i*stride+k];
  return sum.map((x,k) => x/count+actor[k]);
}

// The joint in world space, the turn of its link, and the lowest hoof vertex above the slope in mm.
export function track(registry, view) {
  const coat = registry.objects.get(COAT), dark = registry.objects.get(DARK);
  const actor = registry.objects.get(1).transform.translation;
  legs ??= findLegs(coat);
  const ring = n => centre(coat,legs[view.leg+view.sign]+1+24*(n-1),24,actor);
  const at = ring(view.ring), [upper,lower] = view.link.map(ring);
  // Degrees from straight down in the plane of travel, positive forward.
  const angle = Math.atan2(upper[2]-lower[2],upper[1]-lower[1])*180/Math.PI;
  // limbs are dressed in the order fore left, fore right, hind left, hind right.
  const hoof = HOOF*((view.leg==='hind' ? 2 : 0)+(view.sign>0 ? 1 : 0));
  if (Math.abs(centre(dark,hoof,HOOF,actor)[0]-at[0])>.1) throw Error('Wrong hoof for '+view.name);
  let sole = Infinity;
  for (let i = hoof; i < hoof+HOOF; i++) {
    const y = dark.vertices[i*dark.stride+1]+actor[1], z = dark.vertices[i*dark.stride+2]+actor[2];
    sole = Math.min(sole,1000*(y-ground(z)));
  }
  return {at,angle,sole};
}

export function closeCamera(camera, {at}, {sign,span,ground:level}) {
  const target = level ? [at[0],ground(at[2])+.14,at[2]-.02] : at;
  const distance = span/(2*Math.tan(camera.fov/2));
  return {...camera,target,eye:[target[0]+sign*distance,target[1]+.05*distance,target[2]-.12*distance]};
}

// Draw the grade beside the outer edge of the hoof with a tick every 50 mm.
// Ticks are fixed in the world and numbered in centimetres of -Z, so a planted
// hoof keeps its place against them while the camera moves.
export function drawSlope(ctx, matrix, {at}, {sign}, col, row, width, height) {
  const x = at[0]+sign*.03;
  const point = (z,up=0) => {
    const p = [x,ground(z)+up,z,1];
    const [cx,cy,,w] = [0,1,2,3].map(r => p.reduce((sum,v,c) => sum+matrix[4*c+r]*v,0));
    return [col+width*(cx/w+1)/2,row+height*(1-cy/w)/2];
  };
  ctx.save();
  ctx.beginPath();
  ctx.rect(col,row,width,height);
  ctx.clip();
  ctx.strokeStyle = ctx.fillStyle = '#00e5ff';
  ctx.lineWidth = 2;
  ctx.beginPath();
  ctx.moveTo(...point(at[2]-1));
  ctx.lineTo(...point(at[2]+1));
  const middle = Math.round(at[2]*20);
  for (let i = middle-10; i <= middle+10; i++) {
    ctx.moveTo(...point(i/20));
    ctx.lineTo(...point(i/20,i%2 ? -.008 : -.015));
    if (i%2===0) { const [px,py] = point(i/20,-.032); ctx.fillText(String(-i*5),px-14,py); }
  }
  ctx.stroke();
  ctx.restore();
}
