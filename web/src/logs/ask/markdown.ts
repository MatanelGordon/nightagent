const escape = (text: string) => text.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;').replace(/'/g, '&#39;');

function inline(source: string, shown: Set<number>, earlier: boolean, plain = false): string {
  const text = escape(source);
  return text.replace(/`([^`]+)`|\*\*(.+?)\*\*|\[?#(\d+)\]?/g, (whole, code: string, strong: string, rawID: string) => {
    if (code !== undefined) return `<code>${code}</code>`;
    if (strong !== undefined) return `<strong>${inline(strong, shown, earlier, plain)}</strong>`;
    if (plain) return whole;
    const id = Number(rawID);
    if (!earlier && shown.has(id)) return `<button type="button" class="chat-row font-mono text-xs text-link hover:underline" data-chat-row="${id}" aria-label="Open row ${id}">#${id}</button>`;
    return `<span class="${earlier ? '' : 'chat-unchecked'}"${earlier ? '' : ' title="The model was not shown this row, so it is not checked"'}>#${id}${earlier ? '' : '<small class="text-xs"> (not checked)</small>'}</span>`;
  });
}

export function answerHTML(source: string, shown: Set<number>, earlier = false, recommended = new Set<string>(), plain = false): string {
  const lines = String(source).replace(/\r/g, '').split('\n');
  const html: string[] = [];
  const bullet = /^\s*([-*+]|\d+[.)])\s+/;
  const fence = /^\s*```/;
  const table = /^\s*\|/;
  for (let index = 0; index < lines.length;) {
    if (!lines[index].trim()) { index++; continue; }
    if (fence.test(lines[index])) {
      const opening = lines[index++];
      const code: string[] = [];
      while (index < lines.length && !fence.test(lines[index])) code.push(lines[index++]);
      index++;
      if (/^\s*```\s*sql\s*$/i.test(opening) && recommended.has(code.join('\n').trim())) continue;
      html.push(`<pre class="chat-code overflow-x-auto rounded-ctl border border-line bg-ink-950 p-3 font-mono text-xs"><code>${escape(code.join('\n'))}</code></pre>`);
      continue;
    }
    const heading = plain && /^(#{1,6})\s+(.+)$/.exec(lines[index]);
    if (heading) {
      const level = heading[1].length;
      html.push(`<h${level}>${inline(heading[2], shown, earlier, plain)}</h${level}>`);
      index++;
      continue;
    }
    if (bullet.test(lines[index])) {
      const ordered = /^\s*\d/.test(lines[index]);
      const items: string[] = [];
      while (index < lines.length && bullet.test(lines[index])) items.push(`<li>${inline(lines[index++].replace(bullet, ''), shown, earlier, plain)}</li>`);
      html.push(`<${ordered ? 'ol' : 'ul'}>${items.join('')}</${ordered ? 'ol' : 'ul'}>`);
      continue;
    }
    if (table.test(lines[index])) {
      const rows: string[][] = [];
      while (index < lines.length && table.test(lines[index])) rows.push(lines[index++].trim().replace(/^\|/, '').replace(/\|$/, '').split('|').map(cell => cell.trim()));
      const rule = (row: string[]) => row.every(cell => /^:?-+:?$/.test(cell));
      const header = rows.length > 1 && rule(rows[1]) ? rows[0] : null;
      const body = rows.slice(header ? 2 : 0).filter(row => !rule(row));
      html.push(`<div class="overflow-x-auto"><table>${header ? `<thead><tr>${header.map(cell => `<th>${inline(cell, shown, earlier, plain)}</th>`).join('')}</tr></thead>` : ''}<tbody>${body.map(row => `<tr>${row.map(cell => `<td>${inline(cell, shown, earlier, plain)}</td>`).join('')}</tr>`).join('')}</tbody></table></div>`);
      continue;
    }
    const words: string[] = [];
    while (index < lines.length && lines[index].trim() && !fence.test(lines[index]) && !bullet.test(lines[index]) && !table.test(lines[index]) && !(plain && /^#{1,6}\s+/.test(lines[index]))) words.push(lines[index++].replace(/^\s*#{1,6}\s+/, '').trim());
    html.push(`<p>${inline(words.join(' '), shown, earlier, plain)}</p>`);
  }
  return html.join('');
}

export function recommendedSQL(source: string, max = 3): string[] {
  return [...String(source).matchAll(/^[ \t]*```[ \t]*sql[ \t]*\n([\s\S]*?)\n[ \t]*```/gim)].map(match => match[1].trim()).filter(Boolean).slice(0, max);
}
