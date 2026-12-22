'use strict';

// The SQL tab of the Logs page (specification F5 and section 8, The editor): the
// editor, Run and Stop, the result as a table, Show in list, downloads, examples
// and recent queries. Nothing is drawn before the tab is shown for the first
// time. Then the editor is a plain text field, and Monaco is loaded and takes its
// place, with the language of logs-sqlite.js; on a phone, or when Monaco does
// not load, the plain field stays, with the same buttons. Every query goes through logsDB with the
// owner 'sql'. Elements use data-log, which app.js leaves alone.

(() => {
  const MONACO = 'vendor/monaco-0.58.0/vs'; // relative to the page, so it works under a base path
  const MONACO_WORKER = MONACO + '/assets/editor.worker-Dpo8bqBT.js';
  // vs/editor alone has neither completion nor hover; the second module adds them.
  const MONACO_MODULES = ['vs/editor', 'vs/toggleHighContrast-CmI6H2gJ'];
  const PHONE = matchMedia('(max-width: 620px), (hover: none) and (pointer: coarse)'); // Monaco does not support phones
  const RECENT_KEY = 'nightagent.logs.recent';
  const RECENT_MAX = 20;
  const REVOKE_MS = 60000; // a downloaded file stays reachable this long
  const BLOB_SHOWN = 64; // bytes of a blob shown in a cell
  const LONG_CELL = 48; // characters from which a cell wraps instead of staying on one line
  const REFUSED = 'Only SELECT, WITH and EXPLAIN work here.';
  const MAC = /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent);
  const KINDS = {csv: {label: 'CSV', extension: 'csv'}, jsonl: {label: 'JSON lines', extension: 'jsonl'}};

  // The nine examples: the eight of section 8, and the sessions of D13, as they appear in Examples.
  const EXAMPLES = [
    {title: 'Errors and warnings, newest first', sql:
      "select id, time, level, event, step, message\nfrom logs\nwhere level in ('error', 'warn')\norder by ts desc, id desc"},
    {title: 'How often each event happened', sql:
      'select event, level, count(*) as n, min(time) as first, max(time) as last\nfrom logs\ngroup by event\norder by n desc'},
    {title: 'The slowest steps', sql:
      'select run, step, status, attempts,\n  round((coalesce(finished, (select max(ts) from logs)) - started) / 60000.0, 1) as minutes\nfrom steps\n' +
      'where started > 0\norder by minutes desc\nlimit 20'},
    {title: 'Every failed command of the agents', sql:
      "select id, time, step, data ->> 'tool' as tool, data ->> 'input' as command,\n  data ->> 'exit_code' as exit_code, message\nfrom logs\n" +
      "where event = 'session.tool_failed'\norder by ts, id"},
    {title: 'Time lost waiting for usage limits', sql:
      "select run, step, count(*) as waits,\n  round(sum(unixepoch(data ->> 'retry_at', 'subsec') - ts / 1000.0) / 60, 1) as minutes\nfrom logs\n" +
      "where event = 'step.waiting'\ngroup by run, step\norder by minutes desc"},
    {title: 'Tokens used by reports per day', sql:
      "select substr(time, 1, 10) as day, count(*) as reports,\n  sum(data ->> 'prompt_tokens') as prompt_tokens,\n  sum(data ->> 'completion_tokens') as completion_tokens,\n" +
      "  sum(coalesce(data ->> 'prompt_tokens', 0) + coalesce(data ->> 'completion_tokens', 0)) as tokens\nfrom logs\nwhere event = 'report.ready'\ngroup by day\norder by day"},
    {title: 'Late or skipped schedules', sql:
      "select id, time, event, schedule, data ->> 'due_at' as due_at, data ->> 'late_s' as late_s, message\nfrom logs\n" +
      "where event in ('schedule.skipped', 'schedule.missed', 'schedule.waiting')\n   or event = 'schedule.triggered' and data ->> 'late_s' >= 60\norder by ts, id"},
    {title: 'Script evaluations and how long they took', sql:
      "select id, time, schedule, event, data ->> 'duration_ms' as duration_ms,\n  data ->> 'for' as purpose, data ->> 'code' as code\nfrom logs\n" +
      "where event in ('schedule.evaluated', 'schedule.eval_failed')\norder by ts, id"},
    {title: 'What each agent session did', sql:
      "select session, min(step) as step, count(*) as rows, min(time) as first, max(time) as last,\n  sum(level = 'error') as errors\nfrom logs\n" +
      "where session is not null\ngroup by session\norder by min(ts)"}
  ];

  let root = null; // the element of this part, kept while the tab lives
  let area = null; // where the frame wants it
  let frame = null; // the whole Logs page
  let plain = null; // the plain text field
  let box = null; // where Monaco draws
  let monaco = null;
  let editor = null; // Monaco's editor, once it has loaded
  let started = false; // the tab has been shown, so its editor is chosen
  let observer = null; // watches the area until then
  let busy = null; // {done, owner} of a query, a download or Show in list that runs
  let result = null; // the result that is shown: {sql, ids, status}

  const $ = selector => root.querySelector(selector);
  const number = n => Number(n).toLocaleString('en-US');
  const plural = (n, word) => number(n) + ' ' + word + (n === 1 ? '' : 's');
  const withoutComments = sql => String(sql).replace(/^(\s*(--[^\n]*(\n|$)|\/\*[\s\S]*?(\*\/|$)))*\s*/, '');

  // ---- Building ------------------------------------------------------------

  const menu = (name, label, extra = '') => '<div class="logs-sql-menu' + extra + '"><button type="button" class="btn" data-log="sql-' + name +
    '" aria-expanded="false" aria-controls="logs-sql-' + name + '">' + label + '</button><div class="logs-sql-pop" id="logs-sql-' + name + '" hidden></div></div>';

  function build() {
    root = document.createElement('div');
    root.className = 'logs-sql';
    root.dataset.editor = 'plain';
    root.innerHTML = '<div class="logs-sql-bar">' +
      '<button type="button" class="btn primary" data-log="sql-run" aria-keyshortcuts="Control+Enter Meta+Enter">Run</button>' +
      '<button type="button" class="btn" data-log="sql-stop" disabled>Stop</button>' + menu('examples', 'Examples') + menu('recent', 'Recent') +
      '<span class="logs-sql-keys subtle">' + (MAC ? 'Cmd' : 'Ctrl') + '+Enter runs the query, or only the selected text</span></div>' +
      '<label class="visually-hidden" for="logs-sql-text">SQL query</label>' +
      '<textarea class="logs-sql-plain" id="logs-sql-text" rows="7" spellcheck="false" autocapitalize="off" autocomplete="off"></textarea>' +
      '<div class="logs-sql-monaco" hidden></div>' +
      '<p class="logs-sql-note subtle" hidden></p>' +
      '<p class="logs-sql-message error-text" role="alert" hidden></p>' +
      '<p class="logs-sql-status subtle" role="status"></p>' +
      '<section class="logs-sql-result" aria-label="Result of the query" hidden><div class="logs-sql-result-bar">' +
      '<button type="button" class="btn" data-log="sql-list" hidden>Show in list</button>' + menu('download', 'Download', ' logs-sql-end') + '</div>' +
      '<p class="logs-sql-more subtle" hidden></p><div class="logs-sql-table"></div></section>';
    plain = $('.logs-sql-plain');
    box = $('.logs-sql-monaco');
    plain.value = EXAMPLES[0].sql;
    root.addEventListener('click', clicked);
    root.addEventListener('keydown', keyed);
    document.addEventListener('click', event => { if (!event.target.closest?.('.logs-sql-menu')) closeMenus(); });
    logsPage.on('load', cleared);
  }

  // ---- The editor ----------------------------------------------------------

  function useEditor(kind) {
    root.dataset.editor = kind;
    plain.hidden = kind === 'monaco';
    box.hidden = kind !== 'monaco';
  }

  // The query to run: the selected text, or all of it.
  function chosenText() {
    if (editor) {
      const selection = editor.getSelection();
      const model = editor.getModel();
      return selection && !selection.isEmpty() ? model.getValueInRange(selection) : model.getValue();
    }
    const {selectionStart, selectionEnd, value} = plain;
    return selectionEnd > selectionStart ? value.slice(selectionStart, selectionEnd) : value;
  }

  // Puts a query into the editor, with the cursor at its end. Monaco can undo it.
  function setText(sql) {
    if (!editor) {
      plain.value = sql;
      plain.setSelectionRange(sql.length, sql.length);
      return;
    }
    const model = editor.getModel();
    editor.pushUndoStop();
    editor.executeEdits('logs-sql', [{range: model.getFullModelRange(), text: sql}]);
    editor.pushUndoStop();
    const end = model.getPositionAt(sql.length);
    editor.setSelection(new monaco.Selection(end.lineNumber, end.column, end.lineNumber, end.column));
    editor.revealPosition(end);
  }

  function focusEditor() {
    if (editor) editor.focus();
    else plain.focus();
  }

  // Monaco and its two modules, by its own loader. The plain field works meanwhile.
  function loadMonaco() {
    return new Promise((resolve, reject) => {
      const style = document.createElement('link');
      style.rel = 'stylesheet';
      style.href = MONACO + '/editor/editor.main.css';
      const loader = document.createElement('script');
      loader.src = MONACO + '/loader.js';
      loader.onerror = () => reject(new Error('Monaco could not be loaded'));
      loader.onload = () => {
        const amd = window.require;
        if (typeof amd?.config !== 'function') {
          reject(new Error('Monaco could not be loaded'));
          return;
        }
        amd.config({paths: {vs: MONACO}});
        // Without this Monaco starts its helper from a blob: address, which the policy blocks.
        window.MonacoEnvironment = {getWorker: () => new Worker(MONACO_WORKER)};
        amd(MONACO_MODULES, resolve, reject);
      };
      document.head.append(style, loader);
    });
  }

  function startMonaco() {
    useEditor('loading');
    loadMonaco().then(createEditor).catch(error => {
      console.warn('The SQL editor stays a plain text field:', error);
      useEditor('plain');
      editor = null;
      note('The editor could not be loaded, so this is a plain text field. Run, Stop, Examples and Recent work the same.');
    });
  }

  function createEditor(loaded) {
    monaco = loaded;
    const language = logsPage.part('sqlite')?.language?.(monaco);
    const focused = document.activeElement === plain;
    const {selectionStart, selectionEnd} = plain;
    box.hidden = false;
    editor = monaco.editor.create(box, {
      value: plain.value, language: language?.id || 'plaintext', theme: language?.theme || 'vs-dark', ariaLabel: 'SQL query',
      automaticLayout: true, minimap: {enabled: false}, scrollBeyondLastLine: false, wordWrap: 'on', fontSize: 13,
      fontFamily: '"JetBrains Mono", monospace', renderLineHighlight: 'none', overviewRulerLanes: 0, padding: {top: 8, bottom: 8},
      // Tab moves the focus out of the editor, so nobody gets stuck in it.
      tabFocusMode: true,
      quickSuggestions: {other: 'on', comments: 'off', strings: 'on'}, suggestOnTriggerCharacters: true, hover: {delay: 300}
    });
    const model = editor.getModel();
    const from = model.getPositionAt(selectionStart);
    const to = model.getPositionAt(selectionEnd);
    editor.setSelection(new monaco.Selection(from.lineNumber, from.column, to.lineNumber, to.column));
    // Ctrl+Enter and Cmd+Enter on every system. An open completion closes, so
    // that the next Tab leaves the editor instead of choosing from it.
    const runFromEditor = () => {
      editor.trigger('logs-sql', 'hideSuggestWidget', {});
      run();
    };
    editor.addCommand(monaco.KeyMod.CtrlCmd | monaco.KeyCode.Enter, runFromEditor);
    editor.addCommand(monaco.KeyMod.WinCtrl | monaco.KeyCode.Enter, runFromEditor);
    language?.watch(editor);
    document.fonts?.ready.then(() => monaco.editor.remeasureFonts());
    useEditor('monaco');
    if (focused) editor.focus();
  }

  // Builds the part once and puts it into its area.
  function attach() {
    if (!root) build();
    if (area && root.parentNode !== area) area.replaceChildren(root);
  }

  // The first time the tab is shown: the part, and Monaco or, on a phone, the plain field.
  function shownFirst() {
    if (started || !area || area.hidden) return;
    started = true;
    observer?.disconnect();
    attach();
    if (PHONE.matches) useEditor('plain');
    else startMonaco();
  }

  // ---- Messages --------------------------------------------------------------

  function say(text) {
    $('.logs-sql-status').textContent = text;
  }

  function warn(text) {
    const message = $('.logs-sql-message');
    message.textContent = text;
    message.hidden = !text;
  }

  function note(text) {
    const line = $('.logs-sql-note');
    line.textContent = text;
    line.hidden = !text;
  }

  function messageOf(error) {
    if (error.kind === 'refused' && /readonly/i.test(error.message)) return REFUSED; // a with … delete
    if (error.kind === 'time' || error.kind === 'stopped') return error.message + ' The rows are loaded again from what the page received, with the same numbers.';
    if (error.kind === 'replaced') return 'A new range replaced the rows. Run the query again.';
    return error.message || String(error);
  }

  // ---- Running ---------------------------------------------------------------

  // Runs work with the buttons and the status of a running query. owner says
  // whose calls Stop ends: 'sql', or none for Show in list, which its own clock ends.
  function begin(text, owner, work) {
    if (busy) return busy.done;
    closeMenus();
    warn('');
    say(text);
    root.setAttribute('aria-busy', 'true');
    $('[data-log=sql-run]').disabled = true;
    $('[data-log=sql-stop]').disabled = !owner;
    const done = (async () => {
      try {
        await work();
      } catch (error) {
        say(result?.status || ''); // the earlier result stays, and so does its line
        warn(messageOf(error));
      } finally {
        busy = null;
        root.setAttribute('aria-busy', 'false');
        $('[data-log=sql-run]').disabled = false;
        $('[data-log=sql-stop]').disabled = true;
      }
    })();
    busy = {done, owner};
    return done;
  }

  function run(sql = chosenText()) {
    if (busy) return busy.done;
    if (!sql.trim()) {
      warn('Write a query first.');
      return Promise.resolve();
    }
    return begin('Running…', 'sql', async () => {
      const answer = await logsDB.query(sql, {owner: 'sql'});
      remember(sql);
      draw(sql, answer);
    });
  }

  // Ends what runs and resolves when it has ended.
  async function stop() {
    const running = busy;
    if (!running?.owner) return;
    await logsDB.stopQuery(running.owner);
    await running.done;
  }

  // A new range empties the result. The query stays.
  function cleared() {
    result = null;
    $('.logs-sql-result').hidden = true;
    $('.logs-sql-table').replaceChildren();
    say('');
    warn('');
    closeMenus();
  }

  // ---- The result ------------------------------------------------------------

  function draw(sql, {columns, rows, more, ms}) {
    const idColumn = /^explain\b/i.test(withoutComments(sql)) ? -1 : columns.indexOf('id');
    result = {sql: sql.trim(), ids: idColumn >= 0, status: (more ? 'The first ' + plural(rows.length, 'row') : plural(rows.length, 'row')) + ' · ' + ms + ' ms'};
    say(result.status);
    const moreLine = $('.logs-sql-more');
    moreLine.textContent = more ? 'The query has more than ' + number(rows.length) + ' rows. ' + (result.ids ? 'Show in list and Download take' : 'Download takes') + ' all of them.' : '';
    moreLine.hidden = !more;
    $('[data-log=sql-list]').hidden = !result.ids;
    $('.logs-sql-table').replaceChildren(table(columns, rows, idColumn));
    $('.logs-sql-result').hidden = false;
  }

  function cell(value) {
    const td = document.createElement('td');
    if (value === null || value === undefined) {
      td.textContent = 'NULL';
      td.className = 'logs-sql-null';
    } else if (value instanceof Uint8Array) {
      const hex = [...value.subarray(0, BLOB_SHOWN)].map(byte => byte.toString(16).padStart(2, '0')).join('');
      td.textContent = "x'" + hex + (value.length > BLOB_SHOWN ? '…' : '') + "'";
    } else {
      td.textContent = String(value);
      if (typeof value === 'number') td.className = 'logs-sql-number';
      else if (td.textContent.length > LONG_CELL) td.className = 'logs-sql-long';
    }
    return td;
  }

  // The rows as a table. With an id column, a row opens its log row; the rows
  // are one stop of the Tab key, and Up, Down, Home, End and Enter work there.
  function table(columns, rows, idColumn) {
    const element = document.createElement('table');
    element.className = 'logs-sql-rows';
    const head = element.createTHead().insertRow();
    for (const name of columns) {
      const th = document.createElement('th');
      th.scope = 'col';
      th.textContent = name;
      head.append(th);
    }
    const body = element.createTBody();
    let first = null;
    for (const values of rows) {
      const tr = document.createElement('tr');
      for (const value of values) tr.append(cell(value));
      if (idColumn >= 0 && Number.isInteger(values[idColumn])) {
        tr.dataset.id = values[idColumn];
        tr.tabIndex = first ? -1 : 0;
        first ||= tr;
      }
      body.append(tr);
    }
    const wrap = $('.logs-sql-table');
    wrap.tabIndex = first ? -1 : 0; // without links the table itself can be scrolled by keyboard
    if (first) element.setAttribute('aria-label', 'Result. Enter opens a row in the list');
    return element;
  }

  function openRow(tr) {
    logsPage.showRow(Number(tr.dataset.id));
  }

  function moveTo(from, to) {
    if (!to) return;
    from.tabIndex = -1;
    to.tabIndex = 0;
    to.focus();
  }

  const linkedSibling = (tr, step) => {
    let next = tr[step];
    while (next && !next.dataset.id) next = next[step];
    return next;
  };

  // Show in list: the list shows every row of the query, also those beyond the
  // ones shown, through the same guard. Then the list comes to the front.
  function showInList() {
    if (!result?.ids) return;
    const {sql} = result;
    begin('Finding the rows for the list…', '', async () => {
      const {count} = await logsPage.setFilter({sql});
      say('The list shows the ' + plural(count, 'row') + ' of this query.');
      frame?.querySelector('[data-log-tab="list"]')?.click();
    });
  }

  // CSV or JSON lines of all rows of the query, made again from the rows loaded now.
  function download(kind) {
    if (!result) return;
    const {sql} = result;
    begin('Making the file…', 'sql', async () => {
      const {blob, rows, complete} = await logsDB.export(sql, kind);
      save(blob, 'nightagent-query-' + stamp() + '.' + KINDS[kind].extension);
      say(complete ? 'Downloaded ' + plural(rows, 'row') + ' as ' + KINDS[kind].label + '.' : 'The download stopped at 200 MB. It has ' + plural(rows, 'row') + '.');
    });
  }

  function stamp() {
    const now = new Date();
    const two = n => String(n).padStart(2, '0');
    return now.getFullYear() + two(now.getMonth() + 1) + two(now.getDate()) + '-' + two(now.getHours()) + two(now.getMinutes()) + two(now.getSeconds());
  }

  function save(blob, name) {
    const address = URL.createObjectURL(blob);
    const link = document.createElement('a');
    link.href = address;
    link.download = name;
    link.hidden = true;
    root.append(link);
    link.click();
    link.remove();
    setTimeout(() => URL.revokeObjectURL(address), REVOKE_MS);
  }

  // ---- Recent queries and menus ----------------------------------------------

  // The last 20 queries that ran, newest first, in this browser only. A browser
  // that keeps nothing, such as a private window, simply has none.
  function recentQueries() {
    try {
      const list = JSON.parse(localStorage.getItem(RECENT_KEY) || '[]');
      return Array.isArray(list) ? list.filter(item => typeof item === 'string').slice(0, RECENT_MAX) : [];
    } catch {
      return [];
    }
  }

  function remember(sql) {
    const text = sql.trim();
    const list = [text, ...recentQueries().filter(item => item !== text)].slice(0, RECENT_MAX);
    try {
      localStorage.setItem(RECENT_KEY, JSON.stringify(list));
    } catch { /* this browser keeps nothing; Recent stays as it was */ }
  }

  function item(log, n, title, code) {
    const button = document.createElement('button');
    button.type = 'button';
    button.dataset.log = log;
    button.dataset.n = n;
    if (title) {
      const strong = document.createElement('span');
      strong.textContent = title;
      button.append(strong);
    }
    if (code) {
      const preview = document.createElement('code');
      preview.textContent = code;
      if (title) preview.setAttribute('aria-hidden', 'true');
      button.append(preview);
    }
    return button;
  }

  function fillMenu(name) {
    const pop = $('#logs-sql-' + name);
    if (name === 'examples') pop.replaceChildren(...EXAMPLES.map((example, n) => item('sql-example', n, example.title, example.sql.split('\n')[0])));
    if (name === 'download') pop.replaceChildren(...Object.entries(KINDS).map(([kind, {label}]) => item('sql-' + kind, 0, label, '')));
    if (name !== 'recent') return;
    const list = recentQueries();
    if (list.length) {
      pop.replaceChildren(...list.map((sql, n) => item('sql-recent-item', n, '', sql)));
    } else {
      const empty = document.createElement('p');
      empty.className = 'subtle';
      empty.textContent = 'No queries yet. The last 20 that ran are kept in this browser.';
      pop.replaceChildren(empty);
    }
  }

  function toggleMenu(button) {
    const open = button.getAttribute('aria-expanded') !== 'true';
    closeMenus();
    if (!open) return;
    const name = button.dataset.log.slice('sql-'.length);
    fillMenu(name);
    button.setAttribute('aria-expanded', 'true');
    $('#logs-sql-' + name).hidden = false;
  }

  function closeMenus() {
    if (!root) return;
    for (const button of root.querySelectorAll('.logs-sql-menu > button[aria-expanded=true]')) {
      button.setAttribute('aria-expanded', 'false');
      $('#' + button.getAttribute('aria-controls')).hidden = true;
    }
  }

  // ---- Events ----------------------------------------------------------------

  function clicked(event) {
    const row = event.target.closest('tr[data-id]');
    if (row) {
      openRow(row);
      return;
    }
    const target = event.target.closest('[data-log]');
    const action = target?.dataset.log;
    const n = Number(target?.dataset.n);
    if (action === 'sql-run') run();
    else if (action === 'sql-stop') stop();
    else if (action === 'sql-list') showInList();
    else if (['sql-examples', 'sql-recent', 'sql-download'].includes(action)) toggleMenu(target);
    else if (action === 'sql-csv' || action === 'sql-jsonl') download(action.slice('sql-'.length));
    else if (action === 'sql-example' || action === 'sql-recent-item') {
      const sql = action === 'sql-example' ? EXAMPLES[n]?.sql : recentQueries()[n];
      closeMenus();
      if (!sql || busy) return;
      setText(sql);
      focusEditor();
      run(sql);
    }
  }

  function keyed(event) {
    if (event.key === 'Enter' && (event.ctrlKey || event.metaKey) && event.target === plain) {
      event.preventDefault();
      run();
      return;
    }
    if (event.key === 'Escape' && event.target.closest('.logs-sql-menu')) {
      const button = event.target.closest('.logs-sql-menu').querySelector(':scope > button');
      if (button.getAttribute('aria-expanded') !== 'true') return;
      event.preventDefault();
      closeMenus();
      button.focus();
      return;
    }
    const row = event.target.closest?.('tr[data-id]');
    if (!row || event.altKey || event.ctrlKey || event.metaKey) return;
    const rows = () => row.parentNode.querySelectorAll('tr[data-id]');
    const to = {ArrowDown: () => linkedSibling(row, 'nextElementSibling'), ArrowUp: () => linkedSibling(row, 'previousElementSibling'),
      Home: () => rows()[0], End: () => [...rows()].pop()}[event.key];
    if (to) {
      event.preventDefault();
      moveTo(row, to());
    } else if (event.key === 'Enter' || event.key === ' ') {
      event.preventDefault();
      openRow(row);
    }
  }

  // ---- The part --------------------------------------------------------------

  logsPage.register('sql', {
    open(element, page) {
      frame = page;
      area = element;
      if (root) attach();
      // The area is hidden until its tab is chosen; the part waits for that.
      if (!started && !observer) {
        observer = new MutationObserver(shownFirst);
        observer.observe(element, {attributes: true, attributeFilter: ['hidden']});
      }
      shownFirst();
    },
    leave: closeMenus,
    // From Show as SQL and from the chat: the query into the editor, and run it if asked.
    async show(input = {}) {
      attach();
      if (typeof input.sql === 'string') setText(input.sql);
      if (!input.run) return;
      await stop();
      await busy?.done; // Show in list ends by itself
      await run(typeof input.sql === 'string' ? input.sql : undefined);
    },
    stop
  });
})();
