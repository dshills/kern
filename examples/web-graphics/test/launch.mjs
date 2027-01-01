// The standalone commands and the matrix run identical checks. Reuse the
// browser process for the matrix, with a fresh browser context per page.
import {chromium, firefox, webkit} from 'playwright';

export function openChrome(executablePath=process.env.CHROME_BIN) {
  const binary = executablePath ? {executablePath} : {channel:process.env.CHROME_CHANNEL || 'chrome'};
  // On macOS, Chrome starts its updater about 20 seconds after launch. The
  // updater inherits Chrome's output pipes and can outlive it by minutes, and
  // browser.close() waits for every holder of those pipes.
  const args = process.platform === 'darwin' ? ['--disable-updater-scheduler'] : [];
  return chromium.launch({...binary,chromiumSandbox:true,args});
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
