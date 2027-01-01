// Writes contact sheets of the posed doe: node render.mjs DIR
//
// One row for each camera and one column for each time. Anything that shows
// the inside of a shell is magenta: a torn or inverted surface. Closed shells
// that drift apart show background between them instead; check.mjs measures that.
import {mkdirSync, writeFileSync} from 'node:fs';
import {join} from 'node:path';
import {crc32, deflateSync} from 'node:zlib';
import {openDoe} from './doe.mjs';

const times = [0, 0.4, 1, 1.8, 2.95];
const size = 360, smooth = 2;
const dot = (a, b) => a[0]*b[0] + a[1]*b[1] + a[2]*b[2];
const cross = (a, b) => [a[1]*b[2]-a[2]*b[1], a[2]*b[0]-a[0]*b[2], a[0]*b[1]-a[1]*b[0]];
const unit = a => { const d = Math.hypot(...a); return a.map(x => x / d); };

// from is the direction from the target to the camera, span the width in
// metres. The cameras are orthographic and stand still.
const sheets = {
  ears: [
    ['front', [0, 0.1, -1], [-0.03, 1.27, -0.59], 0.44], ['back', [0, 0.25, 1], [-0.03, 1.27, -0.57], 0.44],
    ['left', [-1, 0.15, 0], [-0.05, 1.25, -0.58], 0.3], ['right', [1, 0.15, 0], [0.03, 1.25, -0.58], 0.3],
    ['above', [0, 1, -0.35], [-0.03, 1.25, -0.59], 0.44]],
  neck: [
    ['left', [-1, 0, 0], [0, 1.0, -0.5], 0.66], ['right', [1, 0, 0], [0, 1.0, -0.5], 0.66],
    ['throat', [0, -0.5, -1], [0, 1.0, -0.52], 0.6], ['nape', [0, 0.45, 1], [0, 1.05, -0.45], 0.6],
    ['below jaw', [-0.7, -0.6, -0.5], [0, 1.1, -0.6], 0.4], ['below jaw, right', [0.7, -0.6, -0.5], [0, 1.1, -0.6], 0.4]],
  face: [
    ['left eye', [-1, 0.1, -0.35], [-0.09, 1.16, -0.68], 0.2], ['right eye', [1, 0.1, -0.35], [0.03, 1.16, -0.69], 0.2],
    ['muzzle front', [0, 0.05, -1], [-0.07, 1.1, -0.82], 0.28], ['muzzle left', [-1, 0, -0.2], [-0.07, 1.1, -0.78], 0.24],
    ['muzzle below', [0.2, -1, -0.4], [-0.07, 1.08, -0.76], 0.3]],
  roots: [
    ['left ear', [-1, 0.2, 0.2], [-0.07, 1.22, -0.58], 0.12], ['left ear, front', [-0.5, 0.2, -1], [-0.07, 1.22, -0.58], 0.12],
    ['right ear', [1, 0.2, 0.2], [0.04, 1.22, -0.58], 0.12], ['right ear, front', [0.5, 0.2, -1], [0.04, 1.22, -0.58], 0.12],
    ['poll, left', [-1, 0.3, 1], [-0.02, 1.16, -0.53], 0.2], ['poll, right', [1, 0.3, 1], [0, 1.16, -0.53], 0.2]],
  tail: [
    ['left', [-1, 0, 0.1], [0, 0.82, 0.5], 0.36], ['right', [1, 0, 0.1], [0, 0.82, 0.5], 0.36],
    ['behind', [0, 0.1, 1], [0, 0.82, 0.53], 0.36], ['above', [0.2, 1, 0.5], [0, 0.85, 0.5], 0.36],
    ['below', [0.3, -0.7, 1], [0, 0.82, 0.53], 0.36]],
};

