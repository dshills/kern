// Build-time gate for the static, self-contained glTF subset in SPEC R8.
// Check lengths before slicing, and account for decoded images independently
// from their compressed sizes. The browser still decodes and uploads images.
import {createHash} from 'node:crypto';
import {lstat, readFile, realpath, stat} from 'node:fs/promises';
import {isAbsolute, relative, resolve, sep} from 'node:path';

const LIMIT = 64 * 1024 * 1024;
const utf8 = new TextDecoder('utf-8', {fatal:true});
const natural = n => Number.isSafeInteger(n) && n >= 0;
const positive = n => natural(n) && n > 0;

function requireAsset(condition, reason) {
  if (!condition) throw Error(reason);
}

async function localFile(root, path, limit) {
  requireAsset(typeof path === 'string' && path.length && !isAbsolute(path)
    && !/[:\\\x00-\x1f]/.test(path), 'Expected relative project path');
  const file = await realpath(resolve(root, path));
  const key = relative(root, file);
  requireAsset(key !== '..' && !key.startsWith('..'+sep) && !isAbsolute(key),
    'Path resolves outside project');
  const info = await stat(file);
  requireAsset(info.isFile() && info.size <= limit, 'Invalid file or package byte limit exceeded');
  const data = await readFile(file);
  requireAsset(data.length <= limit, 'Package byte limit exceeded');
  return data;
}

// JPEG and PNG dimensions come from the encoded file, never from the manifest.
function imageInfo(bytes, mimeType) {
  let width, height;
  if (mimeType === 'image/png') {
    requireAsset(bytes.length >= 33 && bytes.toString('hex',0,8) === '89504e470d0a1a0a'
      && bytes.readUInt32BE(8) === 13 && bytes.toString('latin1',12,16) === 'IHDR', 'Invalid PNG header');
    width = bytes.readUInt32BE(16);
    height = bytes.readUInt32BE(20);
  } else {
    requireAsset(mimeType === 'image/jpeg' && bytes.length >= 4 && bytes.readUInt16BE() === 0xffd8,
      'Expected embedded PNG or JPEG');
    let at = 2;
    while (at + 4 <= bytes.length && bytes[at] === 0xff) {
      while (bytes[at] === 0xff) at++;
      const marker = bytes[at++];
      if (marker === 0xda || marker === 0xd9 || at+2 > bytes.length) break;
      const length = bytes.readUInt16BE(at);
      requireAsset(length >= 2 && length <= bytes.length-at, 'Invalid JPEG segment');
      if (marker >= 0xc0 && marker <= 0xc3 && length >= 8) {
        height = bytes.readUInt16BE(at+3);
        width = bytes.readUInt16BE(at+5);
        break;
      }
      at += length;
    }
  }
  requireAsset(positive(width) && positive(height) && width*height <= LIMIT/4,
    'Invalid image dimensions or decoded texture budget exceeded');
  return {mimeType, width, height, decodedBytes: width*height*4};
}

