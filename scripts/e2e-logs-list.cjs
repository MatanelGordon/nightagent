'use strict';

// The range, the list, its filters, details, Follow, the yellow lines and the
// downloads of the Activity page (tests.md, section 5, row list), against the real
// service. A range, its size, raw lines and GET api/logs come from Playwright
// routes, with rows that the test makes or testdata/logs/range.jsonl, so this
// part does not wait for the reader. The flows are in scripts/logs-list-flows-*.cjs.
// NIGHTAGENT_E2E_LIST_ONLY=range,filters runs only those flows while working; unset
// runs them all. See scripts/e2e-logs.cjs.

const {ZONE, finishedRun} = require('./logs-list-flows-common.cjs');
const {rangeFlow, scrolling, bigData} = require('./logs-list-flows-range.cjs');
const {filters} = require('./logs-list-flows-filters.cjs');
const {detailsFlow} = require('./logs-list-flows-details.cjs');
const {followFlow, yellowFlow, downloads} = require('./logs-list-flows-follow.cjs');
const {keyboard, stepPage, night} = require('./logs-list-flows-keyboard.cjs');
const {still} = require('./logs-list-flows-still.cjs');

const only = new Set((process.env.NIGHTAGENT_E2E_LIST_ONLY || '').split(',').filter(Boolean));

module.exports = {
  settings: {schedule: {timezone: ZONE}},
  async run(t) {
    const run = await finishedRun(t);
    const big = bigData(run);
    const flows = [
      ['range', width => rangeFlow(t, width, run)],
      ['scrolling', width => scrolling(t, width, big)],
      ['filters', width => filters(t, width)],
      ['details', width => detailsFlow(t, width, run)],
      ['follow', width => followFlow(t, width, run)],
      ['yellow', width => yellowFlow(t, width, run)],
      ['downloads', width => downloads(t, width, run)],
      ['keyboard', width => keyboard(t, width, run)],
      ['step', width => stepPage(t, width, run)],
      ['night', width => night(t, width)],
      ['still', width => still(t, width), [1310]]
    ];
    // Every flow runs on a desktop and on a phone; a flow may name more widths.
    const selected = [1440, 1310, 390].flatMap(width => flows
      .filter(([name, , more = []]) => (!only.size || only.has(name)) && (width !== 1310 || more.includes(width)))
      .map(([name, flow]) => ({name: name + ' at ' + width + ' pixels', run: () => flow(width)})));
    await t.runFlows(selected);
  }
};