function draw(doe, vertices, [, from, target, span], pixels, width, left, top) {
  const n = size * smooth, back = unit(from);
  const right = unit(cross(Math.abs(back[1]) > 0.9 ? [0, 0, -1] : [0, 1, 0], back)), up = cross(back, right);
  const depth = new Float64Array(n * n).fill(-Infinity), color = new Float64Array(n * n * 3).fill(0.55);
  const light = unit(back.map((x, k) => x + 0.5 * up[k] - 0.45 * right[k]));
  const project = i => {
    const p = [0, 1, 2].map(k => vertices[i*6+k] - target[k]);
    return [(dot(p, right)/span + 0.5)*n, (0.5 - dot(p, up)/span)*n, dot(p, back)];
  };
  for (const {v, part} of doe.triangles) {
    const [a, b, c] = v.map(project);
    const area = (b[0]-a[0])*(c[1]-a[1]) - (b[1]-a[1])*(c[0]-a[0]);
    if (area === 0) continue;
    const range = k => [Math.max(0, Math.floor(Math.min(a[k], b[k], c[k]))), Math.min(n-1, Math.ceil(Math.max(a[k], b[k], c[k])))];
    const [x0, x1] = range(0), [y0, y1] = range(1), normals = v.map(i => vertices.subarray(i*6+3, i*6+6));
    for (let y = y0; y <= y1; y++) for (let x = x0; x <= x1; x++) {
      const px = x + 0.5, py = y + 0.5;
      const s = ((px-a[0])*(c[1]-a[1]) - (py-a[1])*(c[0]-a[0])) / area;
      const t = ((b[0]-a[0])*(py-a[1]) - (b[1]-a[1])*(px-a[0])) / area;
      if (s < 0 || t < 0 || s + t > 1) continue;
      const z = a[2] + s*(b[2]-a[2]) + t*(c[2]-a[2]), at = y*n + x;
      if (z <= depth[at]) continue;
      depth[at] = z;
      // y points down on screen, so a front face has negative area.
      let shade = [1, 0, 1];
      if (area < 0) {
        const m = unit([0, 1, 2].map(k => (1-s-t)*normals[0][k] + s*normals[1][k] + t*normals[2][k]));
        const lit = 0.3 + 0.9 * Math.max(0, dot(m, light));
        shade = doe.parts[part].color.map(k => k * lit);
      }
      for (let k = 0; k < 3; k++) color[at*3+k] = shade[k];
    }
  }
  for (let y = 0; y < size; y++) for (let x = 0; x < size; x++) for (let k = 0; k < 3; k++) {
    let sum = 0;
    for (let j = 0; j < smooth; j++) for (let i = 0; i < smooth; i++) sum += Math.min(1, color[((y*smooth+j)*n + x*smooth+i)*3+k]);
    pixels[((top+y)*width + left+x)*3+k] = 255 * (sum / smooth**2) ** (1/2.2);
  }
}

function png(width, height, pixels) {
  const chunk = (type, data) => {
    const body = Buffer.concat([Buffer.from(type), data]), out = Buffer.alloc(body.length + 8);
    out.writeUInt32BE(data.length, 0); body.copy(out, 4); out.writeUInt32BE(crc32(body), body.length + 4);
    return out;
  };
  const head = Buffer.alloc(13), rows = Buffer.alloc(height * (width*3 + 1));
  head.writeUInt32BE(width, 0); head.writeUInt32BE(height, 4); head.set([8, 2], 8);
  for (let y = 0; y < height; y++) rows.set(pixels.subarray(y*width*3, (y+1)*width*3), y*(width*3+1) + 1);
  return Buffer.concat([Buffer.from([137,80,78,71,13,10,26,10]), chunk('IHDR', head), chunk('IDAT', deflateSync(rows)), chunk('IEND', Buffer.alloc(0))]);
}

const out = process.argv[2];
if (!out) throw Error('usage: node render.mjs DIR');
mkdirSync(out, {recursive: true});
const doe = await openDoe(), poses = times.map(t => doe.at(t));
for (const [name, cameras] of Object.entries(sheets)) {
  const width = times.length * size, height = cameras.length * size, pixels = new Uint8Array(width * height * 3);
  cameras.forEach((camera, row) => poses.forEach((v, column) => draw(doe, v, camera, pixels, width, column*size, row*size)));
  writeFileSync(join(out, name + '.png'), png(width, height, pixels));
  console.log(`${join(out, name + '.png')}: rows ${cameras.map(c => c[0]).join(' | ')}; columns ${times.join(', ')} s`);
}
