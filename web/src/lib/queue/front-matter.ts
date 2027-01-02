// One key of the front matter of a prompt, read and written in the text itself. Everything else of the text keeps
// its bytes: the comments, the order, the quotes and the line ends. What this file cannot read for sure is
// 'unclear', and is then never changed.

// unclear: the key is written in a way that only NightAgent reads, or the front matter has no clear end.
export type KeyValue = { state: 'missing' } | { state: 'set'; value: string } | { state: 'unclear' };
export type PromptKey = 'project' | 'output_dir';

type Line = { text: string; end: string };
type Front = { lines: Line[]; close: number };

const missing: KeyValue = { state: 'missing' };
const unclear: KeyValue = { state: 'unclear' };

const linesOf = (text: string): Line[] =>
  [...text.matchAll(/([^\n]*?)(\r?\n|$)/g)].filter((match) => match[0]).map((match) => ({ text: match[1], end: match[2] }));
const joined = (lines: Line[]) => lines.map((line) => line.text + line.end).join('');

// A text that begins with a line of --- alone, also behind spaces or a byte order mark.
const ruleFirst = /^[\s\ufeff]*---[^\S\n]*(\n|$)/;

// The lines of the text and the place of the closing ---. null: no front matter. 'unclear': something like one that
// NightAgent reads in another way, or not at all.
function frontOf(text: string): Front | null | 'unclear' {
  if (!ruleFirst.test(text)) return null;
  const lines = linesOf(text);
  if (lines[0].text !== '---' || !lines[0].end) return 'unclear';
  const close = lines.findIndex((line, index) => index > 0 && line.text === '---');
  // A second document inside the front matter, one value in braces that holds all keys, or a key behind a ?.
  if (close < 0 || lines.slice(1, close).some((line) => /^(---|\.\.\.)(\s|$)|^\s*([{[]|\?(\s|$))/.test(line.text))) return 'unclear';
  // Keys that are all indented: a key at the start of a line would not fit among them.
  if (/^\s/.test(lines.slice(1, close).find((line) => line.text.trim() && !/^\s*#/.test(line.text))?.text ?? '')) return 'unclear';
  // YAML also ends a line at these, and NightAgent splits the text at \n only.
  if (lines.slice(1, close).some((line) => /[\r\u0085\u2028\u2029]/.test(line.text))) return 'unclear';
  return leftOpen(lines.slice(1, close).map((line) => line.text)) ? 'unclear' : { lines, close };
}

// leftOpen says whether one of the keys stands inside quotes or brackets that an earlier line opened, where it is a
// part of another value, or whether they are still open at the end.
function leftOpen(lines: string[]): boolean {
  let quote = '';
  let depth = 0;
  let block = false; // Inside the text of a | or > value.
  for (const line of lines) {
    if ((quote || depth) && /^["']?(project|output_dir)["']?\s*:/.test(line)) return true;
    if (block && (/^\s/.test(line) || !line)) continue;
    let at = 0;
    if (!quote && !depth) {
      const begin = /^\s*(?:-\s+)*(?:(?:"(?:[^"\\]|\\.)*"|'(?:[^']|'')*'|[^\s"'#[{][^:]*?)[ \t]*:(?:[ \t]+|$))?(?:[&!]\S*[ \t]+)*/.exec(line)![0];
      at = begin.length;
      block = /^[|>]/.test(line.slice(at));
      if (!/^["'[{]/.test(line.slice(at))) continue;
    }
    for (let before = at ? '' : ' '; at < line.length; before = line[at++]) {
      const char = line[at];
      if (quote) {
        if (char === '\\' && quote === '"') at++;
        else if (char === quote && quote === "'" && line[at + 1] === "'") at++;
        else if (char === quote) quote = '';
      } else if (char === '#' && /\s/.test(before)) break;
      else if (/["']/.test(char) && /^$|[\s[{,:]/.test(before)) quote = char;
      else if (/[[{]/.test(char)) depth++;
      else if (/[\]}]/.test(char)) depth--;
      if (!quote && depth <= 0) { depth = 0; break; }
    }
  }
  return !!quote || depth > 0;
}

const keyLine = (key: PromptKey) => new RegExp(`^(${key}|"${key}"|'${key}')([ \\t]*:)(?=[ \\t]|$)([ \\t]*)(.*)$`);
const placesOf = (front: Front, key: PromptKey) =>
  front.lines.flatMap((line, index) => index > 0 && index < front.close && keyLine(key).test(line.text) ? [index] : []);

const doubleQuoted = /"(?:[^"\\]|\\.)*"/.source;
const singleQuoted = /'(?:[^']|'')*'/.source;
// A plain value begins with no sign that means something to YAML. Inside it a # needs a character in front of it
// that is no space, and a space needs more of the value behind it.
const plain = /[^\s#"'&*!|>%@`{}[\],?:-](?:[^\s#]|[^\S\n]+(?=[^\s#])|(?<=\S)#)*/.source;
const valueAndComment = new RegExp(`^(${doubleQuoted}|${singleQuoted}|${plain}|)([ \\t]*|[ \\t]+#.*)$`);

// split takes the value and the comment behind it apart. null: not a value on one line that is read here.
function split(rest: string): { value: string; comment: string } | null {
  const found = valueAndComment.exec(rest.startsWith('#') ? ` ${rest}` : rest);
  if (!found) return null;
  const [, raw, comment] = found;
  if (raw.startsWith('"')) {
    try { return { value: JSON.parse(raw) as string, comment }; } catch { return null; }
  }
  if (raw.startsWith("'")) return { value: raw.slice(1, -1).replace(/''/g, "'"), comment };
  if (/:(\s|$)/.test(raw)) return null;
  return { value: /^(null|Null|NULL|~)$/.test(raw) ? '' : raw, comment };
}

// The place of the key and its parts, when it is there once, on one line, in a form that is read here.
function placeOf(front: Front, key: PromptKey) {
  const places = placesOf(front, key);
  if (places.length !== 1) return null;
  const [index] = places;
  const [, name, colon, space, rest] = keyLine(key).exec(front.lines[index].text)!;
  const parts = split(rest);
  // The value goes on below: an indented line, or a list.
  const below = front.lines.slice(index + 1, front.close).find((line) => line.text.trim() && !/^\s*#/.test(line.text));
  if (!parts || below && /^(\s|-(\s|$))/.test(below.text)) return null;
  return { index, name, colon, space, ...parts };
}

// readKey gives the value of the key. '' is a key without a value, which is not the same as no key for output_dir.
export function readKey(text: string, key: PromptKey): KeyValue {
  const front = frontOf(text);
  if (!front) return missing;
  if (front === 'unclear') return unclear;
  if (!placesOf(front, key).length) return missing;
  const place = placeOf(front, key);
  return place ? { state: 'set', value: place.value } : unclear;
}

// A plain word or path stays as it is. Anything else, also a word that YAML reads as no value, gets quotes.
const written = (value: string) => !value || /^[A-Za-z0-9/._][\w/.-]*$/.test(value) && !/^null$/i.test(value) ? value : JSON.stringify(value);

// writeKey is the text with the value in place of the one before, or with the key added. null takes the key out.
// A text that is unclear comes back as it was.
export function writeKey(text: string, key: PromptKey, value: string | null): string {
  const now = readKey(text, key);
  if (now.state === 'unclear' || now.state === 'missing' && value === null || now.state === 'set' && now.value === value) return text;
  const front = frontOf(text);
  if (front === 'unclear') return text;
  const line = value === null ? '' : `${key}:${value ? ' ' : ''}${written(value)}`;
  if (!front) {
    const end = /\r?\n/.exec(text)?.[0] ?? '\n';
    return `---${end}${line}${end}---${end}${text}`;
  }
  const { lines, close } = front;
  const place = placeOf(front, key);
  // In front of the closing line, so that no comment gets another key below it.
  if (!place) return joined([...lines.slice(0, close), { text: line, end: lines[0].end }, ...lines.slice(close)]);
  const { index, name, colon, space, comment } = place;
  const others = lines.slice(1, close).filter((_, at) => at + 1 !== index);
  const rest = lines.slice(close + 1);
  if (value === null && !comment.trim()) {
    if (others.some((other) => other.text.trim() && !other.text.trim().startsWith('#'))) return joined([...lines.slice(0, index), ...lines.slice(index + 1)]);
    // Front matter without a key cannot be read, so it goes with its last one. A comment in it, or a text that
    // would then begin like front matter, keeps it, with the key empty.
    if (!others.length && !ruleFirst.test(joined(rest))) return joined(rest);
  }
  const text2 = value ? `${name}${colon}${space || ' '}${written(value)}${comment}` : `${name}${colon}${comment.trim() ? ` ${comment.trimStart()}` : ''}`;
  return joined([...lines.slice(0, index), { ...lines[index], text: text2 }, ...lines.slice(index + 1)]);
}
