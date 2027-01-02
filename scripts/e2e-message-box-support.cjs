'use strict';

// The message box in a real browser: it moves to every corner, stays in the window whole, and the page
// under it measures the same as without it.

const assert = require('node:assert/strict');
const {atRest} = require('./e2e-locator.cjs');

const SIZES = [
  {width: 1414, height: 900},
  {width: 390, height: 844},
];
const EDGE = 8;

// look measures the box and the page, once with the box and once without it.
function look(box) {
  return box.evaluate((element) => {
    const rect = (node) => {
      const {left, top, right, bottom} = node.getBoundingClientRect();
      return {left, top, right, bottom};
    };
    const page = () => {
      const {scrollWidth, scrollHeight, clientWidth, clientHeight} = document.documentElement;
      const main = rect(document.getElementById('main'));
      return {scrollWidth, scrollHeight, clientWidth, clientHeight, main};
    };
    const ok = [...element.querySelectorAll('button')].find((item) => item.textContent === 'OK');
    const text = element.querySelector('.window-body');
    const place = rect(ok);
    const seen = {
      box: rect(element),
      parts: [rect(element.querySelector('.title-bar')), place],
      onTop: element.contains(
        document.elementFromPoint((place.left + place.right) / 2, (place.top + place.bottom) / 2),
      ),
      textScrolls: text.scrollHeight > text.clientHeight || text.scrollWidth > text.clientWidth,
      page: page(),
    };
    element.style.display = 'none';
    seen.without = page();
    element.style.display = '';
    return seen;
  });
}

const still = (box) => atRest('the message box', () => box.boundingBox());

async function dragTo(page, box, x, y) {
  const bar = await box.getByRole('group').boundingBox();
  await page.mouse.move(bar.x + 40, bar.y + bar.height / 2);
  await page.mouse.down();
  await page.mouse.move(x, y, {steps: 8});
  await page.mouse.up();
  await still(box);
}

function checkPlace(seen, where) {
  const {clientWidth, clientHeight} = seen.page;
  for (const part of [seen.box, ...seen.parts])
    assert.ok(
      part.left >= 0 && part.top >= 0 && part.right <= clientWidth && part.bottom <= clientHeight,
      `the message box is not whole in the window ${where}: ${JSON.stringify(seen)}`,
    );
  assert.ok(seen.onTop, `something lies on the message box ${where}`);
  assert.ok(!seen.textScrolls, `the text of the message box scrolls ${where}`);
  assert.ok(seen.page.scrollWidth <= clientWidth, `the page scrolls sideways ${where}`);
  assert.deepEqual(seen.page, seen.without, `the message box changes the page ${where}`);
}

async function movesToEveryCorner(page, box) {
  for (const size of SIZES) {
    await page.setViewportSize(size);
    await still(box);
    for (const right of [false, true])
      for (const low of [false, true]) {
        await dragTo(page, box, right ? size.width - 1 : 0, low ? size.height - 1 : 0);
        const where = `at the ${low ? 'lower' : 'upper'} ${right ? 'right' : 'left'} corner at ${size.width} px`;
        const seen = await look(box);
        checkPlace(seen, where);
        const {clientWidth, clientHeight} = seen.page;
        const gaps = [
          right ? clientWidth - seen.box.right : seen.box.left,
          low ? clientHeight - seen.box.bottom : seen.box.top,
        ];
        assert.ok(
          gaps.every((gap) => Math.abs(gap - EDGE) <= 1),
          `the message box did not reach its place ${where}: ${gaps}`,
        );
      }
  }
}

// A drawer that holds the focus lies under the box, and Escape in the box closes the box alone.
async function liesOverDrawer(page, box, drawer) {
  await drawer.waitFor();
  checkPlace(await look(box), 'over a drawer');
  await box.getByRole('group').focus();
  await page.keyboard.press('Escape');
  await box.waitFor({state: 'detached'});
  await drawer.waitFor();
  await page.keyboard.press('Escape');
  await drawer.waitFor({state: 'detached'});
}

module.exports = {dragTo, liesOverDrawer, movesToEveryCorner};
