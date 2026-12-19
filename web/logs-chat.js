'use strict';

// Ask, the chat of the Logs page (specification F6, F7, section 9). The loop of a
// question runs here, because the rows are here: an overview made with SQL, then
// one action at a time from the model through api/logs/chat, carried out on the
// loaded rows, and at the end the answer, word by word. The server passes single
// calls on and keeps no conversation. Text of the log and of the model goes into
// the page as text only: the answer's renderer knows paragraphs, lists, bold,
// code and tables, and shows links, images and HTML as they were written.
(() => {
  // Limits of sections 9.3 and 9.4, in tokens unless named otherwise.
  const TOKENS = {fixed: 1600, overview: 600, history: 800, question: 500, work: 1000, task: 200, results: 4000, scan: 3500};
  const DEFAULTS = {ready: true, limit: 11800, reply: 4000, rounds: 8, calls: 16, chars_per_token: 3};
  const QUESTION_CHARS = 1500;
  const READ_CHARS = 6000; // one part of read
  const SCAN_PARTS = 6;
  const SCAN_ROWS = 5000;
  const SCAN_ROW_CHARS = 1200;
  const CELL_CHARS = 160; // of one cell that the model gets
  const LOOKUP_ROWS = 500; // of one query of the model, of which as many go on as fit
  const SHOWN_ROWS = 20; // of a result in the chat
  const WRONG_LIMIT = 3; // wrong queries in a row, then it must answer
  const BUSY_TRIES = 10;
  const BUSY_MS = 1000;
  const MOST_ROWS = 200000; // of the page, section 13
  const EARLIER_ANSWER_CHARS = 1200;
  const QUERIES = 3; // recommended in an answer
  const TABLES = 'logs(id, ts, time, level, event, area, run, step, schedule, message, src, repeats, data, exact, bytes, ref)\n' +
    'runs(run, schedule, started, finished, paused, steps, done, failed, other)\n' +
    'steps(run, step, chain, status, attempts, waits, started, finished, harness, branch, report, note, session)\n' +
    'events(name, level, area, meaning, hint, fields)';
  const BUSY = 'Another question is being answered. Try again in a moment.';
  const NEW_RANGE = 'A new range was chosen, so this question ended.';

  const encoder = new TextEncoder();
  const number = n => Number(n || 0).toLocaleString('en-US');
  const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));
  const literal = value => "'" + String(value).replace(/'/g, "''") + "'";
  const cut = (text, chars) => text.length <= chars ? text : text.slice(0, Math.max(0, chars - 1)) + '…';
  const oneLine = text => String(text ?? '').replace(/\s*\n\s*/g, ' ↵ ').trim();
  const limits = () => ({...DEFAULTS, ...(logsPage.info?.chat || {})});
  const tokensOf = (text, perToken) => Math.ceil(encoder.encode(text).length / perToken);

  function el(tag, className, text) {
    const node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined) node.textContent = text;
    return node;
  }

  function button(label, action, className = 'btn') {
    const node = el('button', className, label);
    node.type = 'button';
    node.dataset.chat = action;
    return node;
  }

  // An end of a question with a message for the operator.
  class Ended extends Error {}

  let root = null;
  let frame = null;
  let parts = null; // the elements of the panel
  let current = null; // the question that runs
  let entries = []; // the conversation, oldest first
  let history = []; // {question, answer} of this load, for follow-ups
  let suggestedFor = -1;

  // ---- The panel -------------------------------------------------------------

  function panel() {
    root = el('div', 'chat');
    root.innerHTML = '<div class="chat-bar"><p class="chat-host subtle" data-chat-host></p>' +
      '<button type="button" class="btn chat-new" data-chat="new">New chat</button></div>' +
      '<p class="chat-off" data-chat-off hidden></p>' +
      '<div class="chat-suggest" data-chat-suggest aria-label="Suggested questions"></div>' +
      '<ol class="chat-log" data-chat-log aria-label="Questions and answers"></ol>' +
      '<p class="visually-hidden" aria-live="polite" data-chat-said></p>' +
      '<form class="chat-form" data-chat-form><label class="visually-hidden" for="chat-question">Question about the loaded rows</label>' +
      '<textarea id="chat-question" rows="2" maxlength="' + QUESTION_CHARS + '" placeholder="Ask about the loaded rows…" data-chat-field></textarea>' +
      '<div class="chat-buttons"><button type="submit" class="btn primary" data-chat="ask">Ask</button>' +
      '<button type="button" class="btn" data-chat="stop" hidden>Stop</button></div></form>';
    const find = name => root.querySelector('[data-chat-' + name + ']');
    parts = {host: find('host'), off: find('off'), suggest: find('suggest'), log: find('log'), said: find('said'), form: find('form'), field: find('field'),
      ask: root.querySelector('[data-chat="ask"]'), stop: root.querySelector('[data-chat="stop"]')};
    root.addEventListener('click', clicked);
    parts.form.addEventListener('submit', event => {
      event.preventDefault();
      ask(parts.field.value);
    });
    parts.field.addEventListener('keydown', event => {
      if (event.key !== 'Enter' || event.shiftKey || event.isComposing) return;
      event.preventDefault();
      parts.form.requestSubmit();
    });
    logsPage.on('info', ready);
    logsPage.on('load', newRange);
    logsPage.on('rows', () => suggest());
  }

  // Whether the chat can be used, which host gets the question, and why not.
  function ready() {
    if (!root) return;
    const chat = logsPage.info?.chat;
    const off = !!chat && !chat.ready;
    parts.host.textContent = chat?.host ? 'Questions and excerpts of the log go to ' + chat.host + (chat.model ? ' (' + chat.model + ')' : '') +
      '. Known secrets are hidden first; that cannot catch everything.' : 'Questions go to the report model.';
    parts.off.hidden = !off;
    parts.form.hidden = off;
    parts.suggest.hidden = off;
    if (off) {
      parts.off.replaceChildren(document.createTextNode(chat.reason + ' '));
      const link = el('a', '', 'Open Settings');
      link.href = '#settings';
      parts.off.append(link);
    }
  }

  function busy(running) {
    parts.ask.disabled = running;
    parts.stop.hidden = !running;
    root.classList.toggle('chat-running', running);
  }

  function clicked(event) {
    const row = event.target.closest('[data-chat-row]');
    if (row) {
      logsPage.showRow(Number(row.dataset.chatRow));
      return;
    }
    const target = event.target.closest('[data-chat]');
    const action = target?.dataset.chat;
    if (action === 'stop') stop(current, 'Stopped. What was found so far stays.');
    else if (action === 'new') clear();
    else if (action === 'suggestion') ask(target.textContent);
    else if (action === 'open-sql') logsPage.openSql(target.closest('[data-chat-query]').dataset.chatQuery);
    else if (action === 'run-sql') runQuery(target.closest('[data-chat-query]'));
    else if (action === 'list-sql') showInList(target.closest('[data-chat-query]'));
  }

  // New chat: the conversation goes, the rows stay.
  async function clear() {
    await stop(current, 'Stopped.');
    entries = [];
    history = [];
    parts.log.replaceChildren();
    parts.said.textContent = '';
    parts.field.focus();
  }

  // A new range: a running question ends, and earlier answers stay readable
  // under a line, without links to rows that are gone.
  function newRange() {
    stop(current, NEW_RANGE);
    history = [];
    suggestedFor = -1;
    if (!entries.some(entry => !entry.earlier)) return;
    for (const entry of entries) {
      if (entry.earlier) continue;
      entry.earlier = true;
      draw(entry, true);
    }
    const line = el('li', 'chat-earlier', 'Earlier range');
    line.setAttribute('role', 'separator');
    parts.log.append(line);
  }

  // Up to four questions made from the loaded rows.
  async function suggest() {
    const state = logsDB.state;
    if (!parts || current || !state.rows || suggestedFor === state.load) return;
    suggestedFor = state.load;
    let row;
    try {
      row = (await logsDB.query("select (select group_concat(step, char(10)) from (select step from logs where event = 'step.failed' and step is not null group by step order by max(ts) desc limit 2)), " +
        "(select count(*) from logs where level in ('error', 'warn')), (select count(*) from steps), (select count(*) from logs where event like 'report.%'), " +
        "(select count(*) from logs where event = 'schedule.triggered')", {owner: 'chat', limit: 1})).rows[0];
    } catch {
      suggestedFor = -1;
      return;
    }
    const [failed, problems, steps, reports, schedules] = row;
    const questions = String(failed || '').split('\n').filter(Boolean).map(step => 'Why did ' + step.replace(/\.md$/, '') + ' fail?');
    if (!questions.length && problems) questions.push('What went wrong in this range?');
    if (steps) questions.push('Which step took the longest?');
    if (reports) questions.push('How many tokens did the reports use?');
    if (schedules) questions.push('Did the nightly run start on time?');
    parts.suggest.replaceChildren(...questions.slice(0, 4).map(text => button(text, 'suggestion', 'btn chat-suggestion')));
  }

  // ---- One question ----------------------------------------------------------

  async function ask(text) {
    const question = String(text || '').trim().slice(0, QUESTION_CHARS);
    if (!question || current) return;
    const entry = entryOf(question);
    parts.field.value = '';
    const q = {question, entry, load: logsDB.state.load, controller: new AbortController(), limits: limits(), calls: 0, lookups: 0, wrong: 0,
      spent: {calls: 0, prompt: 0, completion: 0, ms: 0}, estimated: false, work: [], results: [], ran: new Map(), shown: entry.shown, overview: '', why: ''};
    q.halted = new Promise((_, reject) => { q.halt = reject; });
    q.halted.catch(() => {});
    q.finished = new Promise(resolve => { q.done = resolve; });
    current = q;
    busy(true);
    try {
      if (!logsDB.state.rows) throw new Ended('No rows are loaded. Choose a range first.');
      await search(q);
    } catch (error) {
      if (!q.stopped) say(entry, error instanceof Ended ? error.message : 'The question ended: ' + (error.message || error));
    } finally {
      if (q.stopped) say(entry, q.stopped);
      entry.running = false;
      draw(entry, true);
      usage(q);
      current = null;
      busy(false);
      q.done();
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
      else if (q.calls >= q.limits.calls - 1) q.why = 'No calls are left. Answer from what you have, and say so.';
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
      const reply = await json(q, 'action', {lookups_left: Math.max(0, q.limits.rounds - q.lookups)});
      if (!reply.problem) return reply;
      problem = reply.problem;
      stepOf(q.entry, 'The model gave no usable action', problem);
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

  // ---- Calls to the server ---------------------------------------------------

  // The parts of a call, each within its share of the limit, from "never
  // changes" to "changes each time". share halves the results after a 413.
  function build(q, kind, extra, share) {
    const perToken = q.limits.chars_per_token;
    const chars = tokens => Math.max(0, Math.floor(tokens * perToken));
    const notes = kind === 'notes';
    const body = {kind, overview: notes ? '' : cut(q.overview, chars(TOKENS.overview)), history: notes ? '' : historyText(chars(TOKENS.history)),
      question: q.question, work: notes ? '' : workText(q, chars(TOKENS.work)), results: '', lookups_left: extra.lookups_left ?? 0,
      part: extra.part ?? 0, parts: extra.parts ?? 0, look_for: extra.look_for ?? '', spent: {...q.spent, calls: q.calls}};
    if (notes) {
      body.results = extra.results;
      return {body, ids: extra.ids || []};
    }
    const results = resultsText(q, chars(room(q, body) * share));
    body.results = results.text;
    return {body, ids: results.ids};
  }

  // The tokens left for results in a call with these parts.
  function room(q, body) {
    const perToken = q.limits.chars_per_token;
    const used = TOKENS.fixed + TOKENS.task + tokensOf(body.overview, perToken) + tokensOf(body.history, perToken) + tokensOf(body.question, perToken) + tokensOf(body.work, perToken);
    return Math.max(0, Math.min(TOKENS.results, q.limits.limit - used));
  }

  // One request to api/logs/chat. It waits its turn when another tab asks, and
  // halves the results once when the call is too long.
  async function call(q, kind, extra = {}) {
    let share = 1;
    for (let waited = 0; ;) {
      const built = build(q, kind, extra, share);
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
        q.calls--;
        if (++waited >= BUSY_TRIES) throw new Ended(BUSY);
        await until(q, sleep(BUSY_MS));
        continue;
      }
      if (response.status === 413 && share === 1 && q.calls < q.limits.calls) {
        share = 0.5;
        continue;
      }
      if (!response.ok) throw new Ended(refusal(response.status, await until(q, response.json().catch(() => ({})))));
      for (const id of built.ids) q.shown.add(id);
      return {response, started};
    }
  }

  function refusal(status, answer) {
    const error = answer.error || 'The server answered ' + status + '.';
    if (status === 413) return 'The question does not fit into one call, even with half the results. ' + error + ' Ask about less, or choose a shorter range.';
    return error;
  }

  async function json(q, kind, extra) {
    const {response, started} = await call(q, kind, extra);
    const reply = await until(q, response.json());
    spend(q, reply, started);
    return reply;
  }

  function spend(q, reply, started) {
    q.spent.prompt += reply.usage?.prompt || 0;
    q.spent.completion += reply.usage?.completion || 0;
    q.spent.ms += Math.round(performance.now() - started);
    q.estimated ||= !!reply.estimated;
  }

  // ---- The parts of a call ---------------------------------------------------

  // The overview of the loaded rows (section 9.5), made with SQL, without the model.
  async function overview(q) {
    const state = logsDB.state;
    const zone = state.range?.zone || logsPage.info?.timezone || 'UTC';
    const format = new Intl.DateTimeFormat('sv-SE', {timeZone: zone, year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hourCycle: 'h23'});
    const at = value => {
      const time = typeof value === 'number' ? value : Date.parse(value);
      return Number.isFinite(time) ? format.format(time) : '';
    };
    const hm = value => at(value).slice(11);
    const rows = sql => until(q, logsDB.query(sql, {owner: 'chat', limit: 50})).then(answer => answer.rows);
    const step = stepOf(q.entry, 'Looking over the loaded rows…');
    const levels = await rows("select level, count(*) from logs group by level order by case level when 'error' then 0 when 'warn' then 1 when 'info' then 2 else 3 end");
    const kinds = await rows('select event, count(*) n from logs group by event order by n desc, event limit 13');
    const sessions = await rows("select distinct run || '/' || step from logs where event like 'session.%' and step is not null order by 1 limit 20");
    const steps = await rows('select run, step from steps order by started, run, step limit 40');
    const runs = await rows('select run, coalesce(steps, 0), coalesce(done, 0), coalesce(failed, 0), coalesce(other, 0), started, finished from runs order by coalesce(failed, 0) > 0 desc, started desc limit 6');
    const failed = await rows("select id, step, ts, data ->> 'attempts', coalesce(data ->> 'err', message) from logs where event = 'step.failed' order by ts desc limit 4");
    let previousRun = '';
    const stepNames = steps.map(([run, name]) => {
      const text = (run === previousRun ? '…' : run) + '/' + name;
      previousRun = run;
      return text;
    });
    const open = state.range?.to === null || state.range?.to === undefined || state.range?.to === '';
    const lines = [
      'RANGE ' + at(state.range?.from) + ' to ' + (open ? 'now, open' : at(state.range.to)) + ' ' + zone + ', now ' + at(Date.now()),
      'COMPLETE ' + (state.complete ? 'yes' : 'no, loaded only up to ' + (state.moreFrom ? at(state.moreFrom) : 'where it stopped')),
      'SESSIONS LOADED ' + (sessions.map(item => item[0]).join(', ') || 'none') + '; steps in the range: ' + (stepNames.join(', ') || 'none'),
      'LEVELS ' + levels.map(([level, n]) => level + ' ' + n).join(', '),
      'EVENTS ' + kinds.slice(0, 12).map(([event, n]) => event + ' ' + n).join(', ') + (kinds.length > 12 ? ', …' : ''),
      ...runs.map(([run, total, done, bad, other, started, finished]) => 'RUNS ' + run + ': ' + total + ' steps, ' + done + ' done, ' + bad + ' failed' +
        (other ? ', ' + other + ' other' : '') + ', ' + (hm(started) || '?') + ' to ' + (finished ? hm(finished) : 'now')),
      ...failed.map(([id, name, ts, attempts, why]) => 'FAILED [#' + id + '] ' + name + ' ' + hm(ts) + (attempts ? ' after ' + attempts + ' attempts' : '') + ': ' + cut(oneLine(why), CELL_CHARS))
    ];
    for (const [id] of failed) q.shown.add(Number(id));
    step.set('Looked over ' + number(state.rows) + ' loaded rows');
    return lines.join('\n');
  }

  function historyText(chars) {
    if (!history.length) return '';
    const text = 'EARLIER QUESTIONS OF THIS RANGE\n' + history.slice(-2).map(item => 'Q: ' + oneLine(item.question) + '\nA: ' + cut(oneLine(item.answer), EARLIER_ANSWER_CHARS)).join('\n');
    return cut(text, chars);
  }

  // One line per lookup, "- action target: result in short", and what the model
  // learned from it. When full, the oldest lookups lose their query.
  function workText(q, chars) {
    const shortened = q.work.map(() => false);
    const text = () => [...q.work.map((item, i) => (shortened[i] ? item.short : item.line) + (item.learned ? '\n  learned: ' + cut(item.learned, 300) : '')),
      ...(q.why ? ['STOP: ' + q.why] : [])].join('\n');
    for (let i = 0; i < q.work.length && text().length > chars; i++) shortened[i] = true;
    const all = text();
    return all.length <= chars ? all : '(earlier lookups left out)\n' + all.slice(all.length - chars + 30).replace(/^[^\n]*\n/, '');
  }

  // The last result, and the one before if it fits whole.
  function resultsText(q, chars) {
    const [last, before] = [q.results[q.results.length - 1], q.results[q.results.length - 2]];
    if (!last) return {text: '', ids: []};
    const first = last.render(chars);
    if (!before) return first;
    const whole = before.render(Infinity);
    return first.text.length + 2 + whole.text.length <= chars ? {text: first.text + '\n\n' + whole.text, ids: [...first.ids, ...whole.ids]} : first;
  }

  // A result as a table: a title, a header and one line per row, columns
  // separated by " | ". Cells are cut, empty columns left out, and equal
  // neighbouring rows become one row with a count.
  function tableResult(title, columns, rows, more) {
    const cell = value => value === null || value === undefined ? '' : value instanceof Uint8Array ? '[' + value.length + ' bytes]' :
      cut(oneLine(value), CELL_CHARS).replace(/\|/g, '\\|');
    const texts = rows.map(row => row.map(cell));
    const keep = columns.map((_, i) => texts.some(row => row[i] !== ''));
    const empty = columns.filter((_, i) => !keep[i]);
    const names = columns.filter((_, i) => keep[i]);
    const lines = [];
    for (const row of texts.map(row => row.filter((_, i) => keep[i]))) {
      const previous = lines[lines.length - 1];
      if (previous && previous.cells.join('\u0000') === row.join('\u0000')) previous.count++;
      else lines.push({cells: row, count: 1});
    }
    const repeated = lines.some(line => line.count > 1);
    const head = [...names, ...(repeated ? ['same_rows'] : [])].join(' | ');
    const idColumn = names.indexOf('id');
    const total = number(lines.length) + (more ? '+' : '');
    const label = n => 'RESULT ' + title + ': ' + (lines.length ? (n ? 'rows 1-' + n + ' of ' + total : 'no rows fit, ' + total + ' found') : 'no rows') +
      (empty.length && lines.length ? '; empty columns left out: ' + empty.join(', ') : '');
    return {
      render(chars) {
        const shown = [];
        const ids = [];
        let size = label(lines.length).length + head.length + 1;
        for (const line of lines) {
          const text = [...line.cells, ...(repeated ? [String(line.count)] : [])].join(' | ');
          if (size + text.length + 1 > chars) break;
          size += text.length + 1;
          shown.push(text);
          if (idColumn >= 0 && /^\d+$/.test(line.cells[idColumn])) ids.push(Number(line.cells[idColumn]));
        }
        const all = [label(shown.length)];
        if (shown.length) all.push(head, ...shown);
        return {text: cut(all.join('\n'), chars), ids};
      }
    };
  }

  const textResult = (text, ids = []) => ({render: chars => ({text: cut(text, chars), ids: chars >= text.length ? ids : []})});

  // ---- The actions -----------------------------------------------------------

  async function lookup(q, sql) {
    const text = String(sql || '').trim();
    const step = stepOf(q.entry, 'Running SQL…', text);
    if (!text) return wrong(q, step, text, 'The action sql needs a query in "sql".');
    const key = text + '\u0000' + logsDB.state.rows;
    if (q.ran.has(key)) {
      step.set('Did not run the same query again');
      q.work.push({line: '- sql ' + oneLine(text) + ': not run again, the same as before', short: '- sql (the same query again): not run'});
      q.results.push(textResult('RESULT sql: not run again. You ran this query before and no rows came since. It gave ' + q.ran.get(key) + '.'));
      return;
    }
    try {
      const answer = await until(q, logsDB.query(text, {owner: 'chat', limit: LOOKUP_ROWS}));
      q.wrong = 0;
      const count = number(answer.rows.length) + (answer.more ? '+' : '');
      q.ran.set(key, count + ' rows');
      step.set('Ran SQL: ' + count + (answer.rows.length === 1 ? ' row' : ' rows'));
      step.add(tableOf(answer.columns, answer.rows.slice(0, SHOWN_ROWS), answer.rows.length > SHOWN_ROWS ? 'The first ' + SHOWN_ROWS + ' of ' + count + ' rows' : ''));
      q.work.push({line: '- sql ' + oneLine(text) + ': ' + count + ' rows', short: '- sql (query left out): ' + count + ' rows'});
      q.results.push(tableResult('sql', answer.columns, answer.rows, answer.more));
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
    q.work.push({line: '- sql ' + oneLine(sql) + ': error: ' + oneLine(message), short: '- sql (query left out): error'});
    q.results.push(textResult('RESULT sql: error: ' + message + '\nThe tables are:\n' + TABLES));
  }

  async function read(q, target) {
    const match = /^#?(\d+)(?:\/(\d+))?$/.exec(String(target || '').trim());
    const step = stepOf(q.entry, 'Reading row ' + oneLine(target) + '…');
    const result = (line, text, ids) => {
      q.work.push({line, short: line});
      q.results.push(textResult(text, ids));
    };
    if (!match) {
      step.set('Could not read ' + oneLine(target));
      return result('- read ' + oneLine(target) + ': not a row id', 'RESULT read: "' + oneLine(target) + '" is not a row id such as 1204 or 1204/2.');
    }
    const id = Number(match[1]);
    const part = Math.max(1, Number(match[2] || 1));
    const row = await until(q, logsDB.row(id));
    if (!row) {
      step.set('Row ' + id + ' is not loaded');
      return result('- read ' + id + ': no such row', 'RESULT read ' + id + ': there is no row ' + id + ' in the loaded range.');
    }
    const size = Math.max(200, Math.min(READ_CHARS, Math.floor(room(q, build(q, 'action', {}, 1).body) * q.limits.chars_per_token) - 200));
    let text = '';
    let total = 0;
    try {
      const response = await until(q, fetch('api/logs/raw?' + new URLSearchParams({ref: row.ref, view: 'text', offset: String((part - 1) * size), length: String(size)}),
        {signal: q.controller.signal, cache: 'no-store'}));
      if (!response.ok) throw new Error('The full text is not there: ' + response.status);
      const answer = await until(q, response.json());
      text = String(answer.text ?? '');
      total = Number(answer.total) || text.length;
    } catch (error) {
      alive(q);
      const whole = row.message + '\n' + JSON.stringify(row.data ?? {});
      text = whole.slice((part - 1) * size, part * size);
      total = whole.length;
    }
    const count = Math.max(1, Math.ceil(total / size));
    step.set('Read row ' + id + (count > 1 ? ', part ' + part + ' of ' + count : ''));
    step.add(el('pre', 'chat-code', cut(text, 2000)));
    result('- read ' + id + (part > 1 ? '/' + part : '') + ': part ' + part + ' of ' + count,
      'RESULT read ' + id + ': part ' + part + ' of ' + count + ', ' + row.time + ' ' + row.event + (row.step ? ' ' + row.step : '') + '\n' + text, [id]);
  }

  async function loadStep(q, target) {
    const [run, ...rest] = String(target || '').trim().split('/');
    const name = rest.join('/');
    const step = stepOf(q.entry, 'Adding the session of ' + oneLine(name || target) + '…');
    const result = (line, value) => {
      q.work.push({line, short: line});
      q.results.push(value);
    };
    const known = run && name ? (await until(q, logsDB.query('select session from steps where run = ' + literal(run) + ' and step = ' + literal(name), {owner: 'chat', limit: 1}))).rows : [];
    if (!known.length) {
      step.set('No step ' + oneLine(target) + ' in the range');
      return result('- load ' + oneLine(target) + ': not a step of the range', textResult('RESULT load: ' + oneLine(target) + ' is not run/step of a step in the loaded range. The overview names the steps.'));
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
    } else if (state.rows >= MOST_ROWS) {
      note = ', not added: the page holds the most rows it can';
    } else {
      const added = await until(q, logsPage.addStep(run, name));
      rows = added.rows || 0;
      counts = Object.entries(added.events || {}).sort((a, b) => b[1] - a[1]);
      note = (added.session && added.session !== 'kept' ? ', session ' + added.session : '') + (added.reason === 'limit' ? ', stopped at the limit of the page' : '');
    }
    step.set('Added the session of ' + name.replace(/\.md$/, '') + ': ' + number(rows) + ' rows' + note);
    result('- load ' + run + '/' + name + ': ' + number(rows) + ' rows' + note, tableResult('load ' + run + '/' + name + ', ' + number(rows) + ' rows' + note, ['event', 'rows'], counts, false));
  }

  // Many rows read by the model in parts, each a notes call of its own.
  async function scan(q, sql, question) {
    const text = String(sql || '').trim();
    const lookFor = oneLine(question) || q.question;
    const step = stepOf(q.entry, 'Scanning rows…', text);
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
      const line = [id, time, event, name || '', cut(oneLine(message), SCAN_ROW_CHARS), cut(oneLine(data), SCAN_ROW_CHARS / 2)].join(' | ');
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
      step.set('Scanning rows, part ' + (i + 1) + ' of ' + parts.length + '…');
      const reply = await json(q, 'notes', {results: part.lines.join('\n'), ids: part.ids, part: i + 1, parts: parts.length, look_for: lookFor});
      notes.push('part ' + (i + 1) + ': ' + oneLine(reply.text || 'nothing'));
      done += part.ids.length;
    }
    const unread = ids.length - done;
    step.set('Scanned ' + number(done) + ' rows' + (unread ? ', ' + number(unread) + ' not read' : ''));
    if (notes.length) step.add(el('pre', 'chat-code', notes.join('\n')));
    q.work.push({line: '- scan ' + oneLine(text) + ': ' + number(done) + ' of ' + number(ids.length) + ' rows read', short: '- scan (query left out): ' + number(done) + ' rows read'});
    q.results.push(textResult('RESULT scan for "' + lookFor + '": ' + number(done) + ' rows read in ' + parts.length + ' parts, ' + number(unread) + ' not read\n' + notes.join('\n')));
  }

  // The answer, word by word. What arrived stays when it stops early.
  async function answer(q) {
    const entry = q.entry;
    const {response, started} = await call(q, 'answer');
    const reader = response.body.getReader();
    const decoder = new TextDecoder();
    let held = '';
    let end = null;
    let problem = '';
    entry.running = true;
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
          if (typeof item.text === 'string') {
            entry.text += item.text;
            draw(entry);
          } else if (item.end) end = item;
          else if (item.error) problem = item.error;
        }
      }
    } catch (error) {
      alive(q);
      problem = 'The answer stopped early: the connection to NightAgent broke off.';
    }
    spend(q, end || {}, started);
    if (!end && !problem) problem = 'The answer stopped early: the connection to NightAgent broke off.';
    entry.running = false;
    draw(entry, true);
    if (problem) say(entry, problem);
    else history.push({question: q.question, answer: entry.text});
    parts.said.textContent = entry.text;
    await recommend(entry);
  }

  // ---- What the chat shows ---------------------------------------------------

  function entryOf(question) {
    const item = el('li', 'chat-entry');
    const steps = el('ol', 'chat-steps');
    steps.setAttribute('aria-label', 'What the model looked up');
    const answer = el('div', 'chat-answer');
    const queries = el('div', 'chat-queries');
    const problem = el('p', 'chat-problem');
    problem.setAttribute('role', 'status');
    problem.hidden = true;
    const foot = el('p', 'chat-usage subtle');
    item.append(el('p', 'chat-question', question), steps, answer, queries, problem, foot);
    parts.log.append(item);
    const entry = {item, steps, answer, queries, problem, foot, text: '', shown: new Set(), earlier: false, running: false, frame: 0};
    entries.push(entry);
    return entry;
  }

  function stepOf(entry, summary, sql) {
    const item = el('li', 'chat-step');
    const details = el('details');
    const title = el('summary', '', summary);
    details.append(title);
    if (sql) details.append(el('pre', 'chat-code', sql));
    item.append(details);
    entry.steps.append(item);
    return {set: text => { title.textContent = text; }, add: node => node && details.append(node)};
  }

  function say(entry, text) {
    entry.problem.textContent = text;
    entry.problem.hidden = false;
  }

  function usage(q) {
    const tokens = q.spent.prompt + q.spent.completion;
    q.entry.foot.textContent = number(q.lookups) + (q.lookups === 1 ? ' lookup, ' : ' lookups, ') + number(q.calls) + (q.calls === 1 ? ' call, ' : ' calls, ') +
      number(tokens) + ' tokens' + (q.estimated ? '. Token counts are estimated' : '');
  }

  function tableOf(columns, rows, caption) {
    if (!columns.length) return null;
    const wrap = el('div', 'chat-table');
    const table = el('table');
    if (caption) table.append(el('caption', '', caption));
    const head = el('tr');
    for (const name of columns) head.append(el('th', '', name));
    table.append(el('thead'), el('tbody'));
    table.tHead.append(head);
    for (const row of rows) {
      const line = el('tr');
      for (const value of row) line.append(el('td', '', value === null || value === undefined ? '' : cut(String(value), 300)));
      table.tBodies[0].append(line);
    }
    wrap.append(table);
    return wrap;
  }

  // Draws the answer from its text, at most once per frame while it streams.
  function draw(entry, now) {
    if (entry.running && !now) {
      if (!entry.frame) entry.frame = requestAnimationFrame(() => { entry.frame = 0; draw(entry, true); });
      return;
    }
    entry.answer.setAttribute('aria-busy', String(entry.running));
    entry.answer.replaceChildren(...blocks(entry.text, (id, text) => rowLink(entry, id, text)));
  }

  // A row number becomes a link only if the model was shown that row in this load.
  function rowLink(entry, id, text) {
    if (entry.earlier) return document.createTextNode(text);
    if (entry.shown.has(id)) {
      const link = el('button', 'chat-row', '#' + id);
      link.type = 'button';
      link.dataset.chatRow = String(id);
      link.setAttribute('aria-label', 'Open row ' + id);
      return link;
    }
    const plain = el('span', 'chat-unchecked', '#' + id);
    plain.title = 'The model was not shown this row, so it is not checked';
    plain.append(el('small', '', ' (not checked)'));
    return plain;
  }

  // The renderer of answers: paragraphs, lists, bold, code and tables. Anything
  // else, links, images and HTML among them, stays text.
  function blocks(text, link) {
    const lines = String(text).replace(/\r/g, '').split('\n');
    const bullet = /^\s*([-*+]|\d+[.)])\s+/;
    const fence = /^\s*```/;
    const table = /^\s*\|/;
    const nodes = [];
    for (let i = 0; i < lines.length;) {
      const line = lines[i];
      if (!line.trim()) {
        i++;
      } else if (fence.test(line)) {
        const code = [];
        for (i++; i < lines.length && !fence.test(lines[i]); i++) code.push(lines[i]);
        i++;
        const pre = el('pre', 'chat-code');
        pre.append(el('code', '', code.join('\n')));
        nodes.push(pre);
      } else if (table.test(line)) {
        const rows = [];
        while (i < lines.length && table.test(lines[i])) rows.push(lines[i++]);
        nodes.push(tableBlock(rows, link));
      } else if (bullet.test(line)) {
        const list = el(/^\s*\d/.test(line) ? 'ol' : 'ul');
        for (; i < lines.length && bullet.test(lines[i]); i++) {
          const item = el('li');
          item.append(...inline(lines[i].replace(bullet, ''), link));
          list.append(item);
        }
        nodes.push(list);
      } else {
        const words = [];
        while (i < lines.length && lines[i].trim() && !fence.test(lines[i]) && !table.test(lines[i]) && !bullet.test(lines[i])) words.push(lines[i++].replace(/^\s*#{1,6}\s+/, '').trim());
        const paragraph = el('p');
        paragraph.append(...inline(words.join(' '), link));
        nodes.push(paragraph);
      }
    }
    return nodes;
  }

  function tableBlock(lines, link) {
    const cells = line => line.trim().replace(/^\|/, '').replace(/\|$/, '').split('|').map(cell => cell.trim());
    const rule = row => row.every(cell => /^:?-+:?$/.test(cell));
    const rows = lines.map(cells);
    const header = rows.length > 1 && rule(rows[1]) ? rows[0] : null;
    const wrap = el('div', 'chat-table');
    const table = el('table');
    const add = (row, tag, parent) => {
      const line = el('tr');
      for (const value of row) {
        const cell = el(tag);
        cell.append(...inline(value, link));
        line.append(cell);
      }
      parent.append(line);
    };
    if (header) {
      table.append(el('thead'));
      add(header, 'th', table.tHead);
    }
    const body = el('tbody');
    for (const row of rows.slice(header ? 2 : 0)) if (!rule(row)) add(row, 'td', body);
    table.append(body);
    wrap.append(table);
    return wrap;
  }

  function inline(text, link) {
    const nodes = [];
    let at = 0;
    for (const match of text.matchAll(/`([^`]+)`|\*\*(.+?)\*\*|\[?#(\d+)\]?/g)) {
      if (match.index > at) nodes.push(document.createTextNode(text.slice(at, match.index)));
      if (match[1] !== undefined) nodes.push(el('code', '', match[1]));
      else if (match[2] !== undefined) {
        const strong = el('strong');
        strong.append(...inline(match[2], link));
        nodes.push(strong);
      } else nodes.push(link(Number(match[3]), match[0]));
      at = match.index + match[0].length;
    }
    if (at < text.length) nodes.push(document.createTextNode(text.slice(at)));
    return nodes;
  }

  // Queries that the answer recommends, checked by SQLite before they are shown.
  async function recommend(entry) {
    const found = [...entry.text.matchAll(/```[ \t]*sql[ \t]*\n([\s\S]*?)```/gi)].map(match => match[1].trim()).filter(Boolean).slice(0, QUERIES);
    for (const sql of found) {
      const box = el('div', 'chat-query');
      box.dataset.chatQuery = sql;
      box.append(el('pre', 'chat-code', sql));
      const problem = await logsDB.check(sql).catch(error => ({message: error.message}));
      if (problem) box.append(el('p', 'chat-problem', 'This query has an error: ' + problem.message));
      const actions = el('div', 'chat-buttons');
      actions.append(button('Open in editor', 'open-sql'), button('Run', 'run-sql'), button('Show in list', 'list-sql'));
      box.append(actions);
      entry.queries.append(box);
    }
  }

  // Run: the first rows of a recommended query, in the chat.
  async function runQuery(box) {
    box.querySelector('.chat-table, .chat-result')?.remove();
    try {
      const answer = await logsDB.query(box.dataset.chatQuery, {owner: 'sql', limit: SHOWN_ROWS});
      box.append(tableOf(answer.columns, answer.rows, number(answer.rows.length) + (answer.more ? '+' : '') + ' rows, ' + answer.ms + ' ms') || el('p', 'chat-result subtle', 'No rows.'));
    } catch (error) {
      box.append(el('p', 'chat-result chat-problem', error.message));
    }
  }

  // Show in list: the list shows the rows of the query, because the operator asked.
  async function showInList(box) {
    box.querySelector('.chat-result')?.remove();
    try {
      await logsPage.setFilter({sql: box.dataset.chatQuery});
      frame?.querySelector('[data-log-tab="list"]')?.click();
    } catch (error) {
      box.append(el('p', 'chat-result chat-problem', error.message));
    }
  }

  logsPage.register('ask', {
    open(element, logsFrame) {
      if (!root) panel();
      frame = logsFrame;
      if (root.parentNode !== element) element.replaceChildren(root);
      ready();
      suggest();
    },
    show({text} = {}) {
      if (!root) return;
      parts.field.value = String(text || '').slice(0, QUESTION_CHARS);
      parts.field.focus();
    },
    stop: () => stop(current, NEW_RANGE)
  });
})();
