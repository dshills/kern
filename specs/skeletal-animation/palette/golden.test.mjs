import {test} from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync, readdirSync} from 'node:fs';
import {SceneRegistry} from '../../../examples/web-graphics/scene-protocol.mjs';
import {vectors} from './generate.mjs';

const dir = new URL('./golden/', import.meta.url);
const read = name => readFileSync(new URL(name+'.bin', dir));
const words = (b, start, n) => Array.from({length:n}, (_,i) => b.readUInt32LE(start+i*4));
function records(name) {
  const b = read(name);
  assert.equal(b.toString('ascii',0,4), 'KSCN');
  assert.deepEqual(words(b,4,2), [4,b.length]);
  const list = [];
  let pos = 16;
  for (let i=0; i<b.readUInt32LE(12); i++) {
    const [op,len,id,reserved] = words(b,pos,4);
    assert.equal(reserved,0);
    assert.ok(len >= 16 && len%4 === 0 && pos+len <= b.length);
    list.push({op,id,data:b.subarray(pos+16,pos+len)});
    pos += len;
  }
  assert.equal(pos,b.length);
  return list;
}

test('generator reproduces all checked-in bytes and v1 refuses the profile', () => {
  assert.deepEqual(readdirSync(dir).sort(), Object.keys(vectors).map(k=>k+'.bin').sort());
  for (const [name,b] of Object.entries(vectors)) assert.deepEqual(read(name),b);
  const registry = new SceneRegistry();
  assert.throws(()=>registry.stage(read('setup')), /Unsupported scene version/);
  // The first three records are ordinary v1 setup, through byte 211.
  const prefix = read('setup').subarray(0,212);
  prefix.writeUInt32LE(1,4);
  prefix.writeUInt32LE(212,8);
  prefix.writeUInt32LE(3,12);
  registry.stage(prefix).commit();
  assert.equal(registry.retainedBytes,84);
});

test('shared bind data, independent rest poses and ordered release', () => {
  const r = records('setup');
  assert.deepEqual(r.map(x=>[x.op,x.id]), [[9,1],[2,2],[3,3],[18,4],
    [1,10],[19,11],[20,12],[1,20],[19,21],[20,22],[6,20]]);
  const skin = r[3].data;
  assert.deepEqual(words(skin,0,5), [2,3,64,42,0]);
  assert.equal(skin.length,92);
  assert.deepEqual(words(skin,20,18), [
    0,0,0x3f800000,0,0,0, 1,0,0x3f800000,0,0,0, 65536,0,0x3f000000,0x3f000000,0,0]);
  for (const [i,owner] of [[5,10],[8,20]]) {
    assert.deepEqual(words(r[i].data,0,4), [owner,64,42,0]);
    assert.deepEqual(words(r[i+1].data,0,4), [owner,4,owner+1,3]);
    assert.equal(r[i].data.length,3088);
    for (let j=0;j<64;j++)
      assert.deepEqual(words(r[i].data,16+j*48,12),
        [0x3f800000,0,0,0, 0,0x3f800000,0,0, 0,0,0x3f800000,0]);
  }
  for (const [name,ids] of [['retire',[12,11,10]],['release',[22,21,20,4,2,3]]])
    assert.deepEqual(records(name).map(x=>[x.op,x.id,x.data.length]), ids.map(id=>[11,id,0]));
});

test('one complete pose, child pivot and swap', () => {
  const b = read('single');
  assert.equal(b.length,3108);
  assert.deepEqual(words(b,12,6), [1,21,3092,11,0,64]);
  const rest = records('setup')[5].data.subarray(16);
  const expected = Buffer.from(rest);
  [0,-1,0,1, 1,0,0,-1, 0,0,1,0].forEach((v,i)=>expected.writeFloatLE(v,48+i*4));
  assert.deepEqual(b.subarray(36),expected);
  const [a,c] = records('swap');
  assert.deepEqual([a.op,a.id,c.op,c.id],[21,11,21,21]);
  assert.deepEqual(a.data.subarray(4),rest);
  assert.deepEqual(c.data,b.subarray(32));
});

