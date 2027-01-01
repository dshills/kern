// Checks measure.mjs on synthetic pages with known counts. No capture is needed.
import assert from 'node:assert/strict';
import test from 'node:test';
import {deflateSync} from 'node:zlib';
import {CANVAS, PAGE, TITLE, backdrop, decodePng, measure} from './spline-exposure/measure.mjs';

const {width, height} = PAGE;

// An empty page. Its backdrop is off by up to one level, as dither may be.
function page() {
  const data = Buffer.alloc(width*height*3);
  for (let y = 0; y < height; y++) for (let x = 0; x < width; x++) {
    const shift = (x + 2*y) % 3 - 1;
    backdrop(x, y).forEach((v, c) => { data[(y*width + x)*3 + c] = Math.round(v) + (x >= CANVAS.left ? shift : 0); });
  }
  return {width, height, data};
}

function fill({data}, left, top, w, h, color) {
  for (let y = top; y < top + h; y++) for (let x = left; x < left + w; x++) data.set(color, (y*width + x)*3);
}

// Writes each row with the next of the five PNG filters, and splits the data
// into two IDAT chunks. The decoder ignores checksums, so they are zero.
function encodePng({width, height, data}, colorType = 2) {
  const stride = width*3, raw = Buffer.alloc((stride + 1)*height);
  for (let y = 0; y < height; y++) {
    const filter = y % 5;
    raw[y*(stride + 1)] = filter;
    for (let x = 0; x < stride; x++) {
      const at = (row, column) => row < 0 || column < 0 ? 0 : data[row*stride + column];
      const left = at(y, x - 3), up = at(y - 1, x), corner = at(y - 1, x - 3);
      let guess = 0;
      if (filter === 1) guess = left;
      if (filter === 2) guess = up;
      if (filter === 3) guess = Math.floor((left + up)/2);
      if (filter === 4) {
        const near = v => Math.abs(left + up - corner - v);
        guess = [left, up, corner].reduce((best, v) => near(v) < near(best) ? v : best);
      }
      raw[y*(stride + 1) + 1 + x] = data[y*stride + x] - guess;
    }
  }
  const chunk = (type, body) => {
    const out = Buffer.alloc(body.length + 12);
    out.writeUInt32BE(body.length);
    out.write(type, 4, 'latin1');
    body.copy(out, 8);
    return out;
  };
  const head = Buffer.alloc(13);
  head.writeUInt32BE(width);
  head.writeUInt32BE(height, 4);
  head.set([8, colorType], 8);
  const packed = deflateSync(raw), half = packed.length >> 1;
  return Buffer.concat([Buffer.from('\x89PNG\r\n\x1a\n', 'latin1'), chunk('IHDR', head),
    chunk('IDAT', packed.subarray(0, half)), chunk('IDAT', packed.subarray(half)), chunk('IEND', Buffer.alloc(0))]);
}

test('the backdrop follows the gradient of the page', () => {
  // Calculated by hand from the CSS: the centre, the edge and the page around it.
  const centre = backdrop(935, 414);
  [32, 50, 59].forEach((v, c) => assert.ok(Math.abs(centre[c] - v) < .1));
  assert.deepEqual(backdrop(100, 414), [12, 17, 22]);
  assert.deepEqual(backdrop(935, 68), [12, 17, 22]);
  // Halfway along the 676.8-pixel radius, at half the opacity.
  const half = backdrop(935 + 338, 414);
  [22, 33.5, 40.5].forEach((v, c) => assert.ok(Math.abs(half[c] - v) < .1));
});

test('a page without a scene has no scene pixels', () => {
  assert.deepEqual(measure(page()), {scene: 0, red: 0, green: 0, blue: 0, any: 0, all: 0});
});

test('clipping is counted by channel, over scene pixels only', () => {
  const image = page();
  fill(image, 600, 100, 100, 50, [90, 80, 70]);      // 5,000 pixels of scene
  fill(image, 600, 100, 30, 10, [255, 120, 40]);     // 300 red
  fill(image, 640, 100, 20, 10, [40, 255, 255]);     // 200 green and blue
  fill(image, 670, 100, 10, 10, [255, 255, 255]);    // 100 white
  fill(image, 600, 120, 100, 10, [254, 254, 254]);   // bright, but not clipped
  fill(image, 800, 400, 20, 20, [4, 4, 4]);          // 400 darker than the backdrop
  // Corners of the canvas: 4 blue pixels.
  for (const x of [CANVAS.left, CANVAS.right - 1]) for (const y of [CANVAS.top, CANVAS.bottom - 1]) {
    fill(image, x, y, 1, 1, [0, 0, 255]);
  }
  // White page text: the header, footer, article and title.
  fill(image, 58, 20, 1300, 30, [255, 255, 255]);
  fill(image, 58, 860, 1300, 20, [255, 255, 255]);
  fill(image, 58, 330, 300, 250, [255, 255, 255]);
  fill(image, TITLE.left, TITLE.top, TITLE.right - TITLE.left, TITLE.bottom - TITLE.top, [255, 255, 255]);

  const expected = {scene: 5404, red: 400, green: 300, blue: 304, any: 604, all: 100};
  assert.deepEqual(measure(image), expected);
  const decoded = decodePng(encodePng(image));
  assert.ok(decoded.data.equals(image.data), 'all five PNG filters decode');
  assert.deepEqual(measure(decoded), expected);
});

test('pictures that the mask does not describe are refused', () => {
  assert.throws(() => measure({width: 720, height: 450, data: Buffer.alloc(720*450*3)}), /expected 1440 x 900/);
  const moved = page();
  fill(moved, 300, 200, 40, 40, [255, 255, 255]);
  assert.throws(() => measure(moved), /layout/);
  assert.throws(() => decodePng(Buffer.from('not a picture')), /not a PNG/);
  assert.throws(() => decodePng(encodePng({width: 2, height: 2, data: Buffer.alloc(12)}, 6)), /8-bit RGB/);
});
