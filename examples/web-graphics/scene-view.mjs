// The protocol decoder validates the entire frame and owns stable CPU arrays.
// The view owns the Three.js objects. Replacing a renderer leaves this tree intact.
import * as T from 'three/webgpu';

function makeGeometry({vertices, indices, stride = 6}) {
  const geometry = new T.BufferGeometry();
  const data = new T.InterleavedBuffer(vertices, stride);
  geometry.setAttribute('position', new T.InterleavedBufferAttribute(data, 3, 0));
  geometry.setAttribute('normal', new T.InterleavedBufferAttribute(data, 3, 3));
  if (stride >= 8) geometry.setAttribute('uv', new T.InterleavedBufferAttribute(data, 2, 6));
  // Three.js also takes the bitangent as w * (normal cross tangent).
  if (stride === 12) geometry.setAttribute('tangent', new T.InterleavedBufferAttribute(data, 4, 8));
  geometry.setIndex(new T.BufferAttribute(indices, 1));
  geometry.computeBoundingBox();
  geometry.computeBoundingSphere();
  return geometry;
}

// The decoder has already put the rows of every level in upload order.
function makeNormalMap({levels, width, height}) {
  const texture = new T.DataTexture(levels[0].data, width, height, T.RGBAFormat, T.UnsignedByteType);
  texture.mipmaps = levels;
  texture.generateMipmaps = false;
  texture.flipY = false;
  texture.colorSpace = T.NoColorSpace;
  texture.wrapS = texture.wrapT = T.RepeatWrapping;
  texture.magFilter = T.LinearFilter;
  texture.minFilter = T.LinearMipmapLinearFilter;
  texture.needsUpdate = true;
  return texture;
}

// Linear radiance. Half floats are filterable in both WebGPU and WebGL 2
// without an optional feature, and hold the protocol's whole range.
function makeEnvironment({width, height}) {
  const data = new Uint16Array(4*width*height);
  const texture = new T.DataTexture(data, width, height, T.RGBAFormat, T.HalfFloatType);
  texture.mapping = T.EquirectangularReflectionMapping;
  texture.colorSpace = T.LinearSRGBColorSpace;
  texture.generateMipmaps = false;
  texture.flipY = false;
  // Longitude is periodic, latitude ends at the poles.
  texture.wrapS = T.RepeatWrapping;
  texture.wrapT = T.ClampToEdgeWrapping;
  texture.magFilter = texture.minFilter = T.LinearFilter;
  return texture;
}

function updateEnvironment(texture, {radiance}) {
  const {data} = texture.image;
  for (let i = 0, j = 0; i < radiance.length; i += 3, j += 4) {
    for (let k = 0; k < 3; k++) data[j+k] = T.DataUtils.toHalfFloat(radiance[i+k]);
    data[j+3] = 0x3c00; // 1
  }
  // Upload the texels, then filter them again for each roughness.
  texture.needsUpdate = true;
  texture.needsPMREMUpdate = true;
}

// The host owns the original, preloaded GLB trees. Call this once all views
// sharing the assets have been disposed. GLTFLoader may share a bitmap across
// several texture objects, or a material across several meshes.
export function disposeAssets(assets) {
  const geometry = new Set(), materials = new Set(), textures = new Set(), images = new Set();
  for (const root of assets.values()) root.traverse(node => {
    if (node.geometry) geometry.add(node.geometry);
    if (node.material) {
      for (const m of [node.material].flat()) materials.add(m);
    }
  });
  for (const m of materials) {
    for (const value of Object.values(m)) {
      if (value?.isTexture) textures.add(value);
    }
  }
  for (const texture of textures) if (texture.image?.close) images.add(texture.image);
  for (const group of [geometry, materials, textures]) for (const resource of group) resource.dispose();
  for (const image of images) image.close();
  assets.clear();
}

