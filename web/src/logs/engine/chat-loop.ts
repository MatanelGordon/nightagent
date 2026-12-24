import { requestResponse } from '../../lib/api';
import { asData, build, cut, number, oneLine, overviewText, QUESTION_CHARS, room, tableResult, textResult, TOKENS,
  tokensOf, type BudgetQuestion, type ChatHistory, type ChatResult, type ChatWork } from './chat-budget';
import type { ChatLimits, ChatView, Fetcher, LogsDB, LogsPageHooks } from './types';

export const DEFAULTS: ChatLimits = { ready: true, limit: 11_800, reply: 4_000, rounds: 8, calls: 16, chars_per_token: 3 };
const READ_CHARS = 6_000;
const SCAN_PARTS = 6;
const SCAN_ROWS = 5_000;
const SCAN_ROW_CHARS = 1_200;
const LOOKUP_ROWS = 500;
const WRONG_LIMIT = 3;
const BUSY_TRIES = 10;
const BUSY_MS = 1_000;
const MOST_ROWS = 200_000;
const TABLES = 'logs(id, ts, time, level, event, area, run, step, session, schedule, message, src, repeats, data, exact, bytes, ref, origin, source)\n' +
  'runs(run, schedule, started, finished, paused, steps, done, failed, other)\n' +
  'steps(run, step, chain, status, attempts, waits, started, finished, harness, branch, report, note, session)\n' +
  'events(name, level, area, meaning, hint, fields)';
const BUSY = 'Another question is being answered. Try again in a moment.';
const NO_MODEL = 'Choose a model for Logs inquiry in Settings › LLM models.';
export const NEW_RANGE = 'A new range was chosen, so this question ended.';
const NO_CALLS = 'No calls are left. Answer from what you have, and say so.';

type Spent = { calls: number; prompt: number; completion: number; ms: number };
type Choice = { action: string; note?: unknown; sql?: unknown; target?: unknown; question?: unknown; problem?: unknown };
type Reply = Record<string, unknown> & { usage?: { prompt?: number; completion?: number }; estimated?: boolean };

export type ChatQuestion = BudgetQuestion & {
  view: ChatView;
  load: number;
  controller: AbortController;
  limits: ChatLimits;
  calls: number;
  lookups: number;
  wrong: number;
  spent: Spent;
  estimated: boolean;
  work: ChatWork[];
  results: ChatResult[];
  ran: Map<string, string>;
  shown: Set<number>;
  answered: boolean;
  readSize: number;
  stopped?: string;
  halt: (error: Error) => void;
  halted: Promise<never>;
  finished: Promise<void>;
};

class Ended extends Error {
  readonly settings: boolean;
  constructor(message: string, options: { settings?: boolean } = {}) { super(message); this.settings = Boolean(options.settings); }
}
class NoRoom extends Error {}

export type ChatLoopOptions = {
  db: LogsDB;
  page: LogsPageHooks;
  fetcher?: Fetcher;
  baseURI?: string;
  sleep?: (ms: number) => Promise<void>;
  now?: () => number;
};

