import {openScene} from '../../scene-session.mjs';
import {createOrbit} from '../orbit.mjs';
import {directFrame} from '../frame.mjs';
import {createRenderer} from '../renderer.mjs';
import {palettePlayer} from '../palette-player.mjs';
import {openWildlifeRenderer, selectWildlife} from '../wildlife-selection.mjs';
import {cameraAt, doeIn, pickFrame, seenFrom} from './view.mjs';

const MAX_EDGE = 4096;
const RECOVERY_MS = 10000, RECOVERIES = 2;
const LOSS_CHECK_MS = 500;
const DOE = {id:30}; // Kern replays the walk when any part of her is picked.
const backends = {webgpu:'WebGPU',webgl2:'WebGL 2'};

const $ = id => document.getElementById(id);
const stage = $('stage'), {dataset} = document.documentElement;
const query = new URLSearchParams(location.search);
const mode = query.get('renderer') ?? 'auto', wanted = query.get('profile') ?? undefined;
const still = matchMedia('(prefers-reduced-motion: reduce)');
const decode = text => Uint8Array.from(atob(text),c => c.charCodeAt(0));
const sentence = ({message}) => message.replace(/\.?\s*$/,'.');

let engine, canvas, orbit, pending, last, shown;
let busy = true, stopped = false; // Busy covers everything that awaits.
let paused = still.matches, dirty = true; // A dirty picture is drawn even while paused.
let fresh = true; // Kern accepts no pick with its setup step.
let doe = [0,0,0], picks = [], recent = [], frames = 0, recoveries = 0;

// Both engines step Kern and show the result through the orbited camera. After
// a loss, reconnect() shows the last committed scene on a new renderer.
function cpuEngine(bytes, renderer) {
  const session = openScene(bytes);
  function draw() {
    const {width,height} = canvas, {backend} = renderer;
    const frame = aim(directFrame(session.registry,width,height,backend,{shadow:true}),backend);
    renderer.draw(frame);
    present(frame);
  }
  return {
    profile:'CPU',
    get backend() { return renderer.backend; },
    get failure() { return renderer.failure; },
    get lost() { return !!renderer.failure; },
    async step(input) {
      session.step(input).commit();
      draw();
    },
    async reconnect(api) {
      renderer.dispose();
      const next = await createRenderer(api,makeCanvas);
      attach(next);
      ({renderer} = next);
      draw();
      return next.fallback;
    },
    dispose() {
      session.dispose();
      renderer.dispose();
    },
  };
}

function paletteEngine(bytes, first) {
  let renderer;
  // The player sees this in place of the renderer. It swaps in the orbited
  // camera, and a frame counts as shown once it was submitted.
  function adapt(next) {
    renderer = next;
    return {
      backend:next.backend,
      get failure() { return next.failure; },
      async prepare(scene) {
        const frame = aim(scene,next.backend), ticket = await next.prepare(frame);
        return {...ticket,async submit() {
          await ticket.submit();
          present(frame);
        }};
      },
      dispose() { next.dispose(); },
    };
  }
  const player = palettePlayer(bytes,adapt(first),{shadow:true});
  return {
    profile:'PAL1',
    get backend() { return renderer.backend; },
    get failure() { return renderer.failure; },
    get lost() { return player.phase === 'lost' || player.phase === 'stopped'; },
    step:input => player.step(input),
    // A loss before the commit of a step ends the player's session for good.
    async reconnect(api) {
      if (player.phase !== 'lost') throw Error('The PAL1 session has ended');
      const next = await openWildlifeRenderer(api,makeCanvas);
      attach(next);
      await player.recover(adapt(next.renderer));
      return next.fallback;
    },
    dispose() { player.dispose(); },
  };
}

