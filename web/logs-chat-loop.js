'use strict';

// One question of the chat (specification, sections 9.2 to 9.4). The loop runs
// here, because the rows are here: an overview made with SQL, then one action at
// a time from the model through api/logs/chat, carried out on the loaded rows,
// and at the end the answer, word by word. It keeps to the limits of lookups and
// calls, and ends at once on Stop or when a new range replaces the rows (A25).
// Part of logsChatParts; see logs-chat-budget.js. The panel gives each question
// a view: {shown, step(summary, sql), text(part), streaming(on), say(text, {settings})};
// shown holds the rows the model was shown in this load, settings asks for a link
// to the Report model settings.
(() => {
  const {TOKENS, QUESTION_CHARS, number, cut, oneLine, tokensOf, asData, overviewText, tableResult, textResult, build, room} = logsChatParts.budget;
  const {SHOWN_ROWS, el, tableOf} = logsChatParts.render;
  const DEFAULTS = {ready: true, limit: 11800, reply: 4000, rounds: 8, calls: 16, chars_per_token: 3};
  const READ_CHARS = 6000; // one part of read
  const SCAN_PARTS = 6;
  const SCAN_ROWS = 5000;
  const SCAN_ROW_CHARS = 1200;
  const LOOKUP_ROWS = 500; // of one query of the model, of which as many go on as fit
  const WRONG_LIMIT = 3; // wrong queries in a row, then it must answer
  const BUSY_TRIES = 10;
  const BUSY_MS = 1000;
  const MOST_ROWS = 200000; // of the page, section 13
  const TABLES = 'logs(id, ts, time, level, event, area, run, step, schedule, message, src, repeats, data, exact, bytes, ref)\n' +
    'runs(run, schedule, started, finished, paused, steps, done, failed, other)\n' +
    'steps(run, step, chain, status, attempts, waits, started, finished, harness, branch, report, note, session)\n' +
    'events(name, level, area, meaning, hint, fields)';
  const BUSY = 'Another question is being answered. Try again in a moment.';
  const NEW_RANGE = 'A new range was chosen, so this question ended.';
  const NO_CALLS = 'No calls are left. Answer from what you have, and say so.';

  const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));
  const literal = value => "'" + String(value).replace(/'/g, "''") + "'";

  // An end of a question with a message for the operator. settings: the Report
  // model settings may help, because the model server failed or cannot be used.
  class Ended extends Error {
    constructor(message, {settings = false} = {}) {
      super(message);
      this.settings = settings;
    }
  }
  // A call refused as too long when no call is left to try it again: the search ends and the answer follows.
  class NoRoom extends Error {}

  // Starts a question. history holds the questions and answers of this load.
  // q.finished resolves when it has ended; q.answered says that the answer came whole.
  function start(text, view, history) {
    const q = {question: String(text).trim().slice(0, QUESTION_CHARS), view, history, load: logsDB.state.load, controller: new AbortController(),
      limits: {...DEFAULTS, ...(logsPage.info?.chat || {})}, calls: 0, lookups: 0, wrong: 0, spent: {calls: 0, prompt: 0, completion: 0, ms: 0},
      estimated: false, work: [], results: [], ran: new Map(), shown: view.shown, overview: '', why: '', answered: false, readSize: 0};
    q.halted = new Promise((_, reject) => { q.halt = reject; });
    q.halted.catch(() => {});
    q.finished = run(q);
    return q;
  }

  async function run(q) {
    try {
      if (!logsDB.state.rows) throw new Ended('No rows are loaded. Choose a range first.');
      await search(q);
    } catch (error) {
      if (!q.stopped) q.view.say(error instanceof Ended ? error.message : 'The question ended: ' + (error.message || error), {settings: !!error.settings});
    } finally {
      if (q.stopped) q.view.say(q.stopped);
    }
  }

  // Ends a question at once: its call, its query and every wait.
  function stop(q, why) {
    if (!q) return Promise.resolve();
    if (!q.stopped) {
      q.stopped = why;
      q.controller.abort();
      logsDB.stopQuery('chat');
      q.halt(new Ended(why));
    }
    return q.finished;
  }

  // Goes on only while the question runs and its rows are still loaded (A25).
  function alive(q) {
    if (!q.stopped && logsDB.state.load !== q.load) stop(q, NEW_RANGE);
    if (q.stopped) throw new Ended(q.stopped);
  }

  async function until(q, promise) {
    const value = await Promise.race([promise, q.halted]);
    alive(q);
    return value;
  }

  async function search(q) {
    q.overview = await overview(q);
    for (;;) {
      if (q.wrong >= WRONG_LIMIT) q.why = 'Three queries in a row were wrong. Answer now from what you have, and say what is missing.';
      else if (q.lookups >= q.limits.rounds) q.why = 'No lookups are left. Answer from what you have, and say so.';
      else if (q.calls >= q.limits.calls - 1) q.why = NO_CALLS;
      if (q.why) break;
      const choice = await nextAction(q);
      learned(q, choice.note);
      if (choice.action === 'answer') break;
      q.lookups++;
      await act(q, choice);
    }
    await answer(q);
  }

  // The next action. A reply that cannot be used is asked for once more.
  async function nextAction(q) {
    let problem = '';
    for (let attempt = 0; attempt < 2; attempt++) {
      if (q.calls >= q.limits.calls - 1) return {action: 'answer', note: ''};
      let reply;
      try {
        ({reply} = await json(q, 'action', {lookups_left: Math.max(0, q.limits.rounds - q.lookups)}));
      } catch (error) {
        if (!(error instanceof NoRoom)) throw error;
        q.why ||= NO_CALLS;
        return {action: 'answer', note: ''};
      }
      if (!reply.problem) return reply;
      problem = reply.problem;
      q.view.step('The model gave no usable action', problem);
    }
    throw new Ended('The model did not give a usable action twice, so the question ended. ' + problem);
  }

  // What the model learned from the last result goes with that lookup.
  function learned(q, note) {
    const text = oneLine(note);
    if (text && q.work.length) q.work[q.work.length - 1].learned = text;
  }

  function act(q, choice) {
    if (choice.action === 'sql') return lookup(q, choice.sql);
    if (choice.action === 'read') return read(q, choice.target);
    if (choice.action === 'load') return loadStep(q, choice.target);
    return scan(q, choice.sql, choice.question);
  }

  // A lookup done: its line in {work}, shorter when the work is long, and its result.
  function noted(q, line, result, short = line) {
    q.work.push({line, short});
    q.results.push(result);
  }

  // ---- Calls to the server ---------------------------------------------------

  // Whether one more call of this kind fits: the last call is kept for the answer.
  const spare = (q, kind) => q.calls < q.limits.calls - (kind === 'answer' ? 0 : 1);

  // One request to api/logs/chat; every request counts as a call (9.3). It waits
  // its turn when another tab asks, a second apart, ten times; and sends half the
  // results once when the call is too long. A retry never takes the answer's call.
  async function call(q, kind, extra = {}) {
    let cap = Infinity;
    for (let waited = 0; ;) {
      const built = build(q, kind, extra, cap);
      q.calls++;
      const started = performance.now();
      let response;
      try {
        response = await until(q, fetch('api/logs/chat', {method: 'POST', headers: {'Content-Type': 'application/json'}, body: JSON.stringify(built.body), signal: q.controller.signal, cache: 'no-store'}));
      } catch (error) {
        alive(q);
        throw new Ended('NightAgent cannot be reached: ' + error.message);
      }
      if (response.status === 409) {
        if (++waited > BUSY_TRIES || !spare(q, kind)) throw new Ended(BUSY);
        await until(q, sleep(BUSY_MS));
        continue;
      }
      const halving = response.status === 413 && cap === Infinity && built.body.results.length > 0;
      if (halving && !spare(q, kind) && kind !== 'answer') throw new NoRoom();
      if (halving && spare(q, kind)) {
        cap = Math.floor(built.body.results.length / 2);
        continue;
      }
      if (!response.ok) {
        const error = (await until(q, response.json().catch(() => ({})))).error || 'The server answered ' + response.status + '.';
        if (response.status !== 413) throw new Ended(error, {settings: response.status === 502 || response.status === 503});
        throw new Ended('The question does not fit into one call' + (cap < Infinity ? ', even with half the results. ' : '. ') + error + ' Ask about less, or choose a shorter range.');
      }
      for (const id of built.ids) q.shown.add(id);
      return {response, started, ids: built.ids};
    }
  }

  // A call whose reply is JSON → {reply, ids}: ids are the rows that it showed.
  async function json(q, kind, extra) {
    const {response, started, ids} = await call(q, kind, extra);
    const reply = await until(q, response.json());
    spend(q, reply, started);
    return {reply, ids};
  }

  function spend(q, reply, started) {
    q.spent.prompt += reply.usage?.prompt || 0;
    q.spent.completion += reply.usage?.completion || 0;
    q.spent.ms += Math.round(performance.now() - started);
    q.estimated ||= !!reply.estimated;
  }

  // The answer, word by word. What arrived stays when it stops early.
  async function answer(q) {
    const {response, started} = await call(q, 'answer');
    const reader = response.body.getReader();
    const decoder = new TextDecoder();
    let held = '';
    let end = null;
    let problem = '';
    q.view.streaming(true);
    try {
      for (;;) {
        const {done, value} = await until(q, reader.read());
        if (done) break;
        held += decoder.decode(value, {stream: true});
        for (let at; (at = held.indexOf('\n')) >= 0;) {
          const line = held.slice(0, at);
          held = held.slice(at + 1);
          let item;
          try { item = JSON.parse(line); } catch { continue; }
          if (typeof item.text === 'string') q.view.text(item.text);
          else if (item.end) end = item;
          else if (item.error) problem = item.error;
        }
      }
    } catch (error) {
      q.view.streaming(false);
      alive(q);
      problem = 'The answer stopped early: the connection to NightAgent broke off.';
    }
    spend(q, end || {}, started);
    if (!end && !problem) problem = 'The answer stopped early: the connection to NightAgent broke off.';
    q.view.streaming(false);
    if (problem) q.view.say(problem);
    q.answered = !problem;
  }

  // ---- The overview and the actions --------------------------------------------

  // The overview of the loaded rows (section 9.5), made with SQL, without the model.
  async function overview(q) {
    const state = logsDB.state;
    const rows = sql => until(q, logsDB.query(sql, {owner: 'chat', limit: 50})).then(answer => answer.rows);
    const step = q.view.step('Looking over the loaded rows…');
    const found = {
      levels: await rows("select level, count(*) from logs group by level order by case level when 'error' then 0 when 'warn' then 1 when 'info' then 2 else 3 end"),
      kinds: await rows('select event, count(*) n from logs group by event order by n desc, event limit 13'),
      sessions: await rows("select distinct run || '/' || step from logs where event like 'session.%' and step is not null order by 1 limit 20"),
      steps: await rows('select run, step from steps order by started, run, step limit 40'),
      runs: await rows('select run, coalesce(steps, 0), coalesce(done, 0), coalesce(failed, 0), coalesce(other, 0), started, finished from runs order by coalesce(failed, 0) > 0 desc, started desc limit 6'),
      failed: await rows("select id, step, ts, data ->> 'attempts', coalesce(data ->> 'err', message) from logs where event = 'step.failed' order by ts desc limit 4")
    };
    for (const [id] of found.failed) q.shown.add(Number(id));
    step.set('Looked over ' + number(state.rows) + ' loaded rows');
    return overviewText(state, state.range?.zone || logsPage.info?.timezone || 'UTC', found);
  }

  async function lookup(q, sql) {
    const text = String(sql || '').trim();
    const step = q.view.step('Running SQL…', text);
    if (!text) return wrong(q, step, text, 'The action sql needs a query in "sql".');
    const key = text + '\u0000' + logsDB.state.rows;
    if (q.ran.has(key)) {
      step.set('Did not run the same query again');
      return noted(q, '- sql ' + oneLine(text) + ': not run again, the same as before',
        textResult('RESULT sql: not run again. You ran this query before and no rows came since. It gave ' + q.ran.get(key) + '.'), '- sql (the same query again): not run');
    }
    try {
      const answer = await until(q, logsDB.query(text, {owner: 'chat', limit: LOOKUP_ROWS}));
      q.wrong = 0;
      const count = number(answer.rows.length) + (answer.more ? '+' : '');
      q.ran.set(key, count + ' rows');
      step.set('Ran SQL: ' + count + (answer.rows.length === 1 ? ' row' : ' rows'));
      step.add(tableOf(answer.columns, answer.rows.slice(0, SHOWN_ROWS), answer.rows.length > SHOWN_ROWS ? 'The first ' + SHOWN_ROWS + ' of ' + count + ' rows' : ''));
      noted(q, '- sql ' + oneLine(text) + ': ' + count + ' rows', tableResult('sql', answer.columns, answer.rows, answer.more), '- sql (query left out): ' + count + ' rows');
    } catch (error) {
      alive(q);
      const message = error.kind === 'time' ? 'It ran longer than 5 seconds and was stopped. Narrow it: a condition on ts, event or step, fewer columns, or a limit.' : error.message;
      wrong(q, step, text, message);
    }
  }

  // A query that went wrong: SQLite's own message and the tables go to the model.
  function wrong(q, step, sql, message) {
    q.wrong++;
    step.set('SQL failed: ' + cut(oneLine(message), 120));
    noted(q, '- sql ' + oneLine(sql) + ': error: ' + oneLine(message), textResult('RESULT sql: error: ' + message + '\nThe tables are:\n' + TABLES), '- sql (query left out): error');
  }

  async function read(q, target) {
    const match = /^#?(\d+)(?:\/(\d+))?$/.exec(String(target || '').trim());
    const step = q.view.step('Reading row ' + oneLine(target) + '…');
    if (!match) {
      step.set('Could not read ' + oneLine(target));
      return noted(q, '- read ' + oneLine(target) + ': not a row id', textResult('RESULT read: "' + oneLine(target) + '" is not a row id such as 1204 or 1204/2.'));
    }
    const id = Number(match[1]);
    const part = Math.max(1, Number(match[2] || 1));
    const row = await until(q, logsDB.row(id));
    if (!row) {
      step.set('Row ' + id + ' is not loaded');
      return noted(q, '- read ' + id + ': no such row', textResult('RESULT read ' + id + ': there is no row ' + id + ' in the loaded range.'));
    }
    q.readSize ||= readSize(q);
    const size = q.readSize;
    let text = '';
    let total = 0;
    let failed = null; // {why, short}: the full text could not be read, so the model gets the short form and is told (9.2, 9.4)
    try {
      const response = await until(q, fetch('api/logs/raw?' + new URLSearchParams({ref: row.ref, view: 'text', offset: String((part - 1) * size), length: String(size)}),
        {signal: q.controller.signal, cache: 'no-store'}));
      const answer = await until(q, response.json().catch(() => ({})));
      if (!response.ok) throw Object.assign(new Error(response.status === 404 ? 'The file of this row has been removed' : answer.error || 'The server answered ' + response.status), {status: response.status});
      text = String(answer.text ?? '');
      total = Number(answer.total) || text.length;
    } catch (error) {
      alive(q);
      failed = {why: String(error.message || error).replace(/\.$/, ''), short: String(error.status || error.message || error)};
      const whole = row.message + '\n' + JSON.stringify(row.data ?? {});
      text = whole.slice((part - 1) * size, part * size);
      total = whole.length;
    }
    const count = Math.max(1, Math.ceil(total / size));
    const parts = count > 1 ? ', part ' + part + ' of ' + count : '';
    step.set('Read row ' + id + (failed ? ': its full text could not be read (' + oneLine(failed.short) + '), only its short form' : '') + parts);
    step.add(el('pre', 'chat-code', cut(text, 2000)));
    const said = failed ? 'the full text is not available (' + oneLine(failed.why) + '), only the short form' + parts : 'part ' + part + ' of ' + count;
    noted(q, '- read ' + id + (part > 1 ? '/' + part : '') + ': ' + said,
      textResult('RESULT read ' + id + ': ' + said + ', ' + row.time + ' ' + row.event + (row.step ? ' ' + row.step : '') + '\n' + text, [id]));
  }

  // The size of read parts in this question. It leaves room for the work so far at
  // its largest, so it fits each call and stays the same while the work grows.
  function readSize(q) {
    const body = build(q, 'action', {}).body;
    const full = room(q, {...body, work: 'w'.repeat(Math.floor(TOKENS.work * q.limits.chars_per_token))});
    return Math.max(200, Math.min(READ_CHARS, Math.floor(full * q.limits.chars_per_token) - 200));
  }

  async function loadStep(q, target) {
    const [run, ...rest] = String(target || '').trim().split('/');
    const name = rest.join('/');
    const step = q.view.step('Adding the session of ' + oneLine(name || target) + '…');
    const known = run && name ? (await until(q, logsDB.query('select session from steps where run = ' + literal(run) + ' and step = ' + literal(name), {owner: 'chat', limit: 1}))).rows : [];
    if (!known.length) {
      step.set('No step ' + oneLine(target) + ' in the range');
      return noted(q, '- load ' + oneLine(target) + ': not a step of the range', textResult('RESULT load: ' + oneLine(target) + ' is not run/step of a step in the loaded range. The overview names the steps.'));
    }
    const state = logsDB.state;
    const loaded = state.range?.allSteps || state.sources.includes(run + '/' + name);
    let rows = 0;
    let counts = [];
    let note = '';
    if (loaded) {
      counts = (await until(q, logsDB.query("select event, count(*) from logs where event like 'session.%' and run = " + literal(run) + ' and step = ' + literal(name) + ' group by event order by 2 desc', {owner: 'chat', limit: 50}))).rows;
      rows = counts.reduce((sum, [, n]) => sum + n, 0);
      note = ', loaded already';
    } else {
      const added = state.rows >= MOST_ROWS ? {added: false, message: 'the page holds the most rows it can.'} : await until(q, logsPage.addStep(run, name));
      if (!added.added) { // the reason, never "0 rows" (F1, 9.4)
        step.set('Could not add the session of ' + name.replace(/\.md$/, '') + ': ' + added.message);
        return noted(q, '- load ' + run + '/' + name + ': not added: ' + added.message, textResult('RESULT load ' + run + '/' + name + ': the session could not be added: ' + added.message));
      }
      rows = added.rows || 0;
      counts = Object.entries(added.events || {}).sort((a, b) => b[1] - a[1]);
      note = (added.session && added.session !== 'kept' ? ', session ' + added.session : '') + (added.reason ? ', only part of it: ' + added.message.replace(/\.$/, '') : '');
    }
    step.set('Added the session of ' + name.replace(/\.md$/, '') + ': ' + number(rows) + ' rows' + note);
    noted(q, '- load ' + run + '/' + name + ': ' + number(rows) + ' rows' + note, tableResult('load ' + run + '/' + name + ', ' + number(rows) + ' rows' + note, ['event', 'rows'], counts, false));
  }

  // Many rows read by the model in parts, each a notes call of its own: at most
  // six parts, and never more calls than are left.
  async function scan(q, sql, question) {
    const text = String(sql || '').trim();
    const lookFor = oneLine(question) || q.question;
    const step = q.view.step('Scanning rows…', text);
    let ids;
    try {
      const answer = await until(q, logsDB.query(text, {owner: 'chat', limit: SCAN_ROWS}));
      const column = answer.columns.indexOf('id');
      if (column < 0) throw new Error('scan needs a query that selects id.');
      ids = answer.rows.map(row => row[column]).filter(Number.isInteger);
      q.wrong = 0;
    } catch (error) {
      alive(q);
      return wrong(q, step, text, error.kind === 'time' ? 'It ran longer than 5 seconds and was stopped. Narrow it.' : error.message);
    }
    const texts = ids.length ? (await until(q, logsDB.query('select id, time, event, step, message, data from logs where id in (' + ids.join(',') + ') order by ts, id', {owner: 'chat', limit: SCAN_ROWS}))).rows : [];
    const perToken = q.limits.chars_per_token;
    const size = Math.floor(Math.min(TOKENS.scan, q.limits.limit - TOKENS.fixed - TOKENS.task - tokensOf(q.question, perToken) - tokensOf(lookFor, perToken)) * perToken);
    const chunks = [];
    let chunk = {lines: ['id | time | event | step | message | data'], ids: [], size: 0};
    for (const [id, time, event, name, message, data] of texts) {
      const line = asData([id, time, event, name || '', cut(oneLine(message), SCAN_ROW_CHARS), cut(oneLine(data), SCAN_ROW_CHARS / 2)].join(' | '));
      if (chunk.ids.length && chunk.size + line.length > size) {
        chunks.push(chunk);
        chunk = {lines: [chunk.lines[0]], ids: [], size: 0};
      }
      chunk.lines.push(cut(line, size));
      chunk.ids.push(id);
      chunk.size += line.length + 1;
    }
    if (chunk.ids.length) chunks.push(chunk);
    const parts = chunks.slice(0, Math.max(0, Math.min(SCAN_PARTS, q.limits.calls - 1 - q.calls)));
    const notes = [];
    let done = 0;
    for (const [i, part] of parts.entries()) {
      if (!spare(q, 'notes')) break; // a retry took a call, and the last one is the answer's
      step.set('Scanning rows, part ' + (i + 1) + ' of ' + parts.length + '…');
      let sent;
      try {
        sent = await json(q, 'notes', {results: part.lines.join('\n'), ids: part.ids, part: i + 1, parts: parts.length, look_for: lookFor});
      } catch (error) {
        if (error instanceof NoRoom) break;
        throw error;
      }
      notes.push('part ' + (i + 1) + ': ' + oneLine(sent.reply.text || 'nothing'));
      done += sent.ids.length;
    }
    const unread = ids.length - done;
    step.set('Scanned ' + number(done) + ' rows' + (unread ? ', ' + number(unread) + ' not read' : ''));
    if (notes.length) step.add(el('pre', 'chat-code', notes.join('\n')));
    noted(q, '- scan ' + oneLine(text) + ': ' + number(done) + ' of ' + number(ids.length) + ' rows read',
      textResult('RESULT scan for "' + lookFor + '": ' + number(done) + ' rows read in ' + notes.length + ' parts, ' + number(unread) + ' not read\n' + notes.join('\n')), '- scan (query left out): ' + number(done) + ' rows read');
  }

  window.logsChatParts = Object.freeze({...window.logsChatParts, loop: Object.freeze({NEW_RANGE, start, stop})});
})();