export function createSceneView(assets = new Map()) {
  const scene = new T.Scene();
  const camera = new T.PerspectiveCamera();
  camera.position.set(0, 0, 5);
  const target = new T.Vector3();
  const ray = new T.Raycaster();
  const objects = new Map(), users = new WeakMap(), pickIds = new WeakMap();
  const counters = {geometryUpdates: 0, geometryBytes: 0, materialUpdates: 0,
    instanceUpdates: 0, instanceBytes: 0};
  let disposed = false;

  function attach(id, parent, node) {
    (parent ? objects.get(parent) : scene).add(node);
    objects.set(id, node);
  }

  function remove(id) {
    const item = objects.get(id);
    objects.delete(id);
    item.removeFromParent?.();
    // An application may have put its own environment on the scene.
    if (scene.environment === item) scene.environment = null;
    if (item.isMesh) users.get(item.geometry).delete(item);
    item.dispose?.();
  }

  // Call only with the ordered records from a successfully validated step.
  // The return value tells the host to reset its orbit controls to this pose.
  function apply(records) {
    if (disposed) throw Error('Disposed scene view');
    let cameraChanged = false;
    const bounds = new Set(), batches = new Set();
    for (const r of records) {
      if (r.op === 10 && !assets.get(r.asset)?.isObject3D) {
        throw Error(`ASSET: missing model ${r.asset}`);
      }
    }
    for (const r of records) {
      const {op, id} = r;
      const current = objects.get(id);
      switch (op) {
        case 1:
          attach(id, r.parent, new T.Group());
          break;
        case 2: {
          const geometry = makeGeometry(r);
          const meshes = current ? users.get(current) : new Set();
          users.set(geometry, meshes);
          objects.set(id, geometry);
          for (const mesh of meshes) {
            mesh.geometry = geometry;
            if (mesh.isInstancedMesh) bounds.add(mesh);
          }
          current?.dispose();
          counters.geometryUpdates++;
          counters.geometryBytes += r.vertices.byteLength + r.indices.byteLength;
          break;
        }
        case 3: {
          const material = current ?? new T.MeshStandardMaterial();
          material.color.fromArray(r.color);
          material.roughness = r.roughness;
          material.metalness = r.metalness;
          const map = r.normalMap ? objects.get(r.normalMap) : null;
          // Gaining or losing a map changes the shader. Swapping maps does not.
          if (current && !material.normalMap !== !map) material.needsUpdate = true;
          material.normalMap = map;
          objects.set(id, material);
          counters.materialUpdates++;
          break;
        }
        case 4:
        case 5: {
          const geometry = objects.get(r.geometry), material = objects.get(r.material);
          const mesh = op === 4 ? new T.Mesh(geometry, material)
            : new T.InstancedMesh(geometry, material, r.matrices.length / 16);
          if (op === 5) {
            mesh.instanceMatrix.array.set(r.matrices);
            batches.add(mesh);
          }
          users.get(geometry).add(mesh);
          pickIds.set(mesh, id);
          attach(id, r.parent, mesh);
          break;
        }
        case 6:
          current.position.fromArray(r.translation);
          current.quaternion.fromArray(r.rotation).normalize();
          current.scale.fromArray(r.scale);
          break;
        case 7:
        case 8: {
          const light = current ?? (op === 7 ? new T.AmbientLight() : new T.DirectionalLight());
          light.color.fromArray(r.color);
          light.intensity = r.intensity;
          // The protocol encodes travel direction. Three points toward the origin.
          if (op === 8) light.position.fromArray(r.direction).negate();
          if (!current) attach(id, 0, light);
          break;
        }
        case 9:
          camera.position.fromArray(r.eye);
          target.fromArray(r.target);
          camera.lookAt(target);
          camera.fov = T.MathUtils.radToDeg(r.fov);
          camera.near = r.near;
          camera.far = r.far;
          camera.updateProjectionMatrix();
          if (!current) attach(id, 0, camera);
          cameraChanged = true;
          break;
        case 10: {
          // A placement transform must preserve the authored root transform.
          const placement = new T.Group();
          placement.add(assets.get(r.asset).clone(true));
          placement.traverse(node => { if (node.isMesh) pickIds.set(node, id); });
          attach(id, r.parent, placement);
          break;
        }
        case 11:
          bounds.delete(current);
          batches.delete(current);
          remove(id);
          break;
        case 12:
          current.instanceMatrix.array.set(r.matrices);
          batches.add(current);
          break;
        case 15:
          objects.set(id, makeNormalMap(r));
          break;
        case 17: {
          // Three.js drops the filtered copies when this texture is disposed.
          const environment = current ?? makeEnvironment(r);
          updateEnvironment(environment, r);
          scene.environment = environment;
          objects.set(id, environment);
          break;
        }
        default:
          throw Error(`Unknown scene opcode ${op}`);
      }
    }
    // Several records may change a single batch in one frame. Finalize once.
    for (const mesh of batches) {
      mesh.instanceMatrix.needsUpdate = true;
      bounds.add(mesh);
      counters.instanceUpdates++;
      counters.instanceBytes += mesh.instanceMatrix.array.byteLength;
    }
    for (const mesh of bounds) {
      // Culling and picking need the sphere. Box3.setFromObject rebuilds
      // a null box on demand, including after a previous bounds query.
      mesh.boundingBox = null;
      mesh.computeBoundingSphere();
    }
    return cameraChanged;
  }

  function pick(x, y) {
    if (disposed) throw Error('Disposed scene view');
    const result = {id: 0, instance: 0xffffffff};
    if (!(Math.abs(x) <= 1 && Math.abs(y) <= 1)) return result;
    scene.updateMatrixWorld();
    ray.setFromCamera({x, y}, camera);
    ray.layers.mask = camera.layers.mask;
    // Camera clipping planes measure axial depth, ray hits measure distance.
    // The ray's limits are a little loose: they only save work. Rounded limits
    // would lose hits exactly on a plane, so depths are compared below.
    const cosine = ray.ray.direction.dot(camera.getWorldDirection(new T.Vector3()));
    const eye = ray.ray.origin.length();
    // Keep strict distance limits when even a single f32 step at the
    // plane is comparable to the error from subtracting the eye position.
    const floor = 8 * Number.EPSILON * eye;
    ray.near = camera.near * (floor >= camera.near * 2**-25 ? 1 : 1 - 2**-24) / cosine;
    ray.far = camera.far * (floor >= camera.far * 2**-25 ? 1 : 1 + 2**-24) / cosine;
    const candidates = [];
    scene.traverseVisible(node => {
      if (pickIds.has(node) && node.material.visible !== false) candidates.push(node);
    });
    let nearest = Infinity;
    for (const hit of ray.intersectObjects(candidates, false)) {
      if (hit.distance > nearest) break;
      if (Array.isArray(hit.object.material) && !hit.object.material[hit.face.materialIndex].visible) continue;
      // Both planes are inclusive. Forgive the f64 roundoff of a hit, measured
      // at under 5 units of this scale unless a triangle dwarfs its depth, but
      // no more than half an f32 step of the plane.
      const depth = hit.distance * cosine, roundoff = 8 * Number.EPSILON * (eye + hit.distance);
      if (camera.near - depth > Math.min(roundoff, camera.near * 2**-25)) continue;
      if (depth - camera.far > Math.min(roundoff, camera.far * 2**-25)) continue;
      const id = pickIds.get(hit.object), instance = hit.instanceId ?? 0xffffffff;
      if (hit.distance === nearest && (id > result.id || id === result.id && instance >= result.instance)) continue;
      nearest = hit.distance;
      result.id = id;
      result.instance = instance;
    }
    return result;
  }

  return {
    scene, camera, target, apply, pick,
    get(id) { return objects.get(id); },
    get stats() { return {...counters, liveObjects: objects.size}; },
    dispose() {
      if (disposed) return;
      disposed = true;
      // Parents and resources must precede their users in the protocol.
      for (const id of [...objects.keys()].reverse()) remove(id);
    },
  };
}