test('malformed vectors target the intended fields and references', () => {
  for (const [name,offset,value] of [
    ['setup-padding',252,0x400000],['setup-weight',256,0],['setup-rig',364,43],
    ['length',20,3088],['count',32,0xffffffff],['reflection',36,0xbf800000],['nan',48,0x7fc00000],
  ]) {
    const expected = read(name.startsWith('setup')?'setup':'single');
    assert.notEqual(expected.readUInt32LE(offset),value);
    expected.writeUInt32LE(value,offset);
    assert.deepEqual(read('bad-'+name),expected);
  }
  assert.throws(()=>records('bad-short'),assert.AssertionError);
  assert.deepEqual(words(records('bad-owner')[0].data,0,4),[20,4,11,3]);
  assert.deepEqual(records('bad-duplicate').map(x=>x.id),[11,11]);
  assert.deepEqual(records('bad-remove').map(x=>[x.op,x.id]),[[21,11],[11,4]]);
  assert.equal(records('bad-palette')[0].id,11);
  assert.deepEqual(records('bad-geometry')[0],records('setup')[1]);
});

test('packed influences and row dots keep the moved triangle pickable', () => {
  const setup = records('setup');
  const vertices = setup[1].data.subarray(8);
  const influences = setup[3].data.subarray(20);
  const pose = read('single').subarray(36);
  const moved = [0,1,2].map(i => {
    const point = [0,1,2].map(k=>vertices.readFloatLE(i*24+k*4));
    point.push(1);
    const out = [0,0,0];
    for (let lane=0;lane<4;lane++) {
      const joint = influences.readUInt16LE(i*24+lane*2);
      const weight = influences.readFloatLE(i*24+8+lane*4);
      for (let row=0;row<3;row++) {
        const start = joint*48+row*16;
        out[row] += weight*point.reduce((sum,v,k)=>sum+v*pose.readFloatLE(start+4*k),0);
      }
    }
    return out;
  });
  assert.deepEqual(moved,[[0,0,0],[1,1,0],[0,1,0]]);
});

const floats = (b, offset, n) => Array.from({length:n}, (_,i)=>b.readFloatLE(offset+4*i));
const close = (v, expected) => {
  assert.equal(v.length, expected.length);
  v.forEach((x,i)=>assert.ok(Math.abs(x-expected[i]) < 1e-6, v+' vs '+expected));
};

test('lit v1 prefix, canonical packed tie and reversed tie', () => {
  const r = records('lit');
  assert.deepEqual(r.map(x=>[x.op,x.id]),[[9,1],[14,2],[3,3],[8,5],[2,6],[4,7],
    [1,8],[18,4],[1,10],[19,11],[20,12]]);
  const end = r.slice(0,7).reduce((n,x)=>n+16+x.data.length,16);
  const prefix = read('lit').subarray(0,end);
  prefix.writeUInt32LE(1,4);
  prefix.writeUInt32LE(end,8);
  prefix.writeUInt32LE(7,12);
  new SceneRegistry().stage(prefix).commit();
  assert.deepEqual(words(r[10].data,0,4),[10,4,11,3]);
  assert.equal(r[8].data.readUInt32LE(),8);
  const source = [.5-2**-27,.5+2**-27];
  assert.ok(source[1]>source[0]);
  assert.deepEqual(source.map(Math.fround),[.5,.5]);
  for (let i=0;i<3;i++)
    assert.deepEqual(words(r[7].data,20+i*24,6),[65536,0,0x3f000000,0x3f000000,0,0]);
  const reversed = read('lit');
  reversed.writeUInt32LE(1,end+36);
  assert.deepEqual(read('bad-lit-tie'),reversed);
});

