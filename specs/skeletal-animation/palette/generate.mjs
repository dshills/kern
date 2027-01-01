// Run with --write to replace the review vectors. No dependencies or native-endian casts.
import {mkdirSync, writeFileSync} from 'node:fs';

function pack(method, size, values) {
  const bytes = Buffer.alloc(values.length * size);
  values.forEach((v, i) => bytes[method](v, i * size));
  return bytes;
}
const u = (...v) => pack('writeUInt32LE', 4, v);
const f = (...v) => pack('writeFloatLE', 4, v);
const cat = (...parts) => Buffer.concat(parts);
function packet(prefix, last, parts) {
  const body = cat(...parts);
  return cat(prefix, u(16 + body.length), last, body);
}
const record = (op, id, ...parts) => packet(u(op), u(id, 0), parts);
const frame = (...records) => packet(u(0x4e43534b, 4), u(records.length), records);
const remove = id => record(11, id);
const influence = (a, b, w) => cat(pack('writeUInt16LE', 2, [a,b,0,0]), f(w,1-w,0,0));
const rig = u(42, 0);
const skin = record(18, 4, u(2, 3, 64), rig,
  influence(0,0,1), influence(1,0,1), influence(0,1,0.5));
const identity = f(1,0,0,0, 0,1,0,0, 0,0,1,0);
const pivot = f(0,-1,0,1, 1,0,0,-1, 0,0,1,0);
const rows = child => cat(identity, child, ...Array(62).fill(identity));
const rest = rows(identity);
const pose = rows(pivot);
const update = (id, data) => record(21, id, u(64), data);
const actor = id => [
  record(1, id, u(0)),
  record(19, id+1, u(id,64), rig, rest),
  record(20, id+2, u(id,4,id+1,3)),
];
const base = [
  record(9, 1, f(0,0,5, 0,0,0, 1,0.1,100)),
  record(2, 2, u(3,3), f(0,0,0,0,0,1, 2,0,0,0,0,1, 1,2,0,0,0,1), u(0,1,2)),
  record(3, 3, f(1,1,1,0.5,0)),
];
const setup = frame(...base, skin, ...actor(10), ...actor(20),
  record(6, 20, f(3,0,0, 0,0,0,1, 1,1,1)));
const move = update(11, pose);
const single = frame(move);
function changed(bytes, offset, value) {
  const copy = Buffer.from(bytes);
  copy.writeUInt32LE(value, offset);
  return copy;
}
// Two unequal source weights round to the same f32. The higher index
// wins before narrowing, the lower index wins on the wire.
const heavy = 0.5 + 2**-27;
const pairs = [[1,heavy],[0,1-heavy]]
  .map(([index,w])=>[index,Math.fround(w)])
  .sort(([i,a],[j,b])=>b-a || i-j);
const tied = cat(pack('writeUInt16LE',2,[pairs[0][0],pairs[1][0],0,0]),
  f(pairs[0][1],pairs[1][1],0,0));
const litSkin = record(18, 4, u(2,3,64), rig, tied, tied, tied);
const tilt = f(.6,0,.8,3, 0,1,0,0, -.8,0,.6,0);
const litPose = cat(tilt,tilt,...Array(62).fill(identity));
const litBase = [
  record(9, 1, f(2,0,10, 2,0,0, 1,.1,100)),
  record(14, 2, u(3,3), ...[[0,0,0,1],[2,0,1,1],[0,1,0,0]].map(
    ([x,y,s,t]) => f(x,y,0, 0,0,1, s,t, 1,0,0,-1)), u(0,1,2)),
  base[2], record(8, 5, f(1,1,1,1, 0,0,-1)),
  record(2, 6, u(4,6), ...[[-5,-5],[9,-5],[9,5],[-5,5]].map(
    ([x,y]) => f(x,y,-3,0,0,1)), u(0,1,2,0,2,3)),
  record(4, 7, u(0,6,3)),
  record(1, 8, u(0)),
];
const lit = frame(...litBase, litSkin, record(1,10,u(8)), ...actor(10).slice(1));
const transform = (id,x,scale=1) => record(6,id,f(x,0,0, 0,0,0,1, scale,1,1));
const max = 3.4028234663852886e38;
const huge = f(1,0,0,max, 0,1,0,0, 0,0,1,0);
const part = record(20,31,u(10,30,11,3));
const extraSkin = record(18,30,skin.subarray(16));
const mapped = [record(15,40,u(1,1,1),Buffer.from([128,204,230,255])),
  record(16,41,f(1,1,1,.5,0),u(40))];
export const vectors = {
  lit, 'lit-pose': frame(update(11,litPose)),
  'lit-parent': frame(transform(8,-3)),
  'lit-map': frame(...mapped,remove(12),record(20,13,u(10,4,11,41))),
  'bad-lit-tie': changed(lit,16+litBase.reduce((n,b)=>n+b.length,0)+36,1),
  share: frame(extraSkin,part),
  unshare: frame(remove(31),remove(30)),
  'bad-share-release': frame(remove(12),remove(11)),
  'bad-group': frame(remove(12),remove(10)),
  'bad-second': frame(record(19,30,u(10,64),rig,rest)),
  'bad-world': frame(update(11,rows(huge)),transform(10,-max,2)),
  'bad-map': frame(...mapped,record(20,42,u(10,4,11,41))),
  setup, single,
  swap: frame(update(11,rest), update(21,pose)),
  retire: frame(...[12,11,10].map(remove)),
  release: frame(...[22,21,20,4,2,3].map(remove)),
  // Remaining failures start after setup except bad-setup-* (empty).
  'bad-setup-padding': changed(setup, 16+52+108+36+36+4, 64 << 16),
  'bad-setup-weight': changed(setup, 16+52+108+36+36+8, 0),
  'bad-setup-rig': changed(setup, 16+52+108+36+108+20+24, 43),
  'bad-owner': frame(record(20, 30, u(20,4,11,3))),
  'bad-length': changed(single, 20, 3088),
  'bad-short': changed(single.subarray(0,-4), 8, single.length-4),
  'bad-count': changed(single, 32, 0xffffffff),
  'bad-reflection': changed(single, 36, 0xbf800000),
  'bad-nan': changed(single, 36+12, 0x7fc00000),
  'bad-duplicate': frame(move, update(11,rest)),
  'bad-remove': frame(move, remove(4)),
  'bad-palette': frame(remove(11)),
  'bad-geometry': frame(base[1]),
};
if (process.argv[2] === '--write') {
  const dir = new URL('./golden/', import.meta.url);
  mkdirSync(dir, {recursive:true});
  for (const [name, bytes] of Object.entries(vectors))
    writeFileSync(new URL(name+'.bin', dir), bytes);
}