function parseGLB(bytes) {
  requireAsset(bytes.length >= 28 && bytes.toString('latin1',0,4) === 'glTF'
    && bytes.readUInt32LE(4) === 2 && bytes.readUInt32LE(8) === bytes.length, 'Expected a glTF 2.0 binary');
  let at = 12;
  function chunk(type) {
    requireAsset(at+8 <= bytes.length && bytes.toString('latin1',at+4,at+8) === type, 'Missing GLB chunk');
    const size = bytes.readUInt32LE(at);
    at += 8;
    requireAsset(size % 4 === 0 && size <= bytes.length-at, 'Invalid GLB chunk size');
    const part = bytes.subarray(at,at+size);
    at += size;
    return part;
  }
  const gltf = JSON.parse(utf8.decode(chunk('JSON')));
  const bin = chunk('BIN\0');
  requireAsset(at === bytes.length && gltf.asset?.version === '2.0', 'Expected JSON and BIN chunks only');
  requireAsset(!gltf.extensionsRequired?.length, 'Required extensions are unsupported');
  const compression = /draco|meshopt|basisu/i;
  requireAsset(!gltf.extensionsUsed?.some(name => compression.test(name)), 'Compressed assets are unsupported');
  requireAsset(!gltf.animations?.length && !gltf.skins?.length, 'Animations and skins are unsupported');
  const buffer = gltf.buffers?.[0];
  requireAsset(gltf.buffers?.length === 1 && !('uri' in buffer) && positive(buffer.byteLength)
    && bin.length >= buffer.byteLength && bin.length-buffer.byteLength <= 3, 'Expected one embedded buffer');
  const views = gltf.bufferViews.map(view => {
    const start = view.byteOffset ?? 0;
    requireAsset(view.buffer === 0 && natural(start) && positive(view.byteLength)
      && view.byteLength <= buffer.byteLength-start, 'Invalid buffer view');
    requireAsset(!Object.keys(view.extensions ?? {}).some(x => compression.test(x)), 'Compressed view');
    return bin.subarray(start,start+view.byteLength);
  });
  const images = (gltf.images ?? []).map(image => {
    requireAsset(!('uri' in image) && natural(image.bufferView) && views[image.bufferView],
      'Expected embedded image');
    return imageInfo(views[image.bufferView], image.mimeType);
  });
  for (const t of gltf.textures ?? []) {
    requireAsset(natural(t.source) && images[t.source], 'Missing embedded texture source');
    requireAsset(!Object.keys(t.extensions ?? {}).some(x => compression.test(x)), 'Compressed texture');
    requireAsset(t.sampler === undefined || (natural(t.sampler) && gltf.samplers?.[t.sampler]),
      'Missing texture sampler');
  }
  for (const m of gltf.materials ?? []) {
    requireAsset((m.alphaMode ?? 'OPAQUE') === 'OPAQUE', 'Only opaque materials are supported');
    requireAsset(!Object.keys(m.extensions ?? {}).some(x => x.startsWith('KHR_materials_')),
      'Expected core metallic-roughness material');
    const pbr = m.pbrMetallicRoughness ?? {};
    for (const ref of [pbr.baseColorTexture, pbr.metallicRoughnessTexture,
      m.normalTexture, m.occlusionTexture, m.emissiveTexture]) {
      requireAsset(ref === undefined || (natural(ref?.index) && gltf.textures?.[ref.index]),
        'Missing material texture');
    }
  }
  // Account for every accessor once, including shared vertices. Bound the
  // byte range before walking indices or passing it to a typed array.
  const sizes = new Map([[5120,1],[5121,1],[5122,2],[5123,2],[5125,4],[5126,4]]);
  const dimensions = new Map([['SCALAR',1],['VEC2',2],['VEC3',3],['VEC4',4]]);
  let accessorBytes = 0;
  const arrays = gltf.accessors.map(a => {
    const size = sizes.get(a.componentType), width = size*dimensions.get(a.type);
    const data = views[a.bufferView], start = a.byteOffset ?? 0;
    requireAsset(data && natural(a.bufferView) && !a.sparse && positive(a.count)
      && width && natural(start), 'Invalid or unsupported accessor');
    const stride = gltf.bufferViews[a.bufferView].byteStride ?? width;
    requireAsset((gltf.bufferViews[a.bufferView].byteOffset ?? 0) % size === 0
      && natural(stride) && stride >= width && stride <= 252 && stride % size === 0
      && start % size === 0 && a.count <= 1 + Math.floor((data.length - start - width)/stride),
      'Accessor exceeds buffer view');
    accessorBytes += a.count*width;
    requireAsset(accessorBytes <= LIMIT, 'Decoded geometry budget exceeded');
    if (a.componentType === 5126) {
      for (let i=0, offset=start; i<a.count; i++,offset+=stride) {
        for (let j=0; j<width; j+=size) {
          requireAsset(Number.isFinite(data.readFloatLE(offset+j)), 'Non-finite geometry attribute');
        }
      }
    }
    return {...a, data, start, stride, size};
  });
  let vertices = 0, triangles = 0;
  for (const mesh of gltf.meshes) {
    requireAsset(!mesh.weights && mesh.primitives?.length, 'Expected static mesh');
    for (const p of mesh.primitives) {
      requireAsset((p.mode ?? 4) === 4 && !p.targets, 'Expected triangles without morph targets');
      requireAsset(!Object.keys(p.extensions ?? {}).some(x => compression.test(x)), 'Compressed geometry');
      requireAsset(p.material === undefined || (natural(p.material) && gltf.materials?.[p.material]),
        'Missing material');
      const pos = arrays[p.attributes.POSITION];
      requireAsset(pos?.type === 'VEC3' && pos.componentType === 5126, 'Expected float positions');
      for (const id of Object.values(p.attributes)) {
        requireAsset(natural(id) && arrays[id]?.count === pos.count, 'Invalid vertex attribute');
      }
      vertices += pos.count;
      let count = pos.count;
      if (p.indices !== undefined) {
        const indices = arrays[p.indices];
        requireAsset(natural(p.indices) && indices?.type === 'SCALAR' &&
          [5121,5123,5125].includes(indices.componentType), 'Invalid triangle index accessor');
        count = indices.count;
        requireAsset(triangles*3+count <= LIMIT, 'Too many triangle indices');
        for (let i=0, offset=indices.start; i<count; i++,offset+=indices.stride) {
          requireAsset(indices.data.readUIntLE(offset,indices.size) < pos.count, 'Index outside vertex range');
        }
      }
      requireAsset(count % 3 === 0, 'Incomplete triangle');
      triangles += count/3;
    }
  }
  requireAsset(natural(gltf.scene) && gltf.scenes?.[gltf.scene]?.nodes?.length, 'Missing default scene');
  for (const n of gltf.nodes) {
    requireAsset(n.skin === undefined && !n.weights && !n.extensions?.EXT_mesh_gpu_instancing,
      'Expected static nodes without skin, morph weights or instancing');
    requireAsset(n.mesh === undefined || (natural(n.mesh) && gltf.meshes[n.mesh]), 'Invalid node mesh');
  }
  const seen = new Set();
  let placed = false;
  function visit(id,depth) {
    const n = gltf.nodes[id];
    requireAsset(natural(id) && n && depth <= 64 && !seen.has(id), 'Invalid default scene graph');
    seen.add(id);
    if (n.mesh !== undefined) placed = true;
    for (const child of n.children ?? []) visit(child,depth+1);
  }
  for (const id of gltf.scenes[gltf.scene].nodes) visit(id,1);
  requireAsset(placed, 'Default scene has no mesh');
  return {vertices, triangles, images, accessorBytes, copyright:gltf.asset.copyright ?? null,
    decodedTextureBytes: images.reduce((sum,img) => sum+img.decodedBytes,0)};
}

