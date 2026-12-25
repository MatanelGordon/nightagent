import { requestResponse } from '../../lib/api';
import type { Fetcher, LogFilter, LogRange, LogSources, RawResult, TimeValue } from './types';

const BLOCK_BYTES = 1024 * 1024;
const NOT_OURS = 'Something in front of NightAgent answered instead, such as a sign-in page.';

export const timeOf = (value: TimeValue): number => value === null || value === undefined || value === '' ? Number.NaN
  : value instanceof Date ? value.getTime() : typeof value === 'number' ? value : Date.parse(value);

export const isoOf = (value: TimeValue): string => typeof value === 'string' && Number.isNaN(Date.parse(value))
  ? value : new Date(timeOf(value)).toISOString();

export const sourceOf = (ref: string): string => ref.startsWith('a:') ? 'app' : ref.slice(2).split(':').slice(0, -2).join(':');

export function chosen(sources: LogSources): Required<LogSources> {
  return { app: Boolean(sources.app), ui: Boolean(sources.ui), steps: [...new Set(sources.steps || [])], allSteps: Boolean(sources.allSteps) };
}

export const coversRange = (sources: Required<LogSources>, range: LogRange): boolean =>
  (sources.app || !range.app) && (sources.ui || !range.ui)
  && (sources.allSteps || !range.allSteps && (range.steps || []).every(step => sources.steps.includes(step)));

export function rangeQuery(range: LogRange, sources: Required<LogSources>, after: string[], limits: { rows: number; bytes: number } | null): string {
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

export function rangeFrom(range: LogRange, moreFrom: TimeValue): LogRange {
  const from = timeOf(moreFrom);
  return Number.isFinite(from) ? { ...range, from, preset: 'custom' } : range;
}

export async function readBlocks(
  reader: ReadableStreamDefaultReader<Uint8Array>, insert: (blob: Blob) => void,
  options: { going: () => boolean; replaced: () => Error; signal: AbortSignal }
): Promise<void> {
  const bytes = (chunks: Uint8Array[]) => chunks.map(chunk => Uint8Array.from(chunk).buffer);
  let held: Uint8Array[] = [];
  let size = 0;
  try {
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      if (!options.going()) throw options.replaced();
      held.push(value);
      size += value.length;
      const cut = value.lastIndexOf(10);
      if (size < BLOCK_BYTES || cut < 0) continue;
      insert(new Blob(bytes([...held.slice(0, -1), value.subarray(0, cut + 1)])));
      held = [value.subarray(cut + 1)];
      size = held[0].length;
    }
  } finally {
    const at = held.findLastIndex(chunk => chunk.includes(10));
    if (at >= 0 && options.going() && options.signal.reason !== 'memory') {
      insert(new Blob(bytes([...held.slice(0, at), held[at].subarray(0, held[at].lastIndexOf(10) + 1)])));
    }
  }
}

type Completeness = { complete: boolean; moreFrom: string | null; reason: string | null; message: string };

export function joined(state: Completeness, result: Completeness): Completeness {
  const was = { complete: state.complete, moreFrom: state.moreFrom, reason: state.reason, message: state.message };
  if (!result.reason) return was;
  const now = { complete: false, moreFrom: result.moreFrom, reason: result.reason, message: result.message };
  if (was.complete) return now;
  const earlier = timeOf(now.moreFrom) < timeOf(was.moreFrom) ? now : was;
  const reason = [was.reason, now.reason].includes('limit') ? 'limit' : earlier.reason;
  return { complete: false, moreFrom: earlier.moreFrom || was.moreFrom || now.moreFrom, reason, message: earlier.message };
}

export function partialAfter(partial: string[], steps: string[], mode: 'whole' | 'part' | 'none', reason: string | null, complete: boolean): string[] {
  if (mode === 'whole') return complete ? [] : partial;
  if (mode !== 'part') return partial;
  const others = partial.filter(source => !steps.includes(source));
  return reason ? [...others, ...steps] : others;
}

export async function rawPart(
  input: { ref: string; view: string; offset: number; length: number }, signal?: AbortSignal,
  options: { fetcher?: Fetcher; baseURI?: string } = {}
): Promise<RawResult> {
  const query = new URLSearchParams({ ref: input.ref, view: input.view, offset: String(input.offset), length: String(input.length) });
  const response = await requestResponse(`logs/raw?${query}`, {
    fetcher: options.fetcher, baseURI: options.baseURI, signal, cache: 'no-store'
  });
  const answer = await response.json().catch(() => null) as Partial<RawResult> & { error?: string } | null;
  const failed = (message: string, short: string) => Object.assign(new Error(message), { status: response.status, short });
  if (response.status === 404) throw failed('The file of this row has been removed.', '404');
  if (!response.ok) throw failed(answer?.error || `The server answered ${response.status}.`, String(response.status));
  if (typeof answer?.text !== 'string' || !Number.isFinite(answer.next) || !Number.isFinite(answer.total)) {
    throw failed(NOT_OURS, "not NightAgent's answer");
  }
  return answer as RawResult;
}

function literal(value: unknown): string {
  return `'${String(value).replace(/'/g, "''").replace(/\0/g, "' || char(0) || '")}'`;
}

function conditions(wanted: LogFilter = {}): string[] {
  const parts: string[] = [];
  const list = (values: string[]) => values.map(literal).join(', ');
  if (wanted.levels?.length) parts.push(`level in (${list(wanted.levels)})`);
  if (wanted.events?.length) parts.push(`event in (${list(wanted.events)})`);
  for (const key of ['run', 'step', 'session', 'schedule', 'source'] as const) if (wanted[key]) parts.push(`${key} = ${literal(wanted[key])}`);
  const from = timeOf(wanted.from);
  const to = timeOf(wanted.to);
  if (Number.isFinite(from)) parts.push(`ts >= ${Math.floor(from)}`);
  if (Number.isFinite(to)) parts.push(`ts < ${Math.ceil(to)}`);
  if (wanted.text) parts.push(`instr(lower(message || char(10) || event || char(10) || coalesce(step, '') || char(10) || data), lower(${literal(wanted.text)})) > 0`);
  return parts;
}

export const viewOf = (wanted: LogFilter = {}): { where: string; sql: string } =>
  ({ where: conditions(wanted).join(' and ') || '1', sql: wanted.sql ? String(wanted.sql) : '' });

function statementOf(sql: string): string {
  const text = String(sql);
  let end = 0;
  for (let i = 0; i < text.length;) {
    const two = text.slice(i, i + 2);
    if (two === '--') i = text.includes('\n', i) ? text.indexOf('\n', i) + 1 : text.length;
    else if (two === '/*') i = text.includes('*/', i + 2) ? text.indexOf('*/', i + 2) + 2 : text.length;
    else if (/\s|;/.test(text[i])) i++;
    else {
      const close = ({ "'": "'", '"': '"', '`': '`', '[': ']' } as Record<string, string>)[text[i]];
      i = close ? (text.indexOf(close, i + 1) + 1 || text.length) : i + 1;
      end = i;
    }
  }
  return text.slice(0, end).trim();
}

export function sqlOf(wanted: LogFilter = {}): string {
  const parts = conditions(wanted);
  if (wanted.sql) parts.push(`id in (select id from (\n${statementOf(wanted.sql)}\n))`);
  return `select * from logs${parts.length ? `\nwhere ${parts.join('\n  and ')}` : ''}\norder by ts, id`;
}
