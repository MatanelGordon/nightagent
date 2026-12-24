'use strict';

// What logs-db.js uses that holds no state of its own, in logsDBParts: times as
// the server takes them, the address of a range request, the SQL of a filter (the
// view of the list and the text of Show as SQL), and what an added read changes in
// what the page says is loaded (specification F3, G4); and how the bytes of a
// range become blocks for SQLite; and one part of a row's full text.
(() => {
  const BLOCK_BYTES = 1024 * 1024;
  const NOT_OURS = 'Something in front of NightAgent answered instead, such as a sign-in page.';
  const timeOf = value => value === null || value === undefined || value === '' ? NaN : value instanceof Date ? value.getTime() : typeof value === 'number' ? value : Date.parse(value);
  const isoOf = value => typeof value === 'string' && Number.isNaN(Date.parse(value)) ? value : new Date(timeOf(value)).toISOString();
  const sourceOf = ref => ref.startsWith('a:') ? 'app' : ref.slice(2).split(':').slice(0, -2).join(':');

  function chosen(sources) {
    return {app: !!sources.app, ui: !!sources.ui, steps: [...new Set(sources.steps || [])], allSteps: !!sources.allSteps};
  }

  // Whether a read of these sources goes on with every source of the range, as
  // Continue and Follow do, or with some only, as an added session does.
  const coversRange = (sources, range) => (sources.app || !range.app) && (sources.ui || !range.ui) && (sources.allSteps || !range.allSteps && (range.steps || []).every(step => sources.steps.includes(step)));

  function rangeQuery(range, sources, after, limits) {
    const query = new URLSearchParams();
    query.set('from', isoOf(range.from));
    if (range.to !== null && range.to !== undefined && range.to !== '') query.set('to', isoOf(range.to));
    if (sources.app) query.set('app', '1');
    if (sources.ui) query.set('ui', '1');
    if (sources.allSteps) query.set('steps', 'all');
    for (const step of sources.steps) query.append('step', step);
    for (const ref of after) query.append('after', ref);
    if (limits) {
      query.set('max_rows', String(limits.rows));
      query.set('max_bytes', String(limits.bytes));
    }
    return query.toString();
  }

  // The range of Load from: from where the rows go on, a range of its own.
  function rangeFrom(range, moreFrom) {
    const from = timeOf(moreFrom);
    return Number.isFinite(from) ? {...range, from, preset: 'custom'} : range;
  }

  // Cuts what arrives into blocks of about 1 MB at a line end. What is held when
  // the reading ends, breaks off or is stopped goes in too, up to its last whole
  // line: a line without its end was cut off and is left out. going() says
  // whether the load is still the one read; replaced() is the error when not.
  async function readBlocks(reader, insert, {going, replaced, signal}) {
    let held = [];
    let size = 0;
    try {
      for (;;) {
        const {done, value} = await reader.read();
        if (done) break;
        if (!going()) throw replaced();
        held.push(value);
        size += value.length;
        const cut = value.lastIndexOf(10);
        if (size < BLOCK_BYTES || cut < 0) continue;
        insert(new Blob([...held.slice(0, -1), value.subarray(0, cut + 1)]));
        held = [value.subarray(cut + 1)];
        size = held[0].length;
      }
    } finally {
      const at = held.findLastIndex(chunk => chunk.includes(10));
      if (at >= 0 && going() && signal.reason !== 'memory') insert(new Blob([...held.slice(0, at), held[at].subarray(0, held[at].lastIndexOf(10) + 1)]));
    }
  }

  // What is loaded after a read of some sources only, such as a session, that
  // brought rows: the load stays as complete as it was, and a read that did not
  // end adds its gap. Where both have a gap, the earlier one counts; at the limit
  // of the page only Load from goes on.
  function joined(state, result) {
    const was = {complete: state.complete, moreFrom: state.moreFrom, reason: state.reason, message: state.message};
    if (!result.reason) return was;
    const now = {complete: false, moreFrom: result.moreFrom, reason: result.reason, message: result.message};
    if (was.complete) return now;
    const earlier = timeOf(now.moreFrom) < timeOf(was.moreFrom) ? now : was;
    const reason = [was.reason, now.reason].includes('limit') ? 'limit' : earlier.reason;
    return {complete: false, moreFrom: earlier.moreFrom || was.moreFrom || now.moreFrom, reason, message: earlier.message};
  }

  // The sessions added only in part, after a read (mode as in settle): a read of
  // every source that ends complete leaves none; a session read that did not end
  // makes its sessions partial until a read of them ends.
  function partialAfter(partial, steps, mode, reason, complete) {
    if (mode === 'whole') return complete ? [] : partial;
    if (mode !== 'part') return partial;
    const others = partial.filter(source => !steps.includes(source));
    return reason ? [...others, ...steps] : others;
  }

  // One part of the full text or the original line of a session row, from
  // api/logs/raw → {text, next, total}. An answer that is not NightAgent's, such as
  // the sign-in page of a proxy in front of it, fails like a refusal. An error has
  // short, the status or a few words, for a line that has little room.
  async function rawPart({ref, view, offset, length}, signal) {
    const response = await fetch('api/logs/raw?' + new URLSearchParams({ref, view, offset: String(offset), length: String(length)}), {signal, cache: 'no-store'});
    const answer = await response.json().catch(() => null);
    const failed = (message, short) => Object.assign(new Error(message), {status: response.status, short});
    if (response.status === 404) throw failed('The file of this row has been removed.', '404');
    if (!response.ok) throw failed(answer?.error || 'The server answered ' + response.status + '.', String(response.status));
    if (typeof answer?.text !== 'string' || !Number.isFinite(answer.next) || !Number.isFinite(answer.total)) throw failed(NOT_OURS, "not NightAgent's answer");
    return answer;
  }

  // ---- The SQL of a filter ----------------------------------------------------

  function literal(value) {
    return "'" + String(value).replace(/'/g, "''").replace(/\0/g, "' || char(0) || '") + "'";
  }

  // The conditions of a filter as SQL. The same text is the view of the list and
  // what Show as SQL shows, so both give the same rows.
  function conditions(wanted = {}) {
    const parts = [];
    const list = values => values.map(literal).join(', ');
    if (wanted.levels?.length) parts.push('level in (' + list(wanted.levels) + ')');
    if (wanted.events?.length) parts.push('event in (' + list(wanted.events) + ')');
    for (const key of ['run', 'step', 'schedule']) if (wanted[key]) parts.push(key + ' = ' + literal(wanted[key]));
    const from = timeOf(wanted.from);
    const to = timeOf(wanted.to);
    if (Number.isFinite(from)) parts.push('ts >= ' + Math.floor(from));
    if (Number.isFinite(to)) parts.push('ts < ' + Math.ceil(to));
    if (wanted.text) parts.push("instr(lower(message || char(10) || event || char(10) || coalesce(step, '') || char(10) || data), lower(" + literal(wanted.text) + ')) > 0');
    return parts;
  }

  const viewOf = wanted => ({where: conditions(wanted).join(' and ') || '1', sql: wanted.sql ? String(wanted.sql) : ''});

  // The statement without what may follow it: semicolons, spaces and comments,
  // which the worker's guard allows. Strings, quoted names and comments are read
  // as SQLite reads them, so a -- or ; inside them stays.
  function statementOf(sql) {
    const text = String(sql);
    let end = 0;
    for (let i = 0; i < text.length;) {
      const two = text.slice(i, i + 2);
      if (two === '--') i = text.includes('\n', i) ? text.indexOf('\n', i) + 1 : text.length;
      else if (two === '/*') i = text.includes('*/', i + 2) ? text.indexOf('*/', i + 2) + 2 : text.length;
      else if (/\s|;/.test(text[i])) i++;
      else {
        const close = {"'": "'", '"': '"', '`': '`', '[': ']'}[text[i]];
        i = close ? (text.indexOf(close, i + 1) + 1 || text.length) : i + 1;
        end = i;
      }
    }
    return text.slice(0, end).trim();
  }

  function sqlOf(wanted = {}) {
    const parts = conditions(wanted);
    if (wanted.sql) parts.push('id in (select id from (\n' + statementOf(wanted.sql) + '\n))');
    return 'select * from logs' + (parts.length ? '\nwhere ' + parts.join('\n  and ') : '') + '\norder by ts, id';
  }

  window.logsDBParts = Object.freeze({timeOf, isoOf, sourceOf, chosen, coversRange, rangeQuery, rangeFrom, readBlocks, joined, partialAfter, rawPart, viewOf, sqlOf});
})();
