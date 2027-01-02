'use strict';

const assert = require('node:assert/strict');
const {atRest} = require('./e2e-locator.cjs');
const {modelList, openModelSettings} = require('./e2e-models-support.cjs');

async function drag(page, from, to) {
  const [start, end] = await atRest('the two model connection handles', () =>
    Promise.all([from.boundingBox(), to.boundingBox()]),
  );
  await page.mouse.move(start.x + start.width / 2, start.y + start.height / 2);
  await page.mouse.down();
  await page.mouse.move(end.x + end.width / 2, end.y + end.height / 2, {steps: 8});
  await page.mouse.up();
}

async function arrow(page, use, model) {
  const edge = page.getByRole('group', {name: `${use} from ${model}`, exact: true});
  await edge.waitFor({state: 'attached'});
  return edge;
}

async function assertArrowEnds(edge, from, to) {
  const [start, end, points] = await atRest('the arrow and its two handles', () =>
    Promise.all([
      from.boundingBox(),
      to.boundingBox(),
      edge.locator('.svelte-flow__edge-path').evaluate((path) => {
        const matrix = path.getScreenCTM();
        const screenPoint = (point) => {
          const {x, y} = new DOMPoint(point.x, point.y).matrixTransform(matrix);
          return {x, y};
        };
        return [
          screenPoint(path.getPointAtLength(0)),
          screenPoint(path.getPointAtLength(path.getTotalLength())),
        ];
      }),
    ]),
  );
  const centre = (box) => ({x: box.x + box.width / 2, y: box.y + box.height / 2});
  const distance = (a, b) => Math.hypot(a.x - b.x, a.y - b.y);
  assert.ok(distance(points[0], centre(start)) <= 9, 'the arrow does not start on its model');
  assert.ok(distance(points[1], centre(end)) <= 9, 'the arrow does not end on its use');
}

async function clickArrow(page, edge) {
  const point = await edge.locator('.svelte-flow__edge-path').evaluate((path) => {
    const middle = path.getPointAtLength(path.getTotalLength() / 2);
    return new DOMPoint(middle.x, middle.y).matrixTransform(path.getScreenCTM());
  });
  await page.mouse.click(point.x, point.y);
}

module.exports = {
  async run(t) {
    const page = await t.page({width: 1440});
    await openModelSettings(t, page);
    await page.getByRole('link', {name: 'Show as a canvas', exact: true}).click();
    await page.waitForFunction(() => location.hash === '#settings/models/canvas');
    await page.getByLabel('LLM models canvas', {exact: true}).waitFor();

    await page.getByRole('button', {name: 'Add model', exact: true}).click();
    const sheet = page.getByRole('dialog', {name: 'Add model', exact: true});
    await sheet.getByRole('textbox', {name: 'Name', exact: true}).fill('Local model');
    await sheet
      .getByRole('textbox', {name: 'URL', exact: true})
      .fill(`http://localhost:${t.modelPort}`);
    await sheet.getByRole('textbox', {name: 'Model ID', exact: true}).fill('local-model');
    await sheet.getByRole('button', {name: 'Test connection', exact: true}).click();
    await sheet.getByRole('status').getByText('It works', {exact: true}).waitFor();
    await sheet.getByRole('button', {name: 'Add model', exact: true}).click();

    const local = page.getByRole('button', {name: 'Connect Local model', exact: true});
    const logs = page.getByRole('button', {name: 'Connect Activity inquiry', exact: true});
    const report = page.getByRole('button', {name: 'Connect Report generation', exact: true});
    await local.waitFor();
    await drag(page, local, logs);
    const logsEdge = await arrow(page, 'Activity inquiry', 'Local model');
    await assertArrowEnds(logsEdge, local, logs);
    await page
      .getByRole('status')
      .filter({
        hasText:
          'Activity inquiry now goes to Local model. Moved Activity inquiry from Default model.',
      })
      .waitFor();
    let saved = await modelList(t);
    assert.deepEqual(saved.items.find((model) => model.id === 'local-model').uses, ['logs']);
    await t.sideways(page);
    await t.shot(page, 'models-canvas-desktop');
    await page.setViewportSize({width: 390, height: 844});
    await t.sideways(page);
    await t.shot(page, 'models-canvas-phone');
    // The canvas was fitted anew for the phone: its sizes are read once they rest.
    const phoneFont = await atRest('the size of model text on the phone', () =>
      page
        .locator('.model-canvas-node')
        .first()
        .evaluate(
          (node) =>
            parseFloat(getComputedStyle(node).fontSize) *
            (node.getBoundingClientRect().width / node.offsetWidth),
        ),
    );
    assert.ok(phoneFont >= 11, `model text is only ${phoneFont}px on the phone`);
    const hit = await page
      .locator('.model-handle')
      .first()
      .evaluate((handle) => {
        const box = handle.getBoundingClientRect();
        const target = getComputedStyle(handle, '::before');
        return {
          width: box.width - parseFloat(target.left) - parseFloat(target.right),
          height: box.height - parseFloat(target.top) - parseFloat(target.bottom),
        };
      });
    assert.ok(hit.width >= 32 && hit.height >= 32, 'a connection target is smaller than 32px');
    await page.setViewportSize({width: 1440, height: 1000});
    // The canvas is built again for the new size, and its handles with it.
    await page.locator('[data-model-canvas].wide-canvas').waitFor();

    await drag(page, local, report);
    const reportEdge = await arrow(page, 'Report generation', 'Local model');
    await assertArrowEnds(reportEdge, local, report);
    await page
      .getByRole('status')
      .filter({
        hasText:
          'Report generation now goes to Local model. Moved Report generation from Default model.',
      })
      .waitFor();
    saved = await modelList(t);
    assert.deepEqual(saved.items.find((model) => model.id === 'local-model').uses, [
      'logs',
      'report',
    ]);

    const logsArrow = await arrow(page, 'Activity inquiry', 'Local model');
    await clickArrow(page, logsArrow);
    await page
      .getByRole('button', {name: 'Remove Activity inquiry from Local model', exact: true})
      .click();
    await page
      .getByRole('status')
      .filter({hasText: 'No model is used for Activity inquiry. Ask is off.'})
      .waitFor();
    saved = await modelList(t);
    assert.deepEqual(saved.items.find((model) => model.id === 'local-model').uses, ['report']);

    await page.reload();
    await page.waitForFunction(() => location.hash === '#settings/models/canvas');
    await arrow(page, 'Report generation', 'Local model');
    await page.getByText('Ask is off.', {exact: true}).waitFor();
    await t.sideways(page);
    await page.setViewportSize({width: 390, height: 844});
    await t.sideways(page);
    await page.close();
  },
};
