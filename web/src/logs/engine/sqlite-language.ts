import type { LogEventInfo } from './types';

const ID = 'sqlite';
const OWNER = 'sqlite';
const THEME = 'nightagent';
const CHECK_MS = 400;
const FIELD_EVENTS = 8;

const LEVELS: Record<string, string> = {
  error: 'Something failed for good, or needs a person',
  warn: 'Something went wrong and NightAgent deals with it, or left something out',
  info: 'An important moment in normal work',
  debug: 'Detail for an investigation. Off by default'
};

const TABLES: Record<string, { meaning: string; columns: Record<string, string> }> = {
  logs: { meaning: "Every row of this load: NightAgent's records and the rows of the step sessions that are loaded", columns: {
    id: 'Number of the row in this load, in order of arrival. #1204 in the chat', ts: 'Time as Unix milliseconds, UTC. Sort by ts, id',
    time: "Time as text in NightAgent's display timezone, such as 2026-12-18 21:04:05.123", level: 'error, warn, info or debug',
    event: 'What the row says, such as step.failed. The table events explains each one', area: 'The part of the event before the dot, such as step',
    run: 'The run, such as 2026-12-18_1700', step: 'The step, such as 02a-refactor.md',
    session: "The agent session of the attempt that wrote the row, as its harness names it. Empty on NightAgent's own records. A resumed attempt has the session it resumed. Not the same as steps.session",
    schedule: 'The recurring schedule', message: 'One sentence that says what happened', src: 'File and line of NightAgent that wrote the record',
    repeats: 'How often a folded record happened again', data: "The fields of the event as JSON, such as data ->> 'exit_code'", exact: '0 when the time is estimated, because the session has no times',
    bytes: 'Size of the original line', ref: 'Where the original line is. The same in every load',
    origin: 'ui for records reported by the page. Empty for other NightAgent records and agent sessions',
    source: 'The ID of the prompt source that the row is about. Only on source, step, prompt and queue events. Empty for the built-in inbox on step events and on older rows'
  } },
  runs: { meaning: 'The runs that overlap the range, as they are now', columns: {
    run: 'The run, such as 2026-12-18_1700', schedule: 'The recurring schedule that started it', started: 'Start, Unix milliseconds', finished: 'End, Unix milliseconds',
    paused: '1 while the run is paused', steps: 'Steps of the run', done: 'Steps that are done', failed: 'Steps that failed', other: 'Steps that are neither done nor failed'
  } },
  steps: { meaning: 'The steps of those runs, as they are now', columns: {
    run: 'The run', step: 'The step, such as 02a-refactor.md', chain: 'The chain of the step', status: 'Its state now, such as done or failed', attempts: 'Attempts so far',
    waits: 'Waits for usage limits so far', started: 'Start, Unix milliseconds', finished: 'End, Unix milliseconds', harness: 'The program that ran it', branch: 'The branch of its work',
    report: 'The state of its report', note: 'The text of its last state', session: 'Its session: kept, cut, removed or none'
  } },
  events: { meaning: 'The registry: every event that a row can have', columns: {
    name: 'The event, such as step.failed', level: 'Its level', area: 'The part before the dot', meaning: 'What it means', hint: 'What to do about it', fields: 'Its fields in data, as JSON'
  } }
};

