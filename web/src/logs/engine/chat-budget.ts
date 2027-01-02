import type { ChatLimits, LogsState } from './types';

export const TOKENS = { fixed: 1600, overview: 600, history: 800, question: 500, work: 1000, task: 200, results: 4000, scan: 3500 };
export const QUESTION_CHARS = 1500;
const CELL_CHARS = 160;
const EARLIER_ANSWER_CHARS = 1200;
const encoder = new TextEncoder();

export const number = (n: unknown): string => Number(n || 0).toLocaleString('en-US');
export const cut = (text: string, chars: number): string => text.length <= chars ? text : text.slice(0, Math.max(0, chars - 1)) + '…';
export const oneLine = (text: unknown): string => String(text ?? '').replace(/\s*\n\s*/g, ' ↵ ').trim();
export const tokensOf = (text: string, perToken: number): number => Math.ceil(encoder.encode(text).length / perToken);
export const asData = (text: unknown): string => String(text).replace(/<(\/?)results>/gi, '<$1 results>');

type Cell = string | number | null | undefined;
type Found = {
  levels: Cell[][];
  kinds: Cell[][];
  sessions: Cell[][];
  steps: Cell[][];
  runs: Cell[][];
  failed: Cell[][];
};

export function overviewText(state: Pick<LogsState, 'range' | 'complete' | 'moreFrom' | 'partial'>, zone: string, found: Found): string {
  const format = new Intl.DateTimeFormat('sv-SE', { timeZone: zone, year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });
  const at = (value: unknown) => {
    const time = typeof value === 'number' ? value : Date.parse(String(value));
    return Number.isFinite(time) ? format.format(time) : '';
  };
  const hm = (value: unknown) => at(value).slice(11);
  let previousRun = '';
  const stepNames = found.steps.map(([run, name]) => {
    const runName = String(run ?? '');
    const text = `${runName === previousRun ? '…' : runName}/${String(name ?? '')}`;
    previousRun = runName;
    return text;
  });
  const open = state.range?.to === null || state.range?.to === undefined || state.range?.to === '';
  return [
    `RANGE ${at(state.range?.from)} to ${open ? 'now, open' : at(state.range?.to)} ${zone}, now ${at(Date.now())}`,
    `COMPLETE ${state.complete ? 'yes' : `no, loaded only up to ${state.moreFrom ? at(state.moreFrom) : 'where it stopped'}`}`,
    `SESSIONS LOADED ${found.sessions.map(item => String(item[0]) + ((state.partial || []).includes(String(item[0])) ? ' (only part)' : '')).join(', ') || 'none'}; steps in the range: ${stepNames.join(', ') || 'none'}`,
    `LEVELS ${found.levels.map(([level, n]) => `${level} ${n}`).join(', ')}`,
    `EVENTS ${found.kinds.slice(0, 12).map(([event, n]) => `${event} ${n}`).join(', ')}${found.kinds.length > 12 ? ', …' : ''}`,
    ...found.runs.map(([run, total, done, bad, other, started, finished]) => `RUNS ${run}: ${total} steps, ${done} done, ${bad} failed` +
      (other ? `, ${other} other` : '') + `, ${hm(started) || '?'} to ${finished ? hm(finished) : 'now'}`),
    ...found.failed.map(([id, name, ts, attempts, why]) => `FAILED [#${id}] ${name} ${hm(ts)}` +
      (attempts ? ` after ${attempts} attempts` : '') + `: ${cut(oneLine(why), CELL_CHARS)}`)
  ].join('\n');
}

export type ChatHistory = { question: string; answer: string }[];
export type ChatWork = { line: string; short: string; learned?: string };
export type RenderedResult = { text: string; ids: number[] };
export type ChatResult = { render(chars: number): RenderedResult };

export type BudgetQuestion = {
  limits: Pick<ChatLimits, 'limit' | 'chars_per_token'>;
  overview: string;
  history: ChatHistory;
  question: string;
  work: ChatWork[];
  results: ChatResult[];
  why: string;
  spent: { prompt: number; completion: number; ms: number; calls?: number };
  calls: number;
};

function historyText(history: ChatHistory, chars: number): string {
  if (!history.length) return '';
  const text = 'EARLIER QUESTIONS OF THIS RANGE\n' + history.slice(-2).map(item =>
    `Q: ${oneLine(item.question)}\nA: ${cut(oneLine(item.answer), EARLIER_ANSWER_CHARS)}`).join('\n');
  return cut(text, chars);
}

function workText(q: BudgetQuestion, chars: number): string {
  const shortened = q.work.map(() => false);
  const text = () => [...q.work.map((item, i) => (shortened[i] ? item.short : item.line) +
    (item.learned ? `\n  learned: ${cut(item.learned, 300)}` : '')), ...(q.why ? [`STOP: ${q.why}`] : [])].join('\n');
  for (let i = 0; i < q.work.length && text().length > chars; i++) shortened[i] = true;
  const all = text();
  return all.length <= chars ? all : '(earlier lookups left out)\n' + all.slice(all.length - chars + 30).replace(/^[^\n]*\n/, '');
}

