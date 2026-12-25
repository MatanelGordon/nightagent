import { render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, describe, expect, it, vi } from 'vitest';
import App from '../App.svelte';

function json(body: unknown, headers: Record<string, string> = {}) {
  return new Response(JSON.stringify(body), { headers: { 'Content-Type': 'application/json', ...headers } });
}

function summary(id: string) {
  return { id, name: `Schedule ${id}`, revision: 'one', enabled: true, timezone: 'UTC', type: 'weekly', summary: 'Mon at 09:00', state: 'scheduled', next_at: null, last_run: null, issue: null };
}

afterEach(() => { window.location.hash = ''; vi.unstubAllGlobals(); vi.restoreAllMocks(); });

describe('App routing', () => {
  it('reloads a schedule when the hash changes to another schedule', async () => {
    const fetcher = vi.fn(async (input: RequestInfo | URL) => {
      const url = new URL(String(input));
      if (url.pathname.endsWith('/api/status')) return json({ runs: [], healthy: true });
      const detail = /\/api\/schedules\/([^/]+)$/.exec(url.pathname);
      const status = /\/api\/schedules\/([^/]+)\/status$/.exec(url.pathname);
      const runs = /\/api\/schedules\/([^/]+)\/runs$/.exec(url.pathname);
      if (url.pathname.endsWith('/api/schedules')) {
        const id = url.searchParams.get('q') ?? '';
        return json({ items: [summary(id)] });
      }
      if (status) return json(summary(decodeURIComponent(status[1])));
      if (runs) return json({ items: [] });
      if (detail) {
        const id = decodeURIComponent(detail[1]);
        return json({ id, prompt: `# ${id}`, settings: { version: 1, name: `Schedule ${id}`, enabled: true, timezone: 'UTC', schedule: { type: 'weekly', days: ['Monday'], at: '09:00' } } }, { ETag: '"one"' });
      }
      return json({});
    });
    vi.stubGlobal('fetch', fetcher);
    vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined);
    window.location.hash = '#schedules/alpha';
    render(App);
    expect(await screen.findByRole('heading', { name: 'Schedule alpha' })).toBeVisible();

    window.history.replaceState(null, '', '#schedules/beta');
    window.dispatchEvent(new HashChangeEvent('hashchange'));

    await waitFor(() => expect(fetcher).toHaveBeenCalledWith(expect.stringContaining('/api/schedules/beta/status'), expect.anything()));
    expect(await screen.findByRole('heading', { name: 'Schedule beta' })).toBeVisible();
  });
});
