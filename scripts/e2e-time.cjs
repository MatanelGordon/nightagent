'use strict';

// The one place that decides how long the browser tests wait. Every time limit
// in scripts/e2e-*.cjs and scripts/logs-list-flows-*.cjs is written as
// limit(milliseconds), with the time that a fast machine needs. The limit is
// TIME_FACTOR times that, because a hosted runner has 4 CPUs for the browser,
// the service and the test. A limit ends a wait that failed: a test that passes
// takes no longer with a larger one. Pauses, polling steps and the limits of the
// product itself, such as the 15 seconds of a query, are not limits of a test.
//
// NIGHTAGENT_E2E_TIME_FACTOR=4 make e2e gives a slow machine more time.

const DEFAULT_TIME_FACTOR = 2;

function timeFactorFrom(value) {
  if (value === undefined || value === '') return DEFAULT_TIME_FACTOR;
  const factor = Number(value);
  if (!Number.isFinite(factor) || factor <= 0) {
    throw new Error('NIGHTAGENT_E2E_TIME_FACTOR must be a positive number, such as 2.');
  }
  return factor;
}

const TIME_FACTOR = timeFactorFrom(process.env.NIGHTAGENT_E2E_TIME_FACTOR);

const limit = (milliseconds) => Math.round(milliseconds * TIME_FACTOR);

// The same as a duration of the settings file, such as the time limit of a step.
const limitSetting = (seconds) => Math.ceil(limit(seconds * 1000) / 1000) + 's';

// Says whether the promise ends within ms. The timer goes with it, so that it does
// not keep the process open for the rest of the limit.
async function endsWithin(promise, ms) {
  let timer;
  const late = new Promise((resolve) => {
    timer = setTimeout(resolve, ms, false);
  });
  try {
    return await Promise.race([promise.then(() => true), late]);
  } finally {
    clearTimeout(timer);
  }
}

module.exports = {DEFAULT_TIME_FACTOR, endsWithin, limit, limitSetting, timeFactorFrom};
