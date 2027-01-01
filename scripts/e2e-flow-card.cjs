'use strict';

// The step card of the Flow view fits its node: no line of it is cut, its links stand on one line and none of
// them breaks. Used by e2e-app-runs.cjs.

const assert = require('node:assert/strict');

// The class of the attempt text in the Flow node (StepCard.svelte), for the attempt this script writes itself.
const ATTEMPT_CLASS = '[[data-dense]_&]:truncate';

// Each card is measured as it is, and a second time with a duration over a minute and a second attempt written
// into it: the steps of a test run take seconds and mostly succeed at once.
async function flowCardsFit(page, where) {
  await page.locator('.svelte-flow__node [data-step-card]').first().waitFor();
  const cards = await page.evaluate((attemptClass) => {
    const measure = (card, stressed) => {
      const row = card.querySelector('[data-step-links]');
      const inside = card.getBoundingClientRect();
      const node = card.closest('article').getBoundingClientRect();
      const links = [...row.querySelectorAll('a')];
      return {
        step: card.querySelector('a').textContent.trim(),
        stressed,
        row: row.textContent.trim(),
        node: Math.round(node.width) + ' x ' + Math.round(node.height),
        cardHeight: card.clientHeight,
        cardNeeds: card.scrollHeight,
        rowHeight: Math.round(row.getBoundingClientRect().height),
        // A line that is cut at its foot, and a part of the link row that leaves the card at a side.
        cut: [...card.children].filter((line) => line.scrollHeight > line.clientHeight + 1).length,
        outside: [...row.querySelectorAll('a, span:not(.sr-only)')].filter((part) => {
          const box = part.getBoundingClientRect();
          return box.width > 0 && (box.left < inside.left - 1 || box.right > inside.right + 1);
        }).length,
        linkLines: new Set(links.map((link) => Math.round(link.getBoundingClientRect().top))).size,
        wrapped: links
          .filter(
            (link) => link.getClientRects().length > 1 || link.getBoundingClientRect().height > 24,
          )
          .map((link) => link.textContent.trim()),
      };
    };
    const all = [];
    for (const card of document.querySelectorAll('.svelte-flow__node [data-step-card]')) {
      all.push(measure(card, false));
      const row = card.querySelector('[data-step-links]');
      const duration = row.lastElementChild.querySelector(
        'span.text-right > span.whitespace-nowrap',
      );
      const before = duration.textContent;
      duration.textContent = '6 m 48 s';
      const attempt = row.firstElementChild.querySelector('span')
        ? null
        : document.createElement('span');
      if (attempt) {
        attempt.className = attemptClass;
        attempt.textContent = 'Attempt 2 (max 3)';
        row.firstElementChild.prepend(attempt);
      }
      all.push(measure(card, true));
      duration.textContent = before;
      if (attempt) attempt.remove();
    }
    return all;
  }, ATTEMPT_CLASS);
  console.log('flow cards of ' + where + ': ' + JSON.stringify(cards));
  assert.ok(cards.length > 0, 'the Flow view of ' + where + ' has no step card');
  for (const card of cards) {
    const name = `${card.step} of ${where}${card.stressed ? ' with a long link row' : ''}: ${JSON.stringify(card)}`;
    assert.ok(
      card.cardNeeds <= card.cardHeight && card.cut === 0,
      'the step card is higher than its Flow node, ' + name,
    );
    assert.ok(
      card.rowHeight <= 44,
      'the link row of the step card takes more than two lines, ' + name,
    );
    assert.equal(card.outside, 0, 'the link row leaves the step card, ' + name);
    assert.ok(card.linkLines <= 1, 'the links of the step card stand on two lines, ' + name);
    assert.deepEqual(card.wrapped, [], 'a link of the step card breaks into two lines, ' + name);
  }
}

module.exports = {flowCardsFit};
