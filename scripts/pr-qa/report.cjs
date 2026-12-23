'use strict';

// The texts of the QA pass (docs/PR-QA.md), read and written in build/pr-qa:
//   node scripts/pr-qa/report.cjs brief AGENT     print the agent's brief: prompt.md filled in with the PR
//   node scripts/pr-qa/report.cjs scrub FILE...   replace credentials in the files with [redacted]
//   node scripts/pr-qa/report.cjs comment AGENT   write comment.md, the PR comment, and print the verdict
// The verdict is PASS, FAIL or UNSURE from the agent's report, or ERROR when there is no report.

const {existsSync, readFileSync, readdirSync, writeFileSync} = require('node:fs');
const path = require('node:path');
const {FILES, SOURCE, STATE, readJson} = require('./state.cjs');
const {redact: redactSecrets} = require('./secrets.cjs');

const MARKER = '<!-- nightagent-pr-qa -->';
// GitHub takes comments of up to 65536 characters.
const MAX_COMMENT = 60000;
const MAX_FILES = 200;
const VERDICT = /^[#>*_\s]*verdict[\s:*_]*(PASS|FAIL|UNSURE)\b/im;
const TIMED_OUT = 124; // the exit status of timeout(1)
const PATHS = {
  prompt: path.join(__dirname, 'prompt.md'),
  pr: path.join(STATE, 'pr.json'),
  diff: path.join(STATE, 'pr.diff'),
  report: path.join(STATE, 'report.md'),
  run: path.join(STATE, 'agent.json'),
  usage: path.join(STATE, 'usage.json'),
  comment: path.join(STATE, 'comment.md'),
};
function die(message) {
  console.error('pr-qa report: ' + message);
  process.exit(2);
}

function need(file, step) {
  const value = readJson(file);
  if (!value) die(path.basename(file) + ' is missing; run the ' + step + ' step first');
  return value;
}

// fenced puts text in a code fence that no run of backticks inside it can close.
function fenced(text) {
  const longest = Math.max(2, ...(text.match(/`+/g) || []).map((run) => run.length));
  const fence = '`'.repeat(longest + 1);
  return fence + 'markdown\n' + text + '\n' + fence;
}

function fileList(files = []) {
  const lines = files
    .slice(0, MAX_FILES)
    .map((file) => '- `' + file.path + '` (+' + file.additions + ' -' + file.deletions + ')');
  if (files.length > MAX_FILES)
    lines.push('- ... and ' + (files.length - MAX_FILES) + ' more, all in build/pr-qa/pr.diff');
  return lines.join('\n') || '- (none)';
}

function brief(agent) {
  const pr = need(PATHS.pr, 'fetch');
  const server = need(FILES.server, 'start');
  const values = {
    agent,
    number: String(pr.number),
    title: pr.title,
    url: pr.url,
    head: (pr.headRefOid || '').slice(0, 12),
    base: pr.baseRefName,
    files: fileList(pr.files),
    body: fenced((pr.body || '').trim() || '(The description is empty.)'),
    app: server.url,
    // The helper of this checkout, by its full path: the only command the agent may run.
    browse: 'node ' + path.join(__dirname, 'browse.cjs'),
    diff: PATHS.diff,
    shots: FILES.shots,
    source: SOURCE,
  };
  // One pass, so a {{name}} inside the description stays as it is.
  const text = readFileSync(PATHS.prompt, 'utf8').replace(
    /\{\{(\w+)\}\}/g,
    (all, key) => values[key] ?? all,
  );
  process.stdout.write(text);
}

// redact replaces every credential in text, the throwaway login of the app included.
const redact = (text) => redactSecrets(text, [readJson(FILES.server)?.password]);

function scrub(files) {
  for (const file of files) {
    if (!existsSync(file)) continue;
    const {clean, count} = redact(readFileSync(file, 'utf8'));
    if (!count) continue;
    writeFileSync(file, clean);
    console.error('pr-qa report: redacted ' + count + ' credential(s) in ' + path.basename(file));
  }
}

function shots() {
  if (!existsSync(FILES.shots)) return [];
  return readdirSync(FILES.shots)
    .filter((name) => name.endsWith('.png'))
    .sort();
}

// Mentions in a report would notify people, so a zero-width joiner breaks them.
const quiet = (text) => text.replace(/@(?=[A-Za-z0-9])/g, '@\u200d');

function failure(run) {
  if (!run) return 'The app or the browser did not start, so no agent ran. The job log says why.';
  if (run.status === TIMED_OUT)
    return 'The ' + run.agent + ' agent ran out of time after ' + run.seconds + ' s.';
  return (
    'The ' +
    run.agent +
    ' agent stopped with exit status ' +
    run.status +
    ' and wrote no report. The job log says why.'
  );
}

function links(pr) {
  const head = pr.headRefOid || '';
  const docs =
    pr.url && head ? pr.url.replace(/\/pull\/\d+$/, '/blob/' + head + '/docs/PR-QA.md') : '';
  const {GITHUB_SERVER_URL: server, GITHUB_REPOSITORY: repo, GITHUB_RUN_ID: id} = process.env;
  return {docs, job: server && repo && id ? server + '/' + repo + '/actions/runs/' + id : ''};
}

function footer(agent, pr, run, docs, job) {
  const usage = readJson(PATHS.usage) || {};
  const names = shots();
  const download = process.env.PR_QA_ARTIFACT_URL;
  const parts = ['Agent: ' + agent + (usage.version ? ' (' + usage.version + ')' : '')];
  if (pr.headRefOid) parts.push('commit ' + pr.headRefOid.slice(0, 7));
  if (run?.seconds !== undefined)
    parts.push(run.seconds < 60 ? run.seconds + ' s' : Math.round(run.seconds / 60) + ' min');
  if (usage.turns) parts.push(usage.turns + ' turns');
  if (usage.cost_usd) parts.push('$' + Number(usage.cost_usd).toFixed(2));
  if (names.length)
    parts.push(
      names.length + ' screenshot(s)' + (download ? ': [download](' + download + ')' : ''),
    );
  if (job) parts.push('[job log](' + job + ')');
  if (docs) parts.push('[how QA works](' + docs + ')');
  const listed = names.length
    ? '\n\n<sub>Screenshots: ' + names.map((name) => '`' + name + '`').join(', ') + '</sub>'
    : '';
  return '---\n<sub>' + parts.join(' · ') + '</sub>' + listed;
}

// skipReason says why no agent tested the pull request when the stub ran in its place.
function skipReason(docs) {
  if (process.env.PR_QA_NOT_ON_MAIN === 'true')
    return (
      'QA ran its self-test: the QA scripts are not on main yet. An agent tests the pull requests ' +
      'that come after this one is merged, see ' +
      docs +
      '.'
    );
  if (process.env.PR_QA_NO_CREDENTIAL === 'true')
    return 'QA skipped: no agent credential is configured, see ' + docs + '.';
  if (process.env.PR_QA_OPEN_ENVIRONMENT === 'true')
    return (
      'QA skipped: the pr-qa environment, which holds the agent credential, must serve the main ' +
      'branch only, or any pull request could read it. See ' +
      docs +
      '.'
    );
  if (process.env.PR_QA_CODEX_LOCAL_ONLY === 'true')
    return (
      "QA skipped: PR_QA_AGENT asks for Codex, which tests only on a developer's own machine " +
      '(`make pr-qa AGENT=codex`). In CI a command that Codex runs could read its API key, so it ' +
      'gets none. Delete the variable to let Claude Code test, see ' +
      docs +
      '.'
    );
  return 'QA skipped: the stub agent ran the self-test of the QA plumbing only.';
}

function comment(agent) {
  const pr = readJson(PATHS.pr) || {};
  const run = readJson(PATHS.run);
  const report = existsSync(PATHS.report) ? quiet(readFileSync(PATHS.report, 'utf8').trim()) : '';
  const verdict = report ? (VERDICT.exec(report)?.[1].toUpperCase() ?? 'UNSURE') : 'ERROR';
  const {docs, job} = links(pr);
  let body;
  if (agent === 'stub') {
    const why = skipReason(docs ? '[docs/PR-QA.md](' + docs + ')' : 'docs/PR-QA.md');
    const details = report || failure(run);
    body =
      '### QA in the browser: skipped\n\n' +
      why +
      '\n\n<details><summary>Self-test of the QA plumbing: ' +
      verdict +
      '</summary>\n\n' +
      details +
      '\n\n</details>';
  } else {
    const noVerdict =
      report && !VERDICT.test(report)
        ? '\n\n_The report has no verdict line, so it counts as UNSURE._'
        : '';
    body = '### QA in the browser: ' + verdict + '\n\n' + (report || failure(run)) + noVerdict;
  }
  const end = '\n\n' + footer(agent, pr, run, docs, job);
  const room = MAX_COMMENT - MARKER.length - end.length - 100;
  if (body.length > room)
    body =
      body.slice(0, room) +
      '\n\n_(The report is cut here: it is longer than a comment can be. The job log has all of it.)_';
  // The report was scrubbed in the agent step already; this step may hold other credentials.
  writeFileSync(PATHS.comment, redact(MARKER + '\n' + body + end + '\n').clean);
  console.log(verdict);
}

const [command, ...args] = process.argv.slice(2);
if (command === 'brief' && args[0]) brief(args[0]);
else if (command === 'scrub' && args.length) scrub(args);
else if (command === 'comment' && args[0]) comment(args[0]);
else die('usage: report.cjs brief AGENT | scrub FILE... | comment AGENT');
