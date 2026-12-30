// Package a full 240-frame take without writing into the documentation tree.
import {execFileSync} from 'node:child_process';
import {mkdirSync, statSync} from 'node:fs';
import {resolve} from 'node:path';

const cwd = resolve(import.meta.dirname, '../../../dist/nightline');
const run = (cmd, args) => execFileSync(cmd, args, {cwd, stdio: 'inherit'});
const ffmpeg = args =>
    run('ffmpeg', ['-v', 'error', '-y', '-framerate', '30', '-i', 'frames/%04d.png', ...args]);

for (let i = 0; i < 240; i++) statSync(resolve(cwd, 'frames', String(i).padStart(4, '0') + '.png'));
ffmpeg([
  '-frames:v', '240', '-an', '-c:v', 'libx264', '-pix_fmt', 'yuv420p', '-crf', '23', '-preset', 'slow',
  '-movflags', '+faststart', 'nightline.mp4'
]);
ffmpeg(['-frames:v', '1', '-vf', 'scale=1200:500:flags=lanczos', '-q:v', '4', 'nightline.jpg']);
mkdirSync(resolve(cwd, 'preview'), {recursive: true});
ffmpeg([
  '-vf', 'fps=15:start_time=0:round=up,scale=864:360:flags=lanczos', '-frames:v', '120', '-start_number',
  '0', 'preview/%03d.png'
]);

// Keep the preview at exactly eight seconds using integer milliseconds.
const webp = ['-loop', '0', '-lossy', '-q', '63', '-m', '4'];
for (let i = 0; i < 120; i++) {
  webp.push('-d', i % 3 === 1 ? '66' : '67', 'preview/' + String(i).padStart(3, '0') + '.png');
}
run('img2webp', [...webp, '-o', 'nightline.webp']);
