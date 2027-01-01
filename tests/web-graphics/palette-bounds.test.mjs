import {test} from 'node:test';
import assert from 'node:assert/strict';
import {affineBounds,bindBoxes,posedBounds} from '../../examples/web-graphics/direct/palette-bounds.mjs';

const identity = [1,0,0,0, 0,1,0,0, 0,0,1,0];
const f = Math.fround, max = (2-2**-23)*2**127;
function pose(...rows) {
  return {op:19,id:11,jointCount:rows.length,rigLow:42,rigHigh:0,
    rows:new Float32Array(rows.flat()),revision:Object.freeze({})};
}
function mesh(points, lanes, jointCount = 4, stride = 6) {
  const vertices = new Float32Array(stride*points.length);
  const joints = new Uint16Array(4*points.length), weights = new Float32Array(joints.length);
  points.forEach((p,v) => {
    vertices.set([...p,0,0,1],stride*v);
    if (stride === 12) vertices.set([1,0,0,1],stride*v+8);
    lanes[v].forEach(([j,w],i) => {
      joints[4*v+i] = j;
      weights[4*v+i] = w;
    });
  });
  return [{op:18,id:4,geometry:2,vertexCount:points.length,jointCount,rigLow:42,rigHigh:0,joints,weights},
    {op:2,id:2,stride,vertices,indices:new Uint32Array([0,1,2])}];
}

test('bind boxes include every contributor, skip empty joints and survive independent revisions', () => {
  const [skin,g] = mesh([[0,0,0],[2,0,0],[1,2,0]], [[[0,1]],[[1,1]],[[0,.5],[1,.5]]]);
  const bind = bindBoxes(skin,g);
  assert.deepEqual(bind.boxes,[
    {min:[0,0,0],max:[1,2,0]}, {min:[1,0,0],max:[2,2,0]}, null,null]);
  assert.throws(() => { bind.boxes[0].min[0] = 3; },TypeError);
  const a = pose(identity,identity,identity,identity), b = {...pose(identity,identity,identity,identity),id:21};
  const rest = posedBounds(skin,g,a), other = posedBounds(skin,g,b);
  assert.notEqual(rest,other);
  const moved = pose(identity,[0,-1,0,1, 1,0,0,-1, 0,0,1,0],identity,identity);
  const box = posedBounds(skin,g,moved);
  assert.ok(box.min[0] < -1 && box.min[0] > -1.0001 && box.max[0] < 1.0001);
  assert.ok(rest.max[0] >= 2 && rest.max[0] < 2.0001);
  assert.throws(() => { box.max[1] = 0; },TypeError);
  assert.equal(posedBounds(skin,g,{...moved}),box);
  assert.equal(posedBounds(skin,g,a),rest);
  assert.equal(posedBounds(skin,g,b),other);
  assert.equal(bindBoxes(skin,g),bind);
  assert.notEqual(posedBounds({...skin,id:30},g,moved),box);
  assert.throws(() => posedBounds(skin,g,{...a,rigLow:43}),/Mismatched/);
});

test('reject overflow before cancellation, including zero-weight padding only', () => {
  const c = f(Math.SQRT1_2);
  const rotation = [c,c,0,-max/2, -c,c,0,0, 0,0,1,0];
  const p = [max*.875,max*.875,0];
  assert.ok(c*p[0]+c*p[1]-max/2 < max);
  assert.throws(() => affineBounds({min:p,max:p},rotation),/finite/);
  const data = mesh([p,p,p],Array(3).fill([[1,1]]),3);
  const rest = posedBounds(...data,pose(identity,identity,rotation));
  assert.ok(rest.min[0] > max*.87);
  assert.throws(() => posedBounds(...data,pose(rotation,identity,identity)),/finite/);
  assert.throws(() => posedBounds(...data,pose(identity,rotation,identity)),/finite/);
  const scaling = [...identity];
  scaling[0] = 2;
  scaling[3] = -max;
  assert.throws(() => affineBounds(rest,scaling),/finite/);
});

test('cancellation encloses both contracted and separately rounded dots', () => {
  const c = f(Math.SQRT1_2), t = -f(3*c);
  const p = [3,0,0];
  const data = mesh([p,p,p],Array(3).fill([[0,1]]),1);
  const box = posedBounds(...data,pose([c,-c,0,t, c,c,0,0, 0,0,1,0]));
  const contracted = f(3*c+t), separate = f(f(3*c)+t);
  assert.ok(contracted > separate);
  assert.ok(box.min[0] <= separate && box.max[0] >= contracted);
});

test('flush-to-zero can discard a macroscopic product before a cancelling translation', () => {
  const p = [0,2**125,0], tiny = 2**-127;
  const box = affineBounds({min:p,max:p},[1,tiny,0,-.25, -tiny,1,0,0, 0,0,1,0]);
  assert.ok(box.min[0] <= -.25 && box.max[0] >= 0);
});

test('brute-force f64 and rounded f32 skinning stay inside across strides and scales', () => {
  let seed = 471;
  const rand = () => (seed = (Math.imul(seed,1664525)+1013904223) >>> 0)/2**32;
  for (const stride of [6,8,12]) for (const scale of [2**-130,1,2**50,2**120]) {
    const coord = () => (2*rand()-1)*scale;
    const points = Array.from({length:96},() => [coord(),coord(),coord()]);
    const lanes = points.map((_,v) => {
      const w = Array.from({length:1+v%4},rand).sort((a,b) => b-a);
      const sum = w.reduce((a,b) => a+b);
      return w.map((x,i) => [(i+v)%4,x/sum]);
    });
    const [skin,g] = mesh(points,lanes,4,stride);
    for (let frame = 0; frame < 12; frame++) {
      const palette = pose(...Array.from({length:4},() => {
        const a = 6*rand(), b = 6*rand(), c = Math.cos(a), s = Math.sin(a);
        const u = Math.cos(b), t = Math.sin(b);
        return [c,-s*u,s*t,coord(), s,c*u,-c*t,coord(), 0,t,u,coord()];
      }));
      const box = posedBounds(skin,g,palette);
      for (const round of [f,x=>x]) for (let v = 0; v < points.length; v++) {
        const w = skin.weights.subarray(4*v,4*v+4);
        const sum = w.reduce((a,b) => round(a+b),0);
        for (let k = 0; k < 3; k++) {
          let result = 0;
          for (let i = 3; i >= 0; i--) {
            const r = 12*skin.joints[4*v+i]+4*k;
            let dot = palette.rows[r+3];
            for (let j = 0; j < 3; j++) {
              dot = round(dot+round(palette.rows[r+j]*g.vertices[stride*v+j]));
            }
            result = round(result+round(round(w[i]/sum)*dot));
          }
          assert.ok(box.min[k] <= result && result <= box.max[k]);
        }
      }
    }
  }
});
