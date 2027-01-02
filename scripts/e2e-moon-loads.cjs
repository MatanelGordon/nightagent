'use strict';

// What Moon mode may load, and what the classic interface must not: the classic interface requests no script or
// style of Moon mode or three.js (plan B4), and the textures are served as images that the browser keeps. Starts
// no browser; e2e-moon.cjs passes the context in.

const assert = require('node:assert/strict');
const {existsSync, readFileSync} = require('node:fs');
const path = require('node:path');
const {moon, pause, visit} = require('./e2e-moon-support.cjs');

const root = path.resolve(__dirname, '..');
const PAGES = ['#prompts', '#prompts/waiting', '#runs', '#schedules', '#activity', '#settings'];
// What only a module of src/moon/, src/sheep/ or three.js says in its text.
const MARKERS = [/moon-page-title/, /nightagent\.moon\b/, /data-moon-page/, /WebGLRenderer/];

// The files that build/ui-moon-load.txt names, when the build left it. Its lines may have a size in front.
function listed() {
  const file = path.join(root, 'build', 'ui-moon-load.txt');
  if (!existsSync(file)) return null;
  return readFileSync(file, 'utf8')
    .split('\n')
    .flatMap((line) => /(assets\/[^\s"']+\.(?:js|css))/.exec(line)?.[1] ?? []);
}

async function classicLoadsNothingOfMoon(service, context) {
  const page = await context.newPage();
  const asked = new Set();
  page.on('request', (request) => asked.add(request.url()));
  try {
    await page.goto('about:blank');
    for (const hash of PAGES) {
      await page.goto(service.app + '?ui=classic' + hash);
      await page.locator('nav').first().waitFor();
      await pause(1000); // the status is asked again and again, so the network is never quite idle
    }
  } finally {
    await page.close();
  }
  const files = [...asked].filter((url) => /\.(?:js|css|webp)(?:\?|$)/.test(url));
  assert.ok(files.length > 0, 'the classic pages loaded no file at all');
  const bad = [];
  for (const url of files) {
    if (/three|moon|sheep/i.test(path.basename(new URL(url).pathname)))
      bad.push(`${url}: its name`);
    if (/\.webp/.test(url)) bad.push(`${url}: a Moon texture`);
    if (/\.webp/.test(url)) continue;
    const text = await (await context.request.get(url)).text();
    for (const marker of MARKERS) if (marker.test(text)) bad.push(`${url}: says ${marker}`);
  }
  // The files of the Moon load are not all Moon's: Tabs, Dialog and the like are shared with the classic pages. So
  // the rule is the text of what was requested, and the list is only shown beside it.
  const moonFiles = listed();
  const shared = (moonFiles || []).filter((name) => files.some((url) => url.endsWith(name)));
  console.log(
    `        ${files.length} files requested by the classic pages; of the ${moonFiles ? moonFiles.length : 0} of the Moon load, ${shared.length} are shared (${shared.join(', ')})`,
  );
  assert.equal(bad.length, 0, bad.join('; '));
}

// The posters that the home draws answer 200 as image/webp and may be kept for good.
async function texturesAreImages(service, context) {
  const page = await context.newPage();
  const answers = [];
  page.on('response', (response) => {
    if (/\.webp(?:\?|$)/.test(response.url())) answers.push(response);
  });
  try {
    await visit(page, service.app);
    await moon(page, 'runs').waitFor();
    await pause(1000);
  } finally {
    await page.close();
  }
  assert.ok(answers.length > 0, 'the home asked for no .webp image');
  for (const answer of answers) {
    const name = new URL(answer.url()).pathname;
    assert.equal(answer.status(), 200, `${name} answered ${answer.status()}`);
    const headers = answer.headers();
    assert.equal(headers['content-type'], 'image/webp', `${name} is ${headers['content-type']}`);
    assert.match(headers['cache-control'] || '', /immutable/, `${name} is not kept for good`);
  }
}

module.exports = {classicLoadsNothingOfMoon, texturesAreImages};