const FUNCTIONS: Record<string, [string, string]> = {
  abs: ['abs(x)', 'The absolute value'], avg: ['avg(x)', 'The average of the values of a group'], ceil: ['ceil(x)', 'Rounded up'], char: ['char(x, …)', 'A text of these Unicode code points'],
  coalesce: ['coalesce(x, y, …)', 'The first value that is not NULL'], concat: ['concat(x, …)', 'The texts one after the other'],
  concat_ws: ['concat_ws(separator, x, …)', 'The texts with a separator between them'], count: ['count(x) or count(*)', 'The number of rows, or of values that are not NULL'],
  cume_dist: ['cume_dist() over (…)', 'Window: share of rows up to this one'], date: ['date(time, modifier, …)', 'The date as YYYY-MM-DD'],
  datetime: ['datetime(time, modifier, …)', 'Date and time as YYYY-MM-DD HH:MM:SS'], dense_rank: ['dense_rank() over (…)', 'Window: rank without gaps'],
  exp: ['exp(x)', 'e to the power x'], first_value: ['first_value(x) over (…)', 'Window: the first value of the frame'], floor: ['floor(x)', 'Rounded down'],
  format: ['format(pattern, …)', 'A text made from a pattern, like printf'], glob: ['glob(pattern, x)', 'Whether x fits a pattern with * and ?, case-sensitive'],
  group_concat: ['group_concat(x, separator)', 'The values of a group joined to one text'], hex: ['hex(x)', 'The bytes as hexadecimal'], iif: ['iif(condition, x, y)', 'x if the condition holds, else y'],
  ifnull: ['ifnull(x, y)', 'x, or y if x is NULL'], instr: ['instr(x, y)', 'Position of y in x, from 1; 0 if it is not there'], json: ['json(x)', 'The JSON text, minified'],
  json_array: ['json_array(x, …)', 'A JSON array of the values'], json_array_length: ['json_array_length(json, path)', 'The number of elements of a JSON array'],
  json_each: ['json_each(json, path)', 'Table: one row per element of a JSON array or object'],
  json_extract: ['json_extract(json, path, …)', "A value from JSON, such as json_extract(data, '$.exit_code'). data ->> 'exit_code' is shorter"],
  json_group_array: ['json_group_array(x)', 'The values of a group as a JSON array'], json_group_object: ['json_group_object(name, value)', 'The values of a group as a JSON object'],
  json_object: ['json_object(name, value, …)', 'A JSON object of these names and values'],
  json_pretty: ['json_pretty(json)', 'The JSON text, indented'], json_quote: ['json_quote(x)', 'x as a JSON value'], json_tree: ['json_tree(json, path)', 'Table: one row per element of JSON, also nested ones'],
  json_type: ['json_type(json, path)', 'The JSON type of a value: object, array, text, integer, real, true, false or null'], json_valid: ['json_valid(x)', '1 if x is valid JSON'],
  julianday: ['julianday(time, modifier, …)', 'The time as a Julian day number'], lag: ['lag(x, offset, default) over (…)', 'Window: the value of an earlier row'],
  last_value: ['last_value(x) over (…)', 'Window: the last value of the frame'], lead: ['lead(x, offset, default) over (…)', 'Window: the value of a later row'],
  length: ['length(x)', 'Characters of a text, bytes of a blob'], like: ['like(pattern, x)', 'Whether x fits a pattern with % and _, ignoring case'],
  ln: ['ln(x)', 'The natural logarithm'], log: ['log(x) or log(base, x)', 'The logarithm, base 10 unless given'], lower: ['lower(x)', 'The text in lower case'],
  ltrim: ['ltrim(x, characters)', 'The text without these characters at the start'], max: ['max(x, …)', 'The largest value: of a group, or of the arguments'],
  min: ['min(x, …)', 'The smallest value: of a group, or of the arguments'], mod: ['mod(x, y)', 'The remainder of x divided by y'],
  nth_value: ['nth_value(x, n) over (…)', 'Window: the value of row n of the frame'], ntile: ['ntile(n) over (…)', 'Window: which of n groups the row is in'],
  nullif: ['nullif(x, y)', 'NULL if x equals y, else x'], octet_length: ['octet_length(x)', 'Bytes of the value as text'],
  percent_rank: ['percent_rank() over (…)', 'Window: the rank as a share from 0 to 1'], pow: ['pow(x, y)', 'x to the power y'],
  printf: ['printf(pattern, …)', "A text made from a pattern, such as printf('%.1f', x)"], quote: ['quote(x)', 'x as an SQL literal'], random: ['random()', 'A random integer'],
  rank: ['rank() over (…)', 'Window: rank with gaps'],
  regexp: ["x regexp 'pattern'", 'Whether x fits a JavaScript regular expression, ignoring case. Also regexp(pattern, x)'],
  replace: ['replace(x, y, z)', 'x with every y replaced by z'], round: ['round(x, digits)', 'Rounded to that many digits after the point'],
  row_number: ['row_number() over (…)', 'Window: the number of the row, from 1'], rtrim: ['rtrim(x, characters)', 'The text without these characters at the end'],
  sign: ['sign(x)', '-1, 0 or 1'], sqrt: ['sqrt(x)', 'The square root'],
  strftime: ['strftime(format, time, modifier, …)', "The time as text in a format, such as strftime('%H:%M', ts / 1000, 'unixepoch')"],
  string_agg: ['string_agg(x, separator)', 'The values of a group joined to one text'], substr: ['substr(x, start, length)', 'Part of a text, from 1'],
  sum: ['sum(x)', 'The sum of the values of a group'], time: ['time(time, modifier, …)', 'The time as HH:MM:SS'],
  timediff: ['timediff(a, b)', 'The time from b to a, as text'], total: ['total(x)', 'The sum as a real number, 0 for no rows'],
  trim: ['trim(x, characters)', 'The text without these characters at both ends'], trunc: ['trunc(x)', 'The integer part'],
  typeof: ['typeof(x)', 'null, integer, real, text or blob'], unhex: ['unhex(x)', 'The bytes of a hexadecimal text'],
  unicode: ['unicode(x)', 'The code point of the first character'], unixepoch: ['unixepoch(time, modifier, …)', "Seconds since 1970. With 'subsec' it has milliseconds"],
  upper: ['upper(x)', 'The text in upper case'], zeroblob: ['zeroblob(n)', 'A blob of n zero bytes']
};

