// Optional deterministic film export. Capture the same renderer and camera
// used in the page. The encoder receives frames with a fixed clock.
import {openChrome} from '../test/launch.mjs';
import {createServer} from 'node:http';
import {readFileSync} from 'node:fs';
import {spawn} from 'node:child_process';
import {once} from 'node:events';
import {resolve} from 'node:path';

const dir = resolve(import.meta.dirname, '../../../dist/des-moines');
const html = readFileSync(resolve(dir, 'index.html'));
const server = createServer((req, res) => res.writeHead(200, {'Content-Type': 'text/html'}).end(html));
server.listen(0, '127.0.0.1');
await once(server, 'listening');
const fps = 48;
const browser = await openChrome();
try {
  const p = await browser.newPage({viewport: {width: 1920, height: 1080}});
  p.on('console', (msg) => console.log(msg.text().slice(0, 420)));
  p.on('pageerror', console.error);
  await p.goto('http://127.0.0.1:' + server.address().port + '/?capture&clean');
  await p.waitForFunction(() => typeof window.shoot === 'function');
  console.log(await p.locator('#status').textContent());
  const mux = spawn(
    'ffmpeg',
    [
      '-loglevel',
      'error',
      '-y',
      '-r',
      String(fps),
      '-f',
      'h264',
      '-i',
      'pipe:0',
      '-i',
      resolve(import.meta.dirname, 'freefall.mp3'),
      '-map',
      '0:v:0',
      '-map',
      '1:a:0',
      '-c:a',
      'aac',
      '-b:a',
      '256k',
      '-t',
      '60',
      '-c:v',
      'copy',
      '-movflags',
      '+faststart',
      '-metadata',
      'title=Freefall • Des Moines • Kern Aerial',
      '-metadata',
      'comment=Façades adapted from Tony Webster, Morning Skyline, Des Moines, Iowa, https://commons.wikimedia.org/wiki/File:Morning_Skyline_-_Des_Moines,_Iowa_-_Winter_on_the_Des_Moines_River_(24805016620)_(cropped).jpg under https://creativecommons.org/licenses/by/2.0/',
      resolve(dir, 'Freefall.mp4'),
    ],
    {stdio: ['pipe', 'inherit', 'inherit']},
  );
  const finish = once(mux, 'close');
  try {
    await p.exposeFunction('output', async (data) => {
      if (!mux.stdin.write(Buffer.from(data, 'base64'))) await once(mux.stdin, 'drain');
    });
    await p.evaluate(async (fps) => {
      const w = 1920,
        h = 1080;
      const ctx = new OffscreenCanvas(w, h).getContext('2d', {alpha: false});
      // Reuse the player's embedded mark and copy. The export runs with
      // controls hidden, so composite the credit after the shutter samples.
      const mark = document.querySelector('#kern img');
      await mark.decode();
      const badge = new OffscreenCanvas(258, 82);
      const ink = badge.getContext('2d');
      ink.fillStyle = '#0b1524dd';
      ink.beginPath();
      ink.roundRect(0, 0, 258, 82, 14);
      ink.fill();
      ink.strokeStyle = '#ffffff26';
      ink.stroke();
      ink.drawImage(mark, 18, 17, 48, 48);
      ink.fillStyle = '#fff';
      ink.font = 'bold 23px Arial';
      ink.fillText(document.querySelector('#kern div').firstChild.textContent, 82, 37);
      ink.fillStyle = '#cbd5e5';
      ink.font = '18px Menlo, monospace';
      ink.fillText(document.querySelector('#kern span').textContent, 82, 61);
      const config = {
        codec: 'avc1.64002a',
        avc: {format: 'annexb'},
        width: w,
        height: h,
        framerate: fps,
        bitrate: 25000000,
        latencyMode: 'realtime',
      };
      if (!(await VideoEncoder.isConfigSupported(config)).supported) throw Error('H.264 unavailable');
      let chain = Promise.resolve(),
        error;
      const codec = new VideoEncoder({
        error: (e) => (error = e),
        output(chunk) {
          const b = new Uint8Array(chunk.byteLength);
          chunk.copyTo(b);
          chain = chain.then(() => window.output(b.toBase64()));
        },
      });
      codec.configure(config);
      for (let i = 0; i < 60 * fps; i++) {
        if (error) throw error;
        const t = i / fps;
        // Two samples over a half-frame exposure. Both lie within the
        // frame so the shutter never blends across an edit.
        ctx.shadowBlur = 0;
        ctx.shadowColor = 'transparent';
        ctx.drawImage(window.shoot(t + 0.125 / fps, true), 0, 0);
        ctx.globalAlpha = 0.5;
        ctx.drawImage(window.shoot(t + 0.375 / fps, true), 0, 0);
        ctx.globalAlpha = 1;
        ctx.fillStyle = '#ffffffdf';
        ctx.shadowColor = '#000';
        ctx.shadowBlur = 4;
        ctx.textAlign = 'right';
        ctx.font = '15px Arial';
        ctx.fillText(
          '© OpenStreetMap contributors  ·  OpenFreeMap  ·  © OpenMapTiles  /  USDA NAIP  /  USGS 3DEP  /  Façades adapted from Tony Webster, CC BY 2.0',
          w - 26,
          h - 22,
        );
        ctx.shadowBlur = 0;
        ctx.drawImage(badge, w - badge.width - 38, 32);
        const frame = new VideoFrame(ctx.canvas, {timestamp: Math.round(t * 1e6)});
        codec.encode(frame, {keyFrame: i % (fps * 3) === 0 || t === 50.625});
        frame.close();
        // Yield before reusing the GPU-backed canvas. Batching a second
        // at a time can leave Chrome encoding copies of a stale image.
        await codec.flush();
        await chain;
        if (error) throw error;
        if (i % (fps * 8) === 0) console.log('Frame ' + i + ' at ' + t + ' s');
      }
      codec.close();
    }, fps);
  } finally {
    mux.stdin.end();
  }
  if ((await finish)[0]) throw Error('MP4 export failed');
} finally {
  await browser.close();
  server.close();
}
