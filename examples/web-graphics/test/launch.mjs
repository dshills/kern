// The standalone commands and the matrix run identical checks. Reuse the
// browser process for the matrix, with a fresh browser context per page.
import {chromium, firefox, webkit} from 'playwright';

export function openChrome(executablePath=process.env.CHROME_BIN) {
  const binary = executablePath ? {executablePath} : {channel:process.env.CHROME_CHANNEL || 'chrome'};
  return chromium.launch({...binary,chromiumSandbox:true});
}

export function openBrowser({useWebKit=false}={}) {
  if (useWebKit) return webkit.launch();
  const {FIREFOX,FIREFOX_HEADED} = process.env;
  return FIREFOX ? firefox.launch({executablePath:FIREFOX,headless:!FIREFOX_HEADED}) : openChrome();
}

export async function withBrowser(check, args=process.argv.slice(2)) {
  const browser = await openBrowser();
  try { await check(browser,args); }
  finally { await browser.close(); }
}
