import {openScene} from '../../../examples/web-graphics/scene-session.mjs';
import {createRenderer} from '../../../examples/web-graphics/direct/renderer.mjs';
import {directFrame} from '../../../examples/web-graphics/direct/frame.mjs';
import {pick} from '../../../examples/web-graphics/direct/pick.mjs';
import {trackUploads} from '../../../examples/web-graphics/test/uploads.mjs';

const width = 1200, height = 780;
// Endpoint probes from articulation.test.mjs plus off-axis rays at 45° and 135°.
const probes = [[.39,-.22],[.25,.245],[.04,.44],[-.22,.245]];
const copy = new OffscreenCanvas(width,height).getContext('2d',{willReadFrequently:true});

export async function run(mode, capture) {
  trackUploads();
  // Inspect the adapter the renderer actually uses, in this disposable page.
  let adapter;
  if (mode === 'webgpu') {
    const request = GPUAdapter.prototype.requestDevice;
    GPUAdapter.prototype.requestDevice = function(...args) {
      const {vendor,architecture,isFallbackAdapter} = this.info;
      adapter = {vendor,architecture,fallback:isFallbackAdapter};
      return request.apply(this,args);
    };
  }
  const {canvas,renderer} = await createRenderer(mode);
  Object.assign(canvas,{width,height});
  if (mode === 'webgl2') {
    const gl = canvas.getContext('webgl2');
    const info = gl.getExtension('WEBGL_debug_renderer_info');
    adapter = gl.getParameter(info ? info.UNMASKED_RENDERER_WEBGL : gl.RENDERER);
  }
  const session = openScene(Uint8Array.from(atob(WASM),c => c.charCodeAt(0)));
  const {registry} = session;
  function step(hit) {
    const frame = session.step({width,height,delta:0,pick:hit});
    frame.commit();
    return frame.bytes;
  }
  function pixels(frame) {
    renderer.draw(frame);
    copy.drawImage(canvas,0,0);
    return copy.getImageData(0,0,width,height).data;
  }
  // Columns are bends, rows are camera directions. Keep the pivot clear
  // of the axis markers, comparison mesh and shadow receiver.
  const sheet = capture ? document.createElement('canvas') : null;
  if (sheet) Object.assign(sheet,{width:4*width,height:3*height});
  function inspect(column) {
    if (!sheet) return;
    const objects = new Map(registry.objects);
    for (const id of [7,9,10,11]) objects.delete(id);
    // Look into the crease along its bisector, just above the bend plane.
    const half = column*Math.PI/8;
    const views = [[0,0,2],[2,0,0],[-2*Math.sin(half),2*Math.cos(half),.25]];
    for (const [row,eye] of views.entries()) {
      const camera = {...registry.camera,eye,target:[0,0,0]};
      renderer.draw(directFrame({objects,camera},width,height,renderer.backend,{shading:'pbr'}));
      sheet.getContext('2d').drawImage(canvas,column*width,row*height);
    }
  }
  function pose() {
    const hits = probes.map(([x,y]) => pick(registry,width,height,x,y));
    // Reuse the axis box as a silver backdrop in a private draw list. It
    // cannot intercept picks. Keep the light projection fixed across poses.
    const objects = new Map(registry.objects);
    objects.set(15,{...objects.get(9),id:15,material:3,transform:{
      translation:[0,0,-.6],rotation:[0,0,0,1],scale:[6,4,.02]}});
    const frame = directFrame({objects,camera:registry.camera},width,height,renderer.backend,
      {shading:'pbr',shadow:{casters:[5],bounds:{center:[0,0,0],radius:2},size:1024}});
    const lit = pixels({...frame,shadow:undefined});
    const shaded = pixels(frame);
    const sleeve = probes.map(([x,y]) => {
      const i = 4*(Math.floor((1-y)*height/2)*width+Math.floor((1+x)*width/2));
      return lit[i+1] > lit[i]+30 && lit[i+2] > lit[i]+30;
    });
    return {hits,sleeve,lit,shaded};
  }
  try {
    step();
    const bind = pose();
    inspect(0);
    step(bind.hits[0]);
    const halfway = pose();
    inspect(1);
    step(halfway.hits[1]);
    const bent = pose();
    window.uploads = 0;
    const bytes = step();
    const paused = pose();
    let lost = 0, gained = 0, changed = 0;
    for (let i=0;i<bind.lit.length;i+=4) {
      // Only count shadows on bright surfaces visible in both poses.
      if (bind.lit[i] > 170 && bind.lit[i] === bent.lit[i]) {
        const before = bind.lit[i]-bind.shaded[i] > 20;
        const after = bent.lit[i]-bent.shaded[i] > 20;
        if (before && !after) lost++;
        if (!before && after) gained++;
      }
      if ([0,1,2].some(c => Math.abs(bent.shaded[i+c]-paused.shaded[i+c]) > 8)) changed++;
    }
    const uploads = window.uploads;
    inspect(2);
    step(bent.hits[2]);
    const folded = pose();
    inspect(3);
    const sample = p => ({ids:p.hits.map(h => h.id),sleeve:p.sleeve});
    return {png:sheet?.toDataURL(),backend:renderer.backend,adapter,bind:sample(bind),halfway:sample(halfway),bent:sample(bent),
      folded:sample(folded),lost,gained,idle:{bytes,uploads,changed}};
  } finally {
    renderer.dispose();
    session.dispose();
  }
}
