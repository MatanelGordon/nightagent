'use strict';

const {limit} = require('./e2e-time.cjs');

const DEFAULT_TIMEOUT_MS = limit(30000);

function timeoutFrom(value) {
  if (value === undefined || value === '') return DEFAULT_TIMEOUT_MS;
  const parsed = Number(value);
  if (!Number.isFinite(parsed) || parsed <= 0) {
    throw new Error('NIGHTAGENT_E2E_TIMEOUT_MS must be a positive number of milliseconds.');
  }
  return parsed;
}

function timeoutMessage(label, timeoutMs, details = '') {
  return `Timed out after ${timeoutMs} ms waiting for ${label}.${details ? `\n${details}` : ''}`;
}

module.exports = {DEFAULT_TIMEOUT_MS, timeoutFrom, timeoutMessage};
