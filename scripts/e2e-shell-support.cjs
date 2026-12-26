'use strict';

const assert = require('node:assert/strict');
const {limit} = require('./e2e-time.cjs');

const DEFAULT_TIMEOUT_MS = limit(30000);

function timeoutFrom(value) {
  if (value === undefined || value === '') return DEFAULT_TIMEOUT_MS;
  const parsed = Number(value);
  if (!Number.isFinite(parsed) || parsed <= 0) {
    throw new Error('NIGHTAGENT_E2E_TIMEOUT_MS must be a positive number of milliseconds.');
  }
  return parsed;
}

function timeoutMessage(label, timeoutMs, details = '') {
  return `Timed out after ${timeoutMs} ms waiting for ${label}.${details ? `\n${details}` : ''}`;
}

async function checkWidth(page, label) {
  const size = await page.evaluate(async () => {
    await document.fonts.ready;
    const {clientWidth, scrollWidth} = document.documentElement;
    function clipped(element) {
      for (
        let parent = element.parentElement;
        parent && parent !== document.body;
        parent = parent.parentElement
      ) {
        if (parent.matches('[data-route], main')) continue;
        if (['auto', 'scroll', 'hidden', 'clip'].includes(getComputedStyle(parent).overflowX)) {
          const box = parent.getBoundingClientRect();
          if (box.left >= -1 && box.right <= clientWidth + 1) return true;
        }
      }
      return false;
    }
    const outside = [...document.querySelectorAll('body *')]
      .filter((element) => {
        const box = element.getBoundingClientRect();
        return (
          box.width > 0 &&
          box.height > 0 &&
          (box.right > clientWidth + 1 || box.left < -1) &&
          !clipped(element)
        );
      })
      .map((element) => `${element.tagName}.${element.getAttribute('class') || ''}`);
    return {clientWidth, scrollWidth, outside};
  });
  assert.equal(size.scrollWidth, size.clientWidth, `${label} overflows: ${JSON.stringify(size)}`);
  assert.deepEqual(size.outside, [], `${label} has elements outside the page`);
}

module.exports = {DEFAULT_TIMEOUT_MS, checkWidth, timeoutFrom, timeoutMessage};
