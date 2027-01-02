import {displayPolicy} from '../render/display.mjs';
import {mountScene,decode} from '../scene-host.mjs';
import {finishes} from './materials.mjs';
import {plot} from './plot.mjs';
import {openProjector} from './projection.mjs';

const $=id=>document.getElementById(id);
const text=(id,str)=>{if($(id).textContent!==str) $(id).textContent=str};
const pressed=(button,state)=>button.setAttribute('aria-pressed',String(state));
const signed=n=>Math.abs(n)<.005?'0.00':n.toFixed(2);
const fmt=n=>String(Math.floor(n)).padStart(2,'0');
let update,view,projector,snapshot,sleeping=false,path=true,fine=false;
const held=new Map(),commands=[];
const thrusters=[...document.querySelectorAll('[data-jet]')];
const cameras=[5,6,7].map(n=>document.querySelector('[data-cmd="'+n+'"]'));
const outcomes=['','Soft capture','Port missed','Hard contact','Out of range'];
let latched=0;
function paint(t) {
  const offset=Math.hypot(t.x,t.y);
  const lateral=Math.hypot(t.vx,t.vy);
  text('time','T+ '+fmt(t.ticks/3600)+':'+fmt(t.ticks/60%60));
  text('state',t.status?outcomes[t.status]:t.pause?(t.ticks?'Paused':'Standby'):['Manual','Auto dock','Braking'][t.pilot]);
  $('state').classList.toggle('waiting',!!t.pause&&t.status!==1);
  text('range',Math.hypot(t.x,t.y,t.z).toFixed(2));
  text('closure',signed(-t.vz));
  text('offset',offset.toFixed(2));
  text('reserve',t.reserve.toFixed(2));
  $('fill').style.width=(100*t.reserve/(12+t.mission*6))+'%';
  $('mission').selectedIndex=t.mission;
  text('speed',t.speed+'×');
  pressed($('speed'),t.speed>1);
  pressed($('pilot'),t.pilot===1);
  pressed($('brake'),t.pilot===2);
  text('pilotLabel',t.pilot===1?'Disengage':'Auto dock');
  $('speed').style.width=t.speed===120?'57px':'';
  $('play').setAttribute('aria-label',t.pause?'Play':'Pause');
  $('playIcon').setAttribute('d',t.pause?'M6 4v16l13-8Z':'M6 4h3v16H6z M15 4h3v16h-3z');
  cameras.forEach((button,i)=>pressed(button,t.camera===i));
  for(const id of ['play','pilot','brake','speed','toggle']) $(id).disabled=!!t.status;
  let hint='Center the port in Scope. Use Brake to match velocity.';
  if(t.status) hint=outcomes[t.status];
  else if(t.interval>3 && path) hint=t.pause?'Play at '+t.speed+'× to follow the orbit. Use E to change the loop.':'One orbit · '+(t.interval*24/60).toFixed(1)+' min · Press E for a radial burn.';
  else if(t.pause) hint=t.ticks?'Resume with Space or fire a thruster.':'Select Auto dock or use the thrusters to fly manually.';
  else if(t.reserve===0) hint='Propellant depleted. Coasting only.';
  else if(t.pilot===1) hint='Automatic approach · Fire a thruster to take control.';
  else if(t.pilot===2) hint='Matching velocity · Select Brake again to coast.';
  else if(t.camera===2 && path) hint='Unpowered coast · 2.5 s between markers.';
  else if(t.camera===1 || t.z<12) hint='Lateral '+lateral.toFixed(2)+' m/s · Keep closing below 0.20 m/s.';
  else if(t.outcome>1 && path) hint='Predicted '+(t.outcome===2?'miss':'hard contact')+' in '+t.eta.toFixed(1)+' s.';
  text('hint',hint);
  if(t.status && !snapshot?.status) {
    $('manual').hidden=true;
    $('toggle').setAttribute('aria-expanded','false');
    $('notice').querySelector('h2').textContent=outcomes[t.status];
    $('notice').querySelector('p').textContent=[
      '', 'Docked in '+(t.ticks/60).toFixed(1)+' s at '+(-t.vz).toFixed(3)+' m/s with '+(offset*100).toFixed(1)+' cm offset.',
      'You crossed the port plane '+offset.toFixed(2)+' m off center. Aim within 25 cm.',
      'Closing '+(-t.vz).toFixed(2)+' m/s · lateral '+lateral.toFixed(2)+' m/s. Stay below 0.20 and 0.08 m/s respectively.',
      'You left the 500 m exercise area. Arrest drift with Brake.'
    ][t.status];
  }
  $('notice').hidden=!t.status;
  plot($('plot'),projector,view,t,path);
  update(t.ticks);
  snapshot=t;
}

