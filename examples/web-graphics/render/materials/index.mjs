// Physically based finishes over the facade shading of film.mjs. Kern
// (main.kern) authors the maps and parameters. TSL samples and blends them.
import * as T from 'three/webgpu';
import {
  attribute, cameraViewMatrix, float, fwidth, mix, normalWorldGeometry,
  positionWorld as world, smoothstep, texture, vec2, vec3, vec4,
} from 'three/tsl';

const LAST_STYLE = 40;
const applied = new WeakMap();

// {name: [result, ...arguments]}, as ../runtime.mjs takes them. Its library
// object and the raw instance exports both work as `api` below.
export const signatures = {
  material_kinds: ['i32'],
  material_map_size: ['u32'],
  material_for_style: ['i32', 'i32'],
  ...Object.fromEntries(['tile', 'slope', 'roughness', 'roughness_range', 'metalness', 'contrast']
    .map((name) => [`material_${name}`, ['f64', 'i32']])),
  material_height: ['f64', 'i32', 'f64', 'f64'],
  material_gradient: ['f64', 'i32', 'f64', 'f64'],
  material_texel: ['u32', 'i32', 'f64', 'f64', 'f64', 'f64', 'f64'],
  material_filtered_roughness: ['f64', 'f64', 'f64'],
};

// Author one layer per finish: normal slopes in RG, roughness in B and
// cavity in A, all signed about 128. Far is the roughness when the mips
// have averaged the relief away.
export function authorMaps(api) {
  const size = api.material_map_size(), count = api.material_kinds();
  const data = new Uint8Array(size * size * 4 * count);
  const texels = new DataView(data.buffer);
  const finishes = [];
  const height = new Float64Array(size * size);
  for (let kind = 0; kind < count; kind++) {
    let mean = 0, variance = 0;
    for (let i = 0; i < height.length; i++) {
      height[i] = api.material_height(kind, (i % size) / size, Math.floor(i / size) / size);
      mean += height[i] / height.length;
    }
    const at = (x, y) => height[((y + size) % size) * size + ((x + size) % size)];
    for (let y = 0; y < size; y++) for (let x = 0; x < size; x++) {
      const du = api.material_gradient(kind, at(x - 1, y), at(x + 1, y));
      const dv = api.material_gradient(kind, at(x, y - 1), at(x, y + 1));
      variance += (du * du + dv * dv) / (2 * height.length);
      const texel = api.material_texel(kind, x / size, y / size, du, dv, at(x, y) - mean);
      texels.setUint32(((kind * size + y) * size + x) * 4, texel, true);
    }
    const roughness = api.material_roughness(kind);
    finishes.push({
      roughness, far: api.material_filtered_roughness(roughness, variance),
      tile: api.material_tile(kind), slope: api.material_slope(kind),
      range: api.material_roughness_range(kind), metalness: api.material_metalness(kind),
      contrast: api.material_contrast(kind),
    });
  }
  const map = new T.DataArrayTexture(data, size, size, count);
  map.wrapS = map.wrapT = T.RepeatWrapping;
  map.magFilter = T.LinearFilter;
  map.minFilter = T.LinearMipmapLinearFilter;
  map.anisotropy = 4;
  map.generateMipmaps = map.needsUpdate = true;
  return {map, finishes};
}

// The finish for a kind node, in metres over `uv`. Tangent and bitangent are
// the world directions of uv. Everything is sampled outside of any branch.
export function surface({map, finishes}, kind, uv, tangent, bitangent) {
  const pick = (values) => values.slice(1).reduce(
    (node, value, i) => kind.equal(i + 1).select(value, node), values[0]);
  const a = pick(finishes.map((f) => vec4(f.tile, f.slope, f.range, f.contrast)));
  const b = pick(finishes.map((f) => vec3(f.roughness, f.far, f.metalness)));
  const near = uv.div(a.x);
  const signed = (coords) => texture(map, coords).depth(kind).mul(255).sub(128).div(127);
  const fine = signed(near);
  // A turned, larger repeat hides the tiling and survives on wide shots.
  const broad = signed(vec2(near.x.mul(0.8).sub(near.y.mul(0.6)),
    near.x.mul(0.6).add(near.y.mul(0.8))).div(7.3));
  const footprint = fwidth(near).length().mul(map.image.width);
  const resolved = smoothstep(1, 12, footprint).oneMinus();
  const slope = fine.xy.mul(a.y);
  const normal = normalWorldGeometry.add(tangent.mul(slope.x)).add(bitangent.mul(slope.y)).normalize();
  const wear = fine.z.mul(0.5).add(broad.z.mul(0.5));
  return {
    normal: normal.transformDirection(cameraViewMatrix).normalize(),
    albedo: fine.w.mul(0.6).add(broad.w.mul(0.4)).mul(a.w).add(1),
    roughness: mix(b.y, b.x, resolved).add(wear.mul(a.z).mul(0.5)).clamp(0.08, 1),
    // Grime is a dielectric: where it is rough it also hides the metal.
    metalness: b.z.mul(wear.mul(-0.6).add(0.8)).clamp(),
  };
}

