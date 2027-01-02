import { describe, expect, it, vi } from 'vitest';
import type { Source, SourceList } from '../sources';
import {
  addressedSource, answerPlace, configuredSources, deletePrompt, keepCounts, listIsOld, readPrompt, relistSource, saveDraft, savePrompt,
  sourceBlocked, sourceLabel, sourcePlace, storedSource, swapPrompts, usableSources, waitingTotal
} from './sources';

function source(id: string, more: Partial<Source> = {}): Source {
  return {
    id, kind: 'folder', name: id, enabled: true, priority: 50, schedule_by_name: false, snapshot: 'move', read_only: false,
    timeout: '30s', fields: {}, builtin: id === 'default', environment: {}, status: { health: 'ok', publishing: 0, copies_waiting: 0 }, ...more
  };
}
const share = source('default', { name: 'Inbox', status: { health: 'ok', publishing: 0, copies_waiting: 0, waiting: 2 } });
const lab = source('lab', { name: 'Lab', fields: { path: '/mnt/lab/', inbox: 'inbox', outputs: 'outputs' }, status: { health: 'ok', publishing: 0, copies_waiting: 0, waiting: 3 } });
const bucket = source('bucket', { name: 'Bucket', kind: 's3', fields: { bucket: 'night', prefix: 'team/', inbox: 'inbox/', outputs: '' }, status: { health: 'down', publishing: 0, copies_waiting: 0, waiting: 9 } });
const list = (items: Source[]): SourceList => ({ etag: '"1"', saved_in: '', kinds: [], items });

