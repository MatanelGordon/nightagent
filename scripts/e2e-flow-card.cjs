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

// The step cards of a list at 390 px: the foot of a card with a usage-limit wait has its times whole, inside the
// card, and the name of each step and each link of the foot is a target of 44 px. So is the name of each step
// in the cards of the Steps tab under them.
async function phoneCardsFit(page) {
  await page.locator('[data-step-card]:visible').first().waitFor();
  const cards = await page.locator('[data-step-card]:visible').evaluateAll((all) =>
    all.map((card) => {
      const edge = card.getBoundingClientRect().right;
      const height = (element) => Math.round(element.getBoundingClientRect().height);
      return {
        step: card.querySelector('a').textContent,
        name: height(card.querySelector('a')),
        links: [...card.querySelectorAll('[data-step-links] a')].map(height),
        inside: [...card.querySelectorAll('[data-step-links] *')].every(
          (part) => part.getBoundingClientRect().right <= edge + 0.5,
        ),
        times: card.querySelector('[data-step-times]').textContent,
      };
    }),
  );
  console.log('step cards at 390 px: ' + JSON.stringify(cards));
  assert.ok(
    cards.some((card) => /usage-limit wait/.test(card.times)),
    'no card with a usage-limit wait at 390 px',
  );
  for (const card of cards) {
    assert.ok(card.name >= 44, card.step + ': the name is ' + card.name + ' px high');
    // A step without an attempt, such as a queued one, has no link in its foot.
    for (const link of card.links)
      assert.ok(link >= 44, card.step + ': a link of the foot is ' + link + ' px high');
    assert.ok(card.inside, card.step + ': the foot runs past the card at 390 px');
  }
  const names = await page.locator('ul[aria-label="Steps"] li a:first-of-type').evaluateAll((all) =>
    all.map((link) => ({
      step: link.textContent,
      height: Math.round(link.getBoundingClientRect().height),
    })),
  );
  console.log('step names of the Steps tab at 390 px: ' + JSON.stringify(names));
  assert.ok(names.length > 0, 'no step in the Steps tab at 390 px');
  for (const name of names)
    assert.ok(
      name.height >= 44,
      name.step + ': the name in the Steps tab is ' + name.height + ' px high',
    );
}

module.exports = {flowCardsFit, phoneCardsFit};
