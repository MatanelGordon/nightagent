'use strict';

const assert = require('node:assert/strict');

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

module.exports = {expectCount};
