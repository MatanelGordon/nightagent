'use strict';

const {randomInt} = require('node:crypto');
const {readFile} = require('node:fs/promises');
const net = require('node:net');

const FALLBACK_EPHEMERAL_START = 32768;
const LOWEST_REQUESTED_PORT = 1024;
const LOWEST_AUTOMATIC_PORT = 10080;
const FETCH_REFUSED_PORTS = new Set([
  1719, 1720, 1723, 2049, 3659, 4045, 4190, 5060, 5061, 6000, 6566, 6665, 6666, 6667, 6668, 6669,
  6679, 6697, 10080,
]);

async function ephemeralPortStart() {
  try {
    const range = await readFile('/proc/sys/net/ipv4/ip_local_port_range', 'utf8');
    const start = Number(range.trim().split(/\s+/, 1)[0]);
    if (Number.isInteger(start) && start > LOWEST_AUTOMATIC_PORT + 1 && start <= 65535)
      return start;
  } catch {
    return FALLBACK_EPHEMERAL_START;
  }
  return FALLBACK_EPHEMERAL_START;
}

function checkPort(port) {
  return new Promise((resolve, reject) => {
    const server = net.createServer();
    server.unref();
    server.once('error', reject);
    server.listen(port, '127.0.0.1', () =>
      server.close((error) => (error ? reject(error) : resolve())),
    );
  });
}

async function allocatePorts(count, options = {}) {
  if (!Number.isInteger(count) || count < 1)
    throw new Error('The number of ports must be a positive integer.');
  const rangeStart = options.ephemeralStart ?? (await ephemeralPortStart());
  if (
    !Number.isInteger(rangeStart) ||
    rangeStart <= LOWEST_AUTOMATIC_PORT + 1 ||
    rangeStart > 65535
  ) {
    throw new Error('The ephemeral port range has an invalid starting port.');
  }

  const requested = Array.from({length: count}, (_, index) =>
    Number(options.requested?.[index] || 0),
  );
  const unavailable = new Set();
  for (const port of requested) {
    if (!port) continue;
    if (!Number.isInteger(port) || port <= LOWEST_REQUESTED_PORT || port > 65535) {
      throw new Error(
        `Port ${port} is not usable. Choose a number from ${LOWEST_REQUESTED_PORT + 1} through ${rangeStart - 1}.`,
      );
    }
    if (FETCH_REFUSED_PORTS.has(port)) {
      throw new Error(
        `Chromium and Node refuse port ${port}. Choose a different browser test port.`,
      );
    }
    if (port >= rangeStart) {
      throw new Error(`Port ${port} is in the ephemeral range. Choose a port below ${rangeStart}.`);
    }
    if (unavailable.has(port))
      throw new Error(`Port ${port} was requested more than once. Choose a different port.`);
    unavailable.add(port);
  }

  for (const port of unavailable) {
    try {
      await checkPort(port);
    } catch (error) {
      if (error.code === 'EADDRINUSE' || error.code === 'EACCES') {
        throw new Error(`Port ${port} is unavailable. Choose another browser test port.`, {
          cause: error,
        });
      }
      throw new Error(
        `Port ${port} could not be checked. Check local network permissions and try again.`,
        {cause: error},
      );
    }
  }

  const ports = [];
  let candidate = options.startPort ?? randomInt(LOWEST_AUTOMATIC_PORT + 1, rangeStart);
  if (
    !Number.isInteger(candidate) ||
    candidate <= LOWEST_AUTOMATIC_PORT ||
    candidate >= rangeStart
  ) {
    throw new Error(
      `The first automatic port must be between ${LOWEST_AUTOMATIC_PORT + 1} and ${rangeStart - 1}.`,
    );
  }
  const candidates = rangeStart - LOWEST_AUTOMATIC_PORT - 1;
  for (const wanted of requested) {
    if (wanted) {
      ports.push(wanted);
      continue;
    }
    let found = 0;
    for (let checked = 0; checked < candidates; checked++) {
      if (candidate <= LOWEST_AUTOMATIC_PORT) candidate = rangeStart - 1;
      const port = candidate--;
      if (unavailable.has(port)) continue;
      try {
        await checkPort(port);
        found = port;
        break;
      } catch (error) {
        if (error.code !== 'EADDRINUSE' && error.code !== 'EACCES') {
          throw new Error(
            `Port ${port} could not be checked. Check local network permissions and try again.`,
            {cause: error},
          );
        }
      }
    }
    if (!found) {
      throw new Error(
        `No browser test port is available from ${LOWEST_AUTOMATIC_PORT + 1} through ${rangeStart - 1}. Stop another local test and try again.`,
      );
    }
    unavailable.add(found);
    ports.push(found);
  }
  return ports;
}

module.exports = {allocatePorts, ephemeralPortStart};
