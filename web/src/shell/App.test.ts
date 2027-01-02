import { render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, describe, expect, it, vi } from 'vitest';
import App, * as app from '../App.svelte';
import { parseHash, type RouteID } from '../lib/router';
import type { PageLoader } from '../lib/router/page-view';

// The type of a .svelte file names only its component.
const { pages } = app as unknown as { pages: Record<RouteID, PageLoader> };

// The Runs chunk is gone, as after an update of the service while the tab was open.
vi.mock('../pages/runs/RunsPage.svelte', () => { throw new Error('Failed to fetch dynamically imported module'); });

function json(body: unknown, headers: Record<string, string> = {}) {
  return new Response(JSON.stringify(body), { headers: { 'Content-Type': 'application/json', ...headers } });
}

function summary(id: string) {
  return { id, name: `Schedule ${id}`, revision: 'one', enabled: true, timezone: 'UTC', type: 'weekly', summary: 'Mon at 09:00', state: 'scheduled', next_at: null, last_run: null, issue: null };
}

afterEach(() => { window.location.hash = ''; vi.unstubAllGlobals(); vi.restoreAllMocks(); });

describe('App routing', () => {
  it('has a loader for the page of every route', () => {
    const addresses = [
      '#runs', '#run/r', '#step/r/s', '#report/r/s', '#page/r/s', '#night/r', '#prompts',
      '#schedules', '#schedules/new', '#schedules/s', '#schedules/s/edit', '#settings', '#project/p', '#activity', '#activity/run/r', '#activity/step/r/s', '#no-such-page'
    ];
    const ids = addresses.map((address) => parseHash(address).id);
    expect(new Set(ids).size).toBe(addresses.length);
    expect(Object.keys(pages).sort()).toEqual([...ids].sort());
    for (const id of ids) expect(pages[id]).toBeTypeOf('function');
  });

  it('says that a page could not load, offers to reload, and keeps the navigation working', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => json({ runs: [], healthy: true, items: [] })));
    vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined);
    window.location.hash = '#schedules';
    render(App);
    expect(await screen.findByRole('heading', { name: 'Schedules' })).toBeVisible();
    expect(document.title).toBe('Schedules · NightAgent');

    window.history.replaceState(null, '', '#runs');
    window.dispatchEvent(new HashChangeEvent('hashchange'));

    expect(await screen.findByRole('heading', { name: 'This page could not load' })).toBeVisible();
    expect(screen.getByRole('button', { name: 'Reload the page' })).toBeVisible();
    expect(document.title).toBe('Runs · NightAgent');
    expect(screen.queryByRole('heading', { name: 'Schedules' })).toBeNull();

    window.history.replaceState(null, '', '#schedules');
    window.dispatchEvent(new HashChangeEvent('hashchange'));
    expect(await screen.findByRole('heading', { name: 'Schedules' })).toBeVisible();
    expect(screen.queryByRole('heading', { name: 'This page could not load' })).toBeNull();
  });

  it('names the run in the browser title', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => json({ runs: [], healthy: true })));
    window.location.hash = '#run/run-id';
    render(App);
    await waitFor(() => expect(document.title).toBe('run-id · Runs · NightAgent'));
    expect(screen.getByRole('link', { name: 'Back to Runs' })).toHaveAttribute('href', '#runs');
  });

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
