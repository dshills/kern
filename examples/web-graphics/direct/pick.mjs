// Ray picking for a committed scene registry, without a renderer. Matches
// scene-view.mjs: inclusive clip planes, front faces only, then the nearest
// hit, the lowest ID and the lowest instance.
//
// One deliberate difference: Three.js first tests a sphere that is too small
// for a sheared object (a rotation under a nonuniform scale) and can miss its
// corners. The direct renderer draws them, so they can be picked here.
import {posedBounds} from './palette-bounds.mjs';
import {cross, identity, local, multiply} from './scene.mjs';

const NONE = 0xffffffff;
const unit = v => {
  const length = Math.sqrt(v[0]*v[0] + v[1]*v[1] + v[2]*v[2]) || 1;
  return v.map(x => x / length);
};

// Scratch space. An instance or a triangle must not allocate.
const placed = new Float64Array(16), inverse = new Float64Array(16);
const origin = new Float64Array(3), direction = new Float64Array(3);
const blend = new Float64Array(12);
let posed = new Float32Array(0); // grows to the largest skin picked

// Geometry records are immutable, and replacing a geometry makes a new one.
const boxes = new WeakMap();
function bounds(geometry) {
  let box = boxes.get(geometry);
  if (box) return box;
  box = [Infinity, Infinity, Infinity, -Infinity, -Infinity, -Infinity];
  const {vertices, stride} = geometry;
  for (let i = 0; i < vertices.length; i += stride) for (let k = 0; k < 3; k++) {
    box[k] = Math.min(box[k], vertices[i+k]);
    box[k+3] = Math.max(box[k+3], vertices[i+k]);
  }
  boxes.set(geometry, box);
  return box;
}

function cameraRay({eye, target, fov, near, far}, aspect, x, y) {
  const back = unit(eye.map((v, i) => v - target[i]));
  const right = unit([back[2], 0, -back[0]]), up = cross(back, right);
  const h = Math.tan(fov/2), dx = x*h*aspect, dy = y*h;
  const toward = unit(back.map((v, i) => right[i]*dx + up[i]*dy - v));
  // Clip planes measure axial depth, hits measure distance along the ray.
  const cosine = -(toward[0]*back[0] + toward[1]*back[1] + toward[2]*back[2]);
  // These limits are a little loose, since rounding them would lose hits
  // exactly on a plane. Keep them strict when a single f32 step at the plane
  // is comparable to the error from subtracting the eye position.
  const moved = Math.sqrt(eye[0]*eye[0] + eye[1]*eye[1] + eye[2]*eye[2]);
  const floor = 8 * Number.EPSILON * moved;
  return {eye, toward, cosine, near, far, moved,
    from: near * (floor >= near * 2**-25 ? 1 : 1 - 2**-24) / cosine,
    to: far * (floor >= far * 2**-25 ? 1 : 1 + 2**-24) / cosine};
}

// Forgive the f64 roundoff of a hit, but no more than half an f32 step.
function clipped({cosine, near, far, moved, from, to}, distance) {
  if (!(distance >= from && distance <= to)) return true;
  const depth = distance * cosine, roundoff = 8 * Number.EPSILON * (moved + distance);
  return near - depth > Math.min(roundoff, near * 2**-25) ||
    depth - far > Math.min(roundoff, far * 2**-25);
}

// Moves the ray into the space of an affine matrix. False if it is singular.
function toLocal(m, {eye, toward}) {
  const a = m[0], b = m[1], c = m[2], d = m[4], e = m[5], f = m[6], g = m[8], h = m[9], i = m[10];
  const det = (a*e - b*d)*i - (a*f - c*d)*h + (b*f - c*e)*g;
  if (det === 0) return false;
  const s = 1 / det, n = inverse;
  n[0] = (e*i - f*h)*s; n[4] = (f*g - d*i)*s; n[8] = (d*h - e*g)*s;
  n[1] = (c*h - b*i)*s; n[5] = (a*i - c*g)*s; n[9] = (b*g - a*h)*s;
  n[2] = (b*f - c*e)*s; n[6] = (c*d - a*f)*s; n[10] = (a*e - b*d)*s;
  const x = eye[0] - m[12], y = eye[1] - m[13], z = eye[2] - m[14];
  for (let k = 0; k < 3; k++) {
    origin[k] = n[k]*x + n[k+4]*y + n[k+8]*z;
    direction[k] = n[k]*toward[0] + n[k+4]*toward[1] + n[k+8]*toward[2];
  }
  const length = Math.sqrt(direction[0]**2 + direction[1]**2 + direction[2]**2);
  for (let k = 0; k < 3; k++) direction[k] /= length;
  return length > 0;
}

function meetsBox(min, max = min, offset = 3) {
  let enter = 0, leave = Infinity;
  for (let k = 0; k < 3; k++) {
    const scale = 1 / direction[k];
    const a = (min[k] - origin[k]) * scale, b = (max[k+offset] - origin[k]) * scale;
    // A ray within a face gives NaN, which must not narrow the interval.
    const first = scale < 0 ? b : a, last = scale < 0 ? a : b;
    if (first > enter) enter = first;
    if (last < leave) leave = last;
  }
  return enter <= leave;
}

