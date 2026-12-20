'use strict';

// The details of a row of the Logs list (specification F1, F2, F4): what the event
// means, every field, the hint, what happened to the step's session, and the
// buttons: Only this event, run or step, Around this moment, Full text and Raw
// line, Copy as JSON, Ask about this, Open step, Failed commands of this step and
// Load the whole step. On a phone they cover the list, with Back. Part of
// logsListParts; see logs-list-common.js. Log text goes into the page as text.
(() => {
  const {PHONE, el, button, number, literal, stepName, tidy, when, registry} = logsListParts.common;
  const MINUTE = 60 * 1000;
  const AROUND_MS = 2 * MINUTE;
  const LAST_ROWS = 20; // of a session in which no command failed
  const RAW_LENGTH = 6000;
  const FAILED_OFFERED = ['step.failed', 'step.retrying', 'step.waiting'];

  // list: {filter(), setFilter(next), said(text, buttons, key), goTo(place, focus),
  // active(), count(), markSelected(id)}.
  function create(list) {
    let selected = null; // the row whose details are open
    const section = el('section', {class: 'logs-details', 'aria-label': 'Details of the row', tabindex: '-1', hidden: true, onkeydown: event => {
      if (event.key !== 'Escape') return;
      event.preventDefault();
      event.stopPropagation();
      close();
    }});

    async function open(row) {
      if (!row) return;
      selected = row;
      list.markSelected(row.id);
      section.replaceChildren(...details(row));
      section.hidden = false;
      if (PHONE.matches) section.querySelector('.logs-back').focus();
      else section.scrollIntoView?.({block: 'nearest'});
      hidden(row);
      const info = await stepOf(row);
      if (selected !== row || !info) return;
      section.querySelector('.logs-step-said')?.replaceChildren(...stepSaid(row, info));
    }

    function close(focus = true) {
      if (!selected) return;
      selected = null;
      section.hidden = true;
      section.replaceChildren();
      list.markSelected(null);
      if (focus) list.goTo(list.active(), true);
    }

    // The open row may be hidden by the filter; the details then say so.
    async function hidden(row) {
      const place = await logsDB.place(row.id).catch(() => -1);
      const line = section.querySelector('.logs-hidden');
      if (!line || selected !== row) return;
      line.replaceChildren(...(place < 0 ? [el('span', {}, 'The current filter hides this row.'), button('Clear filters', () => list.setFilter({}))] : []));
      line.hidden = place >= 0;
    }

    function details(row) {
      const event = registry().get(row.event);
      const data = row.data && typeof row.data === 'object' ? row.data : {};
      const session = String(row.ref || '').startsWith('s:');
      const meanings = new Map((event?.fields || []).map(field => [field.name, field.meaning]));
      const facts = [['Time', row.time + (row.exact === 0 ? ' (estimated)' : '')], ['Level', row.level], ['Event', row.event], ['Run', row.run], ['Step', row.step],
        ['Schedule', row.schedule], ['Written by', row.src], ['Repeats', row.repeats ? number(1 + row.repeats) + ' times' : ''], ['Row', '#' + row.id]];
      const table = el('dl', {class: 'meta'});
      for (const [name, value] of facts) if (value) table.append(el('dt', {}, name), el('dd', {}, String(value)));
      for (const [name, value] of Object.entries(data)) {
        const shown = Array.isArray(value) ? el('pre', {}, value.map(String).join('\n')) : value !== null && typeof value === 'object' ? el('pre', {}, JSON.stringify(value, null, 2)) : String(value);
        table.append(el('dt', {title: meanings.get(name) || null}, name), el('dd', {}, shown));
      }
      const hint = hintOf(event, data);
      const steps = row.run && row.step;
      const parts = [
        el('div', {class: 'logs-details-bar'}, el('button', {type: 'button', class: 'btn logs-back', onclick: () => close()}, '← Back'),
          el('h2', {}, row.event + ' · ' + (row.exact === 0 ? '≈ ' : '') + row.time.slice(11)),
          el('button', {type: 'button', class: 'logs-close', 'aria-label': 'Close details', onclick: () => close()}, '×')),
        el('p', {class: 'logs-hidden logs-said', hidden: true}),
        event?.meaning ? el('p', {}, event.meaning) : null,
        row.event === 'session.tool_failed' && data.input ? el('p', {}, 'The command: ', el('code', {}, String(data.input))) : null,
        el('p', {}, row.message),
        row.exact === 0 ? el('p', {class: 'logs-said'}, '≈ The time of this row is estimated. Its session line has no time of its own, because it was written before NightAgent kept times, or the .times file of the step is missing or damaged. It is placed between the start of its attempt and the next line with a time.') : null,
        hint ? el('p', {class: 'logs-hint'}, 'What to do: ' + hint) : null,
        steps ? el('div', {class: 'logs-step-said'}) : null,
        table,
        el('div', {class: 'actions'},
          button('Only this event', () => narrow({...list.filter(), events: [row.event]})),
          row.run ? button('Only this run', () => narrow({...list.filter(), run: row.run, step: ''})) : null,
          steps ? button('Only this step', () => narrow({...list.filter(), run: row.run, step: row.step})) : null,
          button('Around this moment', () => narrow({from: row.ts - AROUND_MS, to: row.ts + AROUND_MS + 1})),
          session ? button('Full text', () => raw(row, 'text', 0)) : null,
          session ? button('Raw line', () => raw(row, 'line', 0)) : null,
          button('Copy as JSON', () => copy(row)),
          button('Ask about this', () => {
            if (PHONE.matches) close(false);
            logsPage.ask('What happened in row #' + row.id + ' (' + row.event + (row.step ? ' of ' + stepName(row.step) : '') + ' at ' + row.time.slice(0, 19) + ')?');
          }),
          steps ? el('a', {class: 'btn', href: '#step/' + encodeURIComponent(row.run) + '/' + encodeURIComponent(row.step)}, 'Open step') : null,
          steps && FAILED_OFFERED.includes(row.event) ? button('Failed commands of this step', () => failedCommands(row)) : null),
        el('div', {class: 'logs-copied', role: 'status'}),
        el('div', {class: 'logs-raw'})
      ];
      return parts.filter(Boolean); // a part that this row does not have is left out
    }

    // A filter from the details. On a phone the details cover the list, so they close.
    async function narrow(next) {
      await list.setFilter(next);
      if (PHONE.matches) close();
    }

    // The hint of the registry, or the one for a field of this row, such as cause=cutoff.
    function hintOf(event, data) {
      if (!event) return '';
      if (event.hint) return event.hint;
      for (const [key, text] of Object.entries(event.hints || {})) {
        const [name, value] = key.split('=');
        if (String(data[name]) === value) return text;
      }
      return '';
    }

    async function stepOf(row) {
      if (!row.run || !row.step) return null;
      const answer = await logsDB.query('select status, session, started, finished from steps where run = ' + literal(row.run) + ' and step = ' + literal(row.step), {owner: 'list', limit: 1}).catch(() => null);
      const [status, session, started, finished] = answer?.rows[0] || [];
      return answer?.rows.length ? {status, session, started, finished} : null;
    }

    // What happened to the session, from the step's state in run.json when the app has it.
    function sessionText(row, session) {
      const output = typeof findRun === 'function' ? findRun(row.run)?.steps?.find(step => step.name === row.step)?.output : null;
      const at = Date.parse(output?.at);
      const date = Number.isFinite(at) ? ' (' + when(at) + ')' : '';
      if (session === 'removed' || output?.state === 'removed') {
        return 'The session of this step is gone: ' + (output?.keep_days ? 'Removed after ' + output.keep_days + (output.keep_days === 1 ? ' day' : ' days') + date + '.' : 'it was removed' + date + '.');
      }
      if (session === 'cut' || output?.state === 'cut') {
        return 'The session of this step was cut: ' + (output?.limit_mb ? 'Stored up to ' + number(output.limit_mb) + ' MB' + date + '.' : 'it reached its limit' + date + '.');
      }
      if (session === 'none') return 'This step has no session.';
      return '';
    }

    function stepSaid(row, info) {
      const parts = [];
      const text = sessionText(row, info.session);
      if (text) parts.push(el('p', {class: 'logs-said'}, text));
      const from = Number(logsDB.state.range?.from);
      if (Number.isFinite(info.started) && info.started < from) {
        parts.push(el('p', {class: 'logs-said'}, 'This step began before the range, at ' + when(info.started) + '. ',
          button('Load the whole step', () => wholeStep(row, info))));
      }
      return parts;
    }

    // The range of F2: a minute before the step began to a minute after it ended.
    async function wholeStep(row, info) {
      const to = Number.isFinite(info.finished) && info.finished ? info.finished + MINUTE : Date.now();
      const result = await logsPage.load({from: info.started - MINUTE, to, app: true, steps: [row.run + '/' + row.step], allSteps: false, preset: 'custom'});
      if (result.reason !== 'replaced') await list.setFilter({run: row.run, step: row.step});
    }

    // F1: the session of the step, added when it is not loaded, and only its
    // failed commands; or, when none failed, its last rows. A session that could
    // not be added is said with the reason, and nothing is filtered.
    async function failedCommands(row) {
      const source = row.run + '/' + row.step;
      const state = logsDB.state;
      close(false);
      let session = (await stepOf(row))?.session;
      let partly = '';
      if (session !== 'removed' && session !== 'none' && !state.range?.allSteps && !(state.sources || []).includes(source)) {
        list.said('Adding the session of ' + stepName(row.step) + '…');
        const added = await logsPage.addStep(row.run, row.step);
        if (added.reason === 'replaced') return;
        if (!added.added) {
          list.said('The session of ' + stepName(row.step) + ' could not be added: ' + added.message);
          list.goTo(list.active(), true);
          return;
        }
        session = added.session ?? session;
        if (added.reason) partly = ' Only part of the session could be added: ' + added.message;
      }
      const gone = sessionText(row, session);
      if (session === 'removed' || session === 'none' || /^The session of this step is gone/.test(gone)) {
        list.said(gone || 'This step has no session.');
        list.goTo(list.active(), true);
        return;
      }
      const failed = {run: row.run, step: row.step, events: ['session.tool_failed']};
      const answer = await list.setFilter(failed);
      const after = (session === 'cut' ? ' ' + gone : '') + partly;
      if (answer.count) {
        list.said((answer.count === 1 ? 'The command that failed' : 'The ' + number(answer.count) + ' commands that failed') + ' in the session of ' + stepName(row.step) + '.' + after, [], JSON.stringify(tidy(failed)));
      } else {
        const last = {run: row.run, step: row.step, sql: 'select id from logs where run = ' + literal(row.run) + ' and step = ' + literal(row.step) + " and area = 'session' order by ts desc, id desc limit " + LAST_ROWS};
        await list.setFilter(last);
        list.said('No command failed in this session. Its last ' + LAST_ROWS + ' rows are shown instead.' + after, [], JSON.stringify(tidy(last)));
      }
      list.goTo(0, true);
    }

    async function copy(row) {
      const text = JSON.stringify({id: row.id, ts: row.ts, time: row.time, level: row.level, event: row.event, run: row.run, step: row.step, schedule: row.schedule,
        message: row.message, src: row.src, repeats: row.repeats, data: row.data, exact: row.exact, bytes: row.bytes, ref: row.ref}, null, 2);
      const line = section.querySelector('.logs-copied');
      try {
        await navigator.clipboard.writeText(text);
        line.replaceChildren('Copied.');
      } catch {
        line.replaceChildren(el('p', {}, 'The browser did not allow copying. Select it here:'), el('pre', {class: 'logs-text'}, text));
      }
    }

    // The full text or the original line of a session row, in parts.
    async function raw(row, view, offset) {
      const box = section.querySelector('.logs-raw');
      const address = 'api/logs/raw?' + new URLSearchParams({ref: row.ref, view, offset: String(offset), length: String(RAW_LENGTH)});
      let answer;
      try {
        const response = await fetch(address, {cache: 'no-store'});
        answer = await response.json().catch(() => ({}));
        if (!response.ok) throw new Error(response.status === 404 ? 'The file of this row has been removed.' : answer.error || 'The server answered ' + response.status + '.');
      } catch (error) {
        if (selected === row) box.replaceChildren(el('p', {class: 'logs-said'}, error.message));
        return;
      }
      if (selected !== row) return;
      const text = offset && box.dataset.view === view ? box.querySelector('pre') : el('pre', {class: 'logs-text', tabindex: '0', 'aria-label': view === 'line' ? 'Raw line' : 'Full text'});
      text.append(answer.text);
      box.dataset.view = view;
      const more = answer.next ? button('More', () => raw(row, view, answer.next)) : null;
      box.replaceChildren(text, el('div', {class: 'actions'}, more,
        el('a', {class: 'btn', href: 'api/logs/raw?' + new URLSearchParams({ref: row.ref, view, download: '1'}), download: ''}, 'Download all'),
        el('small', {class: 'subtle'}, number(Math.min(text.textContent.length, answer.total)) + ' of ' + number(answer.total) + ' characters')));
    }

    // A row asked for by another part, such as a link of the chat or a row of a query.
    async function showRow(id) {
      const row = await logsDB.row(id).catch(() => null);
      if (!row) return;
      const found = await logsDB.place(id).catch(() => -1);
      if (found >= 0) list.goTo(list.count() - 1 - found, !PHONE.matches);
      open(row);
    }

    return {element: section, open, close, hidden, showRow, selected: () => selected};
  }

  window.logsListParts = Object.freeze({...window.logsListParts, details: Object.freeze({create})});
})();
