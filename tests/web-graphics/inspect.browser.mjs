import assert from 'node:assert/strict';
import {withBrowser} from '../../examples/web-graphics/test/launch.mjs';

// Everything a lost device could disturb: the controls, the camera, and a hash
// of the geometry, colors and transforms the next frame would draw.
function snapshot(page) {
  return page.evaluate(() => {
    const {scene,camera} = host.view;
    let hash = 2166136261;
    const add = array => {
      for (const byte of new Uint8Array(array.buffer,array.byteOffset,array.byteLength)) hash = Math.imul(hash^byte,16777619);
    };
    scene.updateMatrixWorld();
    scene.traverse(node => {
      if (node.isCamera) return;
      add(new Float64Array(node.matrixWorld.elements));
      if (!node.isMesh) return;
      add(node.geometry.attributes.position.data.array);
      add(node.geometry.index.array);
      add(new Float64Array(node.material.color.toArray()));
      if (node.isInstancedMesh) add(node.instanceMatrix.array);
    });
    return {scene:hash>>>0,camera:[...camera.position.toArray(),...camera.quaternion.toArray(),...camera.projectionMatrix.elements],
      time:document.querySelector('#pose-time').value,
      output:document.querySelector('output').textContent,joint:document.querySelector('select').selectedIndex,
      locked:document.querySelector('select').disabled,
      layers:[...document.querySelectorAll('[type=checkbox]')].map(box=>box.checked)};
  });
}

// Rebuilding the orbit controls may round the camera in its last bit. All else
// must match exactly.
function same(actual,expected,message) {
  const {camera,...rest} = actual, {camera:view,...others} = expected;
  assert.deepEqual(rest,others,message);
  assert.ok(camera.every((x,i)=>Math.abs(x-view[i]) < 1e-12),message+': camera moved');
}

// Every step and repaint adds a sample, so a quiet inspector adds none.
async function still(page) {
  assert.ok(await page.evaluate(async () => {
    for (let i=0;i<2;i++) await new Promise(requestAnimationFrame);
    const count = [samples.length,host.stats.frameCount];
    for (let i=0;i<5;i++) await new Promise(requestAnimationFrame);
    return samples.length === count[0] && host.stats.frameCount === count[1];
  }),'Paused inspector kept running');
}

async function lose(page) {
  const before = await page.evaluate(() => {
    const renderer = host.renderer();
    const {backend,frameCount,geometryUpdates,liveObjects} = host.stats;
    window.lostCanvas = renderer.domElement;
    if (backend === 'webgpu') renderer.backend.device.destroy();
    else {
      const loss = renderer.getContext().getExtension('WEBGL_lose_context');
      if (!loss) throw Error('WEBGL_lose_context unavailable');
      loss.loseContext();
    }
    return {backend,frameCount,geometryUpdates,liveObjects,steps:samples.filter(s=>'generation' in s).length};
  });
  await page.waitForFunction(n => host.stats.stopped || (!lostCanvas.isConnected &&
    host.renderer()?.domElement === document.querySelector('#stage canvas') && host.stats.frameCount > n),
    before.frameCount,{timeout:10000});
  assert.equal(await page.locator('#error').textContent(),'');
  assert.equal(await page.locator('#stage canvas').count(),1);
  await still(page);
  // Recovery repaints the retained scene once and never steps the module.
  // Only samples of a module step have a generation time.
  assert.deepEqual(await page.evaluate(() => {
    const {backend,frameCount,geometryUpdates,liveObjects} = host.stats;
    return {backend,frameCount,geometryUpdates,liveObjects,steps:samples.filter(s=>'generation' in s).length};
  }),{...before,frameCount:before.frameCount+1});
}

