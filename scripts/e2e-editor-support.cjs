'use strict';

// Checks the window around the text of a prompt, with the prompt open and saved. The text is
// put back at the end; the page keeps a window of 1440 by 1000.

const assert = require('node:assert/strict');
const path = require('node:path');

const LONG = 'word '.repeat(120).trim();
const TEXT = ['# Budget', '', LONG, '\ttab  and  spaces   ', 'x'.repeat(400), '- last', ''].join(
  '\n',
);

const measure = (field) => {
  const frame = field.closest('.editor');
  const lines = frame.querySelector('.editor-lines');
  const box = frame.getBoundingClientRect();
  const parent = frame.parentElement.getBoundingClientRect();
  return {
    page: document.documentElement.scrollWidth - innerWidth,
    body: document.body.scrollWidth - innerWidth,
    inside: box.left >= parent.left - 1 && box.right <= parent.right + 1,
    sideways: field.scrollWidth - field.clientWidth,
    numbers: getComputedStyle(lines).display !== 'none',
    field: [field.scrollHeight, field.scrollTop],
    lines: [lines.scrollHeight, lines.scrollTop],
  };
};

async function checkEditorFrame(page, field) {
  const before = await field.inputValue();
  const name = page.locator('.editor-name');
  const unsaved = name.getByRole('img', {name: 'Unsaved changes'});
  assert.equal(await unsaved.count(), 0, 'a saved prompt has a dot');
  for (const [width, text] of [1414, 390].flatMap((w) =>
    [TEXT, TEXT.repeat(12)].map((t) => [w, t]),
  )) {
    await page.setViewportSize({width, height: 1000});
    await field.fill(text);
    await unsaved.waitFor();
    // fill leaves the cursor after the text, on its last line.
    await page.getByText(`Ln ${text.split('\n').length}, Col 1`, {exact: true}).waitFor();
    await field.evaluate(async (element) => {
      element.scrollTop = element.scrollHeight;
      await new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done)));
    });
    const size = await field.evaluate(measure);
    const where = `the editor at ${width} px: ${JSON.stringify(size)}`;
    assert.ok(size.page <= 0 && size.body <= 0 && size.sideways <= 0, `scrolls sideways, ${where}`);
    assert.ok(size.inside, `leaves its container, ${where}`);
    assert.equal(size.numbers, width === 1414, `line numbers, ${where}`);
    // The unseen lines wrap and scroll as the text does, or a number stands beside a wrong line.
    if (size.numbers)
      assert.deepEqual(size.lines, size.field, `line numbers out of step, ${where}`);
  }
  // The text is still long. A window that changes its width while the text is scrolled wraps it anew.
  await page.setViewportSize({width: 1414, height: 1000});
  await field.evaluate((element) => {
    element.scrollTop = element.scrollHeight / 2;
  });
  for (const width of [900, 1414]) {
    await page.setViewportSize({width, height: 1000});
    await field.evaluate(
      () => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))),
    );
    const size = await field.evaluate(measure);
    assert.ok(size.field[1] > 0, 'the text is not scrolled');
    assert.deepEqual(size.lines, size.field, `line numbers out of step after a resize to ${width}`);
  }
  await field.fill(before);
  await unsaved.waitFor({state: 'detached'});
  // Pictures of the editor, only for who asks for them: they are not part of the guides.
  const pictures = process.env.NIGHTAGENT_SCREENSHOTS;
  for (const width of pictures ? [1414, 390] : []) {
    await page.setViewportSize({width, height: 1000});
    await page.locator('.editor').evaluate((editor) => {
      document.activeElement.blur();
      editor.scrollIntoView({block: 'center'});
    });
    await page.screenshot({
      path: path.join(pictures, `prompt-editor-${width}.png`),
      animations: 'disabled',
    });
  }
  await page.setViewportSize({width: 1440, height: 1000});
}

module.exports = {checkEditorFrame};