function resultsText(q: BudgetQuestion, chars: number): RenderedResult {
  const last = q.results.at(-1);
  const before = q.results.at(-2);
  if (!last) return { text: '', ids: [] };
  const first = last.render(chars);
  if (!before) return first;
  const whole = before.render(Infinity);
  return first.text.length + 2 + whole.text.length <= chars
    ? { text: `${first.text}\n\n${whole.text}`, ids: [...first.ids, ...whole.ids] } : first;
}

export function tableResult(title: string, columns: string[], rows: unknown[][], more: boolean): ChatResult {
  const cell = (value: unknown) => value === null || value === undefined ? '' : value instanceof Uint8Array ? `[${value.length} bytes]`
    : asData(cut(oneLine(value), CELL_CHARS)).replace(/\|/g, '\\|');
  const texts = rows.map(row => row.map(cell));
  const keep = columns.map((_, i) => texts.some(row => row[i] !== ''));
  const empty = columns.filter((_, i) => !keep[i]);
  const names = columns.filter((_, i) => keep[i]);
  const lines: Array<{ cells: string[]; count: number }> = [];
  for (const row of texts.map(item => item.filter((_, i) => keep[i]))) {
    const previous = lines.at(-1);
    if (previous && previous.cells.join('\0') === row.join('\0')) previous.count++;
    else lines.push({ cells: row, count: 1 });
  }
  const repeated = lines.some(line => line.count > 1);
  const head = [...names, ...(repeated ? ['same_rows'] : [])].join(' | ');
  const idColumn = names.indexOf('id');
  const total = number(lines.length) + (more ? '+' : '');
  const label = (n: number) => `RESULT ${title}: ` + (lines.length ? (n ? `rows 1-${n} of ${total}` : `no rows fit, ${total} found`) : 'no rows') +
    (empty.length && lines.length ? `; empty columns left out: ${empty.join(', ')}` : '');
  return { render(chars) {
    const shown: string[] = [];
    const ids: number[] = [];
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
    return { text: cut(all.join('\n'), chars), ids };
  } };
}

export function textResult(text: string, ids: number[] = []): ChatResult {
  const data = asData(text);
  return { render: chars => ({ text: cut(data, chars), ids: chars >= data.length ? ids : [] }) };
}

function wholeLines(text: string, ids: number[], chars: number): RenderedResult {
  const lines = text.split('\n');
  let size = lines[0].length;
  let kept = 1;
  while (kept < lines.length && size + 1 + lines[kept].length <= chars) size += 1 + lines[kept++].length;
  return { text: lines.slice(0, kept).join('\n'), ids: ids.slice(0, kept - 1) };
}

export type ChatBody = {
  kind: string; overview: string; history: string; question: string; work: string; results: string;
  lookups_left: number; part: number; parts: number; look_for: string; spent: Record<string, number>;
};

export function build(q: BudgetQuestion, kind: string, extra: Record<string, unknown>, cap = Infinity): { body: ChatBody; ids: number[] } {
  const chars = (tokens: number) => Math.max(0, Math.floor(tokens * q.limits.chars_per_token));
  const notes = kind === 'notes';
  const body: ChatBody = {
    kind, overview: notes ? '' : cut(q.overview, chars(TOKENS.overview)), history: notes ? '' : historyText(q.history, chars(TOKENS.history)),
    question: q.question, work: notes ? '' : workText(q, chars(TOKENS.work)), results: '', lookups_left: Number(extra.lookups_left ?? 0),
    part: Number(extra.part ?? 0), parts: Number(extra.parts ?? 0), look_for: String(extra.look_for ?? ''), spent: { ...q.spent, calls: q.calls }
  };
  if (notes) {
    const part = wholeLines(String(extra.results ?? ''), (extra.ids as number[] | undefined) || [], cap);
    body.results = part.text;
    return { body, ids: part.ids };
  }
  const results = resultsText(q, Math.min(chars(room(q, body)), cap));
  body.results = results.text;
  return { body, ids: results.ids };
}

export function room(q: Pick<BudgetQuestion, 'limits'>, body: Pick<ChatBody, 'overview' | 'history' | 'question' | 'work'>): number {
  const used = TOKENS.fixed + TOKENS.task + tokensOf(body.overview, q.limits.chars_per_token) + tokensOf(body.history, q.limits.chars_per_token) +
    tokensOf(body.question, q.limits.chars_per_token) + tokensOf(body.work, q.limits.chars_per_token);
  return Math.max(0, Math.min(TOKENS.results, q.limits.limit - used));
}
