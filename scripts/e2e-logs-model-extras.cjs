'use strict';

// Extra headers and extra body of a model, against the real service and this part's fake model:
// typed, tested, saved, read again, and seen in the calls that the fake model received.

const assert = require('node:assert/strict');
const {modelList, openModelSettings} = require('./e2e-models-support.cjs');

const HEADER = 'X-Gateway-Key';
const VALUE = 'gateway-value-one';
const BIG = '12345678901234567890';
const BODY = '{"top_k": 20, "big_number": ' + BIG + '}';
const MASK = '••••••••';

async function openAdvanced(sheet) {
  const summary = sheet.getByText(/^Advanced/);
  await summary.waitFor();
  if (!(await sheet.locator('details[data-advanced]').evaluate((element) => element.open)))
    await summary.click();
  return sheet.locator('details[data-advanced]');
}

module.exports = {
  async run(t) {
    const page = await t.page({width: 1440});
    await openModelSettings(t, page);

    await page.getByRole('button', {name: 'Add model', exact: true}).click();
    const sheet = page.getByRole('dialog', {name: 'Add model', exact: true});
    await sheet.getByRole('textbox', {name: 'Name', exact: true}).fill('Extras model');
    await sheet
      .getByRole('textbox', {name: 'URL', exact: true})
      .fill('http://127.0.0.1:' + t.modelPort);
    await sheet.getByRole('textbox', {name: 'Model ID', exact: true}).fill('extras-model');
    const advanced = await openAdvanced(sheet);
    await advanced.getByRole('button', {name: 'Add a header', exact: true}).click();
    const name = advanced.getByRole('textbox', {name: 'Name of header 1', exact: true});
    assert.equal(
      await name.evaluate((element) => element === document.activeElement),
      true,
      'the new header does not have the focus',
    );
    await name.fill(HEADER);
    await advanced.getByLabel('Value of ' + HEADER, {exact: true}).fill(VALUE);
    await advanced.getByRole('textbox', {name: /^Extra body/}).fill(BODY);
    await sheet.getByText('Advanced · 1 header, extra body', {exact: true}).waitFor();

    await sheet.getByRole('button', {name: 'Test connection', exact: true}).click();
    await sheet.getByRole('status').getByText('It works', {exact: true}).waitFor();
    await sheet.getByRole('button', {name: 'Add model', exact: true}).click();
    await page.getByRole('status').filter({hasText: 'Extras model was added.'}).waitFor();

    // The service gives the names, never the value, and the body text with its number as written.
    const text = JSON.stringify(await modelList(t));
    assert.equal(text.includes(VALUE), false, 'the value of a header is in GET api/models');
    const saved = (await modelList(t)).items.find((model) => model.id === 'extras-model');
    assert.deepEqual(saved.fields.extra_headers, {[HEADER]: MASK});
    assert.ok(
      saved.fields.extra_body.includes(BIG),
      'the big number was changed: ' + saved.fields.extra_body,
    );

    // The fake model saw both in the call of the test.
    const calls = await (await fetch('http://127.0.0.1:' + t.modelPort + '/calls')).text();
    const seen = JSON.parse(calls).filter((call) =>
      JSON.stringify(call.headers ?? {}).includes(VALUE),
    );
    assert.ok(seen.length > 0, 'no call to the fake model held the header: ' + calls.slice(0, 400));
    const held = [].concat(seen[0].headers[HEADER] ?? []);
    assert.deepEqual(held, [VALUE]);
    assert.ok(
      JSON.stringify(seen[0].body).includes('"top_k"') && calls.includes(BIG),
      'the extra body did not reach the fake model',
    );

    // After a reload the header is masked and the body is there.
    await page.reload();
    await openModelSettings(t, page);
    await page.getByRole('button', {name: 'Edit Extras model', exact: true}).click();
    const edit = page.getByRole('dialog', {name: 'Edit Extras model', exact: true});
    const shown = await openAdvanced(edit);
    await shown.getByText(HEADER, {exact: true}).waitFor();
    await shown.getByText(MASK, {exact: true}).waitFor();
    await shown.getByRole('button', {name: 'Replace ' + HEADER, exact: true}).waitFor();
    const body = await shown.getByRole('textbox', {name: /^Extra body/}).inputValue();
    assert.ok(
      body.includes('"top_k"') && body.includes(BIG),
      'the body is not shown as saved: ' + body,
    );
    assert.equal(
      await page.content().then((html) => html.includes(VALUE)),
      false,
      'the value of a header is on the page',
    );
    await t.sideways(page);

    // On a phone nothing scrolls sideways, also with a long name and a long body.
    await page.setViewportSize({width: 390, height: 844});
    await t.sideways(page);
    await shown.getByRole('button', {name: 'Add a header', exact: true}).click();
    await shown
      .getByRole('textbox', {name: 'Name of header 2', exact: true})
      .fill('X-A-Rather-Long-Header-Name-For-A-Gateway-Tenant-Of-The-Night');
    await shown.getByLabel(/^Value of X-A-Rather/).fill('v'.repeat(120));
    await t.sideways(page);
    await page.close();
  },
};
