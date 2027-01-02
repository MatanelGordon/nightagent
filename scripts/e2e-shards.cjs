'use strict';

// The one list of the browser tests, and which CI job runs them: shard n is
// `make e2e SHARD=n/5` and the job "Browser shard n" of tests.yml. `make e2e` runs
// every shard in turn. scripts/e2e-shards.test.cjs fails when a test is missing here.
//
//   scripts  scripts/e2e-<name>.cjs, one after the other
//   logs     parts of the Logs feature, scripts/e2e-logs-<name>.cjs, all at once
//
// The slowest shard decides how long the browser tests take. Every job writes the
// seconds of its tests into its summary; move a test when one shard falls behind.
module.exports = [
  {
    scripts: [
      'shell',
      'app-runs',
      'reruns',
      'notices',
      'app-prepare',
      'history',
      'folders',
      'schedule',
      'queue-rule',
      'sources',
    ],
    logs: [],
  },
  // themes is in the shard that had only one part of Logs when it was added.
  // moon starts three browsers (no WebGL, the default, software WebGL) and is the longest script of it.
  {scripts: ['themes', 'moon'], logs: ['list']},
  // hours is in the shard that ended first when it was added.
  {scripts: ['hours'], logs: ['sql', 'settings', 'uifix']},
  // chain waits for working hours that really close, which takes about two minutes.
  {scripts: ['chain'], logs: ['chat', 'chat-calls', 'db', 'models', 'models-canvas']},
  // queue-requires and queue-fanout are in the shard that had no script when the first of them was added.
  // sheep starts two browsers (no WebGL and software WebGL) and takes about a minute.
  {scripts: ['queue-requires', 'queue-fanout', 'sheep'], logs: ['frame', 'night', 'loads']},
];