const KEYWORDS = ['all', 'and', 'as', 'asc', 'between', 'by', 'case', 'cast', 'collate', 'create', 'cross', 'current', 'delete', 'desc', 'distinct', 'drop', 'else', 'end', 'escape',
  'except', 'exists', 'explain', 'false', 'filter', 'first', 'following', 'from', 'full', 'glob', 'group', 'having', 'in', 'inner', 'insert', 'intersect', 'into', 'is', 'isnull',
  'join', 'last', 'left', 'like', 'limit', 'match', 'materialized', 'natural', 'nocase', 'not', 'notnull', 'null', 'nulls', 'offset', 'on', 'or', 'order', 'outer', 'over',
  'partition', 'plan', 'pragma', 'preceding', 'query', 'range', 'recursive', 'regexp', 'returning', 'right', 'row', 'rows', 'select', 'set', 'then', 'true', 'unbounded',
  'union', 'update', 'using', 'values', 'when', 'where', 'window', 'with'];
const READING = ['and', 'as', 'asc', 'between', 'by', 'case', 'cast', 'desc', 'distinct', 'else', 'end', 'except', 'exists', 'explain', 'from',
  'glob', 'group', 'having', 'in', 'inner', 'intersect', 'is', 'join', 'left', 'like', 'limit', 'not', 'null', 'offset', 'on', 'or', 'order',
  'over', 'partition', 'recursive', 'regexp', 'select', 'then', 'union', 'using', 'when', 'where', 'with'];
