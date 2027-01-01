// Flight controls and a frame loop around the ORB1 session. Everything
// visible comes from the registry that the normal Orbital host consumes.
import {openScene} from '../../scene-session.mjs';
import {openProjector} from '../projection.mjs';
import {createRenderer} from './renderer.mjs';
import {createRenderer as createWebGPU} from './webgpu.mjs';
import {createMaps} from './surface.mjs';

const canvas = document.querySelector('canvas');
const held = new Map(), commands = [];
let latched = 0, pending, last, stats, failed = false;

function fail(error) {
  failed = true;
  console.error(error);
  const box = document.querySelector('#failure');
  box.hidden = false;
  box.textContent = error.message;
}

async function start() {
  const query = new URLSearchParams(location.search);
  const mode = query.get('renderer') || 'webgl2', shading = query.get('shading') || 'flat';
  const names = {webgl2:'WebGL 2',webgpu:'WebGPU'};
  if (!Object.hasOwn(names,mode)) throw Error('Unknown rendering mode');
  if (!['flat','pbr'].includes(shading)) throw Error('Unknown shading mode');
  const pbr = shading === 'pbr', shadowing = query.get('shadows') || '0', shadows = shadowing === '1';
  if (!['0','1'].includes(shadowing)) throw Error('Unknown shadow mode');
  if (shadows && !pbr) throw Error('Shadows need PBR shading');
  const surfacing = query.get('surfaces') || '0', surfaces = surfacing === '1';
  if (!['0','1'].includes(surfacing)) throw Error('Unknown surface mode');
  if (surfaces && !pbr) throw Error('Surface maps need PBR shading');
  const address = (mode, pbr, shadows, surfaces) => '?renderer='+mode+(pbr ? '&shading=pbr' : '')+(shadows ? '&shadows=1' : '')+(surfaces ? '&surfaces=1' : '');
  const name = names[mode], other = mode === 'webgpu' ? 'webgl2' : 'webgpu';
  // Keep the way back available even when device creation fails.
  const toggle = document.querySelector('#switch');
  toggle.textContent = 'Use '+names[other];
  toggle.onclick = () => { location.search = address(other,pbr,shadows,surfaces); };
  toggle.hidden = false;
  const shade = document.querySelector('#shading');
  shade.textContent = pbr ? 'Flat shading' : 'PBR shading';
  shade.onclick = () => { location.search = address(mode,!pbr); };
  shade.hidden = false;
  const shadowToggle = document.querySelector('#shadows');
  shadowToggle.textContent = shadows ? 'Shadows off' : 'Shadows on';
  shadowToggle.onclick = () => { location.search = address(mode,true,!shadows,surfaces); };
  shadowToggle.hidden = !pbr;
  const surfaceToggle = document.querySelector('#surfaces');
  surfaceToggle.textContent = surfaces ? 'Surfaces off' : 'Surfaces on';
  surfaceToggle.onclick = () => { location.search = address(mode,true,shadows,!surfaces); };
  surfaceToggle.hidden = !pbr;
  const decode = text => Uint8Array.from(atob(text),c => c.charCodeAt(0));
  const maps = surfaces ? createMaps(decode(SURFACE_BYTES)) : undefined;
  const session = openScene(decode(SCENE_BYTES),{profile:'ORB1',createExtension:openProjector});
  // An explicit request never falls back to the other API.
  const renderer = mode === 'webgpu'
    ? await createWebGPU(canvas,{restored,fail,projector:session.extension,pbr,shadows,surfaces:maps})
    : createRenderer(canvas,{projector:session.extension,pbr,shadows,surfaces:maps});
  document.querySelector('#backend').textContent = name;

  function draw() {
    stats = renderer.render(session.registry);
    const t = session.summary;
    document.querySelector('#stats').textContent =
      stats.draws+' draws · '+stats.instances+' instances · '+stats.triangles.toLocaleString('en-US')+' triangles · '+
      (renderer.uploads.bytes/1e6).toFixed(2)+' MB uploaded\n'+
      'Range '+Math.hypot(t.x,t.y,t.z).toFixed(2)+' m · closing '+(-t.vz).toFixed(2)+' m/s · '+
      (t.status ? ['','Soft capture','Port missed','Hard contact','Out of range'][t.status] : t.pause ? 'Paused' : 'Flying');
  }
  function restored() {
    try { if (session.summary) draw(); } catch (error) { fail(error); }
  }
  function advance(delta = 0, controls) {
    const ratio = Math.min(2,devicePixelRatio,renderer.limit/innerWidth,renderer.limit/innerHeight);
    const width = Math.max(1,Math.round(innerWidth*ratio)), height = Math.max(1,Math.round(innerHeight*ratio));
    const resize = canvas.width !== width || canvas.height !== height;
    if (resize) Object.assign(canvas,{width,height});
    session.step({width,height,delta,resize,controls}).commit();
    draw();
    return session.summary;
  }
  function frame(now) {
    pending = undefined;
    try {
      const before = session.summary;
      const jet = [...held.values()].reduce((a,b) => a|b,latched);
      // The setup step takes no controls. Leave them queued for the next.
      const cmd = before && commands.shift() || 0;
      const t = advance(last === undefined ? 0 : Math.min(.1,(now-last)/1000),before ? {cmd,jet} : undefined);
      last = now;
      // A frame without a physics tick must not swallow a short press.
      if (before && (t.pause || t.ticks !== before.ticks)) latched = 0;
      if (!t.pause || commands.length || latched) wake();
      else last = undefined;
    } catch (error) { fail(error); }
  }
  function wake() {
    if (!failed) pending ??= requestAnimationFrame(frame);
  }

  const jets = {KeyW:32,KeyS:16,KeyA:2,KeyD:1,KeyQ:8,KeyE:4,ShiftLeft:64,ShiftRight:64};
  const keys = {KeyR:1,Space:2,KeyG:3,KeyB:4,Digit1:5,Digit2:6,Digit3:7,KeyT:8};
  function command(cmd) {
    if (commands.length < 16) commands.push(cmd);
    wake();
  }
  addEventListener('keydown',e => {
    if (e.altKey || e.ctrlKey || e.metaKey || e.repeat || e.target !== document.body) return;
    if (jets[e.code]) {
      held.set(e.code,jets[e.code]);
      latched |= jets[e.code];
      wake();
    } else if (keys[e.code]) {
      e.preventDefault();
      command(keys[e.code]);
    }
  });
  addEventListener('keyup',e => held.delete(e.code));
  addEventListener('blur',() => { held.clear(); latched = 0; });
  addEventListener('resize',wake);
  for (const button of document.querySelectorAll('[data-cmd]')) button.onclick = () => {
    command(Number(button.dataset.cmd));
    button.blur();
  };
  document.querySelector('select').onchange = e => {
    command(10+e.target.selectedIndex);
    e.target.blur();
  };
  canvas.addEventListener('webglcontextlost',e => e.preventDefault());
  canvas.addEventListener('webglcontextrestored',() => {
    try { renderer.restore(); draw(); } catch (error) { fail(error); }
  });
  // Tests drive fixed steps while the page's own loop is asleep.
  window.diagnostic = {advance,session,renderer,get stats() { return stats; },
    get asleep() { return !!session.summary && pending === undefined; }};
  wake();
}
start().catch(fail);
