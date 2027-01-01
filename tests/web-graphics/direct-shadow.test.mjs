// Placement of the directional shadow map. Pixels are in
// direct-shadow.browser.mjs.
import test from 'node:test';
import assert from 'node:assert/strict';
import {SceneRegistry} from '../../examples/web-graphics/scene-protocol.mjs';
import {directFrame} from '../../examples/web-graphics/direct/frame.mjs';
import {mapContent, reuseMaps, sameContent, shadowFilter} from '../../examples/web-graphics/direct/shadow.mjs';
import {camera, floats, frame, material, matrices, record, triangle, words} from './protocol-fixtures.mjs';

const sun = (id, ...direction) => record(8,id,floats(1,1,1,2,...direction));
const move = (id, at, scale = [1,1,1]) => record(6,id,floats(...at,0,0,0,1,...scale));
function scene(...extra) {
  const registry = new SceneRegistry();
  const step = (...records) => registry.stage(frame(...records)).commit();
  step(camera,triangle,material,record(1,1,words(0)),record(4,4,words(1,2,3)),record(4,5,words(0,2,3)),
    sun(20,.6,0,-.8),...extra);
  return {step,draw:(shadow, width = 64, backend = 'webgpu') => directFrame(registry,width,48,backend,{shadow})};
}
const apply = (m, p) => [0,1,2].map(k => m[k]*p[0]+m[4+k]*p[1]+m[8+k]*p[2]+m[12+k]);
const scaleOf = ({matrix:m}) => Math.hypot(m[0],m[4],m[8]);

test('a frame has a shadow only on request and with something to cast it', () => {
  const {step,draw} = scene();
  for (const off of [undefined,false]) assert.ok(!('shadow' in draw(off)));
  assert.deepEqual(draw(true).shadow,draw({}).shadow);
  assert.equal(draw(true).shadow.size,2048);
  step(record(11,4),record(11,5));
  assert.ok(!('shadow' in draw(true)));
  const dark = scene();
  dark.step(record(11,20));
  assert.ok(!('shadow' in dark.draw(true)));
});

test('a light ID selects the same sun as the lighting', () => {
  const {draw} = scene(sun(21,0,-1,0),sun(22,-1,0,0));
  assert.deepEqual([draw(true),draw({light:20}),draw({light:21}),draw({light:22})].map(f => f.shadow.sun),[0,0,1,2]);
  for (const light of [20,21,22]) {
    const {shadow:{sun,matrix:m},toSun} = draw({light});
    const z = [m[2],m[6],m[10]].map(x => x/scaleOf({matrix:m}));
    z.forEach((x,k) => assert.ok(Math.abs(x-toSun[3*sun+k]) < 1e-6));
  }
  assert.throws(() => draw({light:4}),/No directional light has ID 4/);
});

test('the map covers every instance, nearest to the sun at the smallest depth', () => {
  const {step,draw} = scene(record(5,6,words(1,2,3,40),matrices(40,-3)),move(1,[2,-1,4],[.5,2,3]));
  for (const direction of [[.6,0,-.8],[0,-1,0],[0,1,0],[1,0,0],[-.36,-.48,.8]]) {
    step(sun(20,...direction));
    const {draws,shadow:{matrix,depth,size}} = draw(true), limit = 1-2*6/size;
    for (const {node,world,geometry} of draws) for (let at = 0; at < (node.matrices?.length ?? 16); at += 16) {
      for (let i = 0; i < geometry.vertices.length; i += geometry.stride) {
        let p = geometry.vertices.slice(i,i+3);
        if (node.matrices) p = apply(node.matrices.slice(at,at+16),p);
        const [x,y,z] = apply(matrix,apply(world,p)), d = depth[0]-depth[1]*z;
        assert.ok(Math.abs(x) < limit && Math.abs(y) < limit && d > 0 && d < 1,[x,y,d].join());
      }
    }
    // Right-handed, or the shaders would flip the normal.
    const [x,y,z] = [0,1,2].map(k => [matrix[k],matrix[4+k],matrix[8+k]]);
    assert.ok(x[0]*(y[1]*z[2]-y[2]*z[1])+x[1]*(y[2]*z[0]-y[0]*z[2])+x[2]*(y[0]*z[1]-y[1]*z[0]) > 0);
  }
});

