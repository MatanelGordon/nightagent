import type { Source, SourceList } from '../sources';
import { call, type Fetcher } from './client';
import type { WaitingList } from './types';

// What the pages need to know about sources. With only the built-in Inbox
// configured, configuredSources is empty and the pages show no source at all.

// LIST_AGE is how old the count of a source may get while Prompts is open, and how long a source is then left alone.
export const LIST_AGE = 60_000;

export type SourceBlock = '' | 'off' | 'gone' | 'all-off';

export function configuredSources(list: SourceList | null): Source[] {
  const items = Array.isArray(list?.items) ? list.items : [];
  return items.some((item) => !item.builtin) ? items : [];
}

export const usableSources = (sources: Source[]) => sources.filter((item) => item.enabled);

// The Inbox has no ID in queue entries, steps and lists, and only default is another name for it. A configured
// source may be called inbox, so a kept inbox always means that source, also after it was removed.
export const storedSource = (id: string | undefined): string => !id || id === 'default' ? '' : id;

// Links to a waiting file from before there were sources call the built-in source inbox, and so does a setup without
// other sources. With other sources the Inbox is default in addresses.
export function addressedSource(id: string | undefined, sources: Source[]): string {
  return id === 'inbox' && !sources.length ? '' : storedSource(id);
}

export function findSource(id: string, sources: Source[]): Source | undefined {
  return sources.find((item) => id === '' ? item.builtin : item.id === id);
}

// detached: the source was removed, also when another one has its ID now.
export function sourceLabel(id: string, sources: Source[], detached = false): string {
  if (detached && id) return `${id} (removed)`;
  const found = findSource(id, sources);
  if (found) return found.name || found.id;
  if (id === '') return 'Inbox';
  return sources.length ? `${id} (removed)` : id;
}

export function sourceBlocked(id: string, sources: Source[]): SourceBlock {
  if (!sources.length) return '';
  if (!usableSources(sources).length) return 'all-off';
  const found = findSource(id, sources);
  if (!found) return 'gone';
  return found.enabled ? '' : 'off';
}

// shownCount is the length of the list on screen for the source shown.
export function waitingTotal(sources: Source[], shown: string, shownCount: number | undefined): number {
  return usableSources(sources).reduce((total, item) => {
    if (item.status.health === 'down') return total;
    const isShown = storedSource(item.id) === shown;
    return total + ((isShown ? shownCount : undefined) ?? item.status.waiting ?? 0);
  }, 0);
}

// keepCounts gives a source without a count its last one: while a source is being listed, the service has none.
export function keepCounts(sources: Source[], last: Source[]): Source[] {
  return sources.map((item) => {
    const before = last.find(({ id }) => id === item.id)?.status;
    return { ...item, status: { waiting: before?.waiting, listed_at: before?.listed_at, ...item.status } };
  });
}

// listIsOld: more than a minute. The clock here may be behind the service's, so a list from the future counts as old too.
export const listIsOld = (source: Source, now: number): boolean =>
  !(Math.abs(now - Date.parse(source.status.listed_at ?? '')) <= LIST_AGE);

export function sourcePlace(source: Source, part: 'inbox' | 'outputs'): string {
  const text = (key: string) => typeof source.fields?.[key] === 'string' ? source.fields[key] as string : '';
  const trim = (value: string) => value.replace(/^\/+|\/+$/g, '');
  // An SFTP source has a host and a path, no inbox field, and an answers folder only while it may write. No user name: the place is shown to read, not to sign in.
  if (source.kind === 'sftp') {
    const host = text('host').trim();
    const port = String(source.fields?.port ?? '').trim();
    const path = text(part === 'inbox' ? 'path' : 'outputs');
    if (!host || !path) return '';
    const name = host.includes(':') && !host.startsWith('[') ? `[${host}]` : host;
    return `sftp://${name}${port && port !== '22' ? `:${port}` : ''}${path}`;
  }
  const root = text('bucket') ? `s3://${text('bucket')}` : text('path').replace(/\/+$/, '');
  if (!root || !text(part)) return '';
  return [root, text('bucket') ? trim(text('prefix')) : '', trim(text(part))].filter(Boolean).join('/');
}

export function keepsAnswers(source: Source): boolean {
  return !source.builtin && typeof source.fields?.outputs === 'string' && source.fields.outputs !== '';
}

export function answerPlace(id: string, sources: Source[], detached = false): string {
  if (id === '') return 'Answer stays in NightAgent';
  const found = findSource(id, sources);
  if (!found || detached) return 'Source removed: answer stays in NightAgent';
  if (!keepsAnswers(found)) return 'Answer stays in NightAgent';
  if (!found.enabled) return 'Source is off: answer waits here';
  return `Answer goes back to ${sourceLabel(id, sources)}`;
}

export type PromptFile = { name: string; content: string };

function promptPath(source: string, name: string) {
  const collection = source ? `sources/${encodeURIComponent(source)}/prompts` : 'prompts';
  return `${collection}/${encodeURIComponent(name)}`;
}

export function readPrompt(source: string, name: string, fetcher?: Fetcher) {
  return call<PromptFile>(promptPath(source, name), { fetcher });
}

export function savePrompt(source: string, name: string, content: string, fetcher?: Fetcher) {
  return call<unknown>(promptPath(source, name), { method: 'PUT', body: { content, original: name }, fetcher });
}

// saveDraft adds a file to the Inbox under a name that no start takes, and answers that name.
export function saveDraft(name: string, content: string, fetcher?: Fetcher) {
  return call<{ name: string }>(promptPath('', name), { method: 'PUT', body: { content, original: '', draft: true }, fetcher });
}

export function deletePrompt(source: string, name: string, fetcher?: Fetcher) {
  return call<unknown>(promptPath(source, name), { method: 'DELETE', ...(source ? { body: {} } : {}), fetcher });
}

// swapPrompts exchanges the step numbers of two prompts. Only folders can.
export function swapPrompts(source: string, first: string, second: string, fetcher?: Fetcher) {
  return call<unknown>(promptPath(source, 'reorder'), { method: 'POST', body: { first, second }, fetcher });
}

// A source can use the service's five-minute maximum. Leave time for its answer to reach the page.
const WAITING_READ_TIMEOUT = 315_000;

export function getWaiting(source = '', fetcher?: Fetcher) {
  const suffix = source ? `?source=${encodeURIComponent(source)}` : '';
  return call<WaitingList>(`queue/waiting${suffix}`, { fetcher, timeout: WAITING_READ_TIMEOUT });
}

// relistSource asks for a listing that does not come from the service's cache.
export function relistSource(source: string, fetcher?: Fetcher) {
  return call<unknown>(`sources/${encodeURIComponent(source)}/prompts?refresh=1`, { fetcher, timeout: WAITING_READ_TIMEOUT });
}
