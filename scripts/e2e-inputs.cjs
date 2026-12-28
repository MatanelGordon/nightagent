'use strict';

// Form controls: every select has the app's chevron, the filters of Schedules stay in place, a field
// is finger-high on a phone, and a box stands on the first line of its text.

const assert = require('node:assert/strict');
const {atRest} = require('./e2e-locator.cjs');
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
          picture: (style.backgroundImage.match(/linear-gradient/g) || []).length === 2,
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
    const state = filters.getByRole('group', {name: 'State', exact: true});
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
    // The chips of State: where the row stands, and how high each chip is.
    const chips = () =>
      state.evaluate((row) => {
        const box = row.getBoundingClientRect();
        return {
          row: [box.left, box.top, box.width, box.height].map(Math.round),
          heights: [...row.querySelectorAll('.chip')].map((chip) =>
            Math.round(chip.getBoundingClientRect().height),
          ),
        };
      });
    const before = await boxes();
    const chipsBefore = await chips();
    assert.ok(chipsBefore.heights.length > 0, name + ' State shows no chip');
    if (width === 390)
      assert.deepEqual(
        chipsBefore.heights.filter((height) => height < 44),
        [],
        name + ' State has chips under 44 px',
      );
    const heights = before.map((box) => box[2]);
    assert.equal(new Set(heights).size, 1, name + ' filters differ in height: ' + heights);
    if (width === 390) assert.ok(heights[0] >= 44, name + ' filters are under 44 px: ' + heights);
    else
      assert.ok(
        [28, 36].includes(heights[0]),
        name + ' filters are off the control scale: ' + heights,
      );
    // Another option, and the list it loads, moves and resizes nothing.
    await state.getByRole('button', {name: 'Disabled', exact: true}).click();
    await type.selectOption('weekly');
    await page
      .getByRole('link', {name: /Release watch/})
      .first()
      .waitFor({state: 'detached'});
    assert.deepEqual(await boxes(), before, name + ' filters moved when an option was chosen');
    assert.deepEqual(
      await chips(),
      chipsBefore,
      name + ' State chips moved when an option was chosen',
    );
    await fitsWidth(page, name);
    await capture(page, name);
    await state.getByRole('button', {name: 'All', exact: true}).click();
    await type.selectOption('');
  }
}

// What the fields and choices that are shown measure, once the page stands still at this width.
const measured = (page, name) =>
  atRest(name + ' fields', () =>
    page.evaluate(() => {
      const shown = (selector) =>
        [...document.querySelectorAll(selector)].filter((element) => element.offsetHeight);
      const middle = (box) => box.top + box.height / 2;
      return {
        heights: shown('input.input, select.input').map((field) => [
          field.id || field.getAttribute('aria-label') || field.type,
          field.offsetHeight,
        ]),
        choices: shown('.choice').map((choice) => {
          const texts = document.createTreeWalker(choice, NodeFilter.SHOW_TEXT);
          let text = texts.nextNode();
          while (text && !text.data.trim()) text = texts.nextNode();
          const line = document.createRange();
          line.selectNodeContents(text);
          const mark = choice.querySelector('input').getBoundingClientRect();
          return [text.data.trim(), middle(mark) - middle(line.getClientRects()[0])];
        }),
      };
    }),
  );

async function checkFields(page, name, width) {
  const {heights, choices} = await measured(page, name);
  assert.ok(heights.length > 0, name + ' shows no field');
  if (width === 390)
    assert.deepEqual(
      heights.filter(([, height]) => height < 44),
      [],
      name + ' has fields under 44 px',
    );
  if (width !== 390)
    assert.deepEqual(
      heights.filter(([, height]) => ![28, 36].includes(height)),
      [],
      name + ' has fields off the control scale',
    );
  assert.deepEqual(
    choices.filter(([, offset]) => Math.abs(offset) > 1),
    [],
    name + ' has a box or radio off the middle of its first line',
  );
  return choices;
}

async function inputsEditor({page, goto}) {
  for (const width of WIDTHS) {
    const name = 'inputs-editor-' + width;
    await page.setViewportSize({width, height: width === 390 ? 844 : 1000});
    await goto('schedules/monday-review/edit');
    const zone = page.locator('summary[aria-label="Time zone"]');
    await zone.waitFor();
    await checkFields(page, name, width);
    const at = await atRest(name + ' At', () =>
      zone.evaluate((summary) => {
        const row = summary.closest('[data-tz]').parentElement;
        const sides = (element) => {
          const box = element.getBoundingClientRect();
          return {left: box.left, right: box.right, height: box.height};
        };
        return {
          icons: [...row.querySelectorAll('use')].map((use) => use.getAttribute('href')),
          zone: summary.innerText.trim(),
          row: sides(row),
          time: sides(row.querySelector('input')),
          control: sides(summary),
        };
      }),
    );
    // The time field ends in the clock of the browser: the control beside it is no second clock.
    assert.deepEqual(at.icons, ['#i-globe'], name + ' At shows these icons');
    assert.match(at.zone, /\w/, name + ' does not name the time zone');
    assert.ok(
      at.control.left >= at.time.right && at.control.right <= at.row.right + 1,
      name + ' time zone leaves its row: ' + JSON.stringify(at),
    );
    assert.equal(
      at.control.height,
      at.time.height,
      name + ' At and its time zone differ in height',
    );
    await fitsWidth(page, name);
    await zone.scrollIntoViewIfNeeded();
    await capture(page, name);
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
    const choices = await checkFields(page, name, width);
    assert.ok(choices.length > 0, name + ' shows no box under Used for');
    await fitsWidth(page, name);
    await capture(page, name);
    await sheet.getByRole('heading', {name: 'Used for', exact: true}).scrollIntoViewIfNeeded();
    await capture(page, 'inputs-used-for-' + width);
  }
}

module.exports = {inputsSchedules, inputsEditor, inputsSettings};
