// Measures Spline Flight from inside its own test page. bench.mjs passes this
// function to the page as text, so it uses nothing from outside.
//
// Each sample is one frame of the flight that starts with a click:
//
//     camera   misses every object, so only the camera moves
//     finish   changes the palette, but the host's view never gets the new map.
//              Kern still computes the map, and the host still validates it
//     palette  changes the palette
export function install() {
  const SPACING = 8, WARM = 90; // frames
  const ARCH = 30, NO_INSTANCE = 0xffffffff, ENVIRONMENT = 17; // from the scene and its protocol
  const {view} = host, renderer = host.renderer(), {backend} = renderer, canvas = renderer.domElement;
  const gl = backend.device ? null : renderer.getContext();
  const problem = () => document.querySelector('#error').textContent || (host.stats.stopped ? 'the scene stopped' : '');

  // ---- clicks ----

  // What was hit is decided here, as the flight would carry any object away.
  const ownPick = view.pick;
  let answer;
  view.pick = (...at) => answer ?? ownPick(...at);
  // OrbitControls captures the pointer, which only a real one allows.
  canvas.setPointerCapture = canvas.releasePointerCapture = () => {};
  function click(kind) {
    const b = canvas.getBoundingClientRect();
    const at = {pointerId: 1, isPrimary: true, button: 0, clientX: b.x + b.width / 2, clientY: b.y + b.height / 2};
    answer = kind === 'camera' ? {id: 0, instance: NO_INSTANCE} : {id: ARCH, instance: 0};
    for (const type of ['pointerdown', 'pointerup']) canvas.dispatchEvent(new PointerEvent(type, at));
    answer = undefined;
  }

  // ---- one frame ----

  let current = null; // the sample whose frame is being made
  let tail = null; // the sample whose next frame is being made
  let inside = false; // to filter a map, render calls itself for every face
  const waits = [];
  const ownApply = view.apply, ownRender = renderer.render;
  view.apply = records => {
    if (!current) return ownApply(records);
    current.maps = records.filter(r => r.op === ENVIRONMENT).length;
    const kept = current.kind === 'finish' ? records.filter(r => r.op !== ENVIRONMENT) : records;
    const begun = performance.now(), result = ownApply(kept);
    current.apply = performance.now() - begun;
    return result;
  };
  renderer.render = (...args) => {
    if (inside) return ownRender.apply(renderer, args);
    inside = true;
    try { return draw(args); } finally { inside = false; }
  };
  function draw(args) {
    const sample = current;
    if (!sample) {
      const result = ownRender.apply(renderer, args);
      if (tail && !tail.timer) watch(tail);
      tail = null;
      return result;
    }
    const {render} = renderer.info, draws = render.drawCalls;
    const timer = sample.timer ? backend.beginTimer() : null;
    const begun = performance.now(), result = ownRender.apply(renderer, args);
    sample.render = performance.now() - begun;
    sample.draws = render.drawCalls - draws;
    if (timer) waits.push(backend.endTimer(timer).then(time => { sample.gpu = time.delta; }));
    else watch(sample);
    sample.capture?.();
    return result;
  }
  function watch(sample) {
    const at = sample.ends.push(0) - 1;
    waits.push(finished().then(time => { sample.ends[at] = time; }));
  }
  // When the page hears that the GPU has done everything so far.
  function finished() {
    if (!gl) return backend.device.queue.onSubmittedWorkDone().then(() => performance.now());
    const sync = gl.fenceSync(gl.SYNC_GPU_COMMANDS_COMPLETE, 0), {port1, port2} = new MessageChannel();
    gl.flush();
    return new Promise((resolve, reject) => {
      port1.onmessage = () => { // a fence changes only between tasks
        const status = gl.clientWaitSync(sync, 0, 0);
        if (status === gl.TIMEOUT_EXPIRED) return port2.postMessage(0);
        gl.deleteSync(sync);
        port1.close();
        if (status === gl.WAIT_FAILED) reject(Error('the fence failed')); else resolve(performance.now());
      };
      port2.postMessage(0);
    });
  }

  // ---- the flight ----

  async function fly(plan) {
    if (plan.some(s => s.timer) && !backend.hasTimestamp) throw Error('this browser has no GPU timer');
    const begun = [], taken = [];
    let drawn = host.stats.frameCount, missed = -1; // the first look has nothing to compare with
    await new Promise((resolve, reject) => {
      function look() {
        try {
          const now = performance.now(), {frameCount} = host.stats, frame = begun.push(now) - 1;
          if (problem()) throw Error(problem());
          if (frameCount !== drawn + 1) missed++;
          drawn = frameCount;
          if (current) { // its frame is over
            if (!samples.length) throw Error('a frame was not drawn');
            const {generation, validation, cpu, submit, bytes} = samples.at(-1);
            Object.assign(current, {generation, validation, host: cpu + submit, bytes});
            tail = current;
            current = null;
          }
          samples.length = 0; // the page stops at 1,200 of them
          const due = frame - WARM;
          if (due === SPACING * plan.length) { host.pause(true); return resolve(); }
          requestAnimationFrame(look);
          if (due < 0 || due % SPACING) return;
          current = {...plan[due / SPACING], frame, ends: []};
          taken.push(current);
          click(current.kind);
        } catch (error) { reject(error); }
      }
      // Asked for before the host asks, this stays ahead of the host's callback.
      requestAnimationFrame(look);
      host.pause(false);
    });
    await Promise.all(waits);
    for (const s of taken) {
      const {frame, ends} = s;
      s.gap = begun[frame + 1] - begun[frame];
      if (!s.timer) { s.done = ends[0] - begun[frame]; s.next = ends[1] - begun[frame + 1]; }
      delete s.ends;
      delete s.frame;
    }
    return {samples: taken, frames: begun.length, missed};
  }

  // ---- the picture ----

  function pixels() { // only in the task that drew them
    const c = new OffscreenCanvas(canvas.width, canvas.height).getContext('2d', {willReadFrequently: true});
    c.drawImage(canvas, 0, 0);
    return c.getImageData(0, 0, canvas.width, canvas.height).data;
  }
  function difference(a, b) { // mean of a color channel, out of 255
    let sum = 0;
    for (let i = 0; i < a.length; i++) if (i % 4 !== 3) sum += Math.abs(a[i] - b[i]);
    return sum / (a.length * 3 / 4);
  }
  // One frame of the paused scene, with a click or just drawn again.
  function still(kind) {
    return new Promise((resolve, reject) => {
      const limit = setTimeout(() => reject(Error(problem() || 'no frame was drawn')), 5000);
      requestAnimationFrame(() => {
        current = {kind, ends: [], capture() { clearTimeout(limit); current = null; resolve(pixels()); }};
        if (kind) click(kind); else host.pause(true);
      });
    });
  }
  // The camera stands still, so only the palette can change these.
  async function pictures() {
    const first = await still('palette'), redrawn = await still();
    const second = await still('palette'), third = await still('palette'), again = await still('palette');
    const unmapped = await still('finish'); // the second palette under the map of the first
    await Promise.all(waits);
    return {same_frame: difference(first, redrawn), cycle: difference(first, again),
      changes: [difference(first, second), difference(second, third), difference(third, first)],
      without_map: difference(unmapped, second)};
  }

  function pick() { // the host's own, as in every click
    const times = [];
    for (let i = 0; i < 20; i++) {
      const begun = performance.now();
      ownPick(0, 0);
      times.push(performance.now() - begun);
    }
    return times;
  }
  function state() {
    const {geometries, textures, renderTargets, programs} = renderer.info.memory, info = backend.device?.adapterInfo;
    return {error: problem(), header: document.querySelector('#status').textContent, backend: host.stats.backend,
      device: info ? `${info.vendor} ${info.architecture}` : gl.getParameter(gl.getExtension('WEBGL_debug_renderer_info').UNMASKED_RENDERER_WEBGL),
      visible: document.visibilityState, canvas: [canvas.width, canvas.height],
      memory: {geometries, textures, renderTargets, programs}, geometryUpdates: host.stats.geometryUpdates};
  }
  window.bench = {fly, pictures, pick, state};
}