function enhanceBuildings(material, maps, api, glass) {
  const facade = attribute('facade', 'vec3');
  const code = facade.z.round();
  // One flat test per finish. A chain over the styles would nest a branch
  // for each of them. The commonest wall finish needs no test of its own.
  const plain = api.material_for_style(1);
  const styles = new Map();
  for (let style = 1; style <= LAST_STYLE; style++) {
    const finish = api.material_for_style(style);
    if (finish !== plain) styles.set(finish, [...(styles.get(finish) ?? []), style]);
  }
  let kind = code.greaterThan(0.5).select(float(plain), float(api.material_for_style(0)));
  for (const [finish, members] of styles) {
    const match = members.map((style) => code.equal(style)).reduce((x, y) => x.or(y));
    kind = match.select(float(finish), kind);
  }
  // The facade's x axis and tangent agree with toGlass in film.mjs. Decks
  // store an image displacement there instead, so map them from above.
  const wall = code.greaterThan(0.5);
  const n = normalWorldGeometry;
  const along = vec3(n.z.negate(), 0, n.x);
  const uv = wall.select(facade.xy, world.xz);
  const s = surface(maps, kind, uv, wall.select(along, vec3(1, 0, 0)), wall.select(vec3(0, 1, 0), vec3(0, 0, 1)));
  const {colorNode, roughnessNode} = material;
  // Windows keep the finish city() gave them. Only dust reaches the glass.
  material.colorNode = colorNode.mul(mix(s.albedo, float(1), glass));
  material.roughnessNode = mix(s.roughness, roughnessNode, glass);
  material.metalnessNode = s.metalness.mul(glass.oneMinus());
  material.normalNode = mix(s.normal, n.transformDirection(cameraViewMatrix), glass).normalize();
}

// The weathered copper crown keeps its seams and patina and gains sheet relief.
function enhanceCopper(material, maps, api) {
  const n = normalWorldGeometry;
  const level = n.xz.length();
  const across = mix(vec3(1, 0, 0), vec3(n.z.negate(), 0, n.x).div(level.max(0.001)), smoothstep(0.01, 0.05, level)).normalize();
  const up = across.cross(n).normalize();
  const uv = vec2(world.dot(across), world.dot(up));
  const s = surface(maps, float(api.material_for_style(13)), uv, across, up);
  material.colorNode = material.colorNode.mul(s.albedo);
  material.roughnessNode = s.roughness.add(0.05).clamp(0.08, 1);
  material.metalnessNode = s.metalness;
  material.normalNode = s.normal;
}

// Call once after city(), before architecture() and lighting(). A second
// call on the same material returns the first result. The map is freed along
// with the building material, or by dispose().
export function applyMaterials({buildings, copper, glass}, api) {
  if (applied.has(buildings)) return applied.get(buildings);
  for (const [name, material] of [['buildings', buildings], ['copper', copper]]) {
    if (!material?.isNodeMaterial || !material.colorNode) throw Error(`applyMaterials: run city() first, no ${name} material`);
  }
  if (!buildings.roughnessNode || !glass?.isNode) throw Error('applyMaterials: the building material has no roughness mask');
  const maps = authorMaps(api);
  enhanceBuildings(buildings, maps, api, glass);
  enhanceCopper(copper, maps, api);
  buildings.needsUpdate = copper.needsUpdate = true;
  const dispose = () => maps.map.dispose();
  buildings.addEventListener('dispose', dispose);
  const result = {...maps, materials: {buildings, copper}, dispose};
  applied.set(buildings, result);
  return result;
}
