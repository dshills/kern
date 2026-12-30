import assert from 'node:assert/strict';
import {mkdtemp, readFile, mkdir, writeFile, symlink, rm} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {test} from 'node:test';
import {fileURLToPath} from 'node:url';
import {readAssets} from '../../examples/web-graphics/assets.mjs';

const sculpture = fileURLToPath(new URL('../../examples/web-graphics/sculpture/',import.meta.url));
const base = await readFile(join(sculpture,'assets/base.glb'));
const jsonEnd = 20 + base.readUInt32LE(12);
const binary = base.subarray(jsonEnd+8);

// Rebuild lengths so each failure exercises a specific semantic check.
function variant(change) {
  const doc = JSON.parse(base.toString('utf8',20,jsonEnd));
  const bin = Buffer.from(binary);
  change(doc,bin);
  const json = Buffer.from(JSON.stringify(doc));
  const pad = Buffer.alloc((4-json.length%4)%4,32);
  const glb = Buffer.concat([base.subarray(0,20),json,pad,base.subarray(jsonEnd,jsonEnd+8),bin]);
  glb.writeUInt32LE(glb.length,8);
  glb.writeUInt32LE(json.length + pad.length,12);
  return glb;
}

async function fixture(t) {
  const dir = await mkdtemp(join(tmpdir(),'kern-assets-'));
  t.after(() => rm(dir,{recursive:true, force:true}));
  const project = join(dir,'project');
  await mkdir(project);
  const manifest = models => writeFile(join(project,'assets.json'),JSON.stringify({models}));
  const model = bytes => writeFile(join(project,'model.glb'),bytes);
  return {dir, project, manifest, model};
}

test('packaged sculpture is a self-contained textured mesh with a license', async () => {
  const assets = await readAssets(sculpture);
  assert.equal(assets.length,1);
  const [a] = assets;
  assert.equal(a.id,1);
  assert.equal(a.license,'MIT');
  assert.equal(a.triangles,1024);
  assert.equal(a.vertices,1290);
  assert.equal(a.bytes,base.length);
  assert.deepEqual(Buffer.from(a.data,'base64'),base);
  assert.match(a.sha256,/^[0-9a-f]{64}$/);
  assert.deepEqual(a.images,[{mimeType:'image/png',width:1024,height:256,decodedBytes:1048576}]);
  assert.equal(a.decodedTextureBytes,1048576);
  assert.deepEqual(await readAssets(join(sculpture,'../box')),[]);
});

test('manifest enforces local paths, unique u32 IDs and missing model diagnostics', async t => {
  const {dir,project,manifest,model} = await fixture(t);
  const entry = {id:3,path:'model.glb'};
  await manifest([entry]);
  await assert.rejects(readAssets(project),{code:'ASSET',id:3});
  await model(base);
  await manifest([entry,entry]);
  await assert.rejects(readAssets(project),/unique/);
  for (const id of [0,-1,3.5,2**32,'3']) {
    await manifest([{...entry,id}]);
    await assert.rejects(readAssets(project),/positive u32/);
  }
  await writeFile(join(dir,'outside.glb'),base);
  await symlink(join(dir,'outside.glb'),join(project,'linked.glb'));
  for (const path of ['../outside.glb','linked.glb','https://example.org/a.glb','file:///a.glb',
      join(dir,'outside.glb'),'C:\\outside.glb']) {
    await manifest([{...entry,path}]);
    await assert.rejects(readAssets(project),/relative|outside/);
  }
});

test('reject malformed, dynamic, compressed and external GLB content before bundling',async t => {
  const {project,manifest,model} = await fixture(t);
  await manifest([{id:7,path:'model.glb'}]);
  await model(base.subarray(0,base.length-1));
  await assert.rejects(readAssets(project),/glTF 2.0/);
  for (const [change,reason] of [
    [d => delete d.scene,/default scene/],
    [d => d.nodes[0].children = [0],/graph/],
    [d => d.buffers[0].uri = 'external.bin',/embedded buffer/],
    [d => d.images[0].uri = 'texture.png',/embedded image/],
    [d => d.images[0].mimeType = 'image/ktx2',/PNG or JPEG/],
    [d => d.images[0].mimeType = 'image/jpeg',/PNG or JPEG/],
    [d => d.textures[0].source = 99,/texture source/],
    [d => d.textures[0].sampler = 99,/sampler/],
    [d => d.materials[0].pbrMetallicRoughness.baseColorTexture.index = 1,/material texture/],
    [d => d.materials[0].extensions = {KHR_materials_transmission:{}},/metallic-roughness/],
    [d => d.extensionsRequired = ['KHR_materials_unlit'],/Required extensions/],
    [d => d.extensionsUsed = ['KHR_draco_mesh_compression'],/Compressed/],
    [d => d.bufferViews[0].extensions = {EXT_meshopt_compression:{}},/Compressed/],
    [d => d.skins = [{}],/skins/],
    [d => d.animations = [{}],/Animations/],
    [d => d.materials[0].alphaMode = 'BLEND',/opaque/],
    [d => d.meshes[0].primitives[0].targets = [{}],/morph/],
    [d => d.meshes[0].primitives[0].mode = 1,/triangles/],
    [d => d.bufferViews[0].byteLength = 2**31,/buffer view/],
    [d => d.accessors[0].count = 2**31,/Accessor/],
    [(d,b) => b.writeFloatLE(Infinity,d.bufferViews[0].byteOffset),/Non-finite/],
    [(d,b) => b.writeUInt16LE(65535,d.bufferViews[3].byteOffset),/Index/],
    [(d,b) => b.writeUInt32BE(2**31,d.bufferViews[4].byteOffset+16),/texture budget/],
  ]) {
    await model(variant(change));
    await assert.rejects(readAssets(project), e => e.id===7 && reason.test(e.message));
  }
});