export async function readAssets(projectDir) {
  const root = await realpath(projectDir);
  const manifest = 'assets.json';
  try { await lstat(resolve(root,manifest)); }
  catch (error) { if (error.code === 'ENOENT') return []; throw error; }
  const {models} = JSON.parse(utf8.decode(await localFile(root,manifest,1024*1024)));
  requireAsset(Array.isArray(models), 'Expected models array in assets.json');
  const seen = new Set(), assets = [];
  let packed = 0, decoded = 0, geometry = 0;
  for (const item of models) {
    const id = item?.id;
    try {
      requireAsset(positive(id) && id <= 0xffffffff && !seen.has(id), 'Expected unique positive u32 ID');
      seen.add(id);
      const bytes = await localFile(root,item.path,LIMIT-packed);
      const details = parseGLB(bytes);
      packed += bytes.length;
      decoded += details.decodedTextureBytes;
      geometry += details.accessorBytes;
      requireAsset(decoded <= LIMIT && geometry <= LIMIT, 'Decoded package budget exceeded');
      assets.push({id, path:item.path, bytes:bytes.length, ...details,
        license:item.license ?? null, sha256:createHash('sha256').update(bytes).digest('hex'),
        data:bytes.toString('base64')});
    } catch (error) {
      throw Object.assign(Error('Asset '+id+': '+error.message, {cause:error}), {code:'ASSET', id});
    }
  }
  return assets;
}