test('the camera never moves the map, and animation moves it by whole texels', () => {
  const {step,draw} = scene(move(1,[9,0,0]));
  const first = draw(true).shadow;
  step(record(9,8,floats(3,7,-2,1,0,0,.4,.5,90)));
  assert.deepEqual(draw(true,200,'webgl2').shadow,first);
  let moved = 0;
  for (let i = 1; i <= 50; i++) {
    step(move(1,[9+.0037*i,.0021*i,0]));
    const {matrix,size} = draw(true).shadow;
    assert.deepEqual(matrix.slice(0,12),first.matrix.slice(0,12));
    for (const k of [12,13]) {
      const texels = (matrix[k]-first.matrix[k])*size/2;
      assert.ok(Math.abs(texels-Math.round(texels)) < 2e-3,'Moved '+texels+' texels');
      if (Math.round(texels)) moved++;
    }
  }
  assert.ok(moved > 10,'The test must cross texels');
  // Growth changes the scale only in steps, and never by more than one.
  const scales = new Set();
  for (let i = 0; i < 100; i++) { step(move(1,[9+.09*i,0,0])); scales.add(scaleOf(draw(true).shadow)); }
  assert.ok(scales.size > 4 && scales.size < 12,scales.size+' scales');
  // A change of the light keeps the scale.
  step(sun(20,0,-.6,-.8));
  assert.ok(Math.abs(scaleOf(draw(true).shadow)/[...scales].at(-1)-1) < 1e-6);
});

test('bounds fix the map, but its depth still covers the scene', () => {
  const {step,draw} = scene(), bounds = {center:[.5,.2,.1],radius:2};
  const first = draw({bounds,size:512}).shadow;
  assert.ok(Math.abs(1/scaleOf(first)-2*512/496) < 1e-6);
  step(move(1,[-60,0,80]));
  const next = draw({bounds,size:512}).shadow, z = apply(next.matrix,[-60,0,80])[2], d = next.depth[0]-next.depth[1]*z;
  assert.deepEqual(next.matrix,first.matrix);
  assert.ok(d > 0 && d < 1);
});

test('changed geometry and instances replace cached boxes', () => {
  const {step,draw} = scene(record(5,6,words(0,2,3,2),matrices(2,0)));
  const scale = () => scaleOf(draw(true).shadow), first = scale();
  step(record(12,6,words(2),matrices(2,50)));
  const batch = scale();
  assert.ok(batch < first/10);
  step(record(2,2,words(3,3),floats(0,0,0,0,0,1,500,0,0,0,0,1,0,1,0,0,0,1),words(0,1,2)));
  assert.ok(scale() < batch/4);
});

test('map content follows what the depth pass reads, and nothing else', () => {
  const {step,draw} = scene(record(5,6,words(1,2,3,2),matrices(2,0)));
  let last = mapContent(draw(true));
  const stays = (name, frame = draw(true)) => assert.ok(sameContent(last,mapContent(frame)),name);
  const changes = (name, frame = draw(true)) => {
    const next = mapContent(frame);
    assert.ok(!sameContent(last,next) && !sameContent(next,last),name);
    last = next;
  };
  assert.ok(!sameContent(undefined,last));
  stays('another collection of the same scene');
  step(record(9,8,floats(3,7,-2,1,0,0,.4,.5,90)));
  stays('camera');
  stays('bias and viewport',draw({bias:3},200));
  stays('softness',draw({softness:.1}));
  stays('all nodes by ID',draw({casters:[6,5,4]}));
  step(record(3,3,floats(.1,.2,.3,.4,.5)));
  stays('material');
  step(move(1,[.01,0,0]));
  changes('parent transform');
  step(record(12,6,words(2),matrices(2,.01)));
  changes('instances');
  step(triangle);
  changes('geometry');
  step(sun(20,0,-.6,-.8));
  changes('light');
  changes('size',draw({size:1024}));
  changes('casters',draw({size:1024,casters:[4]}));
  changes('other casters',draw({size:1024,casters:[5]}));
  // Bounds that move across the light keep the depth range, but not the matrix.
  step(sun(20,0,-1,0));
  const [here,there] = [0,1].map(x => draw({bounds:{center:[x,0,0],radius:9}}));
  assert.deepEqual(here.shadow.depth,there.shadow.depth);
  changes('bounds',here);
  changes('bounds moved across the light',there);
  // Numbers are copies, so a caller may edit a frame in place.
  const frame = draw(true);
  changes('all casters',frame);
  frame.draws[0].world = [...frame.draws[0].world];
  stays('equal numbers',frame);
  frame.draws[0].world[12] += 1;
  changes('edited in place',frame);
});

