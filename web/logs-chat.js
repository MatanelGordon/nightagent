'use strict';

// Ask, the chat of the Logs page (specification F6, F7, section 9): the panel and
// the part 'ask'. It says which host gets the questions, offers questions made
// from the loaded rows, shows each question with what the model looked up, its
// answer, its recommended queries and what it used, and starts New chat. One
// question runs in logs-chat-loop.js, the answer is drawn by logs-chat-render.js;
// see logs-chat-budget.js for logsChatParts, the one global the four files share.
(() => {
  const {QUESTION_CHARS, number} = logsChatParts.budget;
  const {SHOWN_ROWS, el, button, tableOf, answerNodes} = logsChatParts.render;
  const loop = logsChatParts.loop;
  const QUERIES = 3; // recommended in an answer
  const FOLLOW_PX = 40; // this close to the end, the conversation follows a growing answer

  let root = null;
  let frame = null;
  let parts = null; // the elements of the panel
  let current = null; // the question that runs
  let entries = []; // the conversation, oldest first
  let history = []; // {question, answer} of this load, for follow-ups
  let shown = new Set(); // the rows the model was shown in this load: they may be links (9.4)
  let suggestedFor = -1;

  function panel() {
    root = el('div', 'chat');
    root.innerHTML = '<div class="chat-scroll" data-chat-scroll><div class="chat-bar"><p class="chat-host subtle" data-chat-host></p>' +
      '<button type="button" class="btn chat-new" data-chat="new">New chat</button></div>' +
      '<p class="chat-off" data-chat-off hidden></p>' +
      '<div class="chat-suggest" data-chat-suggest aria-label="Suggested questions"></div>' +
      '<ol class="chat-log" data-chat-log aria-label="Questions and answers"></ol>' +
      '<p class="visually-hidden" aria-live="polite" data-chat-said></p></div>' +
      '<form class="chat-form" data-chat-form><label class="visually-hidden" for="chat-question">Question about the loaded rows</label>' +
      '<textarea id="chat-question" rows="2" maxlength="' + QUESTION_CHARS + '" placeholder="Ask about the loaded rows…" data-chat-field></textarea>' +
      '<div class="chat-buttons"><button type="submit" class="btn primary" data-chat="ask">Ask</button>' +
      '<button type="button" class="btn" data-chat="stop" hidden>Stop</button></div></form>';
    const find = name => root.querySelector('[data-chat-' + name + ']');
    parts = {host: find('host'), off: find('off'), suggest: find('suggest'), log: find('log'), said: find('said'), form: find('form'), field: find('field'),
      ask: root.querySelector('[data-chat="ask"]'), stop: root.querySelector('[data-chat="stop"]')};
    root.addEventListener('click', clicked);
    follow(find('scroll'));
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
    if (off) parts.off.replaceChildren(document.createTextNode(chat.reason + ' '), settingsLink());
  }

  // A link to the Report model tab of Settings (F6). Settings opens the tab that
  // it showed last, so that is set first.
  function settingsLink() {
    const link = el('a', '', 'Open the Report model settings');
    link.href = '#settings';
    link.addEventListener('click', () => {
      if (typeof settingsTab === 'string') settingsTab = 'report'; // the global of settings.js
    });
    return link;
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
    if (action === 'stop') loop.stop(current, 'Stopped. What was found so far stays.');
    else if (action === 'new') clear();
    else if (action === 'suggestion') ask(target.textContent);
    else if (action === 'open-sql') logsPage.openSql(target.closest('[data-chat-query]').dataset.chatQuery);
    else if (action === 'run-sql' || action === 'list-sql') useQuery(target.closest('[data-chat-query]'), action === 'list-sql');
  }

  // Where the conversation scrolls in a box of its own (the floating panel), it
  // follows a growing answer down, unless the reader scrolled up to read.
  function follow(box) {
    let atEnd = true;
    box.addEventListener('scroll', () => { atEnd = box.scrollHeight - box.scrollTop - box.clientHeight < FOLLOW_PX; });
    new ResizeObserver(() => { if (atEnd) box.scrollTop = box.scrollHeight; }).observe(parts.log);
  }

  // New chat: the conversation goes, the rows stay.
  async function clear() {
    await loop.stop(current, 'Stopped.');
    entries = [];
    history = [];
    shown = new Set();
    parts.log.replaceChildren();
    parts.said.textContent = '';
    parts.field.focus();
  }

  // A new range: a running question ends, and earlier answers stay readable
  // under a line "Earlier range" (F3), without links to rows that are gone. They
  // are dimmed, so the answers of the new range below them stand apart.
  function newRange() {
    loop.stop(current, loop.NEW_RANGE);
    history = [];
    shown = new Set();
    suggestedFor = -1;
    parts.suggest.replaceChildren(); // they were made from the old rows
    const now = entries.filter(entry => !entry.earlier);
    if (!now.length) return;
    for (const entry of now) {
      entry.earlier = true;
      entry.item.classList.add('chat-entry-earlier');
      draw(entry, true);
    }
    const line = el('li', 'chat-earlier', 'Earlier range');
    line.setAttribute('role', 'separator');
    now[0].item.before(line);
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

  // One question: the loop runs it, and the panel shows what it does.
  async function ask(text) {
    const question = String(text || '').trim().slice(0, QUESTION_CHARS);
    if (!question || current) return;
    const entry = entryOf(question);
    parts.field.value = '';
    const q = loop.start(question, {
      shown: entry.shown,
      step: (summary, sql) => stepOf(entry, summary, sql),
      text: part => {
        entry.text += part;
        draw(entry);
      },
      streaming: on => {
        entry.running = on;
        draw(entry, true);
      },
      say: (problem, {settings = false} = {}) => {
        entry.problem.replaceChildren(document.createTextNode(problem), ...(settings ? [' ', settingsLink()] : []));
        entry.problem.hidden = false;
      }
    }, history);
    current = q;
    busy(true);
    await q.finished;
    if (q.answered) {
      history.push({question, answer: entry.text});
      parts.said.textContent = entry.text;
      await recommend(entry);
    }
    entry.foot.textContent = number(q.lookups) + (q.lookups === 1 ? ' lookup, ' : ' lookups, ') + number(q.calls) + (q.calls === 1 ? ' call, ' : ' calls, ') +
      number(q.spent.prompt + q.spent.completion) + ' tokens';
    current = null;
    busy(false);
  }

  // A question in the conversation, with its steps, answer, queries and problem.
  function entryOf(question) {
    const item = el('li', 'chat-entry');
    item.innerHTML = '<p class="chat-question"></p><ol class="chat-steps" aria-label="What the model looked up"></ol><div class="chat-answer"></div>' +
      '<div class="chat-queries"></div><p class="chat-problem" role="status" hidden></p><p class="chat-usage subtle"></p>';
    item.firstChild.textContent = question;
    parts.log.append(item);
    const [steps, answer, queries, problem, foot] = [...item.children].slice(1);
    const entry = {item, steps, answer, queries, problem, foot, text: '', shown, recommended: new Set(), earlier: false, running: false, frame: 0};
    entries.push(entry);
    return entry;
  }

  // A step of the model, such as "Ran SQL: 6 rows", that opens to show its query and result.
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

  // Draws the answer from its text, at most once per frame while it streams.
  function draw(entry, now) {
    if (entry.running && !now) {
      if (!entry.frame) entry.frame = requestAnimationFrame(() => { entry.frame = 0; draw(entry, true); });
      return;
    }
    entry.answer.setAttribute('aria-busy', String(entry.running));
    entry.answer.replaceChildren(...answerNodes(entry));
  }

  // Queries that the answer recommends, checked by SQLite before they are shown.
  async function recommend(entry) {
    const found = [...entry.text.matchAll(/^[ \t]*```[ \t]*sql[ \t]*\n([\s\S]*?)\n[ \t]*```/gim)].map(match => match[1].trim()).filter(Boolean).slice(0, QUERIES);
    entry.recommended = new Set(found);
    if (found.length) draw(entry, true);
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

  // Run shows the first rows of a recommended query in the chat; Show in list
  // limits the list to its rows, because the operator asked for it.
  async function useQuery(box, inList) {
    box.querySelector('.chat-result')?.remove();
    try {
      if (inList) {
        await logsPage.setFilter({sql: box.dataset.chatQuery});
        frame?.querySelector('[data-log-tab="list"]')?.click();
        return;
      }
      const answer = await logsDB.query(box.dataset.chatQuery, {owner: 'sql', limit: SHOWN_ROWS});
      const table = tableOf(answer.columns, answer.rows, number(answer.rows.length) + (answer.more ? '+' : '') + ' rows, ' + answer.ms + ' ms');
      box.append(table ? Object.assign(table, {className: 'chat-table chat-result'}) : el('p', 'chat-result subtle', 'No rows.'));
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
    stop: () => loop.stop(current, loop.NEW_RANGE)
  });
})();
