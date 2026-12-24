'use strict';

const assert = require('node:assert/strict');
const {spawnSync} = require('node:child_process');
const path = require('node:path');
const test = require('node:test');
const {endsWithin, timeFactorFrom} = require('./e2e-time.cjs');

const module_ = path.join(__dirname, 'e2e-time.cjs');

// limit() as a process with this factor sees it.
function limitWith(factor, call) {
  const env = {...process.env, NIGHTAGENT_E2E_TIME_FACTOR: factor};
  const script = `console.log(require(${JSON.stringify(module_)}).${call})`;
  return spawnSync(process.execPath, ['-e', script], {env, encoding: 'utf8'}).stdout.trim();
}

test('every limit is doubled unless the factor says otherwise', () => {
  assert.equal(limitWith('', 'limit(15000)'), '30000');
  assert.equal(limitWith('1', 'limit(15000)'), '15000');
  assert.equal(limitWith('', 'limitSetting(8)'), '16s');
});

test('a factor that is no positive number is refused', () => {
  assert.throws(() => timeFactorFrom('slow'), /positive number/);
  assert.throws(() => timeFactorFrom('0'), /positive number/);
});

test('endsWithin tells an ended promise from a late one, and leaves no timer behind', async () => {
  assert.equal(await endsWithin(Promise.resolve(), 60000), true);
  assert.equal(await endsWithin(new Promise(() => {}), 10), false);
  await assert.rejects(endsWithin(Promise.reject(new Error('broken')), 60000), /broken/);
  assert.equal(process.getActiveResourcesInfo().includes('Timeout'), false);
});