function makeCanvas() {
  const next = Object.assign(document.createElement('canvas'),{role:'img'});
  next.setAttribute('aria-label','A doe walks up a slope among ferns and firs, and stops to listen');
  return next;
}
// The canvas joins the page with its first frame. Until then it may hold the
// synthetic picture that qualified it for PAL1.
function attach(next) {
  // Opening or qualifying a replacement can outlive the page. No engine
  // owns this renderer yet, and the orbit may already have been disposed.
  try {
    if (stopped) throw Error('The page was closed');
    const old = canvas;
    ({canvas} = next);
    if (old) Object.assign(canvas,{width:old.width,height:old.height});
    if (orbit) orbit.connect(canvas);
    else orbit = createOrbit(canvas,{onChange:invalidate,onTap,resetButton:$('reset'),
      minDistance:1.4,maxDistance:6,maxPolarAngle:Math.PI/2}); // Stay above the ground and on it.
  } catch (error) {
    next.renderer.dispose();
    throw error;
  }
}
function aim(frame, backend) {
  const aspect = canvas.width/canvas.height;
  return seenFrom(frame,cameraAt(orbit.view({camera:HOME}).camera,doeIn(frame),aspect),aspect,backend);
}
function present(frame) {
  if (stopped) return;
  doe = doeIn(frame);
  shown = {frame,width:canvas.width,height:canvas.height};
  if (!canvas.isConnected) stage.replaceChildren(canvas);
  dataset.frames = ++frames;
}

function describe(state) {
  if (stopped) return;
  dataset.state = state ?? (paused ? 'paused' : 'playing');
  $('play').textContent = paused ? 'Play' : 'Pause';
}
function stop(error) {
  if (stopped) return;
  describe('stopped');
  dispose();
  stage.replaceChildren();
  for (const control of document.querySelectorAll('button')) control.disabled = true;
  $('status').textContent = 'Stopped';
  $('error').textContent = sentence(error)+' Choose CPU and Auto below to try again.';
  $('error').hidden = false;
  console.error(error);
}
function dispose() {
  stopped = true;
  cancelAnimationFrame(pending);
  clearInterval(watch);
  orbit?.dispose();
  engine?.dispose();
}

// Selects a build and a renderer, and starts the walk from the beginning.
async function start(api) {
  engine = shown = undefined;
  fresh = dirty = true;
  doe = [0,0,0];
  picks = [];
  const pair = {...PAIR,cpu:decode(CPU_BYTES),palette:decode(PALETTE_BYTES)};
  const choice = await selectWildlife(pair,{profile:wanted,mode:api,makeCanvas});
  const open = choice.profile ? choice : await createRenderer(api,makeCanvas);
  attach(open);
  try {
    engine = (choice.profile ? paletteEngine : cpuEngine)(choice.bytes,open.renderer);
  } catch (error) {
    open.renderer.dispose();
    throw error;
  }
  dataset.reason = choice.profile ? 'requested' : choice.reason ? 'fallback' : 'default';
  $('reason').textContent = {
    requested:'You asked for PAL1, and this GPU passed its check.',
    fallback:'You asked for PAL1, but it could not start. '+(choice.reason && sentence(choice.reason)),
    default:'The CPU build is the default. PAL1 is opt-in.',
  }[dataset.reason];
  name(open.fallback);
}
function name(fallback) {
  const {profile,backend} = engine;
  Object.assign(dataset,{profile,backend});
  $('status').textContent = backends[backend]+', doe shaped on the '+(profile === 'PAL1' ? 'GPU (PAL1)' : 'CPU');
  $('fallback').textContent = fallback ? 'WebGPU could not start, so this is WebGL 2. '+sentence(fallback) : '';
}

// Auto gives up on WebGPU when it fails twice in a short time.
async function recover(error) {
  if (stopped) return;
  if (!engine.lost) return stop(error); // Kern or a check failed, not the device.
  const {failure = error, backend} = engine, now = performance.now();
  recent = recent.filter(at => now-at < RECOVERY_MS);
  if (recent.length === RECOVERIES) return stop(failure);
  recent.push(now);
  describe('recovering');
  last = shown = undefined;
  const api = mode === 'auto' && recent.length === RECOVERIES ? 'webgl2' : mode;
  let kept = true;
  try {
    try {
      const fallback = await engine.reconnect(api);
      if (stopped) return;
      name(fallback);
    } catch {
      if (stopped) return;
      kept = false;
      engine.dispose();
      await start(api);
    }
  } catch (again) { return stop(again); }
  dataset.recoveries = ++recoveries;
  dataset.recovered = kept ? 'resumed' : 'restarted';
  $('recovery').textContent = backends[backend]+' was lost. '+
    (kept ? 'The walk went on from the last frame. ' : 'The walk had to start over. ')+sentence(failure);
}

