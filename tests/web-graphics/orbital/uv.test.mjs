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

// The mapping materials.mjs used to infer from vertex order. Float32Array
// rounds exactly as the former Float32BufferAttribute did.
function expected(id,vertices){
  const uv=new Float32Array(vertices.length/STRIDE*2);
  for(let i=0;i<uv.length/2;i++){
    const x=vertices[i*STRIDE],y=vertices[i*STRIDE+1],z=vertices[i*STRIDE+2];
    uv[2*i]=id===10?x+.5:(Math.floor(i/4)%SEGMENTS+Number(i%4===1||i%4===2))/SEGMENTS;
    uv[2*i+1]=(id===10?y:z)+.5;
  }
  return uv;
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
    assert.equal(vertices.length,quads*4*STRIDE,'vertices of '+id);
    assert.equal(indices.length,quads*6,'indices of '+id);
    assert.deepEqual(actual(vertices),expected(id,vertices),'UVs of '+id);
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
      const last=(band*SEGMENTS+SEGMENTS-1)*8;
      assert.equal(uv[band*SEGMENTS*8],0);
      assert.equal(uv[last+2],1);
      assert.equal(uv[last+4],1);
      assert.equal(uv[last],Math.fround(47/48));
    }
  }
});
