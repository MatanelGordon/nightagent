import { afterEach, describe, expect, it, vi } from 'vitest';
import { onRequestFailed } from '../../lib/api';
import { readSchedule } from './api';

describe('schedule API', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('reports a failed definition read once and preserves its ETag on success', async () => {
    const failed = vi.fn();
    const unsubscribe = onRequestFailed(failed);
    const fetcher = vi.fn()
      .mockResolvedValueOnce(Response.json({ error: 'The schedule is unavailable.' }, { status: 503 }))
      .mockResolvedValueOnce(Response.json({ id: 'build-check', prompt: '# Check' }, { headers: { ETag: '"two"' } }));
    vi.stubGlobal('fetch', fetcher);

    await expect(readSchedule('build-check')).rejects.toThrow('The schedule is unavailable.');
    expect(failed).toHaveBeenCalledOnce();
    expect(failed).toHaveBeenCalledWith({
      method: 'GET', path: '/api/schedules/build-check', status: 503, message: 'The schedule is unavailable.'
    });
    await expect(readSchedule('build-check')).resolves.toMatchObject({
      definition: { id: 'build-check', prompt: '# Check' }, etag: '"two"'
    });
    expect(failed).toHaveBeenCalledOnce();
    unsubscribe();
  });
});
