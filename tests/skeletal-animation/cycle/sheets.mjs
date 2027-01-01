import {openScene} from '../../../examples/web-graphics/scene-session.mjs';
import {createRenderer} from '../../../examples/web-graphics/direct/renderer.mjs';
import {directFrame} from '../../../examples/web-graphics/direct/frame.mjs';
import {closeCamera, closeups, drawSlope, track} from './closeups.mjs';

// gait/schedule.kern: 8% grade, four strides plus the final forefoot landing.
const period = 1.14, stop = 4.08*period, restart = stop+3;
const times = {
  stride: Array.from({length:16},(_,i) => period*(1+i/15)),
  stop: Array.from({length:16},(_,i) => stop+(i-12)*period/12),
  restart: Array.from({length:16},(_,i) => restart+(i-3)*period/12),
};
const width = 720, height = 540, label = 32;
let session, canvas, renderer, seconds = 0;

export async function open(mode) {
  session = openScene(Uint8Array.from(atob(WASM),c => c.charCodeAt(0)));
  ({canvas,renderer} = await createRenderer(mode));
  Object.assign(canvas,{width,height});
  document.body.append(canvas);
  session.step({width,height,delta:0}).commit();
  return renderer.backend;
}

function advance(time) {
  const {registry} = session;
  while (time-seconds > 1e-7) {
    const delta = Math.fround(Math.min(0.1,time-seconds));
    const {eye,target} = registry.camera;
    session.step({width,height,delta,eye,target}).commit();
    seconds += delta;
  }
  return registry.objects.get(1).transform.translation;
}

function sheet() {
  const image = document.createElement('canvas');
  image.width = 4*width;
  image.height = 4*(height+label);
  const ctx = image.getContext('2d');
  ctx.fillStyle = '#101620';
  ctx.fillRect(0,0,image.width,image.height);
  ctx.fillStyle = 'white';
  ctx.font = '19px monospace';
  return ctx;
}

export function capture(phase) {
  const views = {profile:sheet(),right:sheet(),left:sheet()};
  const close = closeups.map(view => ({view,ctx:sheet(),track:[]}));
  const z = [];
  for (const [i,time] of times[phase].entries()) {
    const [x,y,forward] = advance(time);
    z.push(forward);
    for (const [view,ctx] of Object.entries(views)) {
      const profile = view==='profile';
      const target = [x,y+(profile ? .69 : .49),forward-(profile ? .13 : 0)];
      const eye = [x+(profile ? 3 : view==='right' ? 2.1 : -2.1),target[1]+.14,target[2]-.22];
      const registry = session.registry;
      const camera = {...registry.camera,eye,target};
      const shadow = profile ? {casters:[30,31,32,33,34],bounds:{center:target,radius:2},size:1024} : undefined;
      const frame = directFrame({...registry,camera},width,height,renderer.backend,{shading:'pbr',shadow});
      // Keep the clearing in the overview. Isolate all five skin ranges for close inspection.
      const deer = frame.draws.filter(d => d.node.id>=30 && d.node.id<35);
      if (deer.length!==5) throw Error('Missing wildlife mesh');
      if (!profile) {
        frame.draws = deer;
        frame.background = [.65,.72,.78];
      }
      renderer.draw(frame);
      const col = (i%4)*width, row = Math.floor(i/4)*(height+label);
      ctx.drawImage(canvas,col,row+label);
      ctx.fillText(`${phase} / ${view}    ${seconds.toFixed(4)} s    z ${forward.toFixed(4)} m`,col+12,row+23);
    }
    for (const {view,ctx,track:followed} of close) {
      const registry = session.registry, joint = track(registry,view);
      followed.push({seconds,...joint});
      const shadow = {casters:[30,31,32,33,34],bounds:{center:joint.at,radius:1.2},size:2048};
      const frame = directFrame({...registry,camera:closeCamera(registry.camera,joint,view)},width,height,renderer.backend,{shading:'pbr',shadow});
      // Keep the doe and the bare ground. Grass would hide the contact.
      frame.draws = frame.draws.filter(({node:{id}}) => (id>=30 && id<35) || (id>=1020 && id<1023));
      if (frame.draws.length!==8) throw Error('Missing wildlife mesh');
      frame.background = [.65,.72,.78];
      renderer.draw(frame);
      const col = (i%4)*width, row = Math.floor(i/4)*(height+label);
      ctx.drawImage(canvas,col,row+label);
      if (view.ground) drawSlope(ctx,frame.viewProjection,joint,view,col,row+label,width,height);
      ctx.fillText(`${phase} / ${view.name}  ${seconds.toFixed(4)} s  z ${forward.toFixed(4)} m  sole ${(Math.round(10*joint.sole)/10+0).toFixed(1)} mm`,col+12,row+23);
    }
  }
  const images = Object.fromEntries(Object.entries(views).map(([view,ctx]) => [view,ctx.canvas.toDataURL()]));
  const tracks = {};
  for (const {view,ctx,track:followed} of close) {
    images['close-'+view.name] = ctx.canvas.toDataURL();
    tracks[view.name] = followed;
  }
  return {images,z,tracks};
}

export function dispose() {
  renderer.dispose();
  session.dispose();
}