export function createChatLoop(options: ChatLoopOptions) {
  const { db, page } = options;
  const fetcher = options.fetcher || fetch;
  const sleep = options.sleep || (ms => new Promise(resolve => setTimeout(resolve, ms)));
  const now = options.now || (() => performance.now());
  const literal = (value: unknown) => `'${String(value).replace(/'/g, "''")}'`;

  function start(text: string, view: ChatView, history: ChatHistory): ChatQuestion {
    const partial: Omit<ChatQuestion, 'halted' | 'halt' | 'finished'> = {
      question: String(text).trim().slice(0, QUESTION_CHARS), view, history, load: db.state.load, controller: new AbortController(),
      limits: { ...DEFAULTS, ...(page.info?.chat || {}) }, calls: 0, lookups: 0, wrong: 0,
      spent: { calls: 0, prompt: 0, completion: 0, ms: 0 }, estimated: false, work: [], results: [], ran: new Map(),
      shown: view.shown, overview: '', why: '', answered: false, readSize: 0
    };
    let halt!: (error: Error) => void;
    const halted = new Promise<never>((_, reject) => { halt = reject; });
    void halted.catch(() => undefined);
    const q = { ...partial, halt, halted, finished: Promise.resolve() } as ChatQuestion;
    q.finished = run(q);
    return q;
  }

  async function run(q: ChatQuestion): Promise<void> {
    try {
      if (!db.state.rows) throw new Ended('No rows are loaded. Choose a range first.');
      await search(q);
    } catch (error) {
      if (!q.stopped) q.view.say(error instanceof Ended ? error.message : `The question ended: ${(error as Error).message || error}`, { settings: error instanceof Ended && error.settings });
    } finally {
      if (q.stopped) q.view.say(q.stopped);
    }
  }

  async function stop(q: ChatQuestion | null, why: string): Promise<void> {
    if (!q) return;
    if (!q.stopped) {
      q.stopped = why;
      q.controller.abort();
      void db.stopQuery('chat');
      q.halt(new Ended(why));
    }
    await q.finished;
  }

  function alive(q: ChatQuestion): void {
    if (!q.stopped && db.state.load !== q.load) void stop(q, NEW_RANGE);
    if (q.stopped) throw new Ended(q.stopped);
  }

  async function until<T>(q: ChatQuestion, promise: Promise<T>): Promise<T> {
    const value = await Promise.race([promise, q.halted]);
    alive(q);
    return value;
  }

  async function search(q: ChatQuestion): Promise<void> {
    q.overview = await overview(q);
    for (;;) {
      if (q.wrong >= WRONG_LIMIT) q.why = 'Three queries in a row were wrong. Answer now from what you have, and say what is missing.';
      else if (q.lookups >= q.limits.rounds) q.why = 'No lookups are left. Answer from what you have, and say so.';
      else if (q.calls >= q.limits.calls - 1) q.why = NO_CALLS;
      if (q.why) break;
      const choice = await nextAction(q);
      learned(q, choice.note);
      if (choice.action === 'answer') break;
      q.lookups++;
      await act(q, choice);
    }
    await answer(q);
  }

  async function nextAction(q: ChatQuestion): Promise<Choice> {
    let issue = '';
    for (let attempt = 0; attempt < 2; attempt++) {
      if (q.calls >= q.limits.calls - 1) return { action: 'answer' };
      let reply: Reply;
      try { ({ reply } = await json(q, 'action', { lookups_left: Math.max(0, q.limits.rounds - q.lookups) })); }
      catch (error) { if (!(error instanceof NoRoom)) throw error; q.why ||= NO_CALLS; return { action: 'answer' }; }
      if (!reply.problem) return reply as Choice;
      issue = String(reply.problem);
      q.view.step('The model gave no usable action', issue);
    }
    throw new Ended(`The model did not give a usable action twice, so the question ended. ${issue}`);
  }

  function learned(q: ChatQuestion, note: unknown): void {
    const text = oneLine(note);
    if (text && q.work.length) q.work.at(-1)!.learned = text;
  }

  async function act(q: ChatQuestion, choice: Choice): Promise<void> {
    if (choice.action === 'sql') return lookup(q, choice.sql);
    if (choice.action === 'read') return read(q, choice.target);
    if (choice.action === 'load') return loadStep(q, choice.target);
    return scan(q, choice.sql, choice.question);
  }

  function noted(q: ChatQuestion, line: string, result: ChatResult, short = line): void {
    q.work.push({ line, short });
    q.results.push(result);
  }

  const spare = (q: ChatQuestion, kind: string) => q.calls < q.limits.calls - (kind === 'answer' ? 0 : 1);

  async function call(q: ChatQuestion, kind: string, extra: Record<string, unknown> = {}) {
    let cap = Infinity;
    for (let waited = 0;;) {
      const built = build(q, kind, extra, cap);
      q.calls++;
      const started = now();
      let response: Response;
      try {
        response = await until(q, requestResponse('logs/chat', { fetcher, baseURI: options.baseURI, method: 'POST',
          headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(built.body), signal: q.controller.signal, cache: 'no-store',
          ignoreFailure: async failed => failed.status === 503
            && ((await failed.json().catch(() => ({}))) as { error?: string }).error === NO_MODEL }));
      } catch (error) {
        alive(q);
        throw new Ended(`NightAgent cannot be reached: ${(error as Error).message}`);
      }
      if (response.status === 409) {
        if (++waited > BUSY_TRIES || !spare(q, kind)) throw new Ended(BUSY);
        await until(q, sleep(BUSY_MS));
        continue;
      }
      const halving = response.status === 413 && cap === Infinity && built.body.results.length > 0;
      if (halving && !spare(q, kind) && kind !== 'answer') throw new NoRoom();
      if (halving && spare(q, kind)) { cap = Math.floor(built.body.results.length / 2); continue; }
      if (!response.ok) {
        const issue = ((await until(q, response.json().catch(() => ({})))) as { error?: string }).error || `The server answered ${response.status}.`;
        if (response.status !== 413) throw new Ended(issue, { settings: response.status === 502 || response.status === 503 });
        throw new Ended(`The question does not fit into one call${cap < Infinity ? ', even with half the results. ' : '. '}${issue} Ask about less, or choose a shorter range.`);
      }
      for (const id of built.ids) q.shown.add(id);
      return { response, started, ids: built.ids };
    }
  }

  async function json(q: ChatQuestion, kind: string, extra: Record<string, unknown>): Promise<{ reply: Reply; ids: number[] }> {
    const { response, started, ids } = await call(q, kind, extra);
    const reply = await until(q, response.json()) as Reply;
    spend(q, reply, started);
    return { reply, ids };
  }

  function spend(q: ChatQuestion, reply: Reply, started: number): void {
    q.spent.prompt += reply.usage?.prompt || 0;
    q.spent.completion += reply.usage?.completion || 0;
    q.spent.ms += Math.round(now() - started);
    q.estimated ||= Boolean(reply.estimated);
  }

  async function answer(q: ChatQuestion): Promise<void> {
    const { response, started } = await call(q, 'answer');
    if (!response.body) throw new Ended('The answer stopped early: the connection to NightAgent broke off.');
    const reader = response.body.getReader();
    const decoder = new TextDecoder();
    let held = '';
    let end: Reply | null = null;
    let issue = '';
    q.view.streaming(true);
    try {
      for (;;) {
        const { done, value } = await until(q, reader.read());
        if (done) break;
        held += decoder.decode(value, { stream: true });
        for (let at; (at = held.indexOf('\n')) >= 0;) {
          const line = held.slice(0, at);
          held = held.slice(at + 1);
          let item: Reply & { text?: string; end?: boolean; error?: string };
          try { item = JSON.parse(line); } catch { continue; }
          if (typeof item.text === 'string') q.view.text(item.text);
          else if (item.end) end = item;
          else if (item.error) issue = item.error;
        }
      }
    } catch {
      q.view.streaming(false);
      alive(q);
      issue = 'The answer stopped early: the connection to NightAgent broke off.';
    }
    spend(q, end || {}, started);
    if (!end && !issue) issue = 'The answer stopped early: the connection to NightAgent broke off.';
    q.view.streaming(false);
    if (issue) q.view.say(issue);
    q.answered = !issue;
  }

  async function overview(q: ChatQuestion): Promise<string> {
    const rows = (sql: string) => until(q, db.query(sql, { owner: 'chat', limit: 50 })).then(answer => answer.rows as Array<Array<string | number | null>>);
    const step = q.view.step('Looking over the loaded rows…');
    const found = {
      levels: await rows("select level, count(*) from logs group by level order by case level when 'error' then 0 when 'warn' then 1 when 'info' then 2 else 3 end"),
      kinds: await rows('select event, count(*) n from logs group by event order by n desc, event limit 13'),
      sessions: await rows("select distinct run || '/' || step from logs where event like 'session.%' and step is not null order by 1 limit 20"),
      steps: await rows('select run, step from steps order by started, run, step limit 40'),
      runs: await rows('select run, coalesce(steps, 0), coalesce(done, 0), coalesce(failed, 0), coalesce(other, 0), started, finished from runs order by coalesce(failed, 0) > 0 desc, started desc limit 6'),
      failed: await rows("select id, step, ts, data ->> 'attempts', coalesce(data ->> 'err', message) from logs where event = 'step.failed' order by ts desc limit 4")
    };
    for (const [id] of found.failed) q.shown.add(Number(id));
    step.set(`Looked over ${number(db.state.rows)} loaded rows`);
    return overviewText(db.state, db.state.range?.zone || page.info?.timezone || 'UTC', found);
  }

  async function lookup(q: ChatQuestion, sql: unknown): Promise<void> {
    const text = String(sql || '').trim();
    const step = q.view.step('Running SQL…', text);
    if (!text) return wrong(q, step, text, 'The action sql needs a query in "sql".');
    const key = `${text}\0${db.state.rows}`;
    if (q.ran.has(key)) {
      step.set('Did not run the same query again');
      noted(q, `- sql ${oneLine(text)}: not run again, the same as before`, textResult(`RESULT sql: not run again. You ran this query before and no rows came since. It gave ${q.ran.get(key)}.`), '- sql (the same query again): not run');
      return;
    }
    try {
      const result = await until(q, db.query(text, { owner: 'chat', limit: LOOKUP_ROWS }));
      q.wrong = 0;
      const count = number(result.rows.length) + (result.more ? '+' : '');
      q.ran.set(key, `${count} rows`);
      step.set(`Ran SQL: ${count}${result.rows.length === 1 ? ' row' : ' rows'}`);
      step.add({ type: 'table', columns: result.columns, rows: result.rows.slice(0, 20), more: result.rows.length > 20 });
      noted(q, `- sql ${oneLine(text)}: ${count} rows`, tableResult('sql', result.columns, result.rows, result.more), `- sql (query left out): ${count} rows`);
    } catch (error) {
      alive(q);
      const failure = error as Error & { kind?: string };
      wrong(q, step, text, failure.kind === 'time' ? 'It ran longer than 5 seconds and was stopped. Narrow it: a condition on ts, event or step, fewer columns, or a limit.' : failure.message);
    }
  }

  function wrong(q: ChatQuestion, step: ReturnType<ChatView['step']>, sql: string, message: string): void {
    q.wrong++;
    step.set(`SQL failed: ${cut(oneLine(message), 120)}`);
    noted(q, `- sql ${oneLine(sql)}: error: ${oneLine(message)}`, textResult(`RESULT sql: error: ${message}\nThe tables are:\n${TABLES}`), '- sql (query left out): error');
  }

  async function read(q: ChatQuestion, target: unknown): Promise<void> {
    const match = /^#?(\d+)(?:\/(\d+))?$/.exec(String(target || '').trim());
    const step = q.view.step(`Reading row ${oneLine(target)}…`);
    if (!match) { step.set(`Could not read ${oneLine(target)}`); noted(q, `- read ${oneLine(target)}: not a row id`, textResult(`RESULT read: "${oneLine(target)}" is not a row id such as 1204 or 1204/2.`)); return; }
    const id = Number(match[1]);
    const part = Math.max(1, Number(match[2] || 1));
    const row = await until(q, db.row(id));
    if (!row) { step.set(`Row ${id} is not loaded`); noted(q, `- read ${id}: no such row`, textResult(`RESULT read ${id}: there is no row ${id} in the loaded range.`)); return; }
    q.readSize ||= readSize(q);
    const size = q.readSize;
    let text = '';
    let total = 0;
    let failed: { why: string; short: string } | null = null;
    try {
      const result = await until(q, db.raw({ ref: row.ref, view: 'text', offset: (part - 1) * size, length: size }, q.controller.signal));
      text = result.text; total = result.total || text.length;
    } catch (error) {
      alive(q);
      const failure = error as Error & { short?: string };
      failed = { why: String(failure.message || failure).replace(/\.$/, ''), short: String(failure.short || failure.message || failure) };
      const whole = `${row.message}\n${JSON.stringify(row.data ?? {})}`;
      text = whole.slice((part - 1) * size, part * size); total = whole.length;
    }
    const count = Math.max(1, Math.ceil(total / size));
    const parts = count > 1 ? `, part ${part} of ${count}` : '';
    step.set(`Read row ${id}${failed ? `: its full text could not be read (${oneLine(failed.short)}), only its short form` : ''}${parts}`);
    step.add({ type: 'code', text: cut(text, 2_000) });
    const said = failed ? `the full text is not available (${oneLine(failed.why)}), only the short form${parts}` : `part ${part} of ${count}`;
    noted(q, `- read ${id}${part > 1 ? `/${part}` : ''}: ${said}`, textResult(`RESULT read ${id}: ${said}, ${row.time} ${row.event}${row.step ? ` ${row.step}` : ''}\n${text}`, [id]));
  }

  function readSize(q: ChatQuestion): number {
    const body = build(q, 'action', {}).body;
    const full = room(q, { ...body, work: 'w'.repeat(Math.floor(TOKENS.work * q.limits.chars_per_token)) });
    return Math.max(200, Math.min(READ_CHARS, Math.floor(full * q.limits.chars_per_token) - 200));
  }

  async function loadStep(q: ChatQuestion, target: unknown): Promise<void> {
    const [run, ...rest] = String(target || '').trim().split('/');
    const name = rest.join('/');
    const step = q.view.step(`Adding the session of ${oneLine(name || target)}…`);
    const known = run && name ? (await until(q, db.query(`select session from steps where run = ${literal(run)} and step = ${literal(name)}`, { owner: 'chat', limit: 1 }))).rows : [];
    if (!known.length) { step.set(`No step ${oneLine(target)} in the range`); noted(q, `- load ${oneLine(target)}: not a step of the range`, textResult(`RESULT load: ${oneLine(target)} is not run/step of a step in the loaded range. The overview names the steps.`)); return; }
    const source = `${run}/${name}`;
    const partial = db.state.partial.includes(source);
    const loaded = db.state.range?.allSteps || db.state.sources.includes(source) && !partial;
    let note = loaded ? ', loaded already' : '';
    if (!loaded) {
      const added = db.state.rows >= MOST_ROWS
        ? { rows: 0, damaged: 0, added: false, reason: 'limit', message: 'the page holds the most rows it can.', session: null }
        : await until(q, page.addStep(run, name));
      if (!added.added && !partial) { step.set(`Could not add the session of ${name.replace(/\.md$/, '')}: ${added.message}`); noted(q, `- load ${source}: not added: ${added.message}`, textResult(`RESULT load ${source}: the session could not be added: ${added.message}`)); return; }
      note = (added.session && added.session !== 'kept' ? `, session ${added.session}` : '') + (added.reason ? `, only part of it: ${(added.message || '').replace(/\.$/, '')}` : '');
    }
    const counts = (await until(q, db.query(`select event, count(*) from logs where event like 'session.%' and run = ${literal(run)} and step = ${literal(name)} group by event order by 2 desc`, { owner: 'chat', limit: 50 }))).rows;
    const rows = counts.reduce((sum, row) => sum + Number(row[1]), 0);
    step.set(`Added the session of ${name.replace(/\.md$/, '')}: ${number(rows)} rows${note}`);
    noted(q, `- load ${source}: ${number(rows)} rows${note}`, tableResult(`load ${source}, ${number(rows)} rows${note}`, ['event', 'rows'], counts, false));
  }

  async function scan(q: ChatQuestion, sql: unknown, question: unknown): Promise<void> {
    const text = String(sql || '').trim();
    const lookFor = oneLine(question) || q.question;
    const step = q.view.step('Scanning rows…', text);
    let ids: number[];
    try {
      const result = await until(q, db.query(text, { owner: 'chat', limit: SCAN_ROWS }));
      const column = result.columns.indexOf('id');
      if (column < 0) throw new Error('scan needs a query that selects id.');
      ids = result.rows.map(row => row[column]).filter((id): id is number => Number.isInteger(id));
      q.wrong = 0;
    } catch (error) {
      alive(q);
      const failure = error as Error & { kind?: string };
      wrong(q, step, text, failure.kind === 'time' ? 'It ran longer than 5 seconds and was stopped. Narrow it.' : failure.message);
      return;
    }
    const texts = ids.length ? (await until(q, db.query(`select id, time, event, step, message, data from logs where id in (${ids.join(',')}) order by ts, id`, { owner: 'chat', limit: SCAN_ROWS }))).rows : [];
    const size = Math.floor(Math.min(TOKENS.scan, q.limits.limit - TOKENS.fixed - TOKENS.task - tokensOf(q.question, q.limits.chars_per_token) - tokensOf(lookFor, q.limits.chars_per_token)) * q.limits.chars_per_token);
    const chunks: Array<{ lines: string[]; ids: number[]; size: number }> = [];
    let chunk = { lines: ['id | time | event | step | message | data'], ids: [] as number[], size: 0 };
    for (const [id, time, event, name, message, data] of texts) {
      const line = asData([id, time, event, name || '', cut(oneLine(message), SCAN_ROW_CHARS), cut(oneLine(data), SCAN_ROW_CHARS / 2)].join(' | '));
      if (chunk.ids.length && chunk.size + line.length > size) { chunks.push(chunk); chunk = { lines: [chunk.lines[0]], ids: [], size: 0 }; }
      chunk.lines.push(cut(line, size)); chunk.ids.push(Number(id)); chunk.size += line.length + 1;
    }
    if (chunk.ids.length) chunks.push(chunk);
    const parts = chunks.slice(0, Math.max(0, Math.min(SCAN_PARTS, q.limits.calls - 1 - q.calls)));
    const notes: string[] = [];
    let done = 0;
    for (const [i, part] of parts.entries()) {
      if (!spare(q, 'notes')) break;
      step.set(`Scanning rows, part ${i + 1} of ${parts.length}…`);
      let sent: { reply: Reply; ids: number[] };
      try { sent = await json(q, 'notes', { results: part.lines.join('\n'), ids: part.ids, part: i + 1, parts: parts.length, look_for: lookFor }); }
      catch (error) { if (error instanceof NoRoom) break; throw error; }
      notes.push(`part ${i + 1}: ${oneLine(sent.reply.text || 'nothing')}`);
      done += sent.ids.length;
    }
    const unread = ids.length - done;
    step.set(`Scanned ${number(done)} rows${unread ? `, ${number(unread)} not read` : ''}`);
    if (notes.length) step.add({ type: 'code', text: notes.join('\n') });
    noted(q, `- scan ${oneLine(text)}: ${number(done)} of ${number(ids.length)} rows read`,
      textResult(`RESULT scan for "${lookFor}": ${number(done)} rows read in ${notes.length} parts, ${number(unread)} not read\n${notes.join('\n')}`), `- scan (query left out): ${number(done)} rows read`);
  }

  return { start, stop, stopIfReplaced: async (q: ChatQuestion) => {
    if (db.state.load !== q.load) await stop(q, NEW_RANGE);
    else await q.finished;
  } };
}
