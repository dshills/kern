// Runs in the browser. Steps the CPU and PAL1 builds of wildlife in lockstep,
// draws each with its own renderer, and compares pixels, picks and resources.
import {openScene} from '../../../examples/web-graphics/scene-session.mjs';
import {directFrame} from '../../../examples/web-graphics/direct/frame.mjs';
import {pick} from '../../../examples/web-graphics/direct/pick.mjs';
import {createRenderer as webgpu} from '../../../examples/web-graphics/direct/webgpu.mjs';
import {createRenderer as webgl2} from '../../../examples/web-graphics/direct/webgl2.mjs';

const width = 960, height = 540, TICK = 1/30, VISIBLE = 8;
const ACTOR = 1, PALETTE = 50, deer = [30,31,32,33,34];
// Ambient light clamps these to pure 0 and 255. Black is everything else.
const COLORS = [[1,0,0],[0,1,0],[0,0,1],[1,1,0],[0,1,1]];
const copy = new OffscreenCanvas(width,height).getContext('2d',{willReadFrequently:true});

// --- Resource counters at the browser's prototypes ---
// Work is charged to the renderer that is drawing. Uniforms are not uploads.
let meter;
const newMeter = () => ({live:new Map(),uploads:0,depthPasses:0,errors:[]});
function watch(prototype, name, note) {
  const original = prototype[name];
  prototype[name] = function(...args) {
    const result = original.apply(this,args);
    if (meter) note(result,args,this);
    return result;
  };
}
if (window.GPUDevice) {
  watch(GPUAdapter.prototype,'requestDevice',(made,_,{info}) => {
    const mine = meter;
    mine.adapter = {vendor:info.vendor,architecture:info.architecture,fallback:info.isFallbackAdapter};
    made.then(device => {
      mine.device = device;
      device.addEventListener('uncapturederror',e => mine.errors.push(e.error.message));
    },() => {});
  });
  watch(GPUDevice.prototype,'createBuffer',(made,[{size}]) => meter.live.set(made,['buffer',size]));
  watch(GPUDevice.prototype,'createTexture',made => meter.live.set(made,['texture',0]));
  watch(GPUBuffer.prototype,'destroy',(_,__,old) => meter.live.delete(old));
  watch(GPUTexture.prototype,'destroy',(_,__,old) => meter.live.delete(old));
  watch(GPUDevice.prototype,'destroy',() => meter.live.clear());
  watch(GPUQueue.prototype,'writeBuffer',(_,[buffer,,data,from = 0,size]) => {
    if (buffer.usage & GPUBufferUsage.UNIFORM) return;
    meter.uploads += size === undefined ? data.byteLength-from*(data.BYTES_PER_ELEMENT ?? 1) : size*(data.BYTES_PER_ELEMENT ?? 1);
  });
  watch(GPUQueue.prototype,'writeTexture',(_,[,data]) => { meter.uploads += data.byteLength; });
  watch(GPUCommandEncoder.prototype,'beginRenderPass',(_,[{colorAttachments}]) => { if (!colorAttachments.length) meter.depthPasses++; });
}
{
  const gl = WebGL2RenderingContext.prototype;
  for (const kind of ['Buffer','Texture','Framebuffer','VertexArray','Program','Shader']) {
    watch(gl,'create'+kind,made => meter.live.set(made,[kind.toLowerCase(),0]));
    watch(gl,'delete'+kind,(_,[old]) => meter.live.delete(old));
  }
  const bytes = data => ArrayBuffer.isView(data) ? data.byteLength : 0;
  watch(gl,'bufferData',(_,[,data]) => { meter.uploads += bytes(data); });
  watch(gl,'bufferSubData',(_,[,,data]) => { meter.uploads += bytes(data); });
  for (const name of ['texImage2D','texSubImage2D']) watch(gl,name,(_,args) => { meter.uploads += bytes(args.at(-1)) || bytes(args.at(-2)); });
  // The renderer clears each depth target once per pass.
  watch(gl,'clear',(_,[mask],context) => { if (mask === context.DEPTH_BUFFER_BIT) meter.depthPasses++; });
}
function resources({live}) {
  const count = {};
  for (const [kind] of live.values()) count[kind] = (count[kind] ?? 0)+1;
  const bufferBytes = [...live.values()].reduce((n,[,size]) => n+size,0);
  return {...count,...bufferBytes && {bufferBytes}};
}

