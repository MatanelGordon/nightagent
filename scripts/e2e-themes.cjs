'use strict';

// The themes. The built-in look and every theme of the release are put on with the setting ui.theme and seen
// on Prompts, a run, Logs and Settings at 1440 px and on Prompts at 390 px, with a picture of each. After a reload
// the page paints nothing before it has the sheet of the theme, so the built-in colours never flash; nothing
// scrolls sideways and no page says an error. In Settings › Appearance a click puts a theme on the whole page
// at once, and Discard takes it off again.

const assert = require('node:assert/strict');
const {cp, readFile, readdir} = require('node:fs/promises');
const path = require('node:path');
const {launch} = require('./e2e-browser.cjs');
const {
  button,
  desktop,
  helpers,
  hours,
  phone,
  role,
  settled,
  watch,
} = require('./e2e-chain-support.cjs');
const {until} = require('./e2e-locator.cjs');
const {printPageState} = require('./e2e-page-diagnostics.cjs');
const {dailySchedule, withService} = require('./e2e-schedule-support.cjs');
const {capture} = require('./e2e-screenshot-support.cjs');

const root = path.resolve(__dirname, '..');
const port = Number(process.env.NIGHTAGENT_E2E_THEMES_PORT || 18432);
// How long the browser test holds theme.css back, so that a page that paints without it is caught.
const SHEET_DELAY_MS = 300;

// The ground that a style sheet gives the page, as a browser says a colour: "rgb(4, 7, 4)".
async function groundOf(file) {
  const [, hex] = /--color-ink-900:\s*#([0-9a-f]{6})\b/i.exec(await readFile(file, 'utf8')) || [];
  assert.ok(hex, file + ' does not say --color-ink-900 as #rrggbb');
  const parts = [0, 2, 4].map((at) => parseInt(hex.slice(at, at + 2), 16));
  return `rgb(${parts.join(', ')})`;
}

// The built-in look first, then the themes of the release with the title that Settings shows.
async function looks() {
  const files = (await readdir(path.join(root, 'themes'))).filter((file) => file.endsWith('.css'));
  const themes = await Promise.all(
    files.sort().map(async (file) => {
      const location = path.join(root, 'themes', file);
      const [, title] = /^\/\* (.+) \*\//.exec(await readFile(location, 'utf8')) || [];
      assert.ok(title, file + ' does not begin with its title');
      return {name: file.slice(0, -'.css'.length), title, ground: await groundOf(location)};
    }),
  );
  assert.ok(themes.length >= 4, 'the release has only ' + themes.length + ' themes');
  const builtIn = await groundOf(path.join(root, 'web', 'src', 'tokens.css'));
  return [{name: '', title: 'NightAgent', ground: builtIn}, ...themes];
}

const ground = (page) => page.evaluate(() => getComputedStyle(document.body).backgroundColor);
const wears = (page, look) =>
  until(
    `the page to have the ground of ${look.title}`,
    async () => (await ground(page)) === look.ground,
  );

// shot takes the picture of a page that stands still in the theme, and checks that it does not scroll sideways.
async function shot(page, look, name) {
  await settled(page);
  assert.equal(
    await ground(page),
    look.ground,
    `${name} does not have the ground of ${look.title}`,
  );
  assert.ok(
    await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
    `${name} scrolls sideways in ${look.title}`,
  );
  await capture(page, `themes-${look.name || 'nightagent'}-${name}`);
}

async function appearance(page, goto) {
  await goto('settings');
  await role(page, 'tab', 'Appearance').click();
  await role(page, 'radiogroup', 'Theme').waitFor();
  await page.getByText('Each theme is a CSS file in').waitFor();
}

// see puts the look on as the saved theme and goes through the pages.
async function see(service, page, look, run) {
  const {goto, request} = helpers(service, page);
  await request('/settings', 'PUT', {ui: {theme: look.name}});
  await goto('prompts');
  await page.reload();
  await hours(page).waitFor();
  // The sheet of the theme is held back for a moment, and the page still paints nothing before it has it.
  const {painted, sheet} = await until('the first paint of the reload', () =>
    page.evaluate(() => {
      const [paint] = performance.getEntriesByType('paint');
      const [theme] = performance
        .getEntriesByType('resource')
        .filter((entry) => entry.name.endsWith('/theme.css'));
      return paint && theme && {painted: paint.startTime, sheet: theme.responseEnd};
    }),
  );
  assert.ok(
    sheet >= SHEET_DELAY_MS,
    `theme.css arrived after ${sheet} ms, so it was not held back`,
  );
  assert.ok(
    painted >= sheet,
    `a reload in ${look.title} painted at ${painted} ms, before its theme at ${sheet} ms`,
  );
  await shot(page, look, 'prompts');
  await page.setViewportSize(phone);
  await hours(page).waitFor();
  await shot(page, look, 'prompts-phone');
  await page.setViewportSize(desktop);

  await goto('run/' + run);
  await page.locator('.svelte-flow__node').first().waitFor();
  await shot(page, look, 'run');
  await goto('logs');
  await page.locator('[role=row][data-id]').first().waitFor();
  await shot(page, look, 'logs');
  await appearance(page, goto);
  const chosen = role(role(page, 'radiogroup', 'Theme'), 'radio', look.title);
  assert.ok(await chosen.isChecked(), `Settings does not show ${look.title} as the chosen theme`);
  await shot(page, look, 'settings');
}

async function exercise(service) {
  const page = await service.context.newPage();
  await page.route('**/theme.css', async (route) => {
    await new Promise((resolve) => setTimeout(resolve, SHEET_DELAY_MS));
    await route.continue();
  });
  const {goto, request, finished} = helpers(service, page);
  try {
    await cp(path.join(root, 'themes'), path.join(service.state, 'themes'), {recursive: true});
    await request('/queue', 'POST', {name: 'first.md', content: '# First', new_chain: true});
    await request('/queue', 'POST', {name: 'second.md', content: '# Second', new_chain: true});
    const run = await request('/runs', 'POST', {});
    await goto('prompts'); // finished asks from the page
    await finished(run.id);
    await request('/queue', 'POST', {name: 'waits.md', content: '# Waits', new_chain: true});

    const all = await looks();
    for (const look of all) await see(service, page, look, run.id);

    // A click in Settings puts a theme on at once, on the page that is open, and Discard takes it off again.
    const [builtIn, saved] = [all[0], all.at(-1)];
    await appearance(page, goto);
    await role(role(page, 'radiogroup', 'Theme'), 'radio', builtIn.title).check({force: true});
    await wears(page, builtIn);
    assert.equal(
      (await request('/settings')).values.ui.theme,
      saved.name,
      'a click saved the theme',
    );
    await button(role(page, 'region', 'Unsaved changes'), 'Discard').click();
    await wears(page, saved);
    await page.close();
  } catch (error) {
    await printPageState(page);
    throw error;
  }
}

async function main() {
  const browser = await launch();
  try {
    const options = {basePath: '/night', port, schedule: dailySchedule(), viewport: desktop};
    await withService(browser, options, async (service) => {
      const verify = watch(service.context, service.host);
      await exercise(service);
      verify();
    });
    console.log(
      'The built-in look and every theme were seen on Prompts, a run, Logs and Settings, without a flash on reload.',
    );
  } finally {
    await browser.close();
  }
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