test('softness is a width in the world, within what the filter can reach', () => {
  const {step,draw} = scene(), bounds = {center:[0,0,0],radius:2};
  const plain = draw({bounds}).shadow, texel = size => 2*2*size/(size-16)/size;
  assert.ok(!('softness' in plain));
  assert.deepEqual(draw({bounds,softness:0}).shadow,plain);
  // Everything else is the same, so turning it on keeps the map.
  const {softness,...rest} = draw({bounds,softness:10*texel(2048)}).shadow;
  assert.deepEqual(rest,plain);
  assert.ok(Math.abs(softness-5) < 1e-9);
  const reach = (softness, size = 2048) => draw({bounds,size,softness}).shadow.softness;
  assert.ok(Math.abs(reach(13*texel(2048),1024)*texel(1024)-6.5*texel(2048)) < 1e-9);
  assert.deepEqual([1e-9,1e-300,99,1e300].map(s => reach(s)),[3,3,7,7]);
  // It does not depend on where the map is or on the backend.
  step(sun(20,0,-.6,-.8));
  assert.ok(Math.abs(reach(10*texel(2048))-5) < 1e-9);
  assert.deepEqual(draw({softness:.1},64,'webgl2').shadow,draw({softness:.1}).shadow);
});

test('a list gives each light its own shadow, in the order of the lights', () => {
  const {step,draw} = scene(sun(21,0,-1,0),sun(22,-1,0,0)), one = draw({light:21,size:512}).shadow;
  const list = draw([{light:22,softness:.1},{light:21,size:512},true]).shadow;
  assert.deepEqual(list.map(s => [s.sun,s.size]),[[0,2048],[1,512],[2,2048]]);
  assert.deepEqual(list[1],one);
  assert.equal(shadowFilter(list),'hard+hard+soft');
  assert.deepEqual([undefined,true,{softness:1}].map(s => shadowFilter(draw(s).shadow)),[false,'hard','soft']);
  // Whatever casts nothing leaves the list, and one shadow is never a list.
  assert.deepEqual(draw([{light:21,size:512}]).shadow,one);
  assert.deepEqual(draw([{light:20,casters:[]},{light:21,size:512}]).shadow,one);
  assert.ok(!('shadow' in draw([])) && !('shadow' in draw([{casters:[]}])));
  assert.throws(() => draw([{light:21},{light:21,size:512}]),/Two shadows/);
  assert.throws(() => draw([true,{light:20}]),/Two shadows/);
  assert.throws(() => draw([true,{light:4}]),/No directional light has ID 4/);
  assert.throws(() => draw([true,{light:21,size:1}]),/map size/);
  step(record(11,4),record(11,5));
  assert.ok(!('shadow' in draw([true,{light:21}])));
});

test('kept maps go to the shadows that they already show', () => {
  const {draw} = scene(sun(21,0,-1,0),sun(22,-1,0,0));
  const frame = draw([20,21,22].map(light => ({light}))), contents = frame.shadow.map(shadow => mapContent({...frame,shadow}));
  const maps = contents.map(content => ({size:2048,content})), [a,b,c] = maps, pick = (have, ...want) =>
    reuseMaps(have,want.map(i => frame.shadow[i]),want.map(i => contents[i]));
  assert.deepEqual(pick(maps,0,1,2),{taken:[a,b,c],unused:[]});
  assert.deepEqual(pick(maps,1,2),{taken:[b,c],unused:[a]});
  assert.deepEqual(pick(maps),{taken:[],unused:[a,b,c]});
  // A match comes before any other map of the same size.
  assert.deepEqual(pick([c,b],0,2).taken,[b,c]);
  assert.deepEqual(pick([{...a,size:512}],0),{taken:[],unused:[{...a,size:512}]});
  assert.deepEqual(pick([],0),{taken:[],unused:[]});
});

test('rejects bad options and scales that f32 cannot hold', () => {
  const {step,draw} = scene();
  for (const size of [0,63,100.5,8193,NaN,'512']) assert.throws(() => draw({size}),/map size/);
  for (const bias of [-1,NaN,Infinity]) assert.throws(() => draw({bias}),/bias/);
  for (const softness of [-1,NaN,Infinity,'1e999']) assert.throws(() => draw({softness}),/softness/);
  for (const bounds of [{},{radius:1},{center:[0,0,0],radius:0},{center:[0,0],radius:1},{center:[0,NaN,0],radius:1}]) {
    assert.throws(() => draw({bounds}),/bounds/);
  }
  step(move(1,[0,0,0],[2**100,2**100,2**100]));
  assert.ok(draw(true).shadow);
  assert.throws(() => draw({bounds:{center:[0,0,0],radius:1e-45}}),/f32/);
});
