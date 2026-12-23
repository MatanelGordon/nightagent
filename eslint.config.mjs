// ESLint checks correctness only; Prettier owns style (see .prettierrc.json).
import {createRequire} from 'node:module';

// The linters live in tools/lint, so resolve their packages from there.
const require = createRequire(new URL('./tools/lint/package.json', import.meta.url));
const js = require('@eslint/js');
const globals = require('globals');

// Globals that web/*.js files share. Each is a top-level declaration of one
// classic script, loaded by web/index.html before the next one reads it.
const webShared = Object.fromEntries(
  [
    '$',
    'allRuns',
    'api',
    'button',
    'documentHref',
    'duration',
    'empty',
    'encode',
    'esc',
    'findRun',
    'getRoute',
    'header',
    'human',
    'icon',
    'leaveScheduleEditor',
    'link',
    'loadRun',
    'logsChatParts',
    'logsDB',
    'logsDBParts',
    'logsListParts',
    'logsPage',
    'maxPageSize',
    'notify',
    'now',
    'originLink',
    'page',
    'patch',
    'path',
    'pill',
    'recurringStrip',
    'render',
    'renderMarkdown',
    'request',
    'route',
    'routeVersion',
    'saveSchedule',
    'saveSettings',
    'scheduleActions',
    'scheduleInput',
    'schedulesView',
    'settingHelp',
    'settingTabs',
    'settingsActions',
    'settingsInput',
    'settingsTab',
    'settingsView',
    'showTab',
    'shownRoute',
    'state',
    'stepHref',
    'time',
  ].map((name) => [name, 'writable']),
);

export default [
  {
    ignores: [
      'vendor/**',
      'web/vendor/**',
      'web/fonts/**',
      'web/dist/**',
      'web/src/**',
      'build/**',
      '.plan/**',
      '**/node_modules/**',
    ],
  },
  js.configs.recommended,
  {
    files: ['web/**/*.js'],
    languageOptions: {
      sourceType: 'script',
      globals: {...globals.browser, ...webShared},
    },
    rules: {
      // A shared name is declared by one file and listed here for the others.
      'no-redeclare': ['error', {builtinGlobals: false}],
      'no-unused-vars': ['error', {vars: 'local', args: 'none', caughtErrors: 'none'}],
    },
  },
  {
    files: ['web/logs-worker.js'],
    languageOptions: {globals: {...globals.worker, initSqlJs: 'readonly'}},
  },
  {
    files: ['**/*.cjs'],
    languageOptions: {sourceType: 'commonjs', globals: {...globals.node}},
  },
  {
    // The browser tests pass functions to page.evaluate, which run in the web UI.
    files: ['scripts/e2e*.cjs', 'scripts/logs-*.cjs'],
    languageOptions: {globals: {...globals.node, ...globals.browser, ...webShared}},
  },
  {
    // The planted pages of the QA pass's browser test (scripts/pr-qa/test-browse.sh) run in Chrome.
    files: ['testdata/pr-qa/pages/**/*.js'],
    languageOptions: {sourceType: 'script', globals: {...globals.browser}},
  },
  {
    // Scripts that a schedule runs with Node (examples/scheduled).
    files: ['examples/**/*.js'],
    languageOptions: {sourceType: 'commonjs', globals: {...globals.node}},
  },
  {
    files: ['**/*.mjs'],
    languageOptions: {sourceType: 'module', globals: {...globals.node}},
  },
];
