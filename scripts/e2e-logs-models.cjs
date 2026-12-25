'use strict';

// F16: LLM models against the real service and this part's fake model. The part is
// discovered by e2e-logs.cjs, so it gets isolated settings, ports and cleanup.

const assert = require('node:assert/strict');

const api = (t, path = '') => t.url + 'api/models' + path;

async function modelList(t) {
  const response = await fetch(api(t));
  assert.equal(response.status, 200, 'the models could not be read');
  return response.json();
}

async function changeElsewhere(t, id, change) {
  const list = await modelList(t);
  const item = list.items.find((model) => model.id === id);
  assert.ok(item, 'the model to change elsewhere is missing');
  const draft = {
    id: item.id,
    kind: item.kind,
    name: item.name,
    uses: item.uses,
    fields: item.fields,
  };
  const response = await fetch(api(t, '/' + encodeURIComponent(id)), {
    method: 'PUT',
    headers: {'Content-Type': 'application/json', 'If-Match': list.etag},
    body: JSON.stringify({...draft, ...change}),
  });
  assert.equal(
    response.status,
    200,
    'the model could not be changed through the API: ' + (await response.text()),
  );
}

async function openSettings(t, page) {
  await page.goto(t.url + '#settings/models');
  await page.getByRole('heading', {name: 'LLM models', exact: true}).waitFor();
  const tab = page.locator('#tab-models');
  await tab.waitFor();
  assert.equal(await tab.getAttribute('aria-selected'), 'true');
  return page.getByRole('list', {name: 'LLM models', exact: true});
}

async function openAsk(page) {
  const launcher = page.locator('[data-log="open-ask"]');
  await launcher.waitFor();
  await launcher.click();
  return page.getByRole('dialog', {name: 'Ask', exact: true});
}

async function noModel(page) {
  const ask = await openAsk(page);
  const off = ask.locator('.chat-off');
  await off.waitFor();
  assert.equal(
    await off.evaluate((element) => element.firstChild?.textContent?.trim()),
    'Ask is off.',
  );
  const link = off.getByRole('link', {name: 'Choose a model for Logs inquiry', exact: true});
  await link.waitFor();
  assert.equal(await link.getAttribute('href'), '#settings/models');
  return link;
}

