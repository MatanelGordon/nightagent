'use strict';

// What the chat of the Logs page draws from text of the log and of the model:
// elements made with text only, tables, and the answer's own small renderer for
// paragraphs, lists, bold, code and tables. Links, images and HTML in an answer
// stay text, and a row number becomes a link only if the model was shown that
// row in this load. Part of logsChatParts; see logs-chat-budget.js.
(() => {
  const {cut} = logsChatParts.budget;
  const SHOWN_ROWS = 20; // of a result in the chat
  const CELL_LINE = 32; // characters of a cell that stays on one line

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

  // A table that scrolls by itself; cell(value) gives the nodes of one cell. Short
  // values such as run names and times stay on one line; only long text wraps.
  function tableNode(head, rows, cell, caption) {
    const wrap = el('div', 'chat-table');
    const table = el('table');
    const line = (row, tag) => {
      const item = el('tr');
      for (const value of row) {
        const node = el(tag);
        node.append(...cell(value));
        if (node.textContent.length > CELL_LINE) node.className = 'wrap';
        item.append(node);
      }
      return item;
    };
    if (caption) table.append(el('caption', '', caption));
    if (head) table.append(el('thead'));
    table.tHead?.append(line(head, 'th'));
    table.append(el('tbody'));
    table.tBodies[0].append(...rows.map(row => line(row, 'td')));
    wrap.append(table);
    return wrap;
  }

  // A result of SQLite: its cells as text.
  const tableOf = (columns, rows, caption) => columns.length ?
    tableNode(columns, rows, value => [document.createTextNode(value === null || value === undefined ? '' : cut(String(value), 300))], caption) : null;

  // A row number of an answer: a link if the model was shown that row in this
  // load, "not checked" if not, and plain text under "Earlier range".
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

  // The answer as nodes. Recommended queries are left out, because they have
  // boxes of their own.
  function answerNodes(entry) {
    return blocks(entry.text, (id, text) => rowLink(entry, id, text), entry.recommended);
  }

  function blocks(text, link, recommended) {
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
        if (/^\s*```\s*sql\s*$/i.test(line) && recommended.has(code.join('\n').trim())) continue;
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

  // A table of the answer: | a | b |, with a header when a rule |---| follows it.
  function tableBlock(lines, link) {
    const rows = lines.map(line => line.trim().replace(/^\|/, '').replace(/\|$/, '').split('|').map(cell => cell.trim()));
    const rule = row => row.every(cell => /^:?-+:?$/.test(cell));
    const header = rows.length > 1 && rule(rows[1]) ? rows[0] : null;
    return tableNode(header, rows.slice(header ? 2 : 0).filter(row => !rule(row)), value => inline(value, link));
  }

  // Code, bold and row numbers inside a line; everything else is text.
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

  window.logsChatParts = Object.freeze({...window.logsChatParts, render: Object.freeze({SHOWN_ROWS, el, button, tableOf, answerNodes})});
})();
