'use strict';

// The text parts of one call of the chat (specification, sections 9.3 and 9.5;
// plan.md, Amendments, "text parts of a chat call"), each cut to its share of
// the limit and ordered from "never changes" to "changes each time". Only text:
// logs-chat-loop.js runs the queries and the calls.
//
// The four files of the chat share one global, logsChatParts, and nothing else:
// logs-chat-budget.js (budget), logs-chat-render.js (render), logs-chat-loop.js
// (loop) and logs-chat.js, the panel, loaded in this order.
(() => {
  // Limits of section 9.3, in tokens.
  const TOKENS = {fixed: 1600, overview: 600, history: 800, question: 500, work: 1000, task: 200, results: 4000, scan: 3500};
  const QUESTION_CHARS = 1500;
  const CELL_CHARS = 160; // of one cell that the model gets
  const EARLIER_ANSWER_CHARS = 1200;

  const encoder = new TextEncoder();
  const number = n => Number(n || 0).toLocaleString('en-US');
  const cut = (text, chars) => text.length <= chars ? text : text.slice(0, Math.max(0, chars - 1)) + '…';
  const oneLine = text => String(text ?? '').replace(/\s*\n\s*/g, ' ↵ ').trim();
  const tokensOf = (text, perToken) => Math.ceil(encoder.encode(text).length / perToken);

  // The overview of section 9.5 from what the loop found with SQL. Runs with a
  // failed step come first.
  function overviewText(state, zone, {levels, kinds, sessions, steps, runs, failed}) {
    const format = new Intl.DateTimeFormat('sv-SE', {timeZone: zone, year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hourCycle: 'h23'});
    const at = value => {
      const time = typeof value === 'number' ? value : Date.parse(value);
      return Number.isFinite(time) ? format.format(time) : '';
    };
    const hm = value => at(value).slice(11);
    let previousRun = '';
    const stepNames = steps.map(([run, name]) => {
      const text = (run === previousRun ? '…' : run) + '/' + name;
      previousRun = run;
      return text;
    });
    const open = state.range?.to === null || state.range?.to === undefined || state.range?.to === '';
    return [
      'RANGE ' + at(state.range?.from) + ' to ' + (open ? 'now, open' : at(state.range.to)) + ' ' + zone + ', now ' + at(Date.now()),
      'COMPLETE ' + (state.complete ? 'yes' : 'no, loaded only up to ' + (state.moreFrom ? at(state.moreFrom) : 'where it stopped')),
      'SESSIONS LOADED ' + (sessions.map(item => item[0]).join(', ') || 'none') + '; steps in the range: ' + (stepNames.join(', ') || 'none'),
      'LEVELS ' + levels.map(([level, n]) => level + ' ' + n).join(', '),
      'EVENTS ' + kinds.slice(0, 12).map(([event, n]) => event + ' ' + n).join(', ') + (kinds.length > 12 ? ', …' : ''),
      ...runs.map(([run, total, done, bad, other, started, finished]) => 'RUNS ' + run + ': ' + total + ' steps, ' + done + ' done, ' + bad + ' failed' +
        (other ? ', ' + other + ' other' : '') + ', ' + (hm(started) || '?') + ' to ' + (finished ? hm(finished) : 'now')),
      ...failed.map(([id, name, ts, attempts, why]) => 'FAILED [#' + id + '] ' + name + ' ' + hm(ts) + (attempts ? ' after ' + attempts + ' attempts' : '') + ': ' + cut(oneLine(why), CELL_CHARS))
    ].join('\n');
  }

  // The last two questions and answers of this load, shortened.
  function historyText(history, chars) {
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
  // neighbouring rows become one row with a count. render(chars) gives the text
  // that fits and the ids of the rows in it, which the model is then shown.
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

  // The parts of a call. share halves the results after a 413.
  function build(q, kind, extra, share) {
    const perToken = q.limits.chars_per_token;
    const chars = tokens => Math.max(0, Math.floor(tokens * perToken));
    const notes = kind === 'notes';
    const body = {kind, overview: notes ? '' : cut(q.overview, chars(TOKENS.overview)), history: notes ? '' : historyText(q.history, chars(TOKENS.history)),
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

  window.logsChatParts = Object.freeze({...window.logsChatParts, budget: Object.freeze({
    TOKENS, QUESTION_CHARS, number, cut, oneLine, tokensOf, overviewText, tableResult, textResult, build, room
  })});
})();
