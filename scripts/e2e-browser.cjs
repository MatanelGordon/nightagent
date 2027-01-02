'use strict';

// The one place that finds Playwright and starts Chromium for the browser tests.
// Playwright is pinned in tools/e2e, and `make chromium` installs it with its
// headless Chromium. Two variables choose others:
//   NIGHTAGENT_PLAYWRIGHT  the folder of a playwright-core
//   NIGHTAGENT_CHROMIUM    the program of a Chromium
// With NIGHTAGENT_E2E_FAILURES set to a folder, as scripts/e2e-run.cjs does, a page
// that is still open when its context closes leaves a picture and its text there. A
// flow that passes closes its page, so these are the pages of the flows that failed.
//   node scripts/e2e-browser.cjs   starts the browser once and says what is missing

const {mkdir, writeFile} = require('node:fs/promises');
const path = require('node:path');
const {limit} = require('./e2e-time.cjs');

const root = path.resolve(__dirname, '..');
const INSTALL =
  'Run make chromium, or set NIGHTAGENT_PLAYWRIGHT to the folder of a playwright-core.';

// Where Playwright is, whatever folder the test was started from.
function playwrightPath(env = process.env, base = root) {
  const chosen = env.NIGHTAGENT_PLAYWRIGHT;
  try {
    if (chosen) return require.resolve(path.resolve(chosen));
    return require.resolve('playwright-core', {
      paths: [path.join(base, 'tools', 'e2e'), path.resolve(base, '..', 'tools')],
    });
  } catch {
    const where = chosen ? `NIGHTAGENT_PLAYWRIGHT is ${chosen}, and it` : 'tools/e2e';
    throw new Error(`${where} has no playwright-core. ${INSTALL}`);
  }
}

let left = 0;

async function keepOpenPages(context, folder) {
  for (const page of context.pages()) {
    const name = path.join(folder, `page-${++left}`);
    try {
      await mkdir(folder, {recursive: true});
      await page.screenshot({path: name + '.png', animations: 'disabled', timeout: limit(5000)});
      const text = await page.locator('body').innerText({timeout: limit(5000)});
      await writeFile(name + '.txt', page.url() + '\n\n' + text + '\n');
    } catch (error) {
      // The page may be the thing that is broken; the test's own error says more.
      console.error(`No picture of ${page.url()}: ${error.message.split('\n')[0]}`);
    }
  }
}

// Makes the closing of a context, and of the browser, look for open pages first.
function keepFailures(browser, folder) {
  const newContext = browser.newContext.bind(browser);
  const closeBrowser = browser.close.bind(browser);
  browser.newContext = async (options) => {
    const context = await newContext(options);
    const close = context.close.bind(context);
    context.close = async (reason) => {
      await keepOpenPages(context, folder);
      await close(reason);
    };
    return context;
  };
  browser.close = async (reason) => {
    for (const context of browser.contexts()) await keepOpenPages(context, folder);
    await closeBrowser(reason);
  };
  return browser;
}

// options.webgl chooses the graphics of the browser for the tests of Moon mode:
//   'software'  WebGL 2 drawn by the CPU (SwiftShader), which the product counts as slow
//   'off'       no WebGL at all
//   undefined   what the browser does by itself
const GRAPHICS = {
  software: ['--use-angle=swiftshader', '--enable-unsafe-swiftshader'],
  off: ['--disable-webgl', '--disable-webgl2'],
};

async function launch(options = {}) {
  const {chromium} = require(playwrightPath());
  const program = process.env.NIGHTAGENT_CHROMIUM;
  const args = options.webgl ? GRAPHICS[options.webgl] : undefined;
  if (options.webgl && !args)
    throw new Error(`launch: webgl is ${options.webgl}, not software or off.`);
  const browser = await chromium.launch({
    timeout: limit(30000),
    ...(program ? {executablePath: program} : {}),
    ...(args ? {args} : {}),
  });
  const folder = process.env.NIGHTAGENT_E2E_FAILURES;
  return folder ? keepFailures(browser, folder) : browser;
}

async function main() {
  const browser = await launch();
  console.log(`Chromium ${browser.version()} starts, with Playwright from ${playwrightPath()}`);
  await browser.close();
}

if (require.main === module) {
  main().catch((error) => {
    console.error(error.message);
    process.exitCode = 1;
  });
}

module.exports = {launch, playwrightPath};
