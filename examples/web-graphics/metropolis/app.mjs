import {displayPolicy} from '../render/display.mjs';
import {paint} from './materials.mjs';
import {mountScene,decode} from '../scene-host.mjs';
import {createCulling} from './culling.mjs';

const $ = id => document.getElementById(id);
const params = new URLSearchParams(location.search);
const bridges = new Map([[75,'North'],[166,'Central'],[287,'South']]);
const name = id => bridges.has(id) ? bridges.get(id)+' Bridge' : id ? 'Road '+id : 'Select a road';
const speeds = document.querySelectorAll('[data-speed]');
const shortcuts = document.querySelectorAll('.bridge');
const wasm = decode(SCENE_BYTES);
// Chunking saves triangles but increases draw calls on the city replay.
// Compaction avoids that on WebGPU, and falls back to chunks elsewhere.
const gpuCull = params.get('cull')==='gpu';
const cull = gpuCull || params.get('cull')==='1';
const cullWasm = cull && new WebAssembly.Module(decode(CULL_BYTES));
const unculled = Object.freeze({enabled:false,mode:'off',main:null,reflection:null});
const root = document.documentElement;
let culling, host, paused, previous, sample, frames, fps, late, last, seed = 42;
const sent = [];
const timings = [];
const measure = TESTING ? item=>timings.push(item) : null;
if (TESTING && params.has('stability')) measure.fixedDelta = 0.1;
for (let id=0;id<=347;id++) $('road').add(new Option(name(id),String(id)));

function tell(note) { $('note').textContent = note; }
function send(op,arg,message) {
  if (!host.command(op,arg)) return tell('Controls busy. Try again shortly.');
  sent.push(message);
  if (host.stats.pendingCommands===16) {
    busy(true);
    tell('Processing controls…');
  }
}
function busy(value) {
  for (const el of [...speeds,...shortcuts,$('road'),$('overlay'),$('action')]) el.disabled = value;
  $('step').disabled = value || !paused;
}
function pause(value) {
  paused = value;
  host.pause(value);
  $('step').disabled = !paused || host.stats.pendingCommands===16;
  const label = paused ? 'Resume' : 'Pause';
  $('pause').title = label;
  $('pause').setAttribute('aria-label',label);
  $('symbol').setAttribute('d',paused ? 'M7 5L18 12 7 19Z' : 'M8 5v14M16 5v14');
  last = undefined;
  sample = performance.now();
  frames = host.stats.frameCount;
  fps = 0;
}

function describe(s) {
  const closed = s.closed && s.closed===s.selected;
  $('road').value = String(s.selected);
  $('state').textContent = s.selected ? closed ? 'Closed' : 'Open' : '';
  $('state').classList.toggle('closed',!!closed);
  $('action').textContent = !s.closed ? 'Close road' : closed ? 'Reopen road' : 'Reopen current road';
  $('action').disabled = !s.selected && !s.closed;
  for (const button of speeds) button.setAttribute('aria-pressed',+button.dataset.speed===s.speed);
  for (const button of shortcuts) button.setAttribute('aria-pressed',+button.dataset.road===s.selected);
  $('overlay').setAttribute('aria-pressed',!!s.overlay);
  if (!previous) tell('Close Central Bridge to divert traffic');
  else if (s.seq!==previous.seq) {
    const message = sent.shift();
    const problem = ['','Invalid value','Another road is closed','That would disconnect the city'][s.result];
    tell(problem || message || 'Command applied');
  } else if (previous.selected!==s.selected) tell(s.selected ? name(s.selected)+' selected' : 'Selection cleared');
  if (s.closed && !closed) tell(name(s.closed)+' is closed');
}