// Poses the positions of a PAL1 skin, with the blend and the f32 results of
// std/skin. The result is scratch, valid until the next call. Nothing is kept
// between picks, so a pose cannot go stale.
function pose({vertices, stride}, {vertexCount, joints, weights}, {rows}) {
  if (posed.length < 3*vertexCount) posed = new Float32Array(3*vertexCount);
  for (let v = 0; v < vertexCount; v++) {
    // The registry's weights were narrowed after their division by the sum.
    let sum = 0;
    for (let i = 4*v; i < 4*v+4; i++) sum += weights[i];
    blend.fill(0);
    // Active lanes come first. The rest are zero.
    for (let i = 4*v; i < 4*v+4 && weights[i] > 0; i++) {
      const w = weights[i]/sum, joint = 12*joints[i];
      for (let k = 0; k < 12; k++) blend[k] += rows[joint+k]*w;
    }
    const at = v*stride, x = vertices[at], y = vertices[at+1], z = vertices[at+2];
    for (let k = 0; k < 3; k++) {
      posed[3*v+k] = blend[4*k]*x + blend[4*k+1]*y + blend[4*k+2]*z + blend[4*k+3];
    }
  }
  return posed;
}

// The distance to the nearest visible front face, or Infinity. This is the
// watertight test of Woop, Benthin and Wald (JCGT 2013): adjacent triangles
// evaluate a shared edge identically, so no ray slips between them.
function nearestFace(geometry, m, ray, skin, palette) {
  if (!toLocal(m, ray)) return Infinity;
  if (skin) {
    const {min,max} = posedBounds(skin,geometry,palette);
    if (!meetsBox(min,max,0)) return Infinity;
  } else if (!meetsBox(bounds(geometry))) return Infinity;
  const vertices = skin ? pose(geometry, skin, palette) : geometry.vertices;
  const stride = skin ? 3 : geometry.stride, {indices} = geometry, {eye} = ray;
  const ax = Math.abs(direction[0]), ay = Math.abs(direction[1]), az = Math.abs(direction[2]);
  // Shear along the longest axis of the ray. A swap preserves the winding.
  const kz = ax >= ay && ax >= az ? 0 : ay >= az ? 1 : 2;
  const flip = direction[kz] < 0;
  const kx = (kz + (flip ? 2 : 1)) % 3, ky = (kz + (flip ? 1 : 2)) % 3;
  const sx = direction[kx]/direction[kz], sy = direction[ky]/direction[kz], sz = 1/direction[kz];
  const ox = origin[kx], oy = origin[ky], oz = origin[kz];
  let nearest = Infinity;
  for (let i = 0; i < indices.length; i += 3) {
    const a = indices[i]*stride, b = indices[i+1]*stride, c = indices[i+2]*stride;
    const az = vertices[a+kz] - oz, bz = vertices[b+kz] - oz, cz = vertices[c+kz] - oz;
    const ax = vertices[a+kx] - ox - sx*az, ay = vertices[a+ky] - oy - sy*az;
    const bx = vertices[b+kx] - ox - sx*bz, by = vertices[b+ky] - oy - sy*bz;
    const cx = vertices[c+kx] - ox - sx*cz, cy = vertices[c+ky] - oy - sy*cz;
    const u = cx*by - cy*bx, v = ax*cy - ay*cx, w = bx*ay - by*ax;
    if (u < 0 || v < 0 || w < 0) continue;
    const det = u + v + w;
    if (det === 0) continue;
    const t = sz * (u*az + v*bz + w*cz) / det;
    if (!(t >= 0)) continue;
    // Nonuniform scales change lengths, so measure the hit in the world.
    const x = origin[0] + direction[0]*t, y = origin[1] + direction[1]*t, z = origin[2] + direction[2]*t;
    const dx = m[0]*x + m[4]*y + m[8]*z + m[12] - eye[0];
    const dy = m[1]*x + m[5]*y + m[9]*z + m[13] - eye[1];
    const dz = m[2]*x + m[6]*y + m[10]*z + m[14] - eye[2];
    const distance = Math.sqrt(dx*dx + dy*dy + dz*dz);
    if (distance < nearest && !clipped(ray, distance)) nearest = distance;
  }
  return nearest;
}

function place(a, b, at) {
  for (let c = 0; c < 16; c += 4) for (let r = 0; r < 4; r++) {
    placed[c+r] = a[r]*b[at+c] + a[r+4]*b[at+c+1] + a[r+8]*b[at+c+2] + a[r+12]*b[at+c+3];
  }
  return placed;
}

// x and y are normalized device coordinates with y up. A miss has ID 0, and
// an object that is not a batch has instance 0xffffffff. A hit on a PAL1
// skinned mesh has the ID of that mesh, not of its group, skin or palette.
export function pick({objects, camera}, width, height, x, y) {
  if (!(width > 0 && height > 0)) throw Error('Invalid viewport');
  const result = {id: 0, instance: NONE};
  if (!camera || !(Math.abs(x) <= 1 && Math.abs(y) <= 1)) return result;
  const ray = cameraRay(camera, width/height, x, y);
  const worlds = new Map([[0, identity]]);
  let nearest = Infinity;
  for (const r of objects.values()) { // Parents precede children.
    if (r.parent === undefined) continue;
    const parent = worlds.get(r.parent);
    const world = r.transform ? multiply(parent, local(r.transform)) : parent;
    if (r.op === 1) { worlds.set(r.id, world); continue; }
    if (r.op === 10) throw Error('Direct picking does not support model assets');
    // PAL1 skinned meshes (op 20) have no transform of their own.
    const skin = r.op === 20 ? objects.get(r.skin) : undefined, palette = skin && objects.get(r.palette);
    const geometry = objects.get((skin ?? r).geometry), count = r.op === 5 ? r.matrices.length/16 : 1;
    for (let i = 0; i < count; i++) {
      const distance = nearestFace(geometry, r.op === 5 ? place(world, r.matrices, 16*i) : world, ray, skin, palette);
      // Instances ascend, so an equal distance never replaces a lower one.
      if (distance < nearest || distance === nearest && distance < Infinity && r.id < result.id) {
        nearest = distance;
        result.id = r.id;
        result.instance = r.op === 5 ? i : NONE;
      }
    }
  }
  return result;
}