// --- The two builds ---
// The complete scene casts, and the shadow fits it. This is the normal picture.
const beauty = {shading:'pbr',shadow:{size:2048}};
const casting = ({camera}) => ({shadow:{casters:deer,bounds:{center:camera.target,radius:2},size:2048}});
let mode, spacing, cpu, pal, setup, previous;

async function side(name, wasm, profile) {
  const canvas = Object.assign(document.createElement('canvas'),{width,height,title:name});
  document.body.append(canvas);
  const made = {name,canvas,profile,meter:newMeter()};
  const frame = (registry,options) => directFrame(registry,width,height,mode,{...options,...profile && {profile}});
  // Admit each candidate under every view that is drawn from it.
  const preflight = candidate => !!frame(candidate,beauty) && !!frame(candidate,casting(candidate));
  made.session = openScene(Uint8Array.from(atob(wasm),c => c.charCodeAt(0)),profile && {profile,preflight});
  made.registry = made.session.registry;
  made.frame = (options,registry = made.registry) => frame(registry,options);
  meter = made.meter;
  made.renderer = await (mode === 'webgpu' ? webgpu : webgl2)(canvas,profile && {profile});
  meter = undefined;
  return made;
}
export async function open(backend, pickSpacing) {
  mode = backend;
  spacing = pickSpacing;
  cpu = await side('cpu',CPU_WASM);
  pal = await side('pal1',PAL1_WASM,'PAL1');
  const gl = mode === 'webgl2' && pal.canvas.getContext('webgl2');
  const info = gl && gl.getExtension('WEBGL_debug_renderer_info');
  return {backend:pal.renderer.backend,adapter:gl ? gl.getParameter(info ? info.UNMASKED_RENDERER_WEBGL : gl.RENDERER) : pal.meter.adapter};
}

// Draws and returns what it cost.
function draw(s, frame) {
  meter = s.meter;
  meter.uploads = meter.depthPasses = 0;
  try { s.renderer.draw(frame); } finally { meter = undefined; }
  return {uploads:s.meter.uploads,depthPasses:s.meter.depthPasses};
}
// Reads in the same task, while the canvas still holds the picture.
function shoot(s, frame) {
  draw(s,frame);
  copy.drawImage(s.canvas,0,0);
  return copy.getImageData(0,0,width,height).data;
}
function step(s, input) {
  const {camera} = s.registry;
  const staged = s.session.step({width,height,delta:0,eye:camera?.eye,target:camera?.target,...input});
  staged.commit();
  return staged.bytes;
}

