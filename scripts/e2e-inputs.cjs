'use strict';

// Form controls: every select has the app's chevron, and the filters of Schedules stay in place.

const assert = require('node:assert/strict');
const {capture} = require('./e2e-screenshot-support.cjs');

const WIDTHS = [1440, 390];
// 10 px from the edge, the 16 px chevron, and 6 px before the text.
const CHEVRON_ROOM = 32;

const shownSelects = (page) =>
  page.evaluate(() =>
    [...document.querySelectorAll('select.input')]
      .filter((select) => select.offsetHeight)
      .map((select) => {
        const style = getComputedStyle(select);
        return {
          name: select.id || select.getAttribute('aria-label') || select.options[0].text,
          appearance: style.appearance,
          room: parseFloat(style.paddingRight),
          picture: style.backgroundImage.startsWith('url("data:image/svg+xml'),
          cut: style.textOverflow,
        };
      }),
  );

async function checkSelects(page, name) {
  const selects = await shownSelects(page);
  assert.ok(selects.length > 0, name + ' shows no select');
  for (const select of selects) {
    const about = name + ' select ' + JSON.stringify(select);
    assert.equal(select.appearance, 'none', about + ' keeps the arrow of the browser');
    assert.ok(select.room >= CHEVRON_ROOM, about + ' leaves no room for the chevron');
    assert.ok(select.picture, about + ' has no chevron');
    assert.equal(select.cut, 'ellipsis', about + ' does not cut a long value with …');
  }
}

const fitsWidth = async (page, name) =>
  assert.ok(
    await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
    name + ' scrolls sideways',
  );

async function inputsSchedules({page, goto}) {
  for (const width of WIDTHS) {
    const name = 'inputs-schedules-' + width;
    await page.setViewportSize({width, height: width === 390 ? 844 : 1000});
    await goto('schedules');
    const filters = page.getByRole('search', {name: 'Filter schedules', exact: true});
    await filters.getByRole('searchbox', {name: 'Search by name or ID', exact: true}).waitFor();
    const state = filters.getByRole('combobox', {name: 'State', exact: true});
    const type = filters.getByRole('combobox', {name: 'Rule type', exact: true});
    await page
      .getByRole('link', {name: /Release watch/})
      .first()
      .waitFor();
    await checkSelects(page, name);
    const boxes = () =>
      filters.evaluate((row) =>
        [...row.querySelectorAll('input, select')].map((control) => {
          const box = control.getBoundingClientRect();
          return [box.left, box.width, box.height].map(Math.round);
        }),
      );
    const before = await boxes();
    const heights = before.map((box) => box[2]);
    assert.equal(new Set(heights).size, 1, name + ' filters differ in height: ' + heights);
    if (width === 390) assert.ok(heights[0] >= 44, name + ' filters are under 44 px: ' + heights);
    // Another option, and the list it loads, moves and resizes nothing.
    await state.selectOption('disabled');
    await type.selectOption('weekly');
    await page
      .getByRole('link', {name: /Release watch/})
      .first()
      .waitFor({state: 'detached'});
    assert.deepEqual(await boxes(), before, name + ' filters moved when an option was chosen');
    await fitsWidth(page, name);
    await capture(page, name);
    await state.selectOption('');
    await type.selectOption('');
  }
}

async function inputsSettings({page, goto}) {
  await goto('settings/models');
  await page.getByRole('button', {name: 'Add model', exact: true}).click();
  const sheet = page.getByRole('dialog', {name: 'Add model', exact: true});
  await sheet
    .locator('summary')
    .filter({hasText: /^Limits$/})
    .click();
  await sheet.getByRole('combobox', {name: 'Reasoning effort', exact: true}).waitFor();
  for (const width of WIDTHS) {
    const name = 'inputs-settings-' + width;
    await page.setViewportSize({width, height: width === 390 ? 844 : 1000});
    await checkSelects(page, name);
    await fitsWidth(page, name);
    await capture(page, name);
  }
}

module.exports = {inputsSchedules, inputsSettings};
