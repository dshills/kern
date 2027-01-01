import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {createRequire} from 'node:module';
import test from 'node:test';

const root = new URL('../../../examples/web-graphics/',import.meta.url);
const {chromium} = createRequire(new URL('package.json',root))('playwright');

test('Chrome WebGL 2 draws PAL1 color and moving shadows and shares uploads', async t => {
  const browser = await chromium.launch({channel:'chrome'});
  t.after(()=>browser.close());
  const page = await browser.newPage();
  await page.route('https://fixture.test/**', route => {
    const path = new URL(route.request().url()).pathname.slice(1);
    return route.fulfill(path ? {contentType:'text/javascript',body:readFileSync(new URL(path,root))}
      : {contentType:'text/html',body:'<canvas width="1024" height="1024"></canvas>'});
  });
  await page.goto('https://fixture.test/');
  const names = ['lit','lit-pose','lit-parent','setup','share','single'];
  const bytes = Object.fromEntries(names.map(name=>[name,[...readFileSync(new URL(
    '../../specs/skeletal-animation/palette/golden/'+name+'.bin',root))]]));
  // Leave joint 1 at rest. The other joint alone translates +3 and
  // tilts, so the equal blend covers x=2 where neither individual pose does.
  const blend = Buffer.from(bytes['lit-pose']);
  [1,0,0,0, 0,1,0,0, 0,0,1,0].forEach((v,i)=>blend.writeFloatLE(v,16+20+48+4*i));
  bytes.blend = [...blend];
  const result = await page.evaluate(async bytes => {
    const {SceneRegistry} = await import('/scene-protocol.mjs');
    const {directFrame} = await import('/direct/frame.mjs');
    const {createRenderer} = await import('/direct/renderer.mjs');
    const canvas = document.querySelector('canvas');
    const {renderer} = await createRenderer('webgl2',()=>canvas,{profile:'PAL1'});
    const gl = canvas.getContext('webgl2');
    const debug = gl.getExtension('WEBGL_debug_renderer_info');
    const device = gl.getParameter(debug?.UNMASKED_RENDERER_WEBGL ?? gl.RENDERER);
    let uploads = 0, buffers = 0, depths = 0, receiverOnly = false;
    for (const name of ['texSubImage2D','bufferData','drawElementsInstanced']) {
      const call = gl[name].bind(gl);
      gl[name] = (...args) => {
        if (name === 'texSubImage2D') uploads++;
        if (name === 'bufferData') buffers++;
        if (name === 'drawElementsInstanced') {
          if (gl.getParameter(gl.FRAMEBUFFER_BINDING)) depths++;
          // The receiver is a quad. Suppress triangle color only, preserving
          // the full depth pass and its fitted projection.
          else if (receiverOnly && args[1] === 3) {
            gl.colorMask(false,false,false,false);
            call(...args);
            gl.colorMask(true,true,true,true);
            return;
          }
        }
        return call(...args);
      };
    }
    const options = {profile:'PAL1'};
    let registry = new SceneRegistry(options);
    function step(name, extra) {
      registry.stage(Uint8Array.from(bytes[name])).commit();
      return directFrame(registry,1024,1024,'webgl2',{...options,...extra});
    }
    const counts = () => [uploads,buffers,depths];
    function sample(frame, receiver, points = [.4,3.4]) {
      receiverOnly = receiver;
      renderer.draw(frame);
      const scale = 512 / ((receiver ? 13 : 10)*Math.tan(.5));
      return points.map(x=>{
        const pixel = new Uint8Array(4);
        gl.readPixels(512+(x-2)*scale,512+.2*scale,1,1,gl.RGBA,gl.UNSIGNED_BYTE,pixel);
        return pixel[0];
      });
    }
    const lit = ['lit','lit-pose','lit-pose','lit-parent'].map(name=>{
      const frame = step(name,{shadow:true});
      return {color:sample(frame,false),receiver:sample(frame,true),counts:counts()};
    });
    receiverOnly = false;
    registry = new SceneRegistry(options);
    step('setup');
    const shared = ['share','single'].map(name=>{
      const frame = step(name,{shading:'pbr',openness:true});
      renderer.draw(frame);
      renderer.draw(frame);
      return counts();
    });
    registry = new SceneRegistry(options);
    step('lit');
    const blended = sample(step('blend'),false,[2]);
    renderer.dispose();
    return {device,lit,shared,blended,error:gl.getError()};
  },bytes);
  t.diagnostic(JSON.stringify(result));
  assert.equal(result.error,0);
  const [rest,pose,repeat,parent] = result.lit;
  // Unit irradiance, white Lambertian surface, no ambient light.
  const srgb = cosine => Math.round(255*(1.055*(cosine/Math.PI)**(1/2.4)-.055));
  const white = srgb(1), tilted = srgb(.6);
  assert.deepEqual(rest.receiver,[0,white]);
  assert.deepEqual(pose.receiver,[white,0]);
  assert.deepEqual(repeat.receiver,pose.receiver);
  assert.deepEqual(parent.receiver,[0,white]);
  assert.deepEqual(rest.color,[white,white]);
  assert.deepEqual(pose.color,[white,tilted]);
  assert.deepEqual(repeat.color,pose.color);
  assert.deepEqual(parent.color,[tilted,white]);
  assert.deepEqual(result.blended,[srgb(.8/Math.hypot(.4,.8))]);
  // [palette uploads, static buffer uploads, depth draws]. Rewriting
  // identical rows invalidates depth. An ancestor move needs no upload.
  assert.deepEqual(result.lit.map(x=>x.counts),[[1,6,2],[2,6,4],[3,6,6],[3,6,8]]);
  assert.deepEqual(result.shared,[[5,11,8],[6,11,8]]);
});
