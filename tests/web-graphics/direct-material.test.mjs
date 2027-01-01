// The energy and the opt-in of physically based direct shading, without a
// browser. Pixels are in direct-material.browser.mjs.
import test from 'node:test';
import assert from 'node:assert/strict';
import {directFrame} from '../../examples/web-graphics/direct/frame.mjs';
import {createRenderer} from '../../examples/web-graphics/direct/webgl2.mjs';
import {SceneRegistry} from '../../examples/web-graphics/scene-protocol.mjs';
import {ambient, brdf, fitted, ggx, neutral} from './direct-material-reference.mjs';
import {camera, frame, material, record, triangle, words} from './protocol-fixtures.mjs';

const ROUGHNESS = [.05,.12,.3,.5,.75,1], COSINES = [.02,.08,.2,.45,.7,.95,1];
const view = c => [Math.sqrt(1-c*c),0,c];

// Average over the hemisphere of light, drawn from the GGX half-vectors.
// weigh(l, nl, vh) is the integrand without the distribution term.
function highlight(roughness, c, weigh, N = 120) {
  const a2 = roughness**4, v = view(c);
  let sum = 0;
  for (let i = 0; i < N; i++) for (let j = 0; j < N; j++) {
    const u = (i+.5)/N, turn = Math.PI*(j+.5)/N, nh = Math.sqrt((1-u)/(1+(a2-1)*u)), s = Math.sqrt(1-nh*nh);
    const h = [s*Math.cos(turn),s*Math.sin(turn),nh], vh = v[0]*h[0]+c*nh, nl = 2*vh*nh-c;
    if (vh <= 0 || nl <= 0) continue;
    const density = a2/(Math.PI*(nh*nh*(a2-1)+1)**2)*nh/(4*vh);
    sum += weigh(nl,nh,vh)/density;
  }
  return sum/N**2;
}

test('the fitted tables match the GGX integral and err toward less light', () => {
  let low = Infinity, high = 0, worst = 0;
  for (const r of ROUGHNESS) for (const c of COSINES) {
    const [total,edge] = fitted(c,r);
    const exact = highlight(r,c,(nl,nh) => ggx(nl,c,nh,r)*nl);
    const grazing = highlight(r,c,(nl,nh,vh) => ggx(nl,c,nh,r)*nl*(1-vh)**5);
    low = Math.min(low,total/exact);
    high = Math.max(high,total/exact);
    worst = Math.max(worst,Math.abs(edge-grazing));
  }
  console.log('fit over exact',low.toFixed(4),'to',high.toFixed(4),'edge error',worst.toFixed(4));
  assert.ok(low > .995 && high < 1.045 && worst < .015);
});

// Ambient light is a uniform sky, so a sky made of suns must look the same.
test('suns from everywhere add up to ambient light and never to more energy', () => {
  let most = 0, gain = 0, loss = 0;
  for (const metalness of [0,.5,1]) for (const albedo of [0,1]) for (const r of ROUGHNESS) for (const c of COSINES) {
    const material = {albedo,metalness,roughness:r}, v = view(c), N = 48, a2 = r**4;
    let sum = 0;
    // Draw from the highlight and from a cosine lobe, and weigh by both.
    for (const lobe of [0,1]) for (let i = 0; i < N; i++) for (let j = 0; j < N; j++) {
      const u = (i+.5)/N, turn = Math.PI*(j+.5)/N;
      let l;
      if (lobe) { const s = Math.sqrt(u); l = [s*Math.cos(turn),s*Math.sin(turn),Math.sqrt(1-u)]; }
      else {
        const nh = Math.sqrt((1-u)/(1+(a2-1)*u)), s = Math.sqrt(1-nh*nh), h = [s*Math.cos(turn),s*Math.sin(turn),nh];
        const vh = v[0]*h[0]+c*nh;
        l = h.map((x,k) => 2*vh*x-v[k]);
        if (vh <= 0 || l[2] <= 0) continue;
      }
      const h = l.map((x,k) => x+v[k]), size = Math.hypot(...h), nh = Math.min(1,h[2]/size);
      const fromHighlight = a2/(Math.PI*(nh*nh*(a2-1)+1)**2)*nh/(2*size);
      sum += brdf(material,[0,0,1],v,l)/(fromHighlight+l[2]/Math.PI);
    }
    sum /= N**2;
    const sky = ambient(material,c), label = JSON.stringify({...material,c,sum,sky});
    most = Math.max(most,sum);
    gain = Math.max(gain,sum-sky);
    loss = Math.max(loss,sky-sum);
    assert.ok(sum <= 1.01 && sky <= 1+1e-12,label);
    // The diffuse part of sunlight also loses what the coat reflects on the
    // way in, at most a tenth. The rest is the error of the fit.
    assert.ok(sum-sky < .015 && sky-sum < .1*(1-metalness)*albedo+.04,label);
  }
  console.log('most reflected',most.toFixed(4),'suns over sky',gain.toFixed(4),'under',loss.toFixed(4));
});

