// Measures highlight clipping in Spline Flight captures. It reads PNG files,
// prints a table and writes nothing. README.md explains the mask.
//
//   node tests/web-graphics/spline-exposure/measure.mjs [capture.png | directory]...
import {readFileSync, readdirSync, statSync} from 'node:fs';
import {basename, join} from 'node:path';
import {fileURLToPath, pathToFileURL} from 'node:url';
import {inflateSync} from 'node:zlib';

// Boxes of examples/web-graphics/stage.html.in in the 1440 x 900 viewport of
// spline-flight.browser.mjs, as half-open pixel ranges.
export const PAGE = {width: 1440, height: 900};
export const SECTION = {left: 0, top: 69, right: 1440, bottom: 837};
export const CANVAS = {left: 418, top: 69, right: 1440, bottom: 837};
// The end of the h1, with a small margin: the only text drawn over the canvas.
export const TITLE = {left: 418, top: 372, right: 460, bottom: 455};
// Strips beside the canvas, above and below the text. Only the backdrop is there.
const CONTROLS = [{left: 0, top: 69, right: 418, bottom: 310}, {left: 0, top: 600, right: 418, bottom: 837}];

// The backdrop is predicted to within one level, for rounding and dither.
export const TOLERANCE = 1.5;

const inside = (r, x, y) => x >= r.left && x < r.right && y >= r.top && y < r.bottom;

// The section's CSS: radial-gradient(ellipse 47% 70% at 65% 45%,#20323b,transparent)
// over the body's #0c1116. CSS premultiplies, so only the opacity falls.
export function backdrop(x, y) {
  const width = SECTION.right - SECTION.left, height = SECTION.bottom - SECTION.top;
  const dx = (x + .5 - SECTION.left - .65*width) / (.47*width);
  const dy = (y + .5 - SECTION.top - .45*height) / (.70*height);
  const alpha = inside(SECTION, x, y) ? Math.max(0, 1 - Math.hypot(dx, dy)) : 0;
  return [12 + 20*alpha, 17 + 33*alpha, 22 + 37*alpha];
}

// Decodes the PNG files that Playwright writes: 8-bit RGB without interlacing.
export function decodePng(file) {
  if (file.toString('latin1', 0, 8) !== '\x89PNG\r\n\x1a\n') throw new Error('not a PNG file');
  const width = file.readUInt32BE(16), height = file.readUInt32BE(20);
  if (file[24] !== 8 || file[25] !== 2 || file[28] !== 0) throw new Error('expected 8-bit RGB without interlacing');
  const parts = [];
  for (let at = 8; at < file.length;) {
    const length = file.readUInt32BE(at);
    if (file.toString('latin1', at + 4, at + 8) === 'IDAT') parts.push(file.subarray(at + 8, at + 8 + length));
    at += length + 12;
  }
  const stride = width*3;
  const raw = inflateSync(Buffer.concat(parts), {maxOutputLength: (PAGE.width*3 + 1)*PAGE.height});
  if (raw.length !== (stride + 1)*height) throw new Error('unexpected amount of pixel data');
  const data = Buffer.alloc(stride*height);
  for (let y = 0; y < height; y++) {
    const filter = raw[y*(stride + 1)];
    if (filter > 4) throw new Error(`unknown PNG filter ${filter}`);
    for (let x = 0; x < stride; x++) {
      const i = y*stride + x;
      const a = x >= 3 ? data[i - 3] : 0, b = y ? data[i - stride] : 0, c = x >= 3 && y ? data[i - stride - 3] : 0;
      const pa = Math.abs(b - c), pb = Math.abs(a - c), pc = Math.abs(a + b - 2*c);
      const paeth = pa <= pb && pa <= pc ? a : pb <= pc ? b : c;
      data[i] = raw[y*(stride + 1) + 1 + x] + [0, a, b, (a + b) >> 1, paeth][filter];
    }
  }
  return {width, height, data};
}

// Counts scene pixels and those with a channel at 255. Throws if the picture
// does not have the page layout that the mask describes.
export function measure({width, height, data}, tolerance = TOLERANCE) {
  if (width !== PAGE.width || height !== PAGE.height) {
    throw new Error(`expected ${PAGE.width} x ${PAGE.height}, got ${width} x ${height}`);
  }
  const isBackdrop = (x, y, limit) => backdrop(x, y).every((v, c) => Math.abs(data[(y*width + x)*3 + c] - v) <= limit);
  for (const r of CONTROLS) for (let y = r.top; y < r.bottom; y++) for (let x = r.left; x < r.right; x++) {
    if (!isBackdrop(x, y, TOLERANCE)) throw new Error(`the page backdrop differs at ${x}, ${y}: has the layout changed?`);
  }
  const counts = {scene: 0, red: 0, green: 0, blue: 0, any: 0, all: 0};
  for (let y = CANVAS.top; y < CANVAS.bottom; y++) for (let x = CANVAS.left; x < CANVAS.right; x++) {
    if (inside(TITLE, x, y) || isBackdrop(x, y, tolerance)) continue;
    const i = (y*width + x)*3;
    const r = data[i] === 255, g = data[i + 1] === 255, b = data[i + 2] === 255;
    counts.scene++;
    counts.red += r;
    counts.green += g;
    counts.blue += b;
    counts.any += r || g || b;
    counts.all += r && g && b;
  }
  return counts;
}

function main(args) {
  const captures = fileURLToPath(new URL('../../../dist/web-graphics/spline-flight/captures/', import.meta.url));
  const files = (args.length ? args : [captures]).flatMap(path => statSync(path).isDirectory()
    ? readdirSync(path).filter(name => name.endsWith('.png')).sort().map(name => join(path, name)) : [path]);
  if (!files.length) throw new Error('no PNG files found');
  const channels = ['red', 'green', 'blue', 'any', 'all'];
  console.log('Pixels at 255, in % of scene pixels');
  console.log('capture'.padEnd(22) + ['scene px', ...channels].map(s => s.padStart(9)).join(''));
  for (const file of files) {
    let counts;
    try {
      counts = measure(decodePng(readFileSync(file)));
    } catch (error) {
      console.error(`${file}: ${error.message}`);
      process.exitCode = 1;
      continue;
    }
    const share = c => counts.scene ? (100*counts[c]/counts.scene).toFixed(3) : 'n/a';
    console.log(basename(file, '.png').padEnd(22) + [counts.scene, ...channels.map(share)].map(s => String(s).padStart(9)).join(''));
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) main(process.argv.slice(2));