const TYPES = ['blob', 'int', 'integer', 'numeric', 'real', 'text'];
const JSON_PATH = /(?:->>?|\bjson_extract\s*\(\s*[\w.]*\s*,)\s*$/i;

export function stateAtEnd(text: string): { state: string; start: number } {
  let state = 'code';
  let start = -1;
  let closer = '';
  for (let i = 0; i < text.length; i++) {
    const c = text[i];
    if (state === 'code') {
      if (c === "'") [state, start] = ['string', i];
      else if (c === '"' || c === '`' || c === '[') [state, start, closer] = ['name', i, c === '[' ? ']' : c];
      else if (c === '-' && text[i + 1] === '-') state = 'line';
      else if (c === '/' && text[i + 1] === '*') { state = 'block'; i++; }
    } else if (state === 'string' && c === "'") {
      if (text[i + 1] === "'") i++; else state = 'code';
    } else if ((state === 'name' && c === closer) || (state === 'line' && c === '\n')) state = 'code';
    else if (state === 'block' && c === '*' && text[i + 1] === '/') { state = 'code'; i++; }
  }
  return { state, start };
}

function stringAt(line: string, at: number): { start: number; end: number; text: string } | null {
  for (let i = 0; i < line.length; i++) {
    if (line[i] === '-' && line[i + 1] === '-') return null;
    if (line[i] !== "'") continue;
    let end = i + 1;
    while (end < line.length && !(line[end] === "'" && line[end + 1] !== "'")) end += line[end] === "'" ? 2 : 1;
    if (at > i && at <= end) return { start: i, end, text: line.slice(i + 1, end).replace(/''/g, "'") };
    i = end;
  }
  return null;
}

const escapeRegExp = (text: string) => text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
const likeToRegExp = (pattern: string) => new RegExp('^' + escapeRegExp(pattern).replace(/%/g, '.*').replace(/_/g, '.') + '$', 'i');
const md = (text: unknown) => String(text ?? '').replace(/[\\`*_{}[\]()#+\-.!<>|~]/g, '\\$&');

function tablesOf(text: string): string[] {
  const named = [...text.matchAll(/\b(?:from|join)\s+([a-z_]\w*)/gi)].map(match => match[1].toLowerCase()).filter(name => TABLES[name]);
  return named.length ? [...new Set(named)] : ['logs'];
}

function fieldsOf(registry: LogEventInfo[], events: LogEventInfo[]): Map<string, { meaning: string; events: string[] }> {
  const fields = new Map<string, { meaning: string; events: string[] }>();
  for (const event of events.length ? events : registry) for (const field of event.fields || []) {
    const known = fields.get(field.name) || { meaning: field.meaning, events: [] };
    known.events.push(event.name);
    fields.set(field.name, known);
  }
  return fields;
}

function chosenEvents(text: string, registry: LogEventInfo[]): LogEventInfo[] {
  const patterns: string[] = [];
  for (const match of text.matchAll(/\bevent\s*(?:==?|\blike\b|\bglob\b)\s*'((?:[^']|'')*)'/gi)) patterns.push(match[1].replace(/''/g, "'"));
  for (const match of text.matchAll(/\bevent\s+in\s*\(([^)]*)\)/gi)) for (const item of match[1].matchAll(/'((?:[^']|'')*)'/g)) patterns.push(item[1].replace(/''/g, "'"));
  const tests = patterns.map(pattern => /[%_*?]/.test(pattern) ? likeToRegExp(pattern.replace(/\*/g, '%').replace(/\?/g, '_')) : { test: (name: string) => name === pattern });
  return registry.filter(event => tests.some(test => test.test(event.name)));
}

function explainEvent(event: LogEventInfo): string {
  const parts = [`**${md(event.name)}** · ${md(event.level)}`, md(event.meaning)];
  if (event.hint) parts.push(`*What to do:* ${md(event.hint)}`);
  for (const [when, hint] of Object.entries(event.hints || {})) parts.push(`*If ${md(when)}:* ${md(hint)}`);
  if (event.fields?.length) parts.push(`*Fields in data:* ${event.fields.map(field => md(field.name)).join(', ')}`);
  return parts.join('\n\n');
}

const explainField = (name: string, field: { meaning: string; events: string[] }) => `**data ->> '${md(name)}'**\n\n${md(field.meaning)}\n\n*In:* ` +
  md(field.events.slice(0, FIELD_EVENTS).join(', ') + (field.events.length > FIELD_EVENTS ? ' …' : ''));

type Position = { lineNumber: number; column: number };
type Range = { startLineNumber: number; endLineNumber: number; startColumn: number; endColumn: number };
type Model = {
  getValue(): string; getValueInRange(range: Range): string; getLineContent(line: number): string;
  getWordUntilPosition(position: Position): { word: string; startColumn: number; endColumn: number };
  getWordAtPosition(position: Position): { word: string; startColumn: number; endColumn: number } | null;
  getVersionId(): number; isDisposed(): boolean; getPositionAt(offset: number): Position;
  onDidChangeContent(listener: () => void): { dispose(): void };
};
type Monaco = {
  MarkerSeverity: { Error: number };
  languages: {
    CompletionItemKind: Record<string, number>; CompletionItemInsertTextRule: { InsertAsSnippet: number };
    register(input: object): void; setLanguageConfiguration(id: string, config: object): void; setMonarchTokensProvider(id: string, tokens: object): void;
    registerCompletionItemProvider(id: string, provider: object): void; registerHoverProvider(id: string, provider: object): void;
  };
  editor: { defineTheme(name: string, theme: object): void; setModelMarkers(model: Model, owner: string, marks: object[]): void };
};
type Editor = { getModel(): Model };

function explainWord(word: string, text: string): string {
  const name = word.toLowerCase();
  if (TABLES[name]) return `**Table ${name}**\n\n${md(TABLES[name].meaning)}\n\n*Columns:* ${md(Object.keys(TABLES[name].columns).join(', '))}`;
  for (const table of [...tablesOf(text), ...Object.keys(TABLES)]) if (TABLES[table].columns[name]) return `**${table}.${md(name)}**\n\n${md(TABLES[table].columns[name])}`;
  if (FUNCTIONS[name]) return `**${md(FUNCTIONS[name][0])}**\n\n${md(FUNCTIONS[name][1])}`;
  if (LEVELS[name]) return `**${name}**\n\n${md(LEVELS[name])}`;
  return '';
}

function complete(monaco: Monaco, registry: LogEventInfo[], model: Model, position: Position) {
  const before = model.getValueInRange({ startLineNumber: 1, startColumn: 1, endLineNumber: position.lineNumber, endColumn: position.column });
  const lexical = stateAtEnd(before);
  if (lexical.state !== 'code' && lexical.state !== 'string') return { suggestions: [] };
  const kinds = monaco.languages.CompletionItemKind;
  if (lexical.state === 'string') {
    let typed = before.slice(lexical.start + 1);
    if (typed.includes('\n')) return { suggestions: [] };
    const head = before.slice(0, lexical.start);
    const range = (shift: number): Range => ({ startLineNumber: position.lineNumber, endLineNumber: position.lineNumber,
      startColumn: position.column - typed.length + shift, endColumn: position.column });
    if (JSON_PATH.test(head)) {
      const shift = typed.startsWith('$.') ? 2 : 0;
      typed = typed.slice(shift);
      return { suggestions: [...fieldsOf(registry, chosenEvents(model.getValue(), registry))].map(([name, field]) => ({ label: name, kind: kinds.Field, insertText: name,
        range: range(shift), detail: field.events.length === 1 ? field.events[0] : `${field.events.length} events`, documentation: { value: explainField(name, field) } })) };
    }
    const column = /\b([a-z_][\w.]*)\s*(?:==?|!=|<>|\bnot\s+like\b|\blike\b|\bglob\b|\bnot\s+in\s*\(|\bin\s*\()\s*(?:'(?:[^']|'')*'\s*,\s*)*$/i.exec(head)?.[1].toLowerCase().split('.').pop();
    if (column === 'event' || column === 'name') return { suggestions: registry.map(event => ({ label: event.name, kind: kinds.EnumMember, insertText: event.name,
      range: range(0), detail: event.level, documentation: { value: explainEvent(event) } })) };
    if (column === 'level') return { suggestions: Object.entries(LEVELS).map(([name, meaning]) => ({ label: name, kind: kinds.EnumMember, insertText: name, range: range(0), documentation: meaning })) };
    if (column === 'area') return { suggestions: [...new Set(registry.map(event => event.area))].map(name => ({ label: name, kind: kinds.EnumMember, insertText: name, range: range(0) })) };
    return { suggestions: [] };
  }
  const word = model.getWordUntilPosition(position);
  const range = { startLineNumber: position.lineNumber, endLineNumber: position.lineNumber, startColumn: word.startColumn, endColumn: word.endColumn };
  const beforeWord = before.slice(0, before.length - word.word.length);
  const previous = /([a-z_]\w*)\s*$/i.exec(beforeWord)?.[1].toLowerCase();
  const wantsTable = previous === 'from' || previous === 'join';
  const suggestions: Array<Record<string, unknown>> = Object.entries(TABLES).map(([name, table]) => ({ label: name, kind: kinds.Class, insertText: name, range,
    sortText: `${wantsTable ? '0' : '3'}${name}`, detail: 'table', documentation: table.meaning }));
  const seen = new Set<string>();
  for (const table of tablesOf(model.getValue())) for (const [name, meaning] of Object.entries(TABLES[table].columns)) {
    if (seen.has(name)) continue;
    seen.add(name);
    suggestions.push({ label: name, kind: kinds.Field, insertText: name, range, sortText: `${wantsTable ? '4' : '1'}${name}`, detail: `${table}.${name}`, documentation: meaning });
  }
  for (const [name, [signature, meaning]] of Object.entries(FUNCTIONS)) suggestions.push({ label: name, kind: kinds.Function, insertText: name === 'regexp' ? name : `${name}($0)`,
    range, sortText: `2${name}`, detail: signature, documentation: meaning, insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet });
  for (const name of READING) suggestions.push({ label: name, kind: kinds.Keyword, insertText: name, range, sortText: `5${name}` });
  return { suggestions };
}

function hover(registry: LogEventInfo[], model: Model, position: Position) {
  const line = model.getLineContent(position.lineNumber);
  const text = model.getValue();
  const literal = stringAt(line, position.column - 1);
  if (literal) {
    const range = { startLineNumber: position.lineNumber, endLineNumber: position.lineNumber, startColumn: literal.start + 1, endColumn: literal.end + 2 };
    const event = registry.find(item => item.name === literal.text);
    if (event) return { range, contents: [{ value: explainEvent(event) }] };
    if (LEVELS[literal.text]) return { range, contents: [{ value: `**${literal.text}**\n\n${md(LEVELS[literal.text])}` }] };
    const name = literal.text.replace(/^\$\./, '');
    const field = JSON_PATH.test(line.slice(0, literal.start)) && fieldsOf(registry, chosenEvents(text, registry)).get(name);
    return field ? { range, contents: [{ value: explainField(name, field) }] } : null;
  }
  const word = model.getWordAtPosition(position);
  const value = word && explainWord(word.word, text);
  return word && value ? { range: { startLineNumber: position.lineNumber, endLineNumber: position.lineNumber, startColumn: word.startColumn, endColumn: word.endColumn }, contents: [{ value }] } : null;
}

function namedWord(message: string): string {
  const quoted = /"([^"]+)"/.exec(message);
  if (quoted) return quoted[1];
  return (/\s*:\s*([^\s:]+?)(?:\(\))?\s*$/.exec(message) || /\bfunction\s+([^\s(]+)\(\)/.exec(message))?.[1] || '';
}

export function markOf(text: string, message: string): { start: number; end: number } {
  const word = namedWord(message);
  for (const wanted of word ? [...new Set([word, word.split('.').pop() as string])] : []) {
    const found = [...text.matchAll(new RegExp(`(?<![\\w$])${escapeRegExp(wanted)}(?![\\w$])`, 'gi'))];
    if (found.length === 1) return { start: found[0].index, end: found[0].index + wanted.length };
    if (found.length > 1) break;
  }
  const lines = text.split('\n');
  const first = Math.max(0, lines.findIndex(line => line.trim()));
  const start = lines.slice(0, first).reduce((sum, line) => sum + line.length + 1, 0);
  return { start, end: start + lines[first].length };
}

const tokens = { ignoreCase: true, defaultToken: '', keywords: KEYWORDS, types: TYPES, functions: Object.keys(FUNCTIONS), tokenizer: {
  root: [[/--.*$/, 'comment'], [/\/\*/, 'comment', '@comment'], [/[xX]'[0-9a-fA-F]*'/, 'string.binary'], [/'/, 'string', '@string'], [/"/, 'identifier.quoted', '@doubleQuoted'],
    [/`/, 'identifier.quoted', '@backQuoted'], [/\[/, 'identifier.quoted', '@bracketed'], [/\?\d*|[:@$][a-zA-Z_]\w*/, 'variable'],
    [/0[xX][0-9a-fA-F]+|(\d+(\.\d*)?|\.\d+)([eE][-+]?\d+)?/, 'number'], [/[a-zA-Z_][\w$]*(?=\s*\()/, { cases: { '@functions': 'predefined', '@keywords': 'keyword', '@types': 'type', '@default': 'identifier' } }],
    [/[a-zA-Z_][\w$]*/, { cases: { '@keywords': 'keyword', '@types': 'type', '@default': 'identifier' } }], [/->>|->|\|\||<<|>>|<=|>=|==|!=|<>|[-+*/%&|~<>=]/, 'operator'], [/[;,.]/, 'delimiter'], [/[()]/, '@brackets']],
  comment: [[/[^*]+/, 'comment'], [/\*\//, 'comment', '@pop'], [/\*/, 'comment']], string: [[/[^']+/, 'string'], [/''/, 'string'], [/'/, 'string', '@pop']],
  doubleQuoted: [[/[^\"]+/, 'identifier.quoted'], [/""/, 'identifier.quoted'], [/"/, 'identifier.quoted', '@pop']], backQuoted: [[/[^`]+/, 'identifier.quoted'], [/``/, 'identifier.quoted'], [/`/, 'identifier.quoted', '@pop']],
  bracketed: [[/[^\]]+/, 'identifier.quoted'], [/]/, 'identifier.quoted', '@pop']]
} };

export function createSQLiteLanguage(deps: {
  registry: () => LogEventInfo[];
  check: (sql: string) => Promise<{ message: string } | null>;
  onRows: (listener: () => void) => () => void;
}) {
  let installed: { id: string; theme: string; watch(editor: Editor): { check(): void; dispose(): void } } | null = null;
  function language(monaco: Monaco) {
    if (installed) return installed;
    monaco.languages.register({ id: ID, aliases: ['SQLite'] });
    monaco.languages.setLanguageConfiguration(ID, { comments: { lineComment: '--', blockComment: ['/*', '*/'] }, brackets: [['(', ')']],
      autoClosingPairs: [{ open: '(', close: ')' }, { open: "'", close: "'", notIn: ['string', 'comment'] }, { open: '"', close: '"', notIn: ['string', 'comment'] }],
      surroundingPairs: [{ open: '(', close: ')' }, { open: "'", close: "'" }, { open: '"', close: '"' }] });
    monaco.languages.setMonarchTokensProvider(ID, tokens);
    monaco.languages.registerCompletionItemProvider(ID, { triggerCharacters: ["'", '.', '$'], provideCompletionItems: (model: Model, position: Position) => complete(monaco, deps.registry(), model, position) });
    monaco.languages.registerHoverProvider(ID, { provideHover: (model: Model, position: Position) => hover(deps.registry(), model, position) });
    monaco.editor.defineTheme(THEME, { base: 'vs-dark', inherit: true, rules: [
      { token: 'keyword', foreground: 'F2B84B' }, { token: 'type', foreground: 'FFA1A9' }, { token: 'predefined', foreground: '9B9FFF' },
      { token: 'string', foreground: '73E3A8' }, { token: 'string.binary', foreground: 'FFD37D' }, { token: 'number', foreground: 'FFD37D' },
      { token: 'comment', foreground: '8A8FB8', fontStyle: 'italic' }, { token: 'identifier.quoted', foreground: 'C8CCEF' },
      { token: 'variable', foreground: 'FFA1A9' }, { token: 'operator', foreground: 'A3A7C7' }, { token: 'delimiter', foreground: 'A3A7C7' }
    ], colors: { 'editor.background': '#0F1229', 'editor.lineHighlightBackground': '#161936', 'editorLineNumber.foreground': '#5A6090',
      'editorLineNumber.activeForeground': '#A3A7C7', 'editorCursor.foreground': '#F2B84B', 'editor.selectionBackground': '#3A416C' } });
    installed = { id: ID, theme: THEME, watch(editor) {
      const model = editor.getModel();
      let timer: ReturnType<typeof setTimeout> | null = null;
      async function check() {
        const version = model.getVersionId();
        const text = model.getValue();
        const answer = text.trim() ? await deps.check(text) : null;
        if (model.isDisposed() || model.getVersionId() !== version) return;
        const marks: object[] = [];
        if (answer) {
          const mark = markOf(text, answer.message);
          const from = model.getPositionAt(mark.start);
          const to = model.getPositionAt(mark.end);
          marks.push({ message: answer.message, source: 'SQLite', severity: monaco.MarkerSeverity.Error, startLineNumber: from.lineNumber,
            startColumn: from.column, endLineNumber: to.lineNumber, endColumn: to.column });
        }
        monaco.editor.setModelMarkers(model, OWNER, marks);
      }
      const soon = () => { if (timer) clearTimeout(timer); timer = setTimeout(() => void check().catch(error => console.error(error)), CHECK_MS); };
      const changed = model.onDidChangeContent(soon);
      const off = deps.onRows(soon);
      soon();
      return { check: soon, dispose: () => { if (timer) clearTimeout(timer); changed.dispose(); off(); } };
    } };
    return installed;
  }
  return { language };
}

export const sqliteLanguage = createSQLiteLanguage({
  registry: () => window.logsPage?.info?.events || [],
  check: sql => window.logsDB.check(sql),
  onRows: listener => window.logsPage.on('rows', listener)
});
