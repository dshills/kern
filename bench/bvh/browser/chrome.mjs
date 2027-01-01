// One measurement in a fresh desktop Chrome, which the harness of the web
// graphics tests starts.
//
//     node chrome.mjs PAGE.HTML MODULE INPUT OUTPUT ARRANGEMENT POINTER_FIRST POINTER_COUNT SINGLES
//
// The page comes from its file: URL, offline, and any request but for that
// page and its own worker ends the run. It prints one line of JSON, and
// OUTPUT gets the bytes that page.mjs describes.
import {closeSync, openSync, writeSync} from 'node:fs';
import {pathToFileURL} from 'node:url';
import {openChrome} from '../../../examples/web-graphics/test/launch.mjs';

const CHUNK = 6 << 20;
const [html, module, input, output, arrangement, ...numbers] = process.argv.slice(2);
if (numbers.length !== 3) throw Error('usage: chrome.mjs PAGE.HTML MODULE INPUT OUTPUT ARRANGEMENT POINTER_FIRST POINTER_COUNT SINGLES');
const url = pathToFileURL(html).href;
const browser = await openChrome();
try {
  const page = await browser.newPage({viewport: {width: 1440, height: 900}, offline: true});
  const wrong = [];
  page.on('pageerror', error => wrong.push(error.message));
  page.on('request', request => { if (request.url() !== url && !request.url().startsWith('blob:')) wrong.push('a request for ' + request.url()); });
  await page.goto(url);
  await page.setInputFiles('#module', module);
  await page.setInputFiles('#input', input);
  const report = await page.evaluate(args => measure(...args), [arrangement, ...numbers.map(Number)]);
  const size = await page.evaluate(() => window.output.size), file = openSync(output, 'w');
  for (let at = 0; at < size; at += CHUNK) {
    const text = await page.evaluate(([from, to]) => new Promise((resolve, reject) => {
      const reader = new FileReader();
      reader.onload = () => resolve(reader.result.slice(reader.result.indexOf(',') + 1));
      reader.onerror = () => reject(reader.error);
      reader.readAsDataURL(window.output.slice(from, to));
    }), [at, at + CHUNK]);
    writeSync(file, Buffer.from(text, 'base64'));
  }
  closeSync(file);
  if (wrong.length) throw Error(wrong.join('\n'));
  console.log(JSON.stringify({...report, chrome: browser.version()}));
} finally { await browser.close(); }
