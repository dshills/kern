// The environment filter and the options of frame.photo, without a browser.
// Pixels are in direct-photo.browser.mjs.
import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {FIRST_ROUGHNESS, LAYERS, ROUGHNESS_STEP, SPECULAR_LAYERS, filterEnvironment, half} from '../../examples/web-graphics/direct/photo-environment.mjs';
import {CURVE, photoMode} from '../../examples/web-graphics/direct/photo.mjs';
import {display, lobe, sky, toneScale} from './direct-photo-reference.mjs';

const value = h => h < 1024 ? h*2**-24 : (1+(h&1023)/1024)*2**((h>>10)-15);
const uniform = (height, rgb) => ({id:1,width:2*height,height,pixels:new Float32Array(6*height*height).map((_,i) => rgb[i%3])});

test('half floats round to the nearest', () => {
  for (let h = 0; h < 0x7c00; h++) assert.equal(half(value(h)),h);
  for (const h of [0,1,1022,1023,1024,5000,0x7bfe]) {
    const a = value(h), b = value(h+1);
    assert.equal(half(Math.fround(a+(b-a)*.49)),h);
    assert.equal(half(Math.fround(a+(b-a)*.51)),h+1);
  }
  assert.equal(half(65504),0x7bff);
});

test('a uniform sky stays uniform at every size, up to the largest radiance', () => {
  for (const height of [1,3,32,128]) for (const rgb of [[1,.5,0],[65504,1,0]]) {
    const {base,layers} = filterEnvironment(uniform(height,rgb));
    for (const data of [base,layers]) for (let i = 0; i < data.length; i += 4) {
      assert.deepEqual([...data.subarray(i,i+4)],[...rgb.map(half),0x3c00]);
    }
  }
});

test('the base map is the source in wire order, with values above one', () => {
  const source = sky(), {base,width,height} = filterEnvironment(source);
  assert.deepEqual([width,height],[64,32]);
  let most = 0;
  source.pixels.forEach((x,i) => {
    const got = value(base[4*Math.floor(i/3)+i%3]);
    assert.ok(Math.abs(got-x) <= x/2048+1e-7);
    most = Math.max(most,got);
  });
  assert.ok(most > 30);
});

for (const height of [32,20]) test('filtered layers match a plain sum, height '+height, () => {
  const source = sky(1,height), {layers,cols,rows} = filterEnvironment(source);
  const worst = [];
  for (let layer = 0; layer < LAYERS; layer++) {
    const roughness = layer < SPECULAR_LAYERS ? FIRST_ROUGHNESS+ROUGHNESS_STEP*layer : 0;
    let most = 0;
    for (let row = 0; row < rows; row += 8) for (let col = 0; col < cols; col += row%(rows-1) ? 13 : 43) {
      const b = Math.PI*(.5-row/(rows-1)), a = 2*Math.PI*((col+.5)/cols-.5);
      const expected = lobe(source,[Math.cos(b)*Math.cos(a),Math.sin(b),Math.cos(b)*Math.sin(a)],roughness);
      expected.forEach((x,k) => { most = Math.max(most,Math.abs(value(layers[4*((layer*rows+row)*cols+col)+k])/x-1)); });
    }
    worst.push(most);
  }
  console.log('  worst relative error by layer: '+worst.map(x => (100*x).toFixed(2)+'%').join(' '));
  assert.ok(Math.max(...worst) < .03);
});

test('filtered poles do not depend on the column', () => {
  const {layers,cols,rows} = filterEnvironment(sky());
  for (let layer = 0; layer < LAYERS; layer++) for (const row of [0,rows-1]) {
    const at = 4*(layer*rows+row)*cols;
    for (let col = 1; col < cols; col++) assert.deepEqual(layers.subarray(at+4*col,at+4*col+4),layers.subarray(at,at+4));
  }
});

test('an environment object is filtered once', () => {
  const source = sky(), first = filterEnvironment(source);
  assert.equal(filterEnvironment(source),first);
  const copy = filterEnvironment({...source});
  assert.notEqual(copy,first);
  assert.deepEqual(copy,first);
});

test('bad environments and options are named', () => {
  const good = sky(7), bad = change => () => filterEnvironment({...good,...change});
  assert.throws(bad({width:32}),/Environment 7 must be twice as wide/);
  assert.throws(bad({width:258,height:129}),/height from 1 to 128/);
  assert.throws(bad({pixels:[...good.pixels]}),/Float32Array of 6144/);
  assert.throws(bad({pixels:good.pixels.subarray(3)}),/Float32Array/);
  for (const x of [NaN,-1,Infinity,65536]) {
    const pixels = good.pixels.slice();
    pixels[100] = x;
    assert.throws(bad({pixels}),/invalid radiance/);
  }
  const photo = {gain:1,environment:null};
  assert.equal(photoMode({shading:'diffuse'}),'');
  assert.equal(photoMode({shading:'pbr',photo}),'photo');
  assert.equal(photoMode({shading:'pbr',photo:{gain:1,environment:good}}),'sky');
  assert.throws(() => photoMode({shading:'diffuse',photo}),/needs shading/);
  assert.throws(() => photoMode({shading:'pbr',toneMapping:'neutral',photo}),/its own tone mapping/);
  for (const gain of [0,-1,NaN,Infinity,1e39,undefined]) assert.throws(() => photoMode({shading:'pbr',photo:{gain}}),/Invalid photo gain/);
});

test('the curve has the constants of std/render, and the reference agrees', () => {
  const text = readFileSync(new URL('../../std/render.kern',import.meta.url),'utf8');
  for (const [name,x] of Object.entries(CURVE)) {
    assert.equal(Number(text.match(new RegExp('^const '+name+': f64 = ([0-9.]+)f64$','m'))?.[1]),x,name);
  }
  assert.equal(toneScale(.18),1);
  assert.ok(1e5*toneScale(1e5) < 2);
  // By hand: .3*(.3+.0245786)-.000090537 over .3*(.3*.983729+.432951)+.238081
  // is .21310, which sRGB encodes as 127.24. Gray stays gray.
  for (const x of display([.18,.18,.18])) assert.ok(Math.abs(x-127.24) < .05,String(x));
});
