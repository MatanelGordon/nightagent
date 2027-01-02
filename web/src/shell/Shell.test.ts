import { render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Route } from '../lib/router';
import Shell from './Shell.svelte';

const route: Route = {
  id: 'settings', title: 'Settings', section: 'settings', hash: '#settings', params: {}, unknown: false
};

const response = (runs: unknown[], healthy = true) => new Response(JSON.stringify({ runs, healthy }), {
  headers: { 'Content-Type': 'application/json' }
});

afterEach(() => { window.location.hash = ''; vi.useRealTimers(); vi.restoreAllMocks(); vi.unstubAllGlobals(); });

describe('Shell', () => {
  it('says on every page that the Data folder is outside the volume, with the way to its setting', async () => {
    let risk = true, fail = false;
    vi.stubGlobal('fetch', vi.fn(async () => fail ? Promise.reject(new Error('offline')) : Response.json({ runs: [], healthy: true, ...(risk ? { data_at_risk: true } : {}) })));
    const view = render(Shell, { route: { ...route, id: 'runs', section: 'runs', hash: '#runs' } });
    expect(await screen.findByText(/Data folder is outside/)).toHaveAttribute('role', 'status');
    expect(document.querySelector('[data-risk]')).toHaveTextContent('The Data folder is outside the volume. Its files are lost when the container is made again.');
    expect(screen.getByRole('link', { name: 'Folders & history' })).toHaveAttribute('href', '#settings/folders');
    fail = true;
    await view.rerender({ route });
    await waitFor(() => expect(fetch).toHaveBeenCalledTimes(2), { timeout: 4000 });
    expect(document.querySelector('[data-risk]')).not.toBeNull();
    fail = false;
    risk = false;
    await view.rerender({ route: { ...route, id: 'runs', section: 'runs', hash: '#runs' } });
    await waitFor(() => expect(document.querySelector('[data-risk]')).toBeNull(), { timeout: 4000 });
  });

  it('has no search control or keyboard shortcut on desktop or phone', async () => {
    render(Shell, { route });

    expect(screen.queryByRole('button', { name: 'Search' })).not.toBeInTheDocument();
    await userEvent.setup().keyboard('{Control>}k{/Control}');
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('lets dirty editors cancel compact More navigation', async () => {
    const user = userEvent.setup();
    window.location.hash = '#prompts';
    const guard = vi.fn((event: MouseEvent) => {
      const anchor = (event.target as Element | null)?.closest<HTMLAnchorElement>('a[href^="#"]');
      if (anchor && anchor.hash !== window.location.hash) event.preventDefault();
    });
    document.addEventListener('click', guard, { capture: true });
    render(Shell, { route });

    await user.click(within(screen.getByRole('banner')).getByRole('button', { name: 'Settings' }));

    expect(guard).toHaveBeenCalled();
    expect(window.location.hash).toBe('#prompts');
    document.removeEventListener('click', guard, { capture: true });
  });

  it('keeps the current route and focuses main when the skip link is activated', async () => {
    window.location.hash = route.hash;
    render(Shell, { route });

    const skip = screen.getByRole('link', { name: 'Skip to content' });
    expect(skip).toHaveAttribute('href', route.hash);
    await userEvent.setup().click(skip);

    expect(window.location.hash).toBe(route.hash);
    expect(screen.getByRole('main')).toHaveFocus();
  });

  it('puts the page action after the navigation and before main', () => {
    render(Shell, { route: { ...route, id: 'prompts', title: 'Prompts', section: 'prompts', hash: '#prompts' } });
    const action = screen.getByRole('link', { name: 'Add a prompt' });
    const follows = (a: Node, b: Node) => !!(a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING);
    expect(follows(document.querySelector('aside[aria-label="Main"]')!, action)).toBe(true);
    expect(follows(action, screen.getByRole('main'))).toBe(true);
  });

  it('moves the focus to the page when the focused action opens it, and leaves any other focus alone', async () => {
    const list: Route = { ...route, id: 'prompts', title: 'Prompts', section: 'prompts', hash: '#prompts' };
    const add: Route = { ...list, hash: '#prompts/add', params: { tab: 'add' } };
    const view = render(Shell, { route: list });
    screen.getByRole('link', { name: 'Add a prompt' }).focus();
    await view.rerender({ route: add });
    expect(screen.queryByRole('link', { name: 'Add a prompt' })).toBeNull();
    expect(screen.getByRole('main')).toHaveFocus();

    await view.rerender({ route: list });
    const rail = screen.getAllByRole('link', { name: 'Runs' })[0];
    rail.focus();
    await view.rerender({ route: add });
    expect(rail).toHaveFocus();
  });

  it('hides the active run chip when status has no live run', async () => {
    const fetcher = vi.fn(async () => response([]));
    vi.stubGlobal('fetch', fetcher);
    render(Shell, { route });

    await waitFor(() => expect(fetcher).toHaveBeenCalledOnce());
    expect(screen.queryByRole('link', { name: /Open active run/ })).not.toBeInTheDocument();
    expect(await screen.findByText('Service online')).toBeVisible();
  });

  it('shows the live run from status with its actual progress', async () => {
    const run = {
      id: '2026-12-23_2200', started: '2026-12-23T22:00:00Z', finished: '', paused: false,
      steps: [{ status: 'done' }, { status: 'failed' }, { status: 'running' }, { status: 'queued' }]
    };
    vi.stubGlobal('fetch', vi.fn(async () => response([run])));
    render(Shell, { route });

    const chip = await screen.findByRole('link', { name: 'Open active run 2026-12-23_2200, 2 of 4 steps' });
    expect(chip).toHaveAttribute('href', '#run/2026-12-23_2200');
    expect(chip).toHaveTextContent('2026-12-23_2200');
    expect(chip).toHaveTextContent('2/4');
  });

  it('names the progress of a run with one step', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => response([{ id: 'r1', started: '2026-12-23T22:00:00Z', finished: '', paused: false, steps: [{ status: 'running' }] }])));
    render(Shell, { route });
    expect(await screen.findByRole('link', { name: 'Open active run r1, 0 of 1 step' })).toBeVisible();
  });

  it('shows the oldest unfinished run that owns the execution slot', async () => {
    const queued = {
      id: '2026-12-23_2300', started: '2026-12-23T23:00:00Z', finished: '', paused: false,
      steps: [{ status: 'queued' }]
    };
    const owner = {
      id: '2026-12-23_2200', started: '2026-12-23T22:00:00Z', finished: '', paused: false,
      steps: [{ status: 'running' }, { status: 'queued' }]
    };
    vi.stubGlobal('fetch', vi.fn(async () => response([queued, owner])));
    render(Shell, { route });

    const chip = await screen.findByRole('link', { name: /Open active run/ });
    expect(chip).toHaveAttribute('href', '#run/2026-12-23_2200');
  });

  it('marks the service offline when the status poll fails', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => { throw new Error('offline'); }));
    render(Shell, { route });

    expect(await screen.findByText('Service offline')).toBeVisible();
    expect(screen.queryByRole('link', { name: /Open active run/ })).not.toBeInTheDocument();
  });

  it('marks the service offline when status reports an unhealthy engine', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => response([], false)));
    render(Shell, { route });

    expect(await screen.findByText('Service offline')).toBeVisible();
  });

  it('clears a failed poll state when the next status answer is healthy', async () => {
    vi.useFakeTimers();
    const fetcher = vi.fn()
      .mockRejectedValueOnce(new Error('offline'))
      .mockResolvedValue(response([]));
    vi.stubGlobal('fetch', fetcher);
    render(Shell, { route });

    expect(await screen.findByText('Service offline')).toBeVisible();
    await vi.advanceTimersByTimeAsync(1_500);

    expect(await screen.findByText('Service online')).toBeVisible();
    expect(fetcher).toHaveBeenCalledTimes(2);
  });

  it('pauses status polls while the page is hidden', async () => {
    vi.useFakeTimers();
    vi.stubGlobal('fetch', vi.fn(async () => response([])));
    render(Shell, { route });
    const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true);
    await vi.advanceTimersByTimeAsync(4500);
    expect(fetch).toHaveBeenCalledOnce();
    hidden.mockReturnValue(false);
    await vi.advanceTimersByTimeAsync(1500);
    expect(fetch).toHaveBeenCalledTimes(2);
  });

  it('starts the next status poll only after the current request settles', async () => {
    vi.useFakeTimers();
    let finish!: (value: Response) => void;
    const fetcher = vi.fn(() => new Promise<Response>((resolve) => { finish = resolve; }));
    vi.stubGlobal('fetch', fetcher);
    render(Shell, { route });
    expect(fetcher).toHaveBeenCalledOnce();

    await vi.advanceTimersByTimeAsync(1_500);
    expect(fetcher).toHaveBeenCalledOnce();

    finish(response([]));
    await vi.advanceTimersByTimeAsync(0);
    await vi.advanceTimersByTimeAsync(1_499);
    expect(fetcher).toHaveBeenCalledOnce();
    await vi.advanceTimersByTimeAsync(1);
    expect(fetcher).toHaveBeenCalledTimes(2);
  });

  it('marks a timed-out status request offline, then recovers on the next poll', async () => {
    vi.useFakeTimers();
    const fetcher = vi.fn((_input: RequestInfo | URL, init?: RequestInit) => {
      if (fetcher.mock.calls.length > 1) return Promise.resolve(response([]));
      return new Promise<Response>((_resolve, reject) => {
        init?.signal?.addEventListener('abort', () => reject(init.signal?.reason), { once: true });
      });
    });
    vi.stubGlobal('fetch', fetcher);
    render(Shell, { route });

    await vi.advanceTimersByTimeAsync(15_000);
    expect(screen.getByText('Service offline')).toBeVisible();
    await vi.advanceTimersByTimeAsync(1_500);

    expect(screen.getByText('Service online')).toBeVisible();
    expect(fetcher).toHaveBeenCalledTimes(2);
  });
});
