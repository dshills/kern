import core from './core/kern.mod';
import {session} from './session.mjs';
import {createRenderer} from '../examples/web-graphics/direct/renderer.mjs';
import {displayPolicy} from '../examples/web-graphics/render/display.mjs';

const $=id=>document.getElementById(id);
const params=new URLSearchParams(location.search);
const mode=params.get('renderer') || 'auto';
const display=displayPolicy(params);
const stage=$('stage');
let scene, active, frame, pending, drag, last, stopped=false;
let paused=matchMedia('(prefers-reduced-motion: reduce)').matches;
let controls={}, dirty=true, failures=0, presented=0;
function pause(value) {
  paused=value;
  last=undefined;
  $('play').textContent=value?'Play':'Pause';
}
function stop(error) {
  stopped=true;
  active?.renderer.dispose();
  scene?.dispose();
  if(error) {
    $('error').textContent=error.message;
    $('status').textContent='Scene stopped';
    console.error(error);
  }
}
function bind(canvas) {
  canvas.onpointerdown=e=>{
    if(!e.isPrimary || e.button!==0) return;
    canvas.setPointerCapture(e.pointerId);
    drag={x:e.clientX,y:e.clientY,id:e.pointerId,moved:false};
  };
  canvas.onpointermove=e=>{
    if(drag?.id!==e.pointerId) return;
    const dx=e.clientX-drag.x,dy=e.clientY-drag.y;
    if(!drag.moved && Math.hypot(dx,dy)<4) return;
    drag={x:e.clientX,y:e.clientY,id:e.pointerId,moved:true};
    controls.yaw=(controls.yaw??0)-dx*6/canvas.clientHeight;
    controls.pitch=(controls.pitch??0)-dy*6/canvas.clientHeight;
    dirty=true;
  };
  canvas.onpointercancel=canvas.onlostpointercapture=()=>{drag=null};
  canvas.onpointerup=e=>{
    if(drag?.id!==e.pointerId) return;
    if(!drag.moved && frame) {
      const rect=canvas.getBoundingClientRect();
      const x=2*(e.clientX-rect.left)/rect.width-1,y=1-2*(e.clientY-rect.top)/rect.height;
      pending={pointer:[x,y],pick:scene.pick(x,y)};
      const {id,instance}=pending.pick;
      $('selection').textContent=id?'Node '+id+(instance===0xffffffff?'':' / Instance '+instance):'No selection';
    }
    drag=null;
  };
  canvas.onwheel=e=>{
    e.preventDefault();
    controls.zoom=(controls.zoom??1)*Math.exp(Math.max(-1,Math.min(1,e.deltaY*.001)));
    dirty=true;
  };
}

async function connect(replay=false) {
  const device=await createRenderer(mode);
  if(stopped) return device.renderer.dispose();
  active=device;
  active.limit=device.renderer.limit;
  const {canvas,renderer,fallback}=device;
  if(replay) { scene.restart(); replay=!!scene.tick; };
  bind(canvas);
  stage.replaceChildren(canvas);
  $('status').textContent='Kern Render / '+renderer.backend.toUpperCase()+' / wasm32';
  $('status').title=fallback?.message??'';
  drag=null;
  last=undefined;
  requestAnimationFrame(now=>draw(now,replay));
}
function draw(now,replay=false) {
  if(stopped) return;
  const {canvas,renderer}=active;
  try {
    if(renderer.failure) throw renderer.failure;
    const w=stage.clientWidth,h=stage.clientHeight;
    if(w && h && !document.hidden) {
      const {width,height}=display(w,h,devicePixelRatio,renderer.backend,active.limit);
      const resize=width!==canvas.width || height!==canvas.height;
      if(resize) { canvas.width=width;canvas.height=height; }
      if(!replay && (!scene.tick || pending || resize || !paused)) {
        const delta=paused || last===undefined ? 0 : Math.min(.1,(now-last)/1000);
        scene.step({width,height,resize,delta,...pending});
        pending=null;
        dirty=true;
      }
      if(dirty || replay) {
        frame=scene.plan(width,height,renderer.backend,controls);
        controls={};
        renderer.draw(frame);
        $('status').textContent='Kern Render / '+renderer.backend.toUpperCase()+' / wasm32 / '+
          (PHOTOGRAPHIC?'photo':'diffuse')+' / '+width+'×'+height;
        dirty=false;
        presented++;
        failures=0;
      }
      last=now;
    } else { last=undefined;dirty=true; }
    requestAnimationFrame(t=>draw(t,replay && (!w || !h || document.hidden)));
  } catch(error) {
    if(!renderer.failure || failures++>=1) return stop(error);
    renderer.dispose();
    connect(true).catch(stop);
  }
}
pause(paused);
$('play').onclick=()=>pause(!paused);
$('reset').onclick=()=>{controls={reset:true};dirty=true};
addEventListener('pagehide',e=>{if(!e.persisted) stop()});
try {
  scene=session(Uint8Array.from(atob(SCENE_BYTES),c=>c.charCodeAt(0)),core,PHOTOGRAPHIC);
  if(TESTING) window.kr={
    info:()=>({backend:active?.renderer.backend,tick:scene.tick,generation:scene.generation,
      presented,paused,stats:frame?.stats,eye:frame?.eye,mesh:frame?.meshBytes,shadow:frame?.shadow?.size,
      sky:frame?.photo?.environment?.width,bytes:scene.copied,memory:scene.memory}),
    pick:(x,y)=>scene.pick(x,y), lose:()=>active.renderer.dispose(),
  };
  connect().catch(stop);
} catch(error) { stop(error); }