function wake() {
  if(sleeping){sleeping=false;host.pause(false)}
}
function command(cmd){
  if(commands.length<16) commands.push(cmd);
  wake();
}
function actuate(key,bits){
  if(bits){held.set(key,bits);latched|=bits;wake()}
  else if(held.delete(key) && sleeping) wake();
  const mask=[...held.values()].reduce((a,b)=>a|b,0);
  for(const btn of thrusters) btn.classList.toggle('held',!!(mask&Number(btn.dataset.jet)));
  pressed($('fine'),fine||!!(mask&64));
}
function release(){
  held.clear();latched=0;actuate('',0);
}
function controls(){
  let jet=latched|(fine?64:0);
  for(const bits of held.values()) jet|=bits;
  return {cmd:commands.shift()||0,jet};
}

const params = new URLSearchParams(location.search);
const host=mountScene($('space'),decode(SCENE_BYTES),{
  display: displayPolicy(params),
  createExtension:openProjector,
  profile:'ORB1',target:SCENE_TARGET,orbit:{enabled:false},
  mode:params.get('renderer')||'auto',
  onStatus({backend}){text('backend',backend+' · '+SCENE_TARGET)},
  configureRenderer(r){r.shadowMap.enabled=true},
  measure: TESTING ? window.orbitalMeasure : null,
  readControls:controls,
  onView(v,p){update=finishes(v);view=v;projector=p},
  onSummary(t){
    // A wake or a very fast display can produce a frame with no physics
    // step. Retain a short press until at least one fixed tick consumes it.
    if(t.pause || t.ticks!==snapshot?.ticks)latched=0;
    paint(t);
    document.documentElement.dataset.ready=host.stats.backend;
    if(t.pause && !sleeping && !commands.length && !latched){
      sleeping=true;
      host.pause(true);
    }
  },
  onError(e){console.error(e);$('failure').hidden=false;text('failure',e.code+' · '+e.message)}
});
if(TESTING) window.orb={host,command};

for(const button of document.querySelectorAll('[data-cmd]')){
  button.onclick=()=>{command(Number(button.dataset.cmd));button.blur()};
}
$('mission').onchange=e=>{release();command(10+e.target.selectedIndex);e.target.blur()};
$('toggle').onclick=()=>{
  $('manual').hidden=!$('manual').hidden;
  $('toggle').setAttribute('aria-expanded',String(!$('manual').hidden));
  $('toggle').blur();
};
$('fine').onclick=()=>{fine=!fine;actuate('',0);$('fine').blur()};
$('path').onclick=()=>{
  path=!path;pressed($('path'),path);
  if(snapshot) paint(snapshot);
  $('path').blur();
};
$('help').onclick=()=>{
  if(snapshot&&!snapshot.pause)command(2);
  release();$('guide').showModal();
};
$('close').onclick=()=>$('guide').close();
for(const btn of thrusters){
  btn.onpointerdown=e=>{
    btn.setPointerCapture(e.pointerId);
    actuate(e.pointerId,Number(btn.dataset.jet));
  };
  btn.onlostpointercapture=btn.onpointercancel=btn.onpointerup=e=>actuate(e.pointerId,0);
}
const jets={KeyW:32,KeyS:16,KeyA:2,KeyD:1,KeyQ:8,KeyE:4,ShiftLeft:64,ShiftRight:64};
const keys={KeyR:1,Space:2,KeyG:3,KeyB:4,Digit1:5,Digit2:6,Digit3:7,KeyT:8};
window.addEventListener('keydown',e=>{
  if(e.altKey||e.ctrlKey||e.metaKey||$('guide').open||e.target===$('mission'))return;
  if(e.code==='Space' && e.target.matches('button:focus-visible')) return;
  if(e.code==='Space') e.preventDefault();
  if(e.repeat)return;
  if(jets[e.code])actuate(e.code,jets[e.code]);
  else if(keys[e.code])command(keys[e.code]);
  else if(e.code==='KeyM') $('toggle').click();
  else if(e.code==='KeyP') $('path').click();
  else if(e.key==='?') $('help').click();
});
window.addEventListener('keyup',e=>actuate(e.code,0));
window.addEventListener('blur',release);
document.addEventListener('visibilitychange',()=>{if(document.hidden)release()});
