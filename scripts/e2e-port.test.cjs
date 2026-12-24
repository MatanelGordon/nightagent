'use strict';

const assert = require('node:assert/strict');
const {readFile} = require('node:fs/promises');
const net = require('node:net');
const path = require('node:path');
const test = require('node:test');
const {allocatePorts, ephemeralPortStart} = require('./e2e-port.cjs');

function listen(port = 0) {
  return new Promise((resolve, reject) => {
    const server = net.createServer();
    server.on('error', reject);
    server.listen(port, '127.0.0.1', () => resolve(server));
  });
}

function close(server) {
  return new Promise((resolve, reject) =>
    server.close((error) => (error ? reject(error) : resolve())),
  );
}

async function assertCannotListen(port) {
  try {
    const server = await listen(port);
    await close(server);
  } catch (error) {
    assert.equal(error.code, 'EADDRINUSE');
    return;
  }
  assert.fail(`port ${port} accepted a listener while an outgoing connection used it`);
}

test('allocates unique ports below the ephemeral range and skips a taken port', async (t) => {
  const taken = await listen();
  t.after(() => close(taken));
  const candidate = taken.address().port;

  const ports = await allocatePorts(18, {ephemeralStart: candidate + 1, startPort: candidate});

  assert.equal(new Set(ports).size, ports.length);
  assert.ok(
    ports.every((port) => port > 10080 && port < candidate + 1),
    ports.join(', '),
  );
  assert.ok(!ports.includes(candidate), 'the taken port was returned');
});

test('wraps the automatic walk at port 10081', async () => {
  const ports = await allocatePorts(2, {ephemeralStart: 10083, startPort: 10081});

  assert.deepEqual(ports, [10081, 10082]);
});

test('rejects a repeated requested port', async () => {
  await assert.rejects(
    allocatePorts(2, {requested: [4340, 4340]}),
    /Port 4340 was requested more than once/,
  );
});

test('rejects a requested port that fetch refuses', async () => {
  await assert.rejects(allocatePorts(1, {requested: [10080]}), {
    message: 'Chromium and Node refuse port 10080. Choose a different browser test port.',
  });
});

test('an outgoing connection cannot take a new automatic choice', async (t) => {
  const remote = await listen();
  let outgoing;
  let incoming;
  t.after(async () => {
    outgoing?.destroy();
    incoming?.destroy();
    await close(remote);
  });

  const accepted = new Promise((resolve) => remote.once('connection', resolve));
  outgoing = net.connect({
    host: '127.0.0.1',
    port: remote.address().port,
  });
  await new Promise((resolve, reject) => {
    outgoing.once('connect', resolve);
    outgoing.once('error', reject);
  });
  incoming = await accepted;

  const rangeStart = await ephemeralPortStart();
  assert.ok(
    outgoing.localPort >= rangeStart,
    `outgoing port ${outgoing.localPort} is below ${rangeStart}`,
  );
  await assertCannotListen(outgoing.localPort);
  const [newPort] = await allocatePorts(1, {ephemeralStart: rangeStart, startPort: rangeStart - 1});
  assert.ok(newPort > 10080 && newPort < rangeStart, `${newPort} is outside the safe range`);
  assert.notEqual(outgoing.localPort, newPort, 'the outgoing connection took the new choice');
  const rebound = await listen(newPort);
  await close(rebound);
});

test('the default test target runs the port tests', async () => {
  const makefile = await readFile(path.join(__dirname, '..', 'Makefile'), 'utf8');

  assert.match(
    makefile,
    /\$\(NODE\) --test scripts\/check-e2e-target\.test\.cjs scripts\/e2e-port\.test\.cjs scripts\/e2e-strict-locators\.test\.cjs/,
  );
});
