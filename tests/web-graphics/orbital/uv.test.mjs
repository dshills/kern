// Kern supplies every texture coordinate of the orbital geometry library.
// Build both targets first, as for flight.test.mjs.
import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {openScene} from '../../../examples/web-graphics/scene-session.mjs';

const SEGMENTS=48, STRIDE=8;
// Profile bands per lathe ID: barrel, rim, bell, shell, dish.
const BANDS={11:5,12:8,13:8,14:6,15:7};

function geometries(target){
  const name=target==='wasm32'?'orbital':'orbital64';
  const bytes=readFileSync(new URL('../../../dist/web-graphics/orbital/'+name+'.wasm',import.meta.url));
  const session=openScene(bytes,{target,profile:'ORB1'});
  const staged=session.step({width:1440,height:900});
  staged.commit();
  const shapes=new Map();
  for(const r of staged.records) if(r.vertices){
    assert.ok(!shapes.has(r.id),'geometry '+r.id+' is emitted once');
    shapes.set(r.id,r);
  }
  session.dispose();
  return shapes;
}

// Compare triangle corners in draw order to the old per-quad mapping.
// Adjacent quads now share vertices but must keep their original winding.
function checkCorners(id,vertices,indices){
  const right=[0,1,1,0,1,0];
  for(let k=0;k<indices.length;k++){
    const i=indices[k]*STRIDE;
    const u=id===10?vertices[i]+.5:(Math.floor(k/6)%SEGMENTS+right[k%6])/SEGMENTS;
    const v=vertices[i+(id===10?1:2)]+.5;
    assert.equal(vertices[i+6],Math.fround(u));
    assert.equal(vertices[i+7],Math.fround(v));
  }
}

function actual(vertices){
  const uv=new Float32Array(vertices.length/STRIDE*2);
  for(let i=0;i<uv.length/2;i++) uv.set(vertices.subarray(i*STRIDE+6,i*STRIDE+8),2*i);
  return uv;
}

for(const target of ['wasm32','wasm64']) test(target+' UVs match the original mapping bit for bit',()=>{
  const shapes=geometries(target);
  assert.deepEqual([...shapes.keys()].sort(),[10,11,12,13,14,15]);
  for(const [id,{vertices,indices}] of shapes){
    const quads=id===10?6:SEGMENTS*BANDS[id];
    assert.equal(vertices.length,(id===10?24:BANDS[id]*(SEGMENTS+1)*2)*STRIDE,'vertices of '+id);
    assert.equal(indices.length,quads*6,'indices of '+id);
    checkCorners(id,vertices,indices);
  }
});

test('both targets emit the same geometry',()=>{
  const a=geometries('wasm32'),b=geometries('wasm64');
  for(const [id,{vertices,indices}] of a){
    assert.deepEqual(b.get(id).vertices,vertices);
    assert.deepEqual(b.get(id).indices,indices);
  }
});

test('the lathe seam reaches u=1 instead of wrapping back to zero',()=>{
  const shapes=geometries('wasm32');
  for(const id of Object.keys(BANDS).map(Number)){
    const uv=actual(shapes.get(id).vertices);
    for(let band=0;band<BANDS[id];band++){
      const first=band*(SEGMENTS+1)*4;
      const last=first+SEGMENTS*4;
      assert.equal(uv[first],0);
      assert.equal(uv[last+2],1);
      assert.equal(uv[last],1);
      assert.equal(uv[last-4],Math.fround(47/48));
    }
  }
});
