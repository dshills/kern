import {openScene} from '../scene-session.mjs';
import {createRenderer} from '../direct/renderer.mjs';
import {directFrame} from '../direct/frame.mjs';
import {createOrbit} from '../direct/orbit.mjs';
import {pick} from '../direct/pick.mjs';

const $ = id => document.getElementById(id);
const forms = [...document.querySelectorAll('nav button')];
const stage = document.querySelector('main');
let renderer, session, orbit, observer;

function fail(error) {
  observer?.disconnect();
  orbit?.dispose();
  renderer?.dispose();
  session?.dispose();
  stage.textContent = error.message;
  $('backend').textContent = 'Unable to draw';
  document.querySelectorAll('button,input').forEach(el => el.disabled = true);
}

async function start() {
  const result = await createRenderer(new URLSearchParams(location.search).get('renderer') || 'auto');
  renderer = result.renderer;
  const {canvas} = result;
  session = openScene(Uint8Array.from(atob(SCENE_BYTES), c => c.charCodeAt(0)));
  let front = 0, paused = matchMedia('(prefers-reduced-motion: reduce)').matches;
  let pending, last, shown;
  const queue = [];
  function describe() {
    forms.forEach((button,i) => button.setAttribute('aria-pressed',String(i === front)));
    $('play').textContent = paused ? 'Play' : 'Pause';
  }
  function choose(hit) {
    // Mirror the selection in the controls. Kern owns movement and glazes.
    const i = hit.id >= 300 ? Math.floor((hit.id-300)/10) : hit.id-120;
    if (i < 0 || i >= forms.length) return;
    front = i;
    queue.push(hit);
    describe();
    request();
  }
  function request() {
    if (pending === undefined) pending = requestAnimationFrame(draw);
  }
  function draw(now) {
    pending = undefined;
    try {
      const scale = Math.min(devicePixelRatio,2,4096/Math.max(stage.clientWidth,stage.clientHeight));
      const width = Math.round(stage.clientWidth*scale), height = Math.round(stage.clientHeight*scale);
      if (!width || !height) return;
      const resize = canvas.width !== width || canvas.height !== height;
      if (resize) Object.assign(canvas,{width,height});
      const delta = paused ? 0 : Math.max(.00001,Math.min(.08,(now-(last ?? now))/1000));
      last = now;
      const hit = queue.shift();
      session.step({width,height,delta,resize,pick:hit,eye:orbit.eye,target:orbit.target}).commit();
      shown = orbit.view(session.registry);
      const camera = shown.camera;
      camera.fov = 2*Math.atan(Math.tan(camera.fov/2)*Math.max(1,1.5*height/width));
      const frame = directFrame(shown,width,height,renderer.backend,{
        shading:'pbr', toneMapping:'neutral', shadow:$('shadow').checked && {softness:.18,bounds:{center:[0,1,0],radius:13}},
        openness:OPENNESS,
      });
      // Match the distant floor under the PBR lights.
      renderer.draw({...frame, background:[39/255,49/255,66/255]});
      if (!paused || queue.length) request();
    } catch (error) { fail(error); }
  }
  orbit = createOrbit(canvas,{onChange:request,resetButton:$('reset'),minDistance:6,maxDistance:20,
    maxPolarAngle:Math.PI/2-.03,onTap(x,y) {
      if (shown) choose(pick(shown,canvas.width,canvas.height,x,y));
    }});
  forms.forEach((button,i) => button.onclick = () => choose({id:300+10*i,instance:0xffffffff}));
  $('glaze').onclick = () => forms[front].click();
  $('play').onclick = () => { paused = !paused; last = undefined; describe(); request(); };
  $('shadow').onchange = request;
  describe();
  stage.replaceChildren(canvas);
  $('backend').textContent = renderer.backend === 'webgpu' ? 'WebGPU' : 'WebGL 2';
  observer = new ResizeObserver(request);
  observer.observe(stage);
  request();
}
start().catch(fail);