function update(s) {
  const stats = host.stats, now = performance.now();
  if (!previous || s.seq!==previous.seq || s.selected!==previous.selected) {
    busy(false);
    describe(s);
  }
  if (previous?.tick!==s.tick || previous.selected!==s.selected || previous.closed!==s.closed) {
    const minute = Math.floor((s.tick+1800)%2400*0.6);
    $('clock').textContent = [Math.floor(minute/60),minute%60].map(v=>String(v).padStart(2,'0')).join(':');
    $('window').textContent = 'Bridge counts · '+(s.tick>=600 ? 'last minute' : 'first '+Math.floor(s.tick/10)+' s');
    for (const key of ['cars','trips','queued','reroutes']) $(key).textContent = s[key].toLocaleString('en-US');
    $('queue').textContent = s.selected_queue;
    $('flow').textContent = s.selected_flow;
    for (const button of shortcuts) {
      const value = s[bridges.get(+button.dataset.road).toLowerCase()];
      button.querySelector('b').textContent = value;
      button.style.setProperty('--flow',100*value/Math.max(s.north,s.central,s.south,1)+'%');
    }
  }
  if (last && !paused && !document.hidden && now-last>25) late++;
  last = now;
  if (!previous || paused || now-sample>=500) {
    fps = paused ? 0 : Math.round(1000*(stats.frameCount-frames)/Math.max(now-sample,1));
    frames = stats.frameCount;
    sample = now;
    const planting = culling?.stats.main;
    $('metrics').textContent = [
      (paused?'Paused':fps+' fps')+' · Tick '+s.tick,
      'Kern step '+stats.stepMs.toFixed(2)+' ms',
      'Linear memory '+(stats.memoryBytes/1048576).toFixed(2)+' MiB',
      'Scene '+stats.lastBytes.toLocaleString('en-US')+' bytes',
      'Frames over 25 ms · '+late,
      ...(planting ? [(planting.submitted===null ? 'Planting culled on GPU · ' : 'Planting drawn '+planting.submitted.toLocaleString('en-US')+' / ')+
        planting.instances.toLocaleString('en-US')] : []),
      'Clamped time '+stats.clampedSeconds.toFixed(2)+' s',
    ].join('\n');
  }
  if (!previous) root.dataset.ready = stats.backend;
  previous = s;
}

function reset() {
  host?.dispose();
  delete root.dataset.ready;
  $('failure').hidden = true;
  $('seed').value = seed;
  previous = culling = undefined;
  late = 0;
  sent.length = timings.length = 0;
  paused = matchMedia('(prefers-reduced-motion: reduce)').matches || params.get('paused')==='1';
  host = mountScene($('city'),wasm,{
    display: displayPolicy(params),
    target:SCENE_TARGET,profile:'MET1',mode:params.get('renderer')||'auto',seed,paused,measure,
    orbit:{minDistance:13,maxDistance:1650,maxPolarAngle:1.47,enablePan:true},
    onView(view) {
      paint(view,cull);
      if (cull) culling = createCulling(view,cullWasm,SCENE_TARGET,undefined,gpuCull);
    },
    onSummary:update,
    onStatus({backend,target,reason}) {
      $('backend').textContent = (backend==='webgpu'?'WebGPU':'WebGL 2')+' · '+target;
      $('backend').title = reason || 'Performance and seed';
    },
    onError(e) {
      busy(true);
      $('failure').querySelector('p').textContent = e.code+' · '+e.message;
      $('failure').hidden = false;
    },
  });
  pause(paused);
  busy(true);
}
$('pause').onclick = ()=>{ pause(!paused); tell(paused?'Paused':'Running'); };
$('step').onclick = ()=>send(7,0,'Advanced one tick');
$('reset').onclick = $('failure').querySelector('button').onclick = reset;
$('home').onclick = ()=>{ host.home(); tell('Home camera'); };
$('action').onclick = ()=>{
  const {closed,selected} = previous;
  if (closed) send(4,closed,name(closed)+' reopened');
  else send(3,selected,name(selected)+' closed · Traffic diverting');
};
$('overlay').onclick = ()=>send(6,1-previous.overlay,previous.overlay?'Congestion hidden':'Orange bars show queue lengths');
$('road').onchange = e=>send(2,+e.target.value,name(+e.target.value));
for (const b of speeds) b.onclick = ()=>send(5,+b.dataset.speed,'Speed '+b.textContent);
for (const b of shortcuts) b.onclick = ()=>{
  const road = +b.dataset.road, z = ({75:-420,166:-60,287:420})[road];
  send(2,road,name(road)+' selected');
  host.focus([68,99,z+145],[0,1.5,z]);
};
document.querySelector('form').onsubmit = e=>{
  e.preventDefault();
  seed = $('seed').valueAsNumber;
  reset();
};
document.addEventListener('visibilitychange',()=>{ last = undefined; });
window.addEventListener('pagehide',e=>{ if (!e.persisted) host.dispose(); });
if (TESTING) window.metro = {get host(){ return host; },cull,cullStats:()=>culling?.stats ?? unculled,
  cullRead:async()=>await culling?.read() ?? null,timings,measure,reset};
reset();
