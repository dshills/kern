import {encodeInput} from '/web-graphics/scene-protocol.mjs';
import {player, verify} from '/probe.mjs';

const VISIBLE = 8;
const BACKGROUND = [33, 43, 59];

function readPixels(canvas, copy, width, height) {
  copy.drawImage(canvas, 0, 0);
  return copy.getImageData(0, 0, width, height).data;
}

function surface(pixels) {
  let actorPixels = 0, interiorPixels = 0, minLuma = 255, maxLuma = 0;
  for (let i = 0; i < pixels.length; i += 4) {
    const r = pixels[i], g = pixels[i+1], b = pixels[i+2];
    if (r === BACKGROUND[0] && g === BACKGROUND[1] && b === BACKGROUND[2]) continue;
    actorPixels++;
    if (r === g && g === b) {
      interiorPixels++;
      if (r < minLuma) minLuma = r;
      if (r > maxLuma) maxLuma = r;
    }
  }
  return {
    corner: [pixels[0], pixels[1], pixels[2]],
    actorPixels,
    interiorPixels,
    lumaSpan: interiorPixels ? maxLuma - minLuma : 0,
  };
}

function compare(a, b, width) {
  let any = 0, visible = 0, max = 0, at;
  for (let p = 0; p < a.length / 4; p++) {
    const i = 4 * p;
    const d = Math.max(Math.abs(a[i] - b[i]), Math.abs(a[i+1] - b[i+1]), Math.abs(a[i+2] - b[i+2]));
    if (d) any++;
    if (d > VISIBLE) visible++;
    if (d > max) { max = d; at = [p % width, Math.floor(p / width)]; }
  }
  return {any, visible, max, ...at && {at}};
}

function shadowParity(v1Shaded, v1Open, pal1Shaded, pal1Open, width) {
  let v1Mask = 0, pal1Mask = 0, maskDiff = 0;
  for (let i = 0; i < v1Shaded.length; i += 4) {
    const a = v1Open[i] - v1Shaded[i] > VISIBLE;
    const b = pal1Open[i] - pal1Shaded[i] > VISIBLE;
    if (a) v1Mask++;
    if (b) pal1Mask++;
    if (a !== b) maskDiff++;
  }
  return {
    v1: compare(v1Shaded, v1Open, width),
    pal1: compare(pal1Shaded, pal1Open, width),
    unshadowed: compare(v1Open, pal1Open, width),
    v1Mask,
    pal1Mask,
    maskDiff,
  };
}

async function drawUnshadowed(p, copy, width, height) {
  const ticket = await p.renderer.prepare({...p.frame, shadow: undefined});
  try { ticket.validate(); } catch (e) { ticket.discard(); throw e; }
  await ticket.submit();
  return readPixels(p.canvas, copy, width, height);
}

export async function run(plan) {
  const {actors, width, height, delta, ticks} = plan;
  const copy = new OffscreenCanvas(width, height).getContext('2d', {willReadFrequently: true});
  const errors = [], encoded = new Uint8Array(80);
  const v1 = await player('v1', plan, errors);
  let pal1;
  try {
    pal1 = await player('pal1', plan, errors);
    if (JSON.stringify(v1.adapter) !== JSON.stringify(pal1.adapter)) throw Error('Different adapters');

    const frames = [];
    let maxPoseError = 0, shadow;
    const saved = {v1: new Map(), pal1: new Map()};
    const keep = new Set([0, 119, 120]);

    for (const [index, tick] of ticks.entries()) {
      encodeInput(encoded, {tick, setup: tick === 0, width, height, delta});
      const order = index % 2 ? ['pal1', 'v1'] : ['v1', 'pal1'];
      for (const mode of order) await (mode === 'v1' ? v1 : pal1).step(tick, encoded);
      maxPoseError = Math.max(maxPoseError, verify(v1.frame, pal1.frame, actors));
      const a = readPixels(v1.canvas, copy, width, height);
      const b = readPixels(pal1.canvas, copy, width, height);
      if (keep.has(tick)) {
        saved.v1.set(tick, a);
        saved.pal1.set(tick, b);
      }
      frames.push({
        tick,
        first: order[0],
        v1: surface(a),
        pal1: surface(b),
        diff: compare(a, b, width),
      });
      if (tick === 120) {
        const aOpen = await drawUnshadowed(v1, copy, width, height);
        const bOpen = await drawUnshadowed(pal1, copy, width, height);
        shadow = shadowParity(a, aOpen, b, bOpen, width);
      }
      if (errors.length) throw Error(errors.join('\n'));
    }

    return {
      adapter: v1.adapter,
      isolated: crossOriginIsolated,
      sizes: {v1: v1.sizes, pal1: pal1.sizes},
      maxPoseError,
      frames,
      motion: {
        v1: compare(saved.v1.get(0), saved.v1.get(120), width),
        pal1: compare(saved.pal1.get(0), saved.pal1.get(120), width),
      },
      staleOneTick: compare(saved.v1.get(120), saved.pal1.get(119), width),
      staleBind: compare(saved.v1.get(120), saved.pal1.get(0), width),
      shadow,
    };
  } finally {
    v1.dispose();
    pal1?.dispose();
  }
}