describe('source helpers', () => {
  it('counts only the built-in share as no sources at all', () => {
    expect(configuredSources(null)).toEqual([]);
    expect(configuredSources({} as SourceList)).toEqual([]);
    expect(configuredSources(list([share]))).toEqual([]);
    expect(configuredSources(list([share, lab]))).toEqual([share, lab]);
    expect(usableSources([share, { ...lab, enabled: false }])).toEqual([share]);
  });

  it('takes a kept inbox for the source of that name, also once it was removed', () => {
    expect(['', 'default', undefined].map(storedSource)).toEqual(['', '', '']);
    expect(['inbox', 'lab'].map(storedSource)).toEqual(['inbox', 'lab']);
  });

  it('opens the share for an address with inbox only without other sources', () => {
    expect(addressedSource('inbox', [])).toBe('');
    expect(addressedSource('inbox', [share, lab])).toBe('inbox');
    expect(addressedSource('inbox', [share, source('inbox')])).toBe('inbox');
    expect(addressedSource('default', [share, lab])).toBe('');
  });

  it('labels sources, also a removed one', () => {
    expect(sourceLabel('', [share, lab])).toBe('Inbox');
    expect(sourceLabel('lab', [share, lab])).toBe('Lab');
    expect(sourceLabel('gone', [share, lab])).toBe('gone (removed)');
    expect(sourceLabel('gone', [])).toBe('gone');
    // Another source may have the ID now.
    expect(sourceLabel('lab', [share, lab], true)).toBe('lab (removed)');
    expect(sourceLabel('lab', [], true)).toBe('lab (removed)');
    expect(sourceLabel('', [share], true)).toBe('Inbox');
  });

  it('says why a source cannot be listed', () => {
    expect(sourceBlocked('lab', [share, lab])).toBe('');
    expect(sourceBlocked('lab', [share, { ...lab, enabled: false }])).toBe('off');
    expect(sourceBlocked('gone', [share, lab])).toBe('gone');
    expect(sourceBlocked('', [{ ...share, enabled: false }, lab])).toBe('off');
    expect(sourceBlocked('', [{ ...share, enabled: false }, { ...lab, enabled: false }])).toBe('all-off');
    expect(sourceBlocked('gone', [])).toBe('');
  });

  it('adds up waiting prompts without the sources that are off or down', () => {
    expect(waitingTotal([share, lab, bucket], 'lab', 1)).toBe(3);
    expect(waitingTotal([share, { ...lab, enabled: false }, bucket], '', undefined)).toBe(2);
  });

  it('keeps the last count of a source that is just being listed', () => {
    const listed = (item: Source, waiting: number, listed_at: string) => ({ ...item, status: { ...item.status, waiting, listed_at } });
    const without = { ...lab, status: { health: 'slow' as const, publishing: 0, copies_waiting: 1 } };
    const before = [listed(share, 2, 'then'), listed(lab, 3, 'then')];
    expect(keepCounts([listed(share, 0, 'now'), without], before)).toEqual([
      listed(share, 0, 'now'), listed(without, 3, 'then')
    ]);
    expect(keepCounts([without], [])[0].status.waiting).toBeUndefined();
  });

  it.each([
    ['half a minute', '2026-12-25T11:59:30Z', false],
    ['more than a minute', '2026-12-25T11:58:59Z', true],
    ['a clock that is a little ahead', '2026-12-25T12:00:20Z', false],
    ['a clock that is far ahead', '2026-12-25T12:20:00Z', true],
    ['no list yet', undefined, true]
  ])('says whether a list is too old for its count: %s', (_name, listed_at, old) => {
    expect(listIsOld({ ...lab, status: { ...lab.status, listed_at } }, Date.parse('2026-12-25T12:00:00Z'))).toBe(old);
  });

  it('shows places in folders and buckets, and where an answer goes', () => {
    expect(sourcePlace(lab, 'inbox')).toBe('/mnt/lab/inbox');
    expect(sourcePlace(bucket, 'inbox')).toBe('s3://night/team/inbox');
    expect(sourcePlace(bucket, 'outputs')).toBe('');
    const all = [share, lab, bucket];
    expect(answerPlace('', all)).toBe('Answer stays in NightAgent');
    expect(answerPlace('lab', all)).toBe('Answer goes back to Lab');
    expect(answerPlace('bucket', all)).toBe('Answer stays in NightAgent');
    expect(answerPlace('lab', [share, { ...lab, enabled: false }])).toBe('Source is off: answer waits here');
    expect(answerPlace('gone', all)).toBe('Source removed: answer stays in NightAgent');
    expect(answerPlace('lab', all, true)).toBe('Source removed: answer stays in NightAgent');
  });

  it.each([
    ['the default port', { host: 'sftp.example.com', port: 22, path: '/prompts' }, 'sftp://sftp.example.com/prompts'],
    ['another port', { host: 'sftp.example.com', port: 2222, path: '/prompts' }, 'sftp://sftp.example.com:2222/prompts'],
    ['a port as text', { host: 'sftp.example.com', port: '2222', path: '/prompts' }, 'sftp://sftp.example.com:2222/prompts'],
    ['the default port as text', { host: 'sftp.example.com', port: '22', path: '/prompts' }, 'sftp://sftp.example.com/prompts'],
    ['no port', { host: 'sftp.example.com', path: '/prompts' }, 'sftp://sftp.example.com/prompts'],
    ['an IPv6 address', { host: '2001:db8::1', port: 22, path: '/prompts' }, 'sftp://[2001:db8::1]/prompts'],
    ['an IPv6 address and a port', { host: '2001:db8::1', port: 2222, path: '/prompts' }, 'sftp://[2001:db8::1]:2222/prompts'],
    ['no user name', { host: 'h', user: 'night', path: '/p' }, 'sftp://h/p'],
    ['no host', { host: '', path: '/prompts' }, ''],
    ['no path', { host: 'h', path: '' }, '']
  ])('shows the place of an SFTP source: %s', (_name, fields, place) => {
    const sftp = source('depot', { kind: 'sftp', fields });
    expect(sourcePlace(sftp, 'inbox')).toBe(place);
    expect(sourcePlace(sftp, 'outputs')).toBe('');
  });

  it.each([
    ['the default port', { host: 'sftp.example.com', port: 22, path: '/prompts', outputs: '/answers' }, 'sftp://sftp.example.com/answers'],
    ['another port', { host: 'sftp.example.com', port: 2222, path: '/prompts', outputs: '/srv/answers' }, 'sftp://sftp.example.com:2222/srv/answers'],
    ['an IPv6 address', { host: '2001:db8::1', path: '/prompts', outputs: '/answers' }, 'sftp://[2001:db8::1]/answers'],
    ['no answers folder', { host: 'h', path: '/prompts', outputs: '' }, ''],
    ['no host', { host: '', path: '/prompts', outputs: '/answers' }, '']
  ])('shows the answers place of an SFTP source: %s', (_name, fields, place) => {
    const sftp = source('depot', { kind: 'sftp', fields });
    expect(sourcePlace(sftp, 'outputs')).toBe(place);
  });

  it('sends the answers of an SFTP source back only when it has an answers folder', () => {
    const fields = { host: 'h', path: '/prompts', outputs: '/answers' };
    expect(answerPlace('depot', [share, source('depot', { kind: 'sftp', fields })])).toBe('Answer goes back to depot');
    expect(answerPlace('depot', [share, source('depot', { kind: 'sftp', read_only: true, fields: { ...fields, outputs: '' } })])).toBe('Answer stays in NightAgent');
  });

  it('uses the API of the prompt\'s own source, and today\'s routes for the share', async () => {
    const fetcher = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) => new Response('{}', { status: 200 }));
    await readPrompt('', 'a b.md', fetcher);
    await savePrompt('', 'a.md', 'x', fetcher);
    await deletePrompt('', 'a.md', fetcher);
    await readPrompt('lab', 'a b.md', fetcher);
    await savePrompt('lab', 'a.md', 'x', fetcher);
    await deletePrompt('lab', 'a.md', fetcher);
    await swapPrompts('lab', '1a-a.md', '2a-b.md', fetcher);
    await relistSource('lab', fetcher);
    await saveDraft('1a-plan.md', 'x', fetcher);
    expect(fetcher.mock.calls.map(([url, init]) => [init?.method, new URL(String(url)).pathname + new URL(String(url)).search, init?.body])).toEqual([
      ['GET', '/api/prompts/a%20b.md', undefined],
      ['PUT', '/api/prompts/a.md', '{"content":"x","original":"a.md"}'],
      ['DELETE', '/api/prompts/a.md', undefined],
      ['GET', '/api/sources/lab/prompts/a%20b.md', undefined],
      ['PUT', '/api/sources/lab/prompts/a.md', '{"content":"x","original":"a.md"}'],
      ['DELETE', '/api/sources/lab/prompts/a.md', '{}'],
      ['POST', '/api/sources/lab/prompts/reorder', '{"first":"1a-a.md","second":"2a-b.md"}'],
      ['GET', '/api/sources/lab/prompts?refresh=1', undefined],
      ['PUT', '/api/prompts/1a-plan.md', '{"content":"x","original":"","draft":true}']
    ]);
  });

  it('answers the name a draft was saved under', async () => {
    const fetcher = vi.fn(async () => Response.json({ name: 'plan.md' }));
    await expect(saveDraft('1a-plan.md', 'x', fetcher)).resolves.toEqual({ name: 'plan.md' });
  });
});
