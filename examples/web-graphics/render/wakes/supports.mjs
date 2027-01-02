// Detection of bridge supports emitted as upright boxes, in world space, for
// bakeWakes. No scene IDs or water model here: the caller supplies both.
import * as T from 'three/webgpu';

// Largest horizontal part of the box's Y axis, relative to its length, that
// still counts as upright.
const TILT = 1e-3;

/**
 * Footprint of one box if it crosses the water, otherwise null.
 *
 * @param {T.Matrix4} matrix World matrix of the box.
 * @param {(x: number, z: number) => number} waterAt Water elevation at a world point.
 * @param {{clearance?: number, box?: T.Box3}} [options] clearance: how far
 *   above the water the top must reach (default 0). box: local bounds of the
 *   geometry (default a unit box centred on the origin).
 * @returns {{x: number, z: number, width: number, length: number, yaw: number} | null}
 *   width is the local X size, length the local Z size and yaw the heading of
 *   local +Z from world +Z, in radians.
 */
export function supportFootprint(matrix, waterAt, {clearance = 0, box} = {}) {
  const m = matrix.elements;
  let cx = 0, cy = 0, cz = 0, sx = 1, sy = 1, sz = 1;
  if (box) {
    cx = (box.min.x + box.max.x) / 2;
    cy = (box.min.y + box.max.y) / 2;
    cz = (box.min.z + box.max.z) / 2;
    sx = box.max.x - box.min.x;
    sy = box.max.y - box.min.y;
    sz = box.max.z - box.min.z;
  }
  if (Math.hypot(m[4], m[6]) > TILT * Math.abs(m[5])) return null;
  const x = m[0] * cx + m[4] * cy + m[8] * cz + m[12];
  const y = m[1] * cx + m[5] * cy + m[9] * cz + m[13];
  const z = m[2] * cx + m[6] * cy + m[10] * cz + m[14];
  const width = Math.hypot(m[0], m[2]) * sx;
  const length = Math.hypot(m[8], m[10]) * sz;
  const halfHeight = Math.abs(m[5]) * sy * 0.5;
  const level = waterAt(x, z);
  // Written so that NaN anywhere rejects the box.
  if (!(width > 0 && length > 0 && halfHeight > 0)) return null;
  if (!(y - halfHeight < level && y + halfHeight >= level + clearance)) return null;
  return {x, z, width, length, yaw: Math.atan2(m[8], m[10])};
}

/**
 * Footprints of every support in the groups, ready for bakeWakes. A support is
 * a Mesh or InstancedMesh with exactly this geometry and material (compared by
 * identity, so collect before replacing materials) whose box crosses the water.
 * Updates the world matrices of each group, its ancestors and descendants.
 * Do not pass both a group and one of its descendants: piers would repeat.
 *
 * @param {Iterable<T.Object3D>} groups
 * @param {T.BufferGeometry} geometry A box; its bounding box gives its size.
 * @param {T.Material} material
 * @param {(x: number, z: number) => number} waterAt
 * @param {{clearance?: number, recursive?: boolean, instancedOnly?: boolean}} [options]
 *   recursive: search all descendants (default true), or only each group's
 *   direct children. instancedOnly: ignore plain meshes (default false).
 */
export function collectPiers(groups, geometry, material, waterAt,
  {clearance = 0, recursive = true, instancedOnly = false} = {}) {
  if (!geometry.boundingBox) geometry.computeBoundingBox();
  const options = {clearance, box: geometry.boundingBox};
  const piers = [];
  const matrix = new T.Matrix4();
  const add = () => {
    const pier = supportFootprint(matrix, waterAt, options);
    if (pier) piers.push(pier);
  };
  const visit = mesh => {
    if (!mesh.isMesh || mesh.geometry !== geometry || mesh.material !== material) return;
    if (mesh.isInstancedMesh) {
      for (let i = 0; i < mesh.count; i++) {
        mesh.getMatrixAt(i, matrix);
        matrix.premultiply(mesh.matrixWorld);
        add();
      }
    } else if (!instancedOnly) {
      matrix.copy(mesh.matrixWorld);
      add();
    }
  };
  for (const group of groups) {
    group.updateWorldMatrix(true, true);
    if (recursive) group.traverse(visit);
    else group.children.forEach(visit);
  }
  return piers;
}
