// A prototype of the host's view that keeps the filtered environments of the
// last few maps. bench.mjs bundles the unmodified host with this module in the
// place of scene-view.mjs. ?reuse chooses what it does:
//
//     off       the host's own view, as it ships
//     object    each map has its own texture, and the scene points to one of them
//     node      the same textures behind one node, so materials are never rebuilt
//     unmarked  node, without telling Three.js that the texture was exchanged
//     material  share a PMREM node directly on the standard node materials
import {MeshStandardNodeMaterial} from 'three/webgpu';
import {pmremTexture, texture as textureNode} from 'three/tsl';
import {createSceneView as createOwnView} from '../../../examples/web-graphics/scene-view.mjs';
export {disposeAssets} from '../../../examples/web-graphics/scene-view.mjs';

const CAPACITY = 3; // Spline Flight has three palettes
const ENVIRONMENT = 17, REMOVE = 11;
const mode = new URLSearchParams(location.search).get('reuse') ?? 'off';
if (!['off', 'object', 'node', 'unmarked', 'material'].includes(mode)) throw Error('?reuse=' + mode);

// Exact, so two maps are never taken for each other. Different maps usually
// differ within the first few texels.
function same(a, b) {
  if (a.length !== b.length) return false;
  for (let i = 0; i < a.length; i++) if (a[i] !== b[i]) return false;
  return true;
}

export function createSceneView(assets) {
  const direct = mode === 'material';
  const view = createOwnView(assets, direct ? MeshStandardNodeMaterial : undefined);
  const materials = new Map();
  if (mode === 'off') return view;
  const {scene} = view, ownApply = view.apply, ownGet = view.get, ownDispose = view.dispose;
  let id = 0, node = null, pool = []; // most recently used first
  const counts = {hits: 0, misses: 0};

  function show(record) {
    id = record.id;
    let at = pool.findIndex(entry => same(entry.radiance, record.radiance));
    if (at >= 0) counts.hits++;
    else {
      counts.misses++;
      if (pool.length < CAPACITY) {
        at = pool.push({owner: createOwnView(), slot: pool.length}) - 1;
      } else at = CAPACITY - 1; // the oldest texture and its cube take the new map
      const entry = pool[at];
      // A small view of its own makes, updates and disposes the texture, so all
      // three are exactly what the host does now.
      entry.owner.apply([record]);
      entry.texture = entry.owner.get(record.id);
      entry.radiance = record.radiance; // the decoder made it for this record
    }
    const [entry] = pool.splice(at, 1);
    pool.unshift(entry);
    if (direct) {
      if (node) node.value = entry.texture;
      else node = pmremTexture(entry.texture);
      return;
    }
    scene.environment = entry.texture;
    if (mode === 'object') return;
    // A texture node is part of a material's identity, its texture is not.
    if (node) node.value = entry.texture;
    else scene.environmentNode = node = textureNode(entry.texture);
    // Three.js binds a texture again only if it sees a change, and it does not
    // compare environments. It does compare this number, as a double. The
    // shader gets a float, which is exactly 1 for every slot.
    if (mode === 'node') scene.environmentIntensity = 1 + entry.slot * 2**-40;
  }

  function clear() {
    scene.environment = scene.environmentNode = null;
    scene.environmentIntensity = 1;
    // Three.js drops a filtered cube with its source.
    for (const {owner} of pool) owner.dispose();
    node?.dispose();
    node = null;
    pool = [];
    id = 0;
  }

  view.apply = records => {
    const rest = [], own = [];
    for (const r of records) (r.op === ENVIRONMENT || r.op === REMOVE && r.id === id ? own : rest).push(r);
    const cameraChanged = ownApply(rest);
    for (const r of own) if (r.op === ENVIRONMENT) show(r); else clear();
    if (direct) {
      for (const r of rest) {
        if (r.op === REMOVE) materials.delete(r.id);
        if (r.op !== 3) continue;
        const material = ownGet(r.id);
        if (!(material instanceof MeshStandardNodeMaterial)) throw Error('Expected a standard node material');
        materials.set(r.id, material);
      }
      // Only adding or removing a node changes the shader.
      for (const material of materials.values()) if (material.envNode !== node) {
        material.envNode = node;
        material.needsUpdate = true;
      }
    }
    return cameraChanged;
  };
  view.get = other => id && other === id ? pool[0].texture : ownGet(other);
  view.dispose = () => { clear(); materials.clear(); ownDispose(); };
  view.reuse = () => ({...counts, held: pool.length});
  return view;
}
