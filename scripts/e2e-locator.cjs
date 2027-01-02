'use strict';

const assert = require('node:assert/strict');
const {DEFAULT_TIMEOUT_MS, timeoutMessage} = require('./e2e-shell-support.cjs');

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

async function expectCount(locator, expected) {
  const name = locator.toString();
  try {
    if (expected === 0) await locator.first().waitFor({state: 'detached'});
    else await locator.nth(expected - 1).waitFor();
  } catch (error) {
    const detail = error instanceof Error ? error.message : String(error);
    assert.fail(
      `${name}: expected exactly ${expected} elements, but the last one did not appear. Check that the page finished loading. ${detail}`,
    );
  }
  const actual = await locator.count();
  assert.equal(
    actual,
    expected,
    `${name}: expected exactly ${expected} elements; found ${actual}. Check the page state.`,
  );
}

// until asks again and again until the answer is true, and returns that answer. Use it for an answer
// that takes time, such as a request: page.waitForFunction takes a promise itself for a true answer and
// does not wait. label says what is waited for; ask may be async, for example () => page.evaluate(…).
async function until(label, ask, timeoutMs = DEFAULT_TIMEOUT_MS) {
  const deadline = Date.now() + timeoutMs;
  for (;;) {
    const answer = await ask();
    if (answer) return answer;
    if (Date.now() >= deadline)
      assert.fail(timeoutMessage(label, timeoutMs, 'The last answer: ' + JSON.stringify(answer)));
    await sleep(100);
  }
}

// atRest looks again and again and answers what look() gave once two looks in a row agree and nothing is
// missing from it (a null box in a list is a control that is not shown yet). Use it before a place on the
// page is used: a flow canvas is built and fitted anew a moment after its window, view or list changes.
async function atRest(label, look, timeoutMs) {
  let last;
  return until(
    label + ' to be there and stand still',
    async () => {
      const now = await look();
      const text = JSON.stringify(now);
      const rests =
        Boolean(now) && !(Array.isArray(now) && now.some((item) => !item)) && text === last;
      last = text;
      return rests && now;
    },
    timeoutMs,
  );
}

// Opens Level and Filters of Activity when they are closed, to click what stands under them.
const openLogControls = (page) =>
  page.evaluate(() => {
    const closed = ':is([data-log=level], [data-log=more])[aria-expanded=false]';
    for (const button of document.querySelectorAll(closed)) button.click();
  });

module.exports = {expectCount, until, atRest, openLogControls};