module.exports = {
  async run(t) {
    t.allow(/status of 412/);
    const page = await t.page({width: 1440});
    let list = await openSettings(t, page);

    // The report settings supplied by the logs harness are the built-in model.
    const builtIn = list.getByRole('button', {name: 'Open Default model', exact: true});
    await builtIn.waitFor();
    await builtIn.getByText('default', {exact: true}).waitFor();
    await builtIn
      .getByText('Used for: Report generation, Logs inquiry, Settings assistant, MCP assistant', {
        exact: true,
      })
      .waitFor();
    await t.sideways(page);

    await page.getByRole('button', {name: 'Add model', exact: true}).click();
    const addSheet = page.getByRole('dialog', {name: 'Add model', exact: true});
    await addSheet.getByRole('textbox', {name: 'Name', exact: true}).fill('Logs model');
    await addSheet
      .getByRole('textbox', {name: 'URL', exact: true})
      .fill('http://127.0.0.1:' + t.modelPort);
    await addSheet.getByRole('textbox', {name: 'Model ID', exact: true}).fill('logs-model');
    const add = addSheet.getByRole('button', {name: 'Add model', exact: true});
    await page.waitForFunction(
      () =>
        document.querySelector('[role="dialog"][aria-label="Add model"] footer .btn-primary')
          ?.disabled,
    );
    await addSheet.getByRole('checkbox', {name: 'Logs inquiry', exact: true}).click();
    await addSheet.getByText('Moves Logs inquiry from Default model.', {exact: true}).waitFor();
    await page.waitForFunction(
      () =>
        document.querySelector('[role="dialog"][aria-label="Add model"] footer .btn-primary')
          ?.disabled,
    );
    await addSheet.getByRole('button', {name: 'Test connection', exact: true}).click();
    const connection = addSheet.getByRole('status');
    await connection.getByText('It works', {exact: true}).waitFor();
    await connection.getByText(/The model answered successfully/).waitFor();
    assert.equal(await add.isEnabled(), true, 'a tested model cannot be saved');
    await add.click();

    list = page.getByRole('list', {name: 'LLM models', exact: true});
    const added = list.getByRole('button', {name: 'Open Logs model', exact: true});
    await added.getByText('Used for: Logs inquiry', {exact: true}).waitFor();
    await builtIn
      .getByText('Used for: Report generation, Settings assistant, MCP assistant', {exact: true})
      .waitFor();
    await page
      .getByRole('status')
      .filter({hasText: 'Logs model was added. Moved Logs inquiry from Default model.'})
      .waitFor();

    await page.goto(t.url + '#logs');
    const ask = await openAsk(page);
    await ask.locator('header').getByText('logs-model', {exact: true}).waitFor();
    await page.waitForFunction(() =>
      document.querySelector('#logs-panel-ask .chat-host')?.textContent.includes('(logs-model)'),
    );
    await t.sideways(page);

    await openSettings(t, page);
    await page.getByRole('button', {name: 'Edit Logs model', exact: true}).click();
    const edit = page.getByRole('dialog', {name: 'Edit Logs model', exact: true});
    await edit.getByText('Limits', {exact: true}).click();
    const temperature = edit.getByRole('spinbutton', {name: 'Temperature', exact: true});
    await temperature.clear();
    await temperature.type('0.5');
    assert.equal(await temperature.inputValue(), '0.5');
    await edit.getByRole('button', {name: 'Save', exact: true}).click();
    await page.getByRole('status').filter({hasText: 'Logs model was saved.'}).waitFor();
    let saved = await modelList(t);
    let savedModel = saved.items.find((model) => model.id === 'logs-model');
    assert.equal(savedModel.fields.temperature, 0.5);
    assert.equal(typeof savedModel.fields.temperature, 'number');

    await page.getByRole('button', {name: 'Edit Logs model', exact: true}).click();
    const conflict = page.getByRole('dialog', {name: 'Edit Logs model', exact: true});
    await conflict.getByRole('textbox', {name: 'Name', exact: true}).fill('Logs model local');
    await changeElsewhere(t, 'logs-model', {name: 'Logs model elsewhere'});
    await conflict.getByRole('button', {name: 'Save', exact: true}).click();
    await conflict.getByText('The models changed elsewhere.', {exact: true}).waitFor();
    await conflict.getByRole('button', {name: 'Reload and keep my changes', exact: true}).click();
    const rebased = page.getByRole('dialog', {name: 'Edit Logs model elsewhere', exact: true});
    await rebased.getByRole('heading', {name: 'Edit Logs model elsewhere', exact: true}).waitFor();
    await rebased
      .getByRole('status')
      .filter({hasText: 'Logs model is now Logs model elsewhere. Different: Name.'})
      .waitFor();
    assert.equal(
      await rebased.getByRole('textbox', {name: 'Name', exact: true}).inputValue(),
      'Logs model local',
    );
    await rebased.getByRole('button', {name: 'Save', exact: true}).click();
    await page.getByRole('button', {name: 'Edit Logs model local', exact: true}).waitFor();

    await page.getByRole('button', {name: 'Edit Logs model local', exact: true}).click();
    const removeSheet = page.getByRole('dialog', {name: 'Edit Logs model local', exact: true});
    await removeSheet.getByRole('button', {name: 'Remove this model…', exact: true}).click();
    const remove = page.getByRole('alertdialog', {
      name: 'Remove Logs model local?',
      exact: true,
    });
    await remove
      .getByText('Ask turns off until another model has this use.', {exact: true})
      .waitFor();
    await remove.getByRole('button', {name: 'Remove model', exact: true}).click();
    await page.getByRole('status').filter({hasText: 'Logs model local was removed.'}).waitFor();
    await page.getByText('No model is used for Logs inquiry. Ask is off.', {exact: true}).waitFor();
    saved = await modelList(t);
    assert.equal(
      saved.items.some((model) => model.uses.includes('logs')),
      false,
    );
    await t.sideways(page);

    await page.goto(t.url + '#logs');
    const settings = await noModel(page);
    await t.sideways(page);
    await page.setViewportSize({width: 390, height: 844});
    await t.sideways(page);
    await settings.click();
    await page.waitForFunction(() => location.hash === '#settings/models');
    const modelsTab = page.locator('#tab-models');
    await modelsTab.waitFor();
    assert.equal(await modelsTab.getAttribute('aria-selected'), 'true');
    await t.sideways(page);
    await page.goto(t.url + '#logs');
    await noModel(page);
    await t.sideways(page);
    await page.close();
  },
};