// --- Pictures ---
// White surfaces under the casting sun alone. Only the shadow and the
// shading normal are left.
function clay(frame) {
  const sun = frame.sun.map((x,i) => Math.floor(i/3) === frame.shadow.sun ? x : 0);
  return {...frame,sun,ambient:[0,0,0],draws:frame.draws.map(d => ({...d,albedo:[1,1,1]}))};
}
// The mesh ID of every pixel, drawn through the same vertex stage.
function identify(frame) {
  return {...frame,shadow:undefined,sun:frame.sun.map(() => 0),ambient:[4,4,4],background:[0,0,0],
    draws:frame.draws.map(d => ({...d,albedo:COLORS[deer.indexOf(d.node.id)] ?? [0,0,0]}))};
}
// Blended edge samples have no ID.
function idsOf(pixels) {
  const ids = new Int16Array(width*height);
  for (let i = 0; i < ids.length; i++) {
    const r = pixels[4*i], g = pixels[4*i+1], b = pixels[4*i+2];
    if (!r && !g && !b) continue;
    const k = COLORS.findIndex(c => r === 255*c[0] && g === 255*c[1] && b === 255*c[2]);
    ids[i] = k < 0 ? -1 : deer[k];
  }
  return ids;
}
function pictures(s, registry = s.registry) {
  const cast = s.frame(casting(registry),registry), white = clay(cast);
  const ids = idsOf(shoot(s,identify(cast)));
  const shaded = shoot(s,white), open = shoot(s,{...white,shadow:undefined});
  const shadow = Uint8Array.from(ids,(_,i) => open[4*i]-shaded[4*i] > VISIBLE);
  return {ids,shaded,shadow,picture:shoot(s,s.frame(beauty,registry))};
}
const distance = (a,b,i) => Math.max(Math.abs(a[i]-b[i]),Math.abs(a[i+1]-b[i+1]),Math.abs(a[i+2]-b[i+2]));
// Pixels whose largest channel difference is above 0, and above VISIBLE.
function compare(a, b, only = () => true) {
  const out = {any:0,visible:0,max:0};
  for (let p = 0; p < width*height; p++) {
    const d = only(p) ? distance(a,b,4*p) : 0;
    if (d) out.any++;
    if (d > VISIBLE) out.visible++;
    if (d > out.max) { out.max = d; out.at = [p%width,Math.floor(p/width)]; }
  }
  return out;
}
function difference(a, b) {
  const ground = p => !a.ids[p] && !b.ids[p];
  let deerPixels = 0, ids = 0, shadowPixels = 0, shadowMask = 0, groundShadow = 0;
  for (let p = 0; p < width*height; p++) {
    deerPixels += a.ids[p] !== 0;
    ids += a.ids[p] !== b.ids[p];
    shadowPixels += a.shadow[p];
    shadowMask += a.shadow[p] !== b.shadow[p];
    groundShadow += a.shadow[p] && ground(p);
  }
  return {color:compare(a.picture,b.picture),shadow:compare(a.shaded,b.shaded),
    ground:compare(a.shaded,b.shaded,ground),deerPixels,ids,shadowPixels,groundShadow,shadowMask};
}
// Left to right CPU, PAL1 and 32 times their difference. Color, then shadow.
function sheet(a, b) {
  const canvas = new OffscreenCanvas(3*width,2*height), to = canvas.getContext('2d');
  [[a.picture,b.picture],[a.shaded,b.shaded]].forEach(([x,y],row) => {
    const delta = x.map((v,i) => i%4 === 3 ? 255 : 32*Math.abs(v-y[i]));
    [x,y,delta].forEach((data,column) => to.putImageData(new ImageData(data,width,height),column*width,row*height));
  });
  return canvas.convertToBlob().then(blob => new Promise(done => {
    const reader = new FileReader();
    reader.onload = () => done(reader.result.split(',')[1]);
    reader.readAsDataURL(blob);
  }));
}

// --- Picks ---
const pickAt = (s,x,y) => pick(s.registry,width,height,(x+.5)/width*2-1,1-(y+.5)/height*2);
// The mesh that fills a pixel and its eight neighbors, or -1 near an edge.
function solid(ids, x, y) {
  const id = ids[y*width+x];
  for (let j = -1; j <= 1; j++) for (let i = -1; i <= 1; i++) if (ids[(y+j)*width+x+i] !== id) return -1;
  return id;
}
// Both registries on a grid around the deer, against each other and, away from
// edges, against the drawn IDs.
function picks({ids}, spacing) {
  let left = width, right = 0, top = height, bottom = 0;
  ids.forEach((id,p) => {
    if (!id) return;
    const x = p%width, y = Math.floor(p/width);
    left = Math.min(left,x); right = Math.max(right,x);
    top = Math.min(top,y); bottom = Math.max(bottom,y);
  });
  const out = {points:0,hits:0,disagree:0,drawn:0,wrong:0};
  for (let y = Math.max(1,top-6); y < Math.min(height-1,bottom+6); y += spacing) {
    for (let x = Math.max(1,left-6); x < Math.min(width-1,right+6); x += spacing) {
      const a = pickAt(cpu,x,y).id, b = pickAt(pal,x,y).id, drawn = solid(ids,x,y);
      const part = deer.includes(b) ? b : 0;
      out.points++;
      out.hits += part > 0;
      out.disagree += a !== b;
      if (drawn < 0) continue;
      out.drawn++;
      out.wrong += part !== drawn;
    }
  }
  return out;
}

// --- Steps ---
const sameCamera = () => ['eye','target'].every(k => cpu.registry.camera[k].every((v,i) => v === pal.registry.camera[k][i]));
const pose = () => ({rows:pal.registry.objects.get(PALETTE).rows.slice(),
  vertices:deer.map(id => cpu.registry.objects.get(id-20).vertices.slice())});
