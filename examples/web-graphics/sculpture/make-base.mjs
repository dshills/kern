// Rebuild the original lathed enamel pedestal with "node make-base.mjs".
// Height .22, radius 2. The top is at y=.11 under the sculpture's pins.
import {writeFileSync} from 'node:fs';
import {crc32, deflateSync} from 'node:zlib';

function word(value, little = true) {
  const bytes = Buffer.alloc(4);
  bytes[little ? 'writeUInt32LE' : 'writeUInt32BE'](value);
  return bytes;
}

function pngChunk(name, data) {
  const body = Buffer.concat([Buffer.from(name), data]);
  return Buffer.concat([word(data.length, false), body, word(crc32(body), false)]);
}

// The first half of the atlas is the radial dial, the second half wraps
// around the rim. All grooves and graduations share the same angular seam.
function enamel() {
  const width = 1024, height = 256;
  const scanlines = Buffer.alloc((3 * width + 1) * height);
  for (let y = 0; y < height; y++) {
    const r = y / 127;
    for (let x = 0; x < width; x++) {
      const angle = 2 * Math.PI * x / width;
      const groove = Math.round(3 * Math.sin(y * 2.8) + 2 * Math.sin(y * .8));
      const tick = x % 16 === 0 && y >= (x % 64 === 0 ? 104 : 110) && y <= 113;
      const dial = y < 128 && (tick || [23, 32, 34, 115, 125].includes(y));
      const trim = y >= 128 && (y < 142 || (y > 205 && y < 216));
      const grain = groove + Math.round(4 * Math.cos(6 * angle + r * 4));
      const metal = [199, 147, 78];
      const enamel = y < 128 ? [23, 54, 55] : [14, 37, 41];
      const channels = dial || trim ? metal : enamel;
      const pos = 1 + y * (3 * width + 1) + 3 * x;
      for (let c = 0; c < 3; c++) scanlines[pos + c] = channels[c] + grain;
    }
  }
  return Buffer.concat([
    Buffer.from('89504e470d0a1a0a', 'hex'),
    pngChunk('IHDR', Buffer.concat([word(width, false), word(height, false), Buffer.from([8,2,0,0,0])])),
    pngChunk('IDAT', deflateSync(scanlines, {level: 9})),
    pngChunk('IEND', Buffer.alloc(0)),
  ]);
}

const positions = [], normals = [], uv = [], indices = [];
const profile = [[0,.11,0],[1.96,.11,127],[2,.07,142],[2,-.06,223],[1.95,-.11,245],[0,-.11,255]];
const segments = 128;
for (let j = 1; j < profile.length; j++) {
  const [r0,y0] = profile[j - 1], [r1,y1] = profile[j];
  const length = Math.hypot(y0-y1, r1-r0);
  const start = positions.length / 3;
  for (let i = 0; i <= segments; i++) {
    const a = i * 2 * Math.PI / segments;
    const x = Math.cos(a), z = -Math.sin(a);
    for (const [r, y, row] of [profile[j-1], profile[j]]) {
      positions.push(x*r, y, z*r);
      normals.push(x*(y0-y1)/length, (r1-r0)/length, z*(y0-y1)/length);
      uv.push(i/segments, (row+.5)/256);
    }
    if (i === segments) break;
    const k = start + 2*i;
    if (r1) indices.push(k, k+1, k+3);
    if (r0) indices.push(k, k+3, k+2);
  }
}

const chunks = [], bufferViews = [];
let byteLength = 0;
function append(data, target) {
  const offset = byteLength;
  const pad = Buffer.alloc((4 - data.length % 4) % 4);
  chunks.push(data, pad);
  byteLength += data.length + pad.length;
  return bufferViews.push({buffer: 0, byteOffset: offset, byteLength: data.length, target}) - 1;
}
function attribute(values, type, components) {
  const data = Buffer.alloc(4 * values.length);
  values.forEach((v,i) => data.writeFloatLE(v, 4*i));
  return {bufferView: append(data, 34962), componentType: 5126, count: values.length/components, type};
}
const indexData = Buffer.alloc(2*indices.length);
indices.forEach((v,i) => indexData.writeUInt16LE(v, 2*i));
const accessors = [
  {...attribute(positions,'VEC3',3), min: [-2,-.11,-2], max: [2,.11,2]},
  attribute(normals,'VEC3',3),
  attribute(uv,'VEC2',2),
  {bufferView: append(indexData,34963), componentType:5123, count:indices.length, type:'SCALAR'},
];
const image = append(enamel());
const doc = {
  asset: {version:'2.0', generator:'Kern sculpture/make-base.mjs', copyright:'Kern contributors, MIT'},
  scene:0, scenes:[{nodes:[0]}], nodes:[{name:'Enamel dial', mesh:0}],
  meshes:[{primitives:[{attributes:{POSITION:0,NORMAL:1,TEXCOORD_0:2}, indices:3, material:0}]}],
  materials:[{pbrMetallicRoughness:{baseColorTexture:{index:0}, metallicFactor:.36, roughnessFactor:.4}}],
  images:[{mimeType:'image/png', bufferView:image}], textures:[{source:0}],
  buffers:[{byteLength}], bufferViews, accessors,
};
const json = Buffer.from(JSON.stringify(doc));
const padded = Buffer.concat([json,Buffer.alloc((4-json.length%4)%4,32)]);
writeFileSync(new URL('assets/base.glb', import.meta.url), Buffer.concat([
  Buffer.from('glTF'),word(2),word(28+padded.length+byteLength),
  word(padded.length), Buffer.from('JSON'), padded,
  word(byteLength), Buffer.from('BIN\0'), ...chunks,
]));
