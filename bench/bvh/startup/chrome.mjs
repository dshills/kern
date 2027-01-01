// One start of the demo in a fresh desktop Chrome.
//
//     node chrome.mjs PAGE.HTML MODULE INPUT OUTPUT SINGLES
//
// Unlike ../browser/chrome.mjs this leaves the page alone until its startup
// is over, but for one question that waits for the answer. The rest is the
// same: a file: URL, offline, and no request but for the page and its worker.
import {closeSync, openSync, writeSync} from 'node:fs';
import {pathToFileURL} from 'node:url';
import {openChrome} from '../../../examples/web-graphics/test/launch.mjs';

const CHUNK = 6 << 20;
const [html, module, input, output, singles] = process.argv.slice(2);
if (!(singles > 0)) throw Error('usage: chrome.mjs PAGE.HTML MODULE INPUT OUTPUT SINGLES');
const url = pathToFileURL(html).href;
const browser = await openChrome();
try {
  const page = await browser.newPage({viewport: {width: 1440, height: 900}, offline: true});
  const wrong = [];
  page.on('pageerror', error => wrong.push(error.message));
  page.on('request', request => { if (request.url() !== url && !request.url().startsWith('blob:')) wrong.push('a request for ' + request.url()); });
  await page.goto(url);
  const report = await page.evaluate(() => window.startup);
  await page.setInputFiles('#module', module);
  await page.setInputFiles('#input', input);
  const {city, ...verified} = await page.evaluate(n => window.verify(n), Number(singles));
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
  console.log(JSON.stringify({...report, ...verified, city: {...report.city, ...city}, chrome: browser.version()}));
} finally { await browser.close(); }
