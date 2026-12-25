'use strict';

const assert = require('node:assert/strict');
const {mkdir} = require('node:fs/promises');
const {homedir} = require('node:os');
const path = require('node:path');

const DOCUMENTATION_SCREENSHOT_STYLE =
  'aside[aria-label="Main"] { position: static !important; height: auto !important; align-self: stretch !important; }';

async function capture(page, name) {
  const directory = process.env.NIGHTAGENT_SCREENSHOTS;
  if (!directory) return;
  await mkdir(directory, {recursive: true});
  const fullPage = !(await page.locator('[aria-modal=true]').isVisible());
  const text = await page.evaluate(async (full) => {
    await document.fonts.ready;
    if (full) window.scrollTo(0, 0);
    return [
      document.body.innerText,
      ...Array.from(document.querySelectorAll('input,textarea'))
        .filter((field) => field.offsetHeight)
        .map((field) => field.value),
    ].join('\n');
  }, fullPage);
  assert.ok(!text.includes(homedir()), name + ' shows the home folder');
  await page.screenshot({
    path: path.join(directory, name + '.png'),
    fullPage,
    animations: 'disabled',
    style: DOCUMENTATION_SCREENSHOT_STYLE,
  });
}

async function checkCanvas(page, canvas, name) {
  const size = page.viewportSize();
  await page.setViewportSize({width: 1280, height: 900});
  await canvas.waitFor();
  const widths = await canvas.evaluate(async (element) => {
    await document.fonts.ready;
    return [element, element.parentElement].map((item) => item.getBoundingClientRect().width);
  });
  assert.ok(Math.abs(widths[0] - widths[1]) <= 1, name + ' canvas and parent widths: ' + widths);
  await capture(page, name);
  await page.setViewportSize(size);
}

module.exports = {DOCUMENTATION_SCREENSHOT_STYLE, capture, checkCanvas};
