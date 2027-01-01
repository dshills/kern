import {openScene} from '../../scene-session.mjs';
import {createOrbit} from '../orbit.mjs';
import {pick} from '../pick.mjs';
import {directFrame} from '../frame.mjs';
import {createRenderer} from '../renderer.mjs';
import {cameraFor, ease, eyeFor} from './view.mjs';

// Nodes of technical/main.kern. A pick of the flange moves to the next line
// style, and a pick of any bolt takes the assembly apart or puts it together.
const FLANGE = {id:30,instance:0}, BOLT = {id:34,instance:0};
const STYLE_SECONDS = .55, APART_SECONDS = 3.2; // also in technical/*.kern
const TICK = 1e-6; // Kern finishes every transition at once if no time passes.
const MAX_EDGE = 4096;
const RECOVERY_MS = 10000;
// In the order Kern cycles through them. Sheets are sRGB, like the background
// of a direct frame.
const styles = [
  {name:'engraving',sheet:[.13,.17,.23]},
  {name:'hidden',sheet:[.035,.15,.27]},
  {name:'ink',sheet:[.82,.785,.70]},
  {name:'contours',sheet:[.04,.07,.065]},
];
const names = {webgpu:'WebGPU',webgl2:'WebGL 2'};

const $ = id => document.getElementById(id);
const stage = $('stage'), root = document.documentElement;
const radios = [...document.querySelectorAll('input[name=style]')];
const cutaway = $('cutaway'), angle = $('angle');
const mode = new URLSearchParams(location.search).get('renderer') || 'auto';

let orbit, session, renderer, canvas, pending, last, stopped = false;
let paused = matchMedia('(prefers-reduced-motion: reduce)').matches;
let dirty = true; // The picture needs a step even while paused.
let pendingCut; // Only the last angle requested before a frame reaches Kern.
let style = 0, apart = false, picks = [], recoveries = [];
let from = styles[0].sheet, sheet = from, slide = 1, opened = 0;

function stop(error) {
  if (stopped) return;
  stopped = true;
  cancelAnimationFrame(pending);
  renderer?.dispose();
  orbit?.dispose();
  session?.dispose();
  stage.replaceChildren();
  for (const control of document.querySelectorAll('button,fieldset')) control.disabled = true;
  $('status').textContent = 'Stopped';
  $('error').textContent = error.message+(mode === 'auto' ? '' : ' Choose Auto to try every renderer.');
  $('error').hidden = false;
  console.error(error);
}

function describe() {
  const {name} = styles[style];
  root.dataset.style = name;
  radios[style].checked = true;
  $('explode').textContent = apart ? 'Put together' : 'Take apart';
  $('play').textContent = paused ? 'Play' : 'Pause';
  canvas?.setAttribute('aria-label','Flange assembly, '+(apart ? 'taken apart' : 'put together')+', drawn as '
    +radios[style].labels[0].textContent.trim().toLowerCase()+(cutaway.checked ? ', cutaway at '+angle.value+'°' : ''));
}

function idle() { return paused && !dirty && !picks.length && pendingCut === undefined; }
function request() {
  if (stopped || !renderer || pending !== undefined || idle()) return;
  pending = requestAnimationFrame(frame);
}
function invalidate() { dirty = true; request(); }

function resize() {
  const w = stage.clientWidth, h = stage.clientHeight;
  if (!w || !h) return false;
  const ratio = Math.min(2,devicePixelRatio,MAX_EDGE/w,MAX_EDGE/h);
  const width = Math.max(1,Math.round(w*ratio)), height = Math.max(1,Math.round(h*ratio));
  if (canvas.width !== width || canvas.height !== height) Object.assign(canvas,{width,height});
  return true;
}

// The page and the canvas share one background, blended along with the lines.
function tint(delta) {
  if (slide === 1) return;
  slide = delta ? Math.min(1,slide+delta/STYLE_SECONDS) : 1;
  const t = ease(slide), to = styles[style].sheet;
  sheet = to.map((x,i) => from[i]+(x-from[i])*t);
  root.style.setProperty('--sheet','rgb('+sheet.map(x => Math.round(255*x)).join(' ')+')');
}

function draw() {
  const {width,height} = canvas, {objects,environment,camera} = orbit.view(session.registry);
  const picture = directFrame({objects,environment,camera:cameraFor(camera,width/height,opened)},width,height,renderer.backend,
    {shading:$('pbr').checked ? 'pbr' : 'diffuse',
      // The drafting ribbons are annotations, including hidden edges.
      shadow:$('shadow').checked && {casters:[30,31,32,33,34,35]}});
  try { renderer.draw({...picture,background:sheet}); }
  catch (error) { recover(error).catch(stop); }
}

function step(delta, pick, control) {
  const {width,height} = canvas, {camera} = orbit.view(session.registry);
  session.step({width,height,delta,pick,control,resize:dirty,
    eye:camera ? eyeFor(camera,width/height,opened) : undefined,target:camera?.target}).commit();
  dirty = false;
}

