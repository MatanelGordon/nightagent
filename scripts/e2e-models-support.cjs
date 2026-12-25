'use strict';

const assert = require('node:assert/strict');

const modelAPI = (t, path = '') => t.url + 'api/models' + path;

async function modelList(t) {
  const response = await fetch(modelAPI(t));
  assert.equal(response.status, 200, 'the models could not be read');
  return response.json();
}

async function openModelSettings(t, page) {
  await page.goto(t.url + '#settings/models');
  await page.getByRole('heading', {name: 'LLM models', exact: true}).waitFor();
  const tab = page.locator('#tab-models');
  await tab.waitFor();
  assert.equal(await tab.getAttribute('aria-selected'), 'true');
  return page.getByRole('list', {name: 'LLM models', exact: true});
}

module.exports = {modelAPI, modelList, openModelSettings};