function registry() {
  const scene = new SceneRegistry();
  scene.stage(frame(camera,triangle,material,record(1,1,words(0)),record(4,4,words(1,2,3)))).commit();
  return scene;
}

test('a frame asks for the shading, and diffuse is the default', () => {
  const scene = registry(), read = options => directFrame(scene,64,64,'webgl2',options);
  assert.equal(read().shading,'diffuse');
  assert.equal(read({}).shading,'diffuse');
  const frame = read({shading:'pbr'});
  assert.equal(frame.shading,'pbr');
  assert.deepEqual(frame.eye,[0,0,5]);
  assert.deepEqual([frame.draws[0].roughness,frame.draws[0].metalness],[.25,0]);
  for (const shading of ['PBR',null,'toString']) assert.throws(() => read({shading}),/Unknown direct shading/);
});

test('the neutral shoulder keeps colors up to .8, never clips and keeps their order', () => {
  const ratios = [1,.7,.2], at = peak => neutral(ratios.map(x => x*peak));
  for (const peak of [0,.3,.8]) at(peak).forEach((x,i) => assert.ok(Math.abs(x-ratios[i]*peak) < 1e-12));
  assert.ok(Math.abs((at(.8+1e-6)[0]-at(.8)[0])/1e-6-1) < 1e-4,'The slope jumps');
  let last = at(.8);
  for (let peak = .81; peak < 1e6; peak *= 1.05) {
    const c = at(peak);
    assert.ok(c.every((x,i) => x > last[i]) && c[0] < 1 && c[0] > c[1] && c[1] > c[2],'Peak '+peak);
    last = c;
  }
  assert.ok(Math.min(...last) > .999,'Glare must fade to white');
});

test('a frame asks for tone mapping, and none is the default', () => {
  const scene = registry(), read = options => directFrame(scene,64,64,'webgl2',options);
  assert.equal(read().toneMapping,'none');
  assert.equal(read({shading:'pbr'}).toneMapping,'none');
  for (const shading of ['diffuse','pbr']) assert.equal(read({shading,toneMapping:'neutral'}).toneMapping,'neutral');
  for (const toneMapping of ['Neutral',null,true,'toString']) assert.throws(() => read({toneMapping}),/Unknown tone mapping/);
});

test('WebGL 2 compiles the material shader once, on first use, and frees it', async () => {
  const live = new Set(), sources = [], set = new Map();
  const gl = new Proxy({},{get(_,name) {
    if (/^[A-Z_0-9]+$/.test(name)) return name;
    return (...args) => {
      if (name.startsWith('create')) { const made = {name}; live.add(made); return made; }
      if (name.startsWith('delete') && args[0]) assert(live.delete(args[0]),'Deleted twice');
      if (name === 'shaderSource') sources.push(args[1]);
      if (name.startsWith('uniform')) set.set(args[0],args.at(-1));
      return {getError:0,isContextLost:false,getProgramParameter:true,getUniformLocation:args[1]}[name];
    };
  }});
  const open = () => createRenderer(Object.assign(new EventTarget(),{getContext:() => gl}));
  const scene = registry(), read = options => directFrame(scene,64,64,'webgl2',options);
  const renderer = await open(), {shading,...older} = read();
  assert.equal(shading,'diffuse');
  renderer.draw(read());
  renderer.draw(older); // Callers that build their own frames have no shading.
  assert.equal(sources.length,2);
  assert.ok(!sources.join().includes('roughness') && !set.has('roughness') && !set.has('eye'));
  const before = live.size;
  for (const options of [{shading:'pbr'},{},{shading:'pbr'}]) renderer.draw(read(options));
  assert.equal(sources.length,4);
  assert.equal(live.size,before+1);
  assert.deepEqual([set.get('roughness'),set.get('metalness'),set.get('eye')],[.25,0,[0,0,5]]);
  // Tone mapping adds one program to each shading and leaves the others alone.
  const clamped = [...sources];
  assert.ok(!clamped.join().includes('tone'));
  for (const toneMapping of ['neutral','none','neutral']) for (const shading of ['diffuse','pbr']) {
    renderer.draw(read({shading,toneMapping}));
  }
  assert.equal(sources.length,8);
  assert.equal(live.size,before+3);
  assert.deepEqual(sources.slice(4).map(s => s.includes('tone(')),[false,true,false,true]);
  assert.deepEqual([sources[4],sources[6]],[clamped[0],clamped[2]]);
  renderer.dispose();
  assert.equal(live.size,0);

  const other = await open();
  assert.throws(() => other.draw({...read(),shading:'toon'}),/Unknown direct shading toon/);
  const last = await open();
  assert.throws(() => last.draw({...read(),toneMapping:'film'}),/Unknown tone mapping film/);
  assert.equal(live.size,0);
});
