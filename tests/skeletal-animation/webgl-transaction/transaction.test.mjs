import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {createRequire} from 'node:module';
import test from 'node:test';

const root = new URL('../../../examples/web-graphics/',import.meta.url);
const {chromium} = createRequire(new URL('package.json',root))('playwright');

test('Chrome WebGL 2 isolates PAL1 preparation and invalidates failed submissions', async t => {
  const browser = await chromium.launch({channel:'chrome'});
  t.after(() => browser.close());
  const page = await browser.newPage();
  await page.route('https://fixture.test/**', route => {
    const path = new URL(route.request().url()).pathname.slice(1);
    return route.fulfill(path ? {contentType:'text/javascript',body:readFileSync(new URL(path,root))}
      : {contentType:'text/html',body:'<canvas width="512" height="512"></canvas>'});
  });
  await page.goto('https://fixture.test/');
  const bytes = ['lit','lit-pose','setup','share','single'].map(name => [...readFileSync(new URL(
    '../../specs/skeletal-animation/palette/golden/'+name+'.bin',root))]);
  const result = await page.evaluate(async bytes => {
    const {SceneRegistry} = await import('/scene-protocol.mjs');
    const {directFrame} = await import('/direct/frame.mjs');
    const {createRenderer} = await import('/direct/webgl2.mjs');
    const options = {profile:'PAL1',shadow:true};
    let registry = new SceneRegistry(options);
    function step(i) {
      registry.stage(Uint8Array.from(bytes[i])).commit();
      return directFrame(registry,512,512,'webgl2',options);
    }
    const rest = step(0), pose = step(1);
    registry = new SceneRegistry(options);
    step(2);
    const shared = step(3), single = step(4);
    const canvas = document.querySelector('canvas'), gl = canvas.getContext('webgl2',{alpha:false});
    const debug = gl.getExtension('WEBGL_debug_renderer_info');
    const device = gl.getParameter(debug?.UNMASKED_RENDERER_WEBGL ?? gl.RENDERER);
    const expect = (ok,message) => { if (!ok) throw Error(message); };
    async function rejects(action,pattern) {
      try { await action(); } catch (error) {
        if (pattern.test(error.message)) return;
        throw error;
      }
      throw Error('Expected '+pattern);
    }
    const live = new Set(), uploads = [], targets = [];
    let clears = 0, draws = 0, buffers = 0, depths = 0, inject;
    function wrap(name,fn) {
      const call = gl[name].bind(gl);
      gl[name] = (...args) => fn(call,...args);
    }
    for (const kind of ['Buffer','Texture','VertexArray','Program','Framebuffer','Shader']) {
      wrap('create'+kind,(call,...args) => {
        if (inject === kind) return null;
        const resource = call(...args);
        if (resource) live.add(resource);
        return resource;
      });
      wrap('delete'+kind,(call,item) => {
        if (item) expect(live.delete(item),'Double release '+kind);
        call(item);
      });
    }
    wrap('bufferData',(call,...args) => { buffers++; call(...args); });
    wrap('texSubImage2D',(call,...args) => {
      uploads.push(gl.getParameter(gl.TEXTURE_BINDING_2D));
      call(...args);
      if (inject === 'upload') gl.enable(0); // real INVALID_ENUM after upload
    });
    wrap('clear',(call,...args) => { clears++; call(...args); });
    wrap('drawElementsInstanced',(call,...args) => {
      draws++;
      const target = gl.getParameter(gl.FRAMEBUFFER_BINDING);
      if (target) { depths++; targets.push(target); }
      call(...args);
      if (inject === 'submit') gl.enable(0);
    });
    let renderer = await createRenderer(canvas);
    async function prepare(frame) {
      const before = [clears,draws];
      try { return await renderer.prepare(frame); }
      finally { expect(clears === before[0] && draws === before[1],'Presentation during prepare'); }
    }
    async function submit(frame) {
      const ticket = await prepare(frame), before = [uploads.length,buffers];
      await ticket.submit();
      expect(uploads.length === before[0] && buffers === before[1],'Late upload');
      await rejects(() => ticket.submit(),/Stale/);
    }
    function pixel() {
      const p = new Uint8Array(4), scale = 256/(10*Math.tan(.5));
      gl.readPixels(256+1.4*scale,256+.2*scale,1,1,gl.RGBA,gl.UNSIGNED_BYTE,p);
      return p[0];
    }
    await submit(rest);
    const white = pixel(), baseline = new Set(live), staticBuffers = buffers;
    const intact = () => expect(live.size === baseline.size && [...baseline].every(x => live.has(x)),
      'Changed active resources or leaked staging');
    const abandoned = await prepare(pose);
    expect(pixel() === white && uploads[0] !== uploads[1],'Overwrote active palette');
    await rejects(() => prepare(pose),/already prepared/);
    abandoned.discard();
    abandoned.discard();
    await rejects(() => abandoned.submit(),/Stale/);
    intact();
    for (const cause of ['Framebuffer','upload','Program']) {
      inject = cause;
      await rejects(() => prepare({...pose,shading:'pbr'}),/could not create|error 0x500/);
      inject = undefined;
      intact();
      expect(pixel() === white,'Preparation changed displayed color');
    }
    const before = uploads.length;
    await submit(rest);
    expect(depths === 2 && uploads.length === before && pixel() === white,'Lost rest map or palette');
    await submit(pose);
    const tilted = pixel();
    expect(depths === 4 && targets[0] !== targets[2] && buffers === staticBuffers,'Map or geometry reuse');
    const stale = await prepare(rest);
    renderer.draw(pose);
    await rejects(() => stale.submit(),/Stale/);
    expect(pixel() === tilted && depths === 4,'Stale work affected pose');

    // Exercise ordinary instance and geometry replacements alongside PAL1.
    // Equal indices can stay shared through discard and successful promotion.
    function instanced(x) {
      const matrices = new Float32Array([1,0,0,0, 0,1,0,0, 0,0,1,0, x,0,0,1]);
      return {...pose,shadow:undefined,draws:pose.draws.map(draw => {
        if (draw.skin) return draw;
        const vertices = draw.geometry.vertices.slice();
        vertices[0] += x;
        return {...draw,node:{...draw.node,matrices},geometry:{...draw.geometry,vertices}};
      })};
    }
    const first = instanced(0), second = instanced(1);
    await submit(first);
    const old = new Set(live), start = buffers;
    const replacement = await prepare(second);
    expect(buffers === start+2 && live.size === old.size+3,'Expected isolated vertices, instances and VAO');
    replacement.discard();
    await submit(first);
    expect(buffers === start+2 && [...old].every(x => live.has(x)),'Discard damaged ordinary geometry');
    await submit(second);
    expect(buffers === start+4 && live.size === old.size,'Geometry promotion leaked resources');

    await submit(shared);
    const count = uploads.length, fixed = buffers;
    inject = 'upload';
    await rejects(() => prepare(single),/error 0x500/);
    inject = undefined;
    await submit(shared);
    expect(uploads.length === count+1 && buffers === fixed,'Failed single corrupted setup');
    const committed = await prepare(single);
    inject = 'submit';
    await rejects(() => committed.submit(),/error 0x500/);
    inject = undefined;
    expect(!live.size,'Failed submission retained resources');
    await rejects(() => prepare(shared),/error 0x500/);
    renderer = await createRenderer(canvas);
    const rebuilt = uploads.length;
    await submit(single);
    expect(uploads.length === rebuilt+2,'Missing actor on committed rebuild');

    const loss = gl.getExtension('WEBGL_lose_context');
    const outstanding = await prepare(shared);
    const lost = new Promise(resolve => canvas.addEventListener('webglcontextlost',resolve,{once:true}));
    loss.loseContext();
    await lost;
    expect(/context was lost/.test(renderer.failure?.message),'Missing player loss signal');
    await rejects(() => outstanding.submit(),/context was lost/);
    expect(!live.size,'Context loss retained resources');
    const next = createRenderer(canvas);
    setTimeout(() => loss.restoreContext(),0); // Finish dispatching the cancelable loss event.
    renderer = await next;
    await submit(pose);
    const restored = pixel();
    const last = await prepare(rest);
    renderer.dispose();
    await rejects(() => last.submit(),/disposed/);
    expect(!live.size,'Dispose retained resources');
    return {device,white,tilted,restored,error:gl.getError()};
  },bytes);
  t.diagnostic(JSON.stringify(result));
  assert.deepEqual([result.white,result.tilted,result.restored,result.error],[153,121,121,0]);
});