await withBrowser(async browser => {
  for (const mode of ['auto','webgpu','webgl2']) {
    const page = await browser.newPage({viewport:{width:1200,height:780},offline:true});
    const errors = [];
    page.on('console',m=>{ if (m.type()==='error') errors.push(m.text()); });
    page.on('pageerror',e=>errors.push(e.message));
    try {
      const url = new URL('../../dist/web-graphics/inspect/scene-test.html',import.meta.url);
      url.searchParams.set('renderer',mode);
      await page.goto(url.href);
      await page.waitForFunction(()=>globalThis.host?.stats.frameCount || globalThis.host?.stats.stopped);
      const status = await page.locator('#status').textContent();
      assert.match(status,mode==='auto' ? /WEBGPU|WEBGL2/ : new RegExp(mode.toUpperCase()));
      const canvas = page.locator('#stage canvas');
      assert.equal(await page.getByRole('slider',{name:'Pose',exact:true}).count(),1);
      async function change(fn) {
        const n = await page.evaluate(()=>host.stats.frameCount);
        await fn();
        await page.waitForFunction(n=>host.stats.frameCount>n || host.stats.stopped,n,{timeout:3000});
        assert.equal(await page.locator('#error').textContent(),'');
        return canvas.screenshot();
      }
      const click = name=>change(()=>page.getByRole('button',{name,exact:true}).click());
      const select = index=>change(()=>page.locator('select').selectOption({index}));
      const walk = await click('Walk');
      assert.ok(!walk.equals(await click('+1')));
      assert.ok(walk.equals(await click('−1')));
      const neck = await select(4);
      const skeleton = page.getByRole('checkbox',{name:'Skeleton'});
      const position = await skeleton.boundingBox();
      await skeleton.check();
      await page.waitForFunction(()=>document.querySelector('select').disabled);
      assert.deepEqual(await skeleton.boundingBox(),position);
      await skeleton.uncheck();
      await page.waitForFunction(()=>!document.querySelector('select').disabled);
      assert.ok(!walk.equals(neck));
      if (process.env.CAPTURES) await page.screenshot({path:process.env.CAPTURES+'/'+mode+'.png'});
      assert.ok(!neck.equals(await select(1)));
      assert.ok(walk.equals(await select(0)));
      assert.ok(!(await click('Listen')).equals(await click('Restart')));
      const toggle = name=>change(()=>page.getByRole('checkbox',{name}).click());
      const grid = await toggle('Grid');
      const targets = await toggle('Targets');
      assert.ok(!grid.equals(targets));
      const bones = await toggle('Skeleton');
      assert.ok(!targets.equals(bones));
      assert.ok(await page.locator('select').isDisabled());
      if (process.env.CAPTURES) await page.screenshot({path:process.env.CAPTURES+'/'+mode+'-bones.png'});
      assert.ok(targets.equals(await toggle('Skeleton')));
      assert.ok(bones.equals(await toggle('Skeleton')));
      assert.ok(!bones.equals(await click('Listen')));
      await toggle('Skeleton');
      await toggle('Targets');
      await toggle('Grid');
      assert.ok(await page.locator('select').isEnabled());
      // Lose the device while paused between presets, first with a weight map
      // and overlays selected, then with the skeleton.
      const recovers = async () => {
        await still(page);
        const pose = await snapshot(page), picture = await canvas.screenshot();
        await lose(page);
        same(await snapshot(page),pose,'Recovery changed the pose or selection');
        assert.ok(picture.equals(await canvas.screenshot()),'Recovery changed the picture');
        // The inspector hides Play. Resuming must run steps but hold the pose.
        const steps = await page.evaluate(()=>{ document.querySelector('#play').click(); return samples.length; });
        await page.waitForFunction(n=>samples.length>n+3 || host.stats.stopped,steps,{timeout:3000});
        await page.evaluate(()=>document.querySelector('#play').click());
        await still(page);
        same(await snapshot(page),pose,'Resuming changed the pose or selection');
        const next = await click('+1'), moved = await snapshot(page);
        assert.ok(!picture.equals(next),'Step after recovery drew nothing new');
        assert.notEqual(moved.scene,pose.scene);
        assert.deepEqual({...moved,scene:0,camera:0},{...pose,scene:0,camera:0,time:String(+pose.time+1),
          output:((+pose.time+1)/60).toFixed(3)+' s'});
        assert.ok(picture.equals(await click('−1')),'Stepping back missed the pose');
        same(await snapshot(page),pose,'Stepping back changed the pose or selection');
      };
      await click('Listen');
      await click('+1');
      await select(4);
      await toggle('Targets');
      await toggle('Grid');
      const weights = await snapshot(page);
      assert.deepEqual({...weights,scene:0,camera:0},{scene:0,camera:0,time:'341',output:'5.683 s',joint:4,locked:false,layers:[false,true,true]});
      await recovers();
      await toggle('Skeleton');
      const skeletal = await snapshot(page);
      same({...skeletal,scene:0},{...weights,scene:0,locked:true,layers:[true,true,true]},'Skeleton changed the pose');
      assert.notEqual(skeletal.scene,weights.scene);
      await recovers();
      // The joint chosen before both losses returns with the surface.
      await toggle('Skeleton');
      assert.equal((await snapshot(page)).joint,4);
      assert.ok(!(await canvas.screenshot()).equals(await select(0)));
      assert.equal(await page.locator('#status').textContent(),status);
      const ended = await page.evaluate(async () => {
        host.dispose();
        const {frameCount} = host.stats;
        // Controls that outlive the host must not wake it.
        document.querySelector('#pose-time').valueAsNumber = 90;
        document.querySelector('#pose-time').dispatchEvent(new Event('input',{bubbles:true}));
        for (let i=0;i<5;i++) await new Promise(requestAnimationFrame);
        return {live:host.stats.liveObjects,stopped:host.stats.stopped,renderer:!!host.renderer(),frames:host.stats.frameCount-frameCount};
      });
      assert.deepEqual(ended,{live:0,stopped:true,renderer:false,frames:0});
      assert.equal(await canvas.count(),0);
      assert.equal(await page.locator('#error').textContent(),'');
      assert.deepEqual(errors,[]);
      console.log(mode,status,'recovered weights and skeleton');
    } finally { await page.close(); }
  }
});