const same = (a,b) => a.length === b.length && a.every((x,i) => x === b[i]);
const samePose = (a,b) => same(a.rows,b.rows) && a.vertices.every((v,i) => same(v,b.vertices[i]));

// Advance with a picture per display frame, so that every revision reaches
// both GPUs. Then compare this pose in detail.
export async function phase({ticks = 0, grid = true, orbit, hit, capture}) {
  const cost = {cpu:[],pal1:[]}, bytes = {};
  for (let i = 0; i < Math.max(1,ticks); i++) {
    previous = pal.registry.objects.get(PALETTE);
    for (const s of [cpu,pal]) {
      const input = {delta:ticks ? TICK : 0,pick:hit};
      if (orbit && i === 0) Object.assign(input,orbit(s.registry.camera));
      bytes[s.name] = step(s,input);
      cost[s.name].push(draw(s,s.frame(beauty)));
    }
    if (!sameCamera()) throw Error('The cameras differ');
    await new Promise(requestAnimationFrame);
  }
  setup ??= pose();
  // The same content again must cost nothing and look the same.
  const idle = {};
  const shown = [cpu,pal].map(s => shoot(s,s.frame(beauty)));
  for (const s of [cpu,pal]) idle[s.name] = draw(s,s.frame(beauty));
  const a = pictures(cpu), b = pictures(pal), {objects,camera} = pal.registry;
  const range = (list,key) => [Math.min(...list.map(x => x[key])),Math.max(...list.map(x => x[key]))];
  const [x,y] = [cpu,pal].map(s => s.frame(beauty).shadow);
  const result = {
    z:objects.get(ACTOR).transform.translation[2], fromSetup:samePose(setup,pose()), wasmBytes:bytes,
    ...difference(a,b), repeat:{cpu:compare(shown[0],a.picture),pal1:compare(shown[1],b.picture)},
    shadowFit:Math.max(...x.matrix.map((v,i) => Math.abs(v-y.matrix[i])),...x.depth.map((v,i) => Math.abs(v-y.depth[i]))),
    picks:grid ? picks(b,spacing) : undefined, idle,
    cost:Object.fromEntries(Object.entries(cost).map(([name,list]) => [name,{uploads:range(list,'uploads'),depthPasses:range(list,'depthPasses')}])),
    live:{cpu:resources(cpu.meter),pal1:resources(pal.meter)},
  };
  // What one tick of staleness looks like, for scale: the current scene and
  // camera with the palette before this one.
  if (ticks && previous !== objects.get(PALETTE)) {
    const {color,ground,shadowMask} = difference(a,pictures(pal,{objects:new Map(objects).set(PALETTE,previous),camera}));
    result.stale = {color,ground,shadowMask};
    for (const s of [cpu,pal]) draw(s,s.frame(beauty)); // Put the current palette back.
  }
  return {...result,png:capture ? await sheet(a,b) : undefined};
}

// Picks a pixel well inside one drawn part and restarts both builds with it.
export async function replay(id, capture) {
  const {ids} = pictures(pal), found = [];
  for (let y = 1; y < height-1; y++) for (let x = 1; x < width-1; x++) if (solid(ids,x,y) === id) found.push([x,y]);
  if (!found.length) throw Error('Mesh '+id+' is not visible');
  const at = found[found.length>>1], a = pickAt(cpu,...at), b = pickAt(pal,...at);
  return {at,cpu:a.id,pal1:b.id,...await phase({hit:b,grid:false,capture})};
}
export const orbits = async (ticks,capture) => phase({ticks,capture,
  // Walk around to the other flank, lower and closer.
  orbit:({target:[x,y,z]}) => ({eye:[x-2.1,y+.05,z+1.3],target:[x,y,z]})});

export async function close() {
  const errors = [];
  for (const s of [cpu,pal]) {
    await s.meter.device?.queue.onSubmittedWorkDone();
    draw(s,s.frame(beauty)); // Throws an earlier asynchronous error.
    await s.meter.device?.queue.onSubmittedWorkDone();
    errors.push(...s.meter.errors);
    meter = s.meter;
    s.renderer.dispose();
    meter = undefined;
    s.session.dispose();
  }
  return {errors,live:{cpu:resources(cpu.meter),pal1:resources(pal.meter)}};
}