const idle = () => paused && !dirty && !picks.length;
function request() {
  if (stopped || busy || pending !== undefined || idle()) return;
  pending = requestAnimationFrame(frame);
}
function invalidate() {
  dirty = true;
  request();
}
function resize() {
  const w = stage.clientWidth, h = stage.clientHeight;
  if (!w || !h) return false;
  const ratio = Math.min(2,devicePixelRatio,MAX_EDGE/w,MAX_EDGE/h);
  const width = Math.max(1,Math.round(w*ratio)), height = Math.max(1,Math.round(h*ratio));
  if (canvas.width !== width || canvas.height !== height) Object.assign(canvas,{width,height});
  return true;
}
// A canvas must keep its size until its frame was submitted, so one frame ends
// before the next one starts.
async function frame(now) {
  pending = undefined;
  if (stopped || busy || idle()) return;
  busy = true;
  let waitForSize = false;
  try {
    if (engine.lost) throw engine.failure ?? Error('The renderer was lost');
    if (!resize()) { // The observer asks again.
      last = undefined;
      waitForSize = true;
      return;
    }
    const delta = paused ? 0 : Math.min(.1,(now-(last ?? now))/1000);
    const pick = fresh ? undefined : picks.shift(), before = doe;
    last = paused ? undefined : now;
    dirty = false;
    // Kern moves the camera it is given. It gets the home view and not the
    // orbited one, which the page adds to the finished frame.
    const {eye,target} = cameraAt(HOME,doe,1), {width,height} = canvas;
    await engine.step({width,height,delta,pick,eye,target});
    fresh = false;
    if (delta && !pick) {
      const motion = doe.some((x,i) => x !== before[i]) ? 'walking' : 'standing';
      if (motion !== dataset.motion) {
        dataset.motion = motion;
        $('motion').textContent = motion === 'walking' ? 'Walking' : 'Standing still';
      }
    }
  } catch (error) {
    dirty = true;
    await recover(error);
  } finally {
    busy = false;
    describe();
    if (!waitForSize) request();
  }
}

function onTap(x, y) {
  if (!shown) return;
  const hit = pickFrame(shown.frame,shown.width,shown.height,x,y);
  dataset.pick = hit.id;
  if (!hit.id) return;
  picks.push(hit); // Kern decides what it does.
  request();
}
function pause(value) {
  paused = value;
  last = undefined;
  describe(busy && dataset.state !== 'playing' && dataset.state !== 'paused' ? dataset.state : undefined);
  request();
}
$('replay').onclick = () => {
  picks.push(DOE);
  request();
};
$('play').onclick = () => pause(!paused);
still.onchange = () => { if (still.matches) pause(true); };

for (const link of document.querySelectorAll('nav a')) {
  const {key,value} = link.dataset, next = new URLSearchParams(query);
  if (value) next.set(key,value);
  else next.delete(key);
  link.href = '?'+next;
  if (value === (query.get(key) ?? '') || key === 'renderer' && value === mode) link.setAttribute('aria-current','true');
}
new ResizeObserver(invalidate).observe(stage);
addEventListener('resize',invalidate); // The pixel ratio may change alone.
document.addEventListener('visibilitychange',() => {
  last = undefined;
  if (!document.hidden) invalidate();
});
addEventListener('pagehide',event => { if (!event.persisted && !stopped) dispose(); });
// A paused page draws nothing that could notice a lost device.
const watch = setInterval(() => { if (!busy && engine?.lost) invalidate(); },LOSS_CHECK_MS);

describe('starting');
start(mode).then(() => {
  busy = false;
  describe();
  request();
}).catch(stop);