// Analytic coverage for this fixture only. Project from the eye to z=0
// for picks, or parallel to -Z for the light. Probes avoid all edges.
function covers(triangle, [x,y]) {
  return triangle.every(([a,b],i)=>{
    const [c,d] = triangle[(i+1)%3];
    return (c-a)*(y-b) > (d-b)*(x-a);
  });
}
test('lit triangle changes basis, eye coverage and light coverage outside bind bounds', () => {
  const r = records('lit');
  const mesh = r[1].data;
  assert.deepEqual(words(mesh,152,3),[0,1,2]);
  assert.deepEqual(floats(r[0].data,0,6),[2,0,10,2,0,0]);
  assert.deepEqual(floats(r[3].data,0,7),[1,1,1,1,0,0,-1]);
  assert.deepEqual(words(r[5].data,0,3),[0,6,3]);
  assert.deepEqual([0,1,2,3].map(i=>floats(r[4].data,8+24*i,3)),
    [[-5,-5,-3],[9,-5,-3],[9,5,-3],[-5,5,-3]]);
  const [pose] = records('lit-pose'), [parent] = records('lit-parent');
  assert.deepEqual([pose.op,pose.id,parent.op,parent.id],[21,11,6,8]);
  assert.deepEqual(floats(parent.data,0,10),[-3,0,0,0,0,0,1,1,1,1]);
  const rest = r[9].data.subarray(16), moved = pose.data.subarray(4);
  const probes = [[.4,.2],[3.4,.2]];
  for (const [rows,dx,hits] of [[rest,0,[true,false]],[moved,0,[false,true]],
    [moved,parent.data.readFloatLE(),[true,false]]]) {
    const bind = rows===rest;
    const points = [0,1,2].map(i=>{
      const v = floats(mesh,8+48*i,12);
      const apply = (start,w)=>[0,1,2].map(k=>{
        const dir = [...v.slice(start,start+3),w];
        return [0,1].reduce((total,j)=>total+.5*floats(rows,48*j+16*k,4)
          .reduce((sum,c,l)=>sum+c*dir[l],0),0);
      });
      const n = apply(3,0), t = apply(8,0);
      close(n,bind?[0,0,1]:[.8,0,.6]);
      close(t,bind?[1,0,0]:[.6,0,-.8]);
      assert.equal(v[11],-1);
      close([v[11]*(n[2]*t[0]-n[0]*t[2])],[-1]);
      const p = apply(0,1);
      close(p,(bind?[[0,0,0],[2,0,0],[0,1,0]]:[[3,0,0],[4.2,0,-1.6],[3,1,0]])[i]);
      return [p[0]+dx,p[1],p[2]];
    });
    const eye = points.map(([x,y,z])=>[2+(x-2)*10/(10-z),y*10/(10-z)]);
    assert.deepEqual(probes.map(p=>covers(eye,p)),hits);
    assert.deepEqual(probes.map(p=>covers(points,p)),hits);
  }
});

test('sharing, material edges, teardown and finite inputs with overflowing product', () => {
  const sequence = name=>records(name).map(x=>[x.op,x.id]);
  assert.deepEqual(sequence('share'),[[18,30],[20,31]]);
  assert.deepEqual(records('share')[0].data,records('setup')[3].data);
  assert.deepEqual(words(records('share')[1].data,0,4),[10,30,11,3]);
  assert.deepEqual(sequence('unshare'),[[11,31],[11,30]]);
  assert.deepEqual(sequence('bad-share-release'),[[11,12],[11,11]]);
  assert.deepEqual(sequence('bad-group'),[[11,12],[11,10]]);
  assert.equal(records('bad-second')[0].data.readUInt32LE(),10);
  assert.deepEqual(sequence('lit-map'),[[15,40],[16,41],[11,12],[20,13]]);
  assert.deepEqual(sequence('bad-map'),[[15,40],[16,41],[20,42]]);
  for (const name of ['lit-map','bad-map']) {
    const r = records(name);
    assert.equal(r[1].data.readUInt32LE(20),40);
    assert.deepEqual(words(r.at(-1).data,0,4),[10,4,11,41]);
  }
  const [move,world] = records('bad-world');
  const x = move.data.readFloatLE(4+48+12);
  const [tx,,,,,,,sx] = floats(world.data,0,10);
  assert.ok(Number.isFinite(x));
  assert.equal(Math.fround(sx*x+tx),x);
  assert.equal(Math.fround(sx*x),Infinity);
});
