import {mountScene,decode} from '../web-graphics/scene-host.mjs';
const el=id=>document.getElementById(id);
let paused=matchMedia('(prefers-reduced-motion: reduce)').matches;
let state;
const host=mountScene(el('stage'),decode(SCENE_BYTES),{
  paused,mode:new URLSearchParams(location.search).get('renderer')||'auto',
  createExtension:()=>({
    bindState(bytes){state=new Float64Array(bytes.buffer,bytes.byteOffset,10)},
    readSummary(){return state.slice()}
  }),
  onStatus({backend}){el('status').textContent=backend.toUpperCase()+' / WASM32'},
  onError(e){el('status').textContent='Stopped'; el('error').textContent=e.message; console.error(e)},
  onSummary([,tick,first,pieces,free,error,mode,largest,debt,commands]){
    if (location.search.includes('test-lab')) globalThis.labState=state.slice();
    el('mode').value=mode;
    el('timeline').value=tick;
    el('time').textContent=(tick/4).toFixed(2)+' ms';
    el('tick').textContent=tick+' / 1600';
    el('first').textContent=first?(first/4).toFixed(2)+' ms':'—';
    el('pieces').textContent=pieces;
    el('free').textContent=free+' kg';
    el('largest').textContent=largest+' kg';
    el('energy').textContent=(1000*error).toFixed(2)+' mJ';
    el('debt').textContent=debt?debt+' ticks pending':tick===1600?'Rewind to apply an impulse':commands===64?'Input log full':'';
    if(tick===1600 && !paused) pause(true);
    el('controls').disabled=false;
  }
});
function pause(value){
  paused=value;
  host.pause(value);
  el('play').textContent=value?'Play':'Pause';
}
function send(code){state[0]=code; host.pause(paused)}
el('mode').onchange=e=>send(Number(e.target.value));
el('step').onclick=()=>{pause(true);send(6)};
el('reset').onclick=()=>{pause(true);send(Number(el('mode').value));host.reset()};
el('timeline').oninput=e=>{pause(true);send(1000+Number(e.target.value))};
el('play').onclick=()=>{
  if(paused && state[1]===1600) send(1000);
  pause(!paused);
};
pause(paused);
