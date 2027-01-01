// Times the variants in Chrome, in turns. Each variant is its own bundle in the
// page. The second one without vertex reuse shows what the noise alone does.

const LOOPS = 3, RING = 12, LIVE = 64;
const round = x => +x.toFixed(4);

// Another order in each round. Every variant gets every place equally often.
function order(names, r) {
  const turned = names.map((_,i) => names[(i+r)%names.length]);
  return Math.floor(r/names.length)%2 ? turned.reverse() : turned;
}

// For each variant and round: milliseconds a frame spends in draw(), and until
// the GPU has finished.
export async function batch(variants, wasm, backend, workload, size, rounds) {
  const names = Object.keys(variants), renderers = {};
  const scene = variants.base.open(wasm,workload,size,backend);
  const frames = Array.from({length:RING},scene.next);
  scene.dispose();
  const rows = Object.fromEntries(names.map(name => [name,{draw:[],done:[]}]));
  try {
    for (const name of names) renderers[name] = await variants[name].start(backend);
    for (let r = -2; r < rounds; r++) for (const name of order(names,r+names.length)) {
      const {draw,drain} = renderers[name];
      const from = performance.now();
      for (let i = 0; i < LOOPS*RING; i++) draw(frames[i%RING]);
      const drawn = performance.now();
      await drain();
      const done = performance.now();
      if (r < 0) continue;
      rows[name].draw.push(round((drawn-from)/(LOOPS*RING)));
      rows[name].done.push(round((done-from)/(LOOPS*RING)));
    }
  } finally { for (const r of Object.values(renderers)) r.dispose(); }
  return rows;
}

// Whole frames as a host runs them: the Kern scene, its checks, and the draw.
export async function live(variants, wasm, backend, workload, size) {
  const names = Object.keys(variants), parts = {};
  const rows = Object.fromEntries(names.map(name => [name,{scene:[],draw:[]}]));
  try {
    for (const name of names) {
      parts[name] = {scene:variants[name].open(wasm,workload,size,backend),renderer:await variants[name].start(backend)};
    }
    for (let r = -12; r < LIVE; r++) for (const name of order(names,r+12)) {
      const {scene,renderer} = parts[name];
      const from = performance.now(), frame = scene.next(), made = performance.now();
      renderer.draw(frame);
      const drawn = performance.now();
      await renderer.drain();
      if (r < 0) continue;
      rows[name].scene.push(round(made-from));
      rows[name].draw.push(round(drawn-made));
    }
  } finally { for (const {scene,renderer} of Object.values(parts)) { scene.dispose(); renderer.dispose(); } }
  return rows;
}

// Every variant must show the same pixels.
export async function pixels(variants, wasm, backend, workload, size, ticks = 8) {
  const names = Object.keys(variants), renderers = {}, scene = variants.base.open(wasm,workload,size,backend);
  const shown = new Set();
  try {
    for (const name of names) renderers[name] = await variants[name].start(backend);
    for (let tick = 0; tick < ticks; tick++) {
      const frame = scene.next();
      let expected;
      for (const name of names) {
        const {canvas,draw,drain} = renderers[name];
        draw(frame);
        const copy = new OffscreenCanvas(canvas.width,canvas.height).getContext('2d',{willReadFrequently:true});
        copy.drawImage(canvas,0,0); // Before the browser presents and clears it.
        const words = new Uint32Array(copy.getImageData(0,0,canvas.width,canvas.height).data.buffer);
        expected ??= words;
        if (words.some((x,i) => x !== expected[i])) throw Error([backend,workload,tick,name].join(' ')+' looks different');
        await drain();
      }
      shown.add(expected.reduce((h,x) => Math.imul(h^x,16777619)>>>0,2166136261));
    }
  } finally { scene.dispose(); for (const r of Object.values(renderers)) r.dispose(); }
  return shown.size;
}
