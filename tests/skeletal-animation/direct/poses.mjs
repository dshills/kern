import {openScene} from '../../../examples/web-graphics/scene-session.mjs';
import {createRenderer} from '../../../examples/web-graphics/direct/renderer.mjs';
import {directFrame} from '../../../examples/web-graphics/direct/frame.mjs';
import {pick} from '../../../examples/web-graphics/direct/pick.mjs';

const width = 960, height = 540;
const deer = [30,31,32,33,34];
const copy = new OffscreenCanvas(width,height).getContext('2d',{willReadFrequently:true});
let canvas, renderer, session, first, initialMeshes, previous, actor;

export async function open(mode) {
  session = openScene(Uint8Array.from(atob(WASM),c => c.charCodeAt(0)));
  ({canvas,renderer} = await createRenderer(mode));
  Object.assign(canvas,{width,height});
  document.body.append(canvas);
  return renderer.backend;
}

function pixels(frame) {
  renderer.draw(frame);
  copy.drawImage(canvas,0,0);
  return copy.getImageData(0,0,width,height).data;
}

function changed(a,b,threshold=8,mask) {
  if (!b) return 0;
  let count = 0;
  for (let i=0;i<a.length;i+=4) {
    // For ground shadows count only pixels outside the isolated deer.
    if (mask && (mask[i] !== mask[0] || mask[i+1] !== mask[1] || mask[i+2] !== mask[2])) continue;
    if (Math.abs(a[i]-b[i])+Math.abs(a[i+1]-b[i+1])+Math.abs(a[i+2]-b[i+2]) > threshold) count++;
  }
  return count;
}

export function pose(ticks,replay,capture) {
  const {registry} = session;
  const hit = replay ? pick(registry,width,height,0,0) : undefined;
  let bytes;
  for (let i=0;i<Math.max(1,ticks);i++) {
    const frame = session.step({width,height,delta:ticks ? 0.1 : 0,pick:hit,
      eye:registry.camera?.eye,target:registry.camera?.target});
    frame.commit();
    bytes = frame.bytes;
  }
  const frame = directFrame(registry,width,height,renderer.backend,{shading:'pbr',
    shadow:{casters:deer,bounds:{center:registry.camera.target,radius:2},size:1024}});
  // The tracking camera cancels actor translation. Remove scenery and shadows
  // so neither parallax nor a moving shadow can substitute for skin deformation.
  const plain = {...frame,shadow:undefined};
  const draws = frame.draws.filter(d => deer.includes(d.node.id));
  if (draws.length !== deer.length) throw Error('Missing wildlife mesh');
  initialMeshes ??= draws.map(d => d.geometry.vertices.slice());
  if (replay && draws.some(({geometry},i) => {
    const start = initialMeshes[i];
    return start.length !== geometry.vertices.length || start.some((v,j) => v !== geometry.vertices[j]);
  })) throw Error('Pick did not restore the five setup meshes');
  const isolated = pixels({...plain,draws});
  const lit = pixels(plain);
  const picture = pixels(frame);
  first ??= picture;
  const result = {z:registry.objects.get(1).transform.translation[2],bytes,hit:hit?.id,
    changed:changed(isolated,actor),shadow:changed(lit,picture),
    groundShadow:frame.draws.length > deer.length ? changed(lit,picture,8,isolated) : undefined,
    different:changed(picture,previous,0),fromSetup:replay ? changed(picture,first) : undefined,
    png:capture ? canvas.toDataURL() : undefined};
  previous = picture;
  actor = isolated;
  return result;
}

export function dispose() {
  renderer.dispose();
  session.dispose();
}