function frame(now) {
  pending = undefined;
  if (stopped || !renderer || idle()) return;
  try {
    if (!resize()) { last = undefined; return; } // The observer asks again.
    const delta = paused ? 0 : Math.max(TICK,Math.min(.1,(now-(last ?? now))/1000));
    last = now;
    if (!session.registry.camera) step(0);
    // A step carries one pick. Hurry through all but the last, so that Kern
    // blends from the picture on show directly to the one asked for.
    const queue = picks;
    picks = [];
    for (const pick of queue.slice(0,-1)) step(paused ? 0 : TICK,pick);
    const goal = apart ? 1 : 0, change = delta ? delta/APART_SECONDS : 1;
    opened = opened < goal ? Math.min(goal,opened+change) : Math.max(goal,opened-change);
    step(delta,queue.at(-1),pendingCut);
    pendingCut = undefined;
    tint(delta);
    draw();
    request();
  } catch (error) { stop(error); }
}

async function connect(selection) {
  const result = await createRenderer(selection,() => Object.assign(document.createElement('canvas'),{role:'img'}));
  if (stopped) return result.renderer.dispose();
  const old = canvas;
  ({renderer,canvas} = result);
  if (old) Object.assign(canvas,{width:old.width,height:old.height});
  // The renderer listens first, so this draw finds it closed and recovers,
  // even while paused. WebGPU reports a lost device only to the next draw.
  canvas.addEventListener('webglcontextlost',event => { if (!stopped && renderer && event.target === canvas) draw(); });
  if (orbit) orbit.connect(canvas);
  else orbit = createOrbit(canvas,{onChange:invalidate,onTap,resetButton:$('reset'),minDistance:5,maxDistance:36});
  stage.replaceChildren(canvas);
  $('status').textContent = names[renderer.backend];
  $('reason').textContent = result.fallback ? 'WebGPU did not start, so this is the fallback. '+result.fallback.message+'.' : '';
  describe();
}

// Redraw the last committed scene on a new device before time moves on.
// An automatic choice gives up WebGPU if it fails twice in a short time.
async function recover(error) {
  renderer.dispose();
  renderer = last = undefined;
  const now = performance.now();
  recoveries = recoveries.filter(at => now-at < RECOVERY_MS);
  if (recoveries.length === 2) throw error;
  recoveries.push(now);
  await connect(mode === 'auto' && recoveries.length === 2 ? 'webgl2' : mode);
  if (stopped) return;
  draw();
  request();
}

function select(hit) {
  picks.push(hit);
  if (hit.id === BOLT.id || hit.id === 35) {
    apart = !apart;
  } else {
    style = (style+1)%styles.length;
    from = sheet;
    slide = 0;
  }
  describe();
  request();
}

cutaway.onchange = angle.oninput = () => {
  angle.disabled = !cutaway.checked;
  $('degrees').textContent = angle.value+'°';
  angle.setAttribute('aria-valuetext',angle.value+(angle.value === '1' ? ' degree' : ' degrees'));
  pendingCut = cutaway.checked ? angle.valueAsNumber : 360;
  describe();
  request();
};
$('pbr').onchange = $('shadow').onchange = invalidate;
function onTap(x,y) {
  if (!renderer || !session.registry.camera) return;
  const {width,height} = canvas, {objects,camera} = orbit.view(session.registry);
  // Pick through the drafting overlays (100 and above), including hidden
  // lines that Kern deliberately draws in front of the solid parts.
  const solids = new Map([...objects].filter(([id]) => id < 100));
  const hit = pick({objects:solids,camera:cameraFor(camera,width/height,opened)},width,height,x,y);
  if (hit.id) select(hit);
}
radios.forEach((radio,i) => {
  radio.onchange = () => {
    for (let n = (i-style+styles.length)%styles.length; n > 0; n--) select(FLANGE);
  };
});
$('explode').onclick = () => select(BOLT);
$('play').onclick = () => {
  paused = !paused;
  last = undefined;
  describe();
  request();
};
for (const link of document.querySelectorAll('nav a')) {
  if (link.search === '?renderer='+mode) link.setAttribute('aria-current','true');
}
new ResizeObserver(invalidate).observe(stage);
addEventListener('resize',invalidate); // The pixel ratio may change alone.
document.addEventListener('visibilitychange',() => { if (!document.hidden) invalidate(); });
addEventListener('pagehide',event => {
  if (event.persisted || stopped) return;
  stopped = true;
  renderer?.dispose();
  orbit?.dispose();
  session?.dispose();
});

describe();
try {
  session = openScene(Uint8Array.from(atob(SCENE_BYTES),c => c.charCodeAt(0)),{controlExport:'flange_cutaway'});
  connect(mode).then(request).catch(stop);
} catch (error) { stop(error); }
