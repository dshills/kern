import {LoadingManager,WebGPURenderer} from 'three/webgpu';
import {OrbitControls} from 'three/addons/controls/OrbitControls.js';
import {GLTFLoader} from 'three/addons/loaders/GLTFLoader.js';
import {openScene} from './scene-session.mjs';
import {validCommand} from './scene-met1.mjs';
import {createSceneView, disposeAssets} from './scene-view.mjs';
import {selectRenderer} from './renderer.mjs';

export const decode = data => Uint8Array.from(atob(data), c => c.charCodeAt(0));

// The CPU scene and Kern instance outlive a rendering device. Controls and
// pointer listeners, on the other hand, are scoped to a particular canvas.
export function mountScene(element, bytes, {
  models = [], target = 'wasm32', mode = 'auto', paused = false,
  onStatus = () => {}, onPick = () => {}, onError = console.error,
  profile, seed = 42, onSummary = () => {}, onView = () => {}, orbit = {},
  measure = null, controlExport, createExtension, readControls, configureRenderer, display, createPipeline,
} = {}) {
  const assets = new Map(), view = createSceneView(assets);
  const {scene, camera} = view;
  let session, limit, renderer, pipeline, controls, events, backend, epoch = 0;
  let disposed = false, stopped = false, recovering = false, pending, last, size, resized = true;
  let control, pointer, pick, start, changed = true, frameCount = 0, lastBytes = 0;
  const commands = [];
  let summary, homeEye, stepMs = 0, memoryBytes = 0, clampedSeconds = 0;
  const observer = new ResizeObserver(invalidate);
  const lifetime = new AbortController();

  function request() {
    if (stopped || !renderer || pending !== undefined || document.hidden) return;
    // A canceled callback may have been dequeued before a device switch.
    const id = requestAnimationFrame(now => { if (pending === id) frame(now); });
    pending = id;
  }
  function invalidate() { changed = true; request(); }
  function command(op, arg = 0) {
    if (stopped || profile !== 'MET1' || commands.length >= 16 || !validCommand(op,arg,paused)) return false;
    commands.push({op,arg});
    request();
    return true;
  }
  function focus(eye, target) {
    if (!renderer || !eye || !target) return;
    camera.position.fromArray(eye);
    const aim = controls?.target ?? view.target;
    aim.fromArray(target);
    if (controls) controls.update();
    else camera.lookAt(aim);
    invalidate();
  }
  function suspend() {
    if (pending !== undefined) cancelAnimationFrame(pending);
    pending = undefined;
    last = undefined;
  }
  function disconnect() {
    suspend();
    events?.abort();
    events = undefined;
    controls?.removeEventListener('change',invalidate);
    controls?.dispose();
    controls = undefined;
    pointer = start = pick = undefined;
  }
  function detach() {
    disconnect();
    pipeline?.dispose();
    pipeline = undefined;
    const old = renderer;
    renderer = undefined;
    if (old) {
      old.domElement.remove();
      old.dispose();
    }
  }
  function stop() {
    if (stopped) return;
    stopped = true;
    epoch++;
    lifetime.abort();
    observer.disconnect();
    commands.length = 0;
    disconnect();
    session?.dispose();
    session = undefined;
  }
  function dispose() {
    if (disposed) return;
    disposed = true;
    stop();
    detach();
    view.dispose();
    disposeAssets(assets);
  }
  function fail(error, code) {
    if (stopped) return;
    // A bad tick retires the module but leaves the last good scene intact.
    if (frameCount && ['FRAME','TRAP','MEMORY'].includes(error.code ?? code)) stop();
    else dispose();
    onError(Object.assign(Error(error.message,{cause:error}), {code:error.code || code, backend, target, id:error.id, offset:error.offset}));
  }
  function resize() {
    const w = element.clientWidth, h = element.clientHeight;
    if (!w || !h) {
      last = undefined;
      // Three r188 keeps a frame counter running even with a null animation
      // callback. It has no public stop API. render() restarts it on resize.
      renderer._animation?.stop?.();
      return false;
    }
    const ratio = display ? devicePixelRatio : Math.min(2,devicePixelRatio,limit/w,limit/h);
    if (!size || size.w !== w || size.h !== h || size.ratio !== ratio) {
      if (display) {
        const pixels = display(w,h,ratio,backend,limit);
        renderer.setPixelRatio(1);
        renderer.setSize(pixels.width,pixels.height,false);
      } else {
        renderer.setPixelRatio(ratio);
        renderer.setSize(w,h,false);
      }
      const {width,height} = renderer.domElement;
      camera.aspect = width/height;
      camera.zoom = Math.min(1,camera.aspect);
      camera.updateProjectionMatrix();
      size = {w,h,ratio,width,height};
      resized = changed = true;
    }
    return true;
  }
  function render(now, restore = false) {
    if (!resize()) return;
    const elapsed = paused || last === undefined || restore ? 0 : (now-last)/1000;
    let delta = Math.min(.1,elapsed);
    clampedSeconds += elapsed - delta;
    last = restore ? undefined : now;
    let timing, begin, submit;
    if (typeof TESTING !== 'undefined' && TESTING && measure) {
      if (!paused && measure.fixedDelta) delta = measure.fixedDelta;
      timing = {};
      begin = performance.now();
    }
    if (!restore) {
      // Setup carries only the seed. Preserve a pending pick until a
      // command-free frame, including when the simulation is paused.
      const next = summary && commands[0];
      if (next?.op === 7) delta = 0;
      const staged = session.step({
        width:size.width,height:size.height,delta,
        controls:profile === 'ORB1' && summary ? readControls?.() : undefined,
        control,pointer,pick:next ? undefined : pick,command:next,resize:resized,
        eye:camera.position.toArray(),target:(controls?.target ?? view.target).toArray(),
      }, timing);
      const cameraChanged = view.apply(staged.records);
      staged.commit();
      control = undefined;
      if (cameraChanged) {
        homeEye = camera.position.toArray();
        if (controls) {
          controls.target.copy(view.target);
          controls.update();
          controls.saveState();
        }
      }
      if (!frameCount) onView(view, session.extension);
      if (staged.records.length) changed = true;
      lastBytes = staged.bytes;
      summary = session.summary;
      stepMs = session.stepMs;
      if (next) commands.shift();
      else pick = undefined;
      resized = false;
    }
    if (typeof TESTING !== 'undefined' && TESTING && timing) submit = performance.now();
    if (changed || restore) {
      if (createPipeline) {
        pipeline ??= createPipeline(renderer, scene, camera);
        pipeline.render();
      } else renderer.render(scene,camera);
      frameCount++;
      changed = false;
    }
    if (typeof TESTING !== 'undefined' && TESTING && timing) measure({...timing,cpu:submit-begin,submit:performance.now()-submit,now,bytes:lastBytes});
    if (summary && !restore) onSummary(summary);
    if (!paused || commands.length || pick || control !== undefined) request();
  }
  function frame(now) {
    pending = undefined;
    if (document.hidden || stopped || !renderer) return;
    try { render(now); } catch (error) { fail(error,'FRAME'); }
  }
  function listen(canvas) {
    const {signal} = events;
    function locate(e) {
      const b = canvas.getBoundingClientRect();
      pointer = [(e.clientX-b.left)*2/b.width-1, 1-(e.clientY-b.top)*2/b.height];
    }
    canvas.addEventListener('pointerdown', e => {
      locate(e);
      start = e.isPrimary && e.button===0 ? e : undefined;
    },{signal});
    canvas.addEventListener('pointermove', e => {
      locate(e);
      if (start && Math.hypot(e.clientX-start.clientX, e.clientY-start.clientY)>4) start=undefined;
    },{signal});
    canvas.addEventListener('pointerup', e => {
      locate(e);
      if (start?.pointerId===e.pointerId && Math.hypot(e.clientX-start.clientX,e.clientY-start.clientY)<=4) {
        pick = view.pick(...pointer);
        onPick(pick);
        request();
      }
      start = undefined;
    },{signal});
    canvas.addEventListener('pointercancel', () => { start = pointer = undefined; },{signal});
    canvas.addEventListener('pointerleave', () => { pointer=undefined; },{signal});
  }
  async function connect(selection, restore, orbitTarget = view.target) {
    const current = ++epoch;
    const active = () => !stopped && current === epoch;
    // Three may report device loss while init() is still pending. Track it
    // per candidate so a discarded renderer cannot retire its replacement.
    const lost = new WeakSet();
    const result = await selectRenderer(selection, forceWebGL => {
      const candidate = new WebGPURenderer({forceWebGL,antialias:true,alpha:true});
      candidate.onDeviceLost = () => {
        if (!active()) return;
        if (candidate !== renderer) { lost.add(candidate); return; }
        queueMicrotask(() => { if (active()) recover(); });
      };
      return candidate;
    });
    const candidate = result.renderer;
    // Three filters intentional destruction. Also watch the device itself,
    // including a lost promise that already settled during initialization.
    if (candidate.backend.device) {
      candidate.backend.device.lost.then(candidate.onDeviceLost);
      await Promise.resolve();
    }
    if (!active()) { await candidate.dispose(); return; }
    ({renderer,backend} = result);
    if (lost.has(renderer) || (backend === 'webgl2' && renderer.getContext().isContextLost())) {
      if (restore) throw Error('Device lost while restoring ' + backend);
      return recover();
    }
    limit = renderer.backend.device?.limits?.maxTextureDimension2D ??
      renderer.getContext().getParameter(renderer.getContext().MAX_RENDERBUFFER_SIZE);
    configureRenderer?.(renderer);
    const canvas = renderer.domElement;
    element.replaceChildren(canvas);
    events = new AbortController();
    size = undefined;
    // A scripted camera already has its pose from view.apply().
    if (orbit.enabled !== false) {
      controls = new OrbitControls(camera,canvas);
      controls.enablePan = orbit.enablePan ?? false;
      for (const name of ['minDistance','maxDistance','maxPolarAngle']) {
        if (orbit[name] !== undefined) controls[name] = orbit[name];
      }
      controls.target.copy(orbitTarget);
      controls.update();
      controls.saveState();
      controls.addEventListener('change',invalidate);
    }
    listen(canvas);
    renderer.onError = e => { if (active()) fail(e,'RENDERER'); };
    // Three's WebGL backend forwards webglcontextlost to onDeviceLost.
    if (restore && frameCount && !document.hidden) render(performance.now(), true);
    else invalidate();
    onStatus({backend,target,reason:result.reason});
  }
  async function recover() {
    if (stopped || recovering) return;
    recovering = true;
    const previous = backend;
    const targetBeforeLoss = controls?.target.clone();
    epoch++;
    detach();
    try {
      await connect(previous,true,targetBeforeLoss);
    } catch (e) {
      if (stopped) return;
      if (mode !== 'auto' || previous !== 'webgpu') return fail(e,'DEVICE_LOST');
      detach();
      try { await connect('webgl2',true,targetBeforeLoss); }
      catch (other) { fail(other,'DEVICE_LOST'); }
    } finally { recovering = false; }
  }
  async function init() {
    for (const model of models) {
      try {
        const manager = new LoadingManager();
        let failed = false;
        manager.onError = url => {
          failed = true;
          if (url.startsWith('blob:')) URL.revokeObjectURL(url);
        };
        const asset = await new GLTFLoader(manager).parseAsync(decode(model.data).buffer,'');
        assets.set(model.id,asset.scene);
        if (stopped) { disposeAssets(assets); return; }
        if (failed) throw Error('Embedded texture failed to decode');
      } catch (e) {
        throw Object.assign(Error('Model '+model.id+': '+e.message),{code:'ASSET',id:model.id});
      }
    }
    session = openScene(bytes,{target,assets:assets.keys(),profile,seed,controlExport,createExtension});
    memoryBytes = session.memoryBytes;
    observer.observe(element);
    document.addEventListener('visibilitychange', () => {
      if (document.hidden) suspend();
      else invalidate();
    }, {signal:lifetime.signal});
    window.addEventListener('resize',invalidate,{signal:lifetime.signal});
    await connect(mode,false);
  }
  init().catch(e=>fail(e,'RENDERER'));
  return {
    dispose,
    command,
    setControl(value) { if (controlExport && !stopped) { control = value; request(); } },
    focus,
    home() { focus(homeEye,view.target.toArray()); },
    reset() { controls?.reset(); invalidate(); },
    pause(value) { paused = value; last = undefined; invalidate(); },
    get stats() { return {...view.stats,frameCount,lastBytes,backend,stopped,
      summary,stepMs,memoryBytes,clampedSeconds,pendingCommands:commands.length}; },
    ...(typeof TESTING !== 'undefined' && TESTING ? {view, renderer: () => renderer, recover} : {}),
  };
}
