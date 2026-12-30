import {mountScene,decode} from './scene-host.mjs';
const $ = id=>document.getElementById(id);
let paused = $('play').hidden || matchMedia('(prefers-reduced-motion: reduce)').matches;
const params = new URLSearchParams(location.search);
const samples = [];
function measure(sample) { if (samples.length<1200) samples.push(sample); }
if (TESTING && params.has('benchmark')) measure.fixedDelta = 1/60;
const host = mountScene($('stage'), decode(SCENE_BYTES), {
  models:SCENE_MODELS, target:SCENE_TARGET, mode:params.get('renderer') || 'auto', paused,
  onStatus({backend,target,reason}) {
    $('status').textContent = '● '+backend.toUpperCase()+'  /  '+target;
    $('status').title = reason;
  },
  onError(e) {
    $('error').textContent = [e.code,e.target,e.backend,e.id && 'ID '+e.id,e.offset!=null && 'byte '+e.offset,e.message].filter(Boolean).join(' · ');
    $('status').textContent = 'Scene stopped';
    console.error(e);
  },
  onPick({id,instance}) {
    $('selection').textContent = id ? 'Node '+id+(instance===0xffffffff?'':'  /  Instance '+instance) : 'No selection';
  },
  measure:TESTING ? measure : null,
});
function pause(value) {
  paused = value;
  host.pause(paused);
  $('play').textContent = paused ? 'Play' : 'Pause';
}
pause(paused);
$('play').onclick=()=>pause(!paused);
$('reset').onclick=()=>host.reset();
window.addEventListener('pagehide',e=>{ if (!e.persisted) host.dispose(); });
if (TESTING) Object.assign(window,{host,samples});
