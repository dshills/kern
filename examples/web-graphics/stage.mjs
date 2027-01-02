import {poseControls} from './wildlife/controls.mjs';
import {mountScene,decode} from './scene-host.mjs';
const $ = id=>document.getElementById(id);
let paused = $('play').hidden || matchMedia('(prefers-reduced-motion: reduce)').matches;
const params = new URLSearchParams(location.search);
const samples = [];
function measure(sample) { if (samples.length<1200) samples.push(sample); }
if (TESTING && params.has('benchmark')) measure.fixedDelta = 1/60;
const cutaway = typeof CUTAWAY !== "undefined" && CUTAWAY;
const inspect = typeof WILDLIFE_INSPECT !== 'undefined' && WILDLIFE_INSPECT;
const host = mountScene($('stage'), decode(SCENE_BYTES), {
  // esbuild drops the optional shader and Wasm modules for bare stages.
  ...(PHOTOGRAPHIC ? require('./render/photographic.mjs').photographic(params) : {}),
  controlExport:inspect ? 'wildlife_pose' : cutaway ? 'flange_cutaway' : undefined,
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
if (inspect) poseControls(host);
if (cutaway) {
  const panel = document.createElement('div');
  panel.style.cssText = 'pointer-events:auto;margin-top:16px;width:calc(100% - 4vw);max-width:265px;accent-color:#98efd1';
  panel.innerHTML = `<label style="display:block;padding:6px 0"><input type="checkbox" autocomplete="off"> Cutaway</label>
    <label>Cut angle <span aria-hidden="true">135°</span>
    <input type="range" min="0" max="359" value="135" disabled autocomplete="off"
      style="display:block;width:100%;height:32px;margin:0" aria-valuetext="135 degrees"></label>`;
  const [toggle, angle] = panel.querySelectorAll('input');
  panel.oninput = () => {
    angle.disabled = !toggle.checked;
    panel.querySelector('span').textContent = angle.value+'°';
    angle.setAttribute('aria-valuetext', angle.value+(angle.value==='1'?' degree':' degrees'));
    host.setControl(toggle.checked ? angle.valueAsNumber : 360);
  };
  document.querySelector('article').append(panel);
}
window.addEventListener('pagehide',e=>{ if (!e.persisted) host.dispose(); });
if (TESTING) Object.assign(window,{host,samples});
