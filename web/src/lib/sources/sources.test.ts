import { describe, expect, it, vi } from 'vitest';
import {
  SourceClientError, copyNow, createSource, getSources, removeSource, reorderSources, testSource, updateSource
} from '.';
import type { SourceDraft } from '.';

const draft: SourceDraft = {
  id: 'team', kind: 'folder', name: 'Team', enabled: true, priority: 10,
  schedule_by_name: false, snapshot: 'move', read_only: false, timeout: '30s',
  fields: { path: '/mnt/team', inbox: 'inbox', outputs: 'outputs' }
};

function response(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
}

describe('sources client', () => {
  it('uses the contracted source endpoints and optimistic-concurrency headers', async () => {
    const fetcher = vi.fn<(input: RequestInfo | URL, init?: RequestInit) => Promise<Response>>(
      async () => response({ etag: '"next"', items: [] })
    );
    await getSources(fetcher);
    await testSource(draft, fetcher);
    await createSource({ ...draft, test_id: 'pass' }, '"one"', fetcher);
    await updateSource(draft, '"two"', fetcher);
    await reorderSources(['team'], '"three"', fetcher);
    await removeSource('team', '"four"', { queued: 'keep', queue_revision: 'q1' }, fetcher);
    await copyNow('run one', '1a prompt.md', fetcher);

    expect(fetcher.mock.calls.map(([url]) => new URL(String(url)).pathname)).toEqual([
      '/api/sources', '/api/sources/test', '/api/sources', '/api/sources/team',
      '/api/sources/reorder', '/api/sources/team', '/api/runs/run%20one/1a%20prompt.md/copy'
    ]);
    expect(new Headers(fetcher.mock.calls[2][1]?.headers).get('If-Match')).toBe('"one"');
    expect(fetcher.mock.calls[5][1]?.body).toBe(JSON.stringify({ queued: 'keep', queue_revision: 'q1' }));
  });

  it('preserves server error codes, field errors and the queue revision', async () => {
    const fetcher = vi.fn<(input: RequestInfo | URL, init?: RequestInit) => Promise<Response>>(async () => response({
      error: 'The queue changed.', code: 'queue_changed', fields: { id: 'Already used.' }, queue_revision: 'q2'
    }, 412));
    const error = await removeSource('team', '"old"', undefined, fetcher).catch((reason) => reason);
    expect(error).toBeInstanceOf(SourceClientError);
    expect(error).toMatchObject({ status: 412, code: 'queue_changed', fields: { id: 'Already used.' }, queueRevision: 'q2' });
  });
});
