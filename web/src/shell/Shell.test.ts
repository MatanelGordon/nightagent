import { render, screen, waitFor } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Route } from '../lib/router';
import Shell from './Shell.svelte';

const route: Route = {
  id: 'settings', title: 'Settings', section: 'settings', hash: '#settings', params: {}, unknown: false
};

const response = (runs: unknown[]) => new Response(JSON.stringify({ runs, healthy: true }), {
  headers: { 'Content-Type': 'application/json' }
});

afterEach(() => { window.location.hash = ''; vi.unstubAllGlobals(); });

describe('Shell', () => {
  it('keeps the current route and focuses main when the skip link is activated', async () => {
    window.location.hash = route.hash;
    render(Shell, { route });

    const skip = screen.getByRole('link', { name: 'Skip to content' });
    expect(skip).toHaveAttribute('href', route.hash);
    await userEvent.setup().click(skip);

    expect(window.location.hash).toBe(route.hash);
    expect(screen.getByRole('main')).toHaveFocus();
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

  it('marks the service offline when the status poll fails', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => { throw new Error('offline'); }));
    render(Shell, { route });

    expect(await screen.findByText('Service offline')).toBeVisible();
    expect(screen.queryByRole('link', { name: /Open active run/ })).not.toBeInTheDocument();
  });
});
