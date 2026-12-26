import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { get } from 'svelte/store';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { dismiss, notices, notify } from '../notices';
import RunNow from './RunNow.svelte';
import runNowSource from './RunNow.svelte?raw';

const run = { id: '2026-12-25_0100' };
const json = (body: unknown, status = 200) => Response.json(body, { status });

afterEach(() => {
  for (const notice of get(notices)) dismiss(notice.id);
});

describe('RunNow', () => {
  it('shows the shared status reason and disables a refused start', () => {
    render(RunNow, { state: { ok: false, code: 'nothing_scheduled' } });

    expect(screen.getByRole('button', { name: 'Run now' })).toBeDisabled();
    const link = screen.getByRole('link', { name: 'Add a prompt' });
    expect(link.closest('p')).toHaveTextContent('The chain is empty · Add a prompt');
    expect(link).toHaveAttribute('href', '#prompts/add');
  });

  it('posts once, stays busy through the page callback, and resolves the start notice', async () => {
    let finishStarted!: () => void;
    const started = new Promise<void>((resolve) => { finishStarted = resolve; });
    const onstarted = vi.fn(() => started);
    const fetcher = vi.fn(async () => json(run, 201));
    notify({ tone: 'error', text: 'Old refusal', key: 'start-run' });
    render(RunNow, { fetcher, onstarted });

    const button = screen.getByRole('button', { name: 'Run now' });
    await userEvent.setup().click(button);
    await waitFor(() => expect(onstarted).toHaveBeenCalledWith(run));
    expect(button).toBeDisabled();
    expect(fetcher).toHaveBeenCalledWith(expect.stringContaining('/api/runs'), expect.objectContaining({
      method: 'POST', body: JSON.stringify({})
    }));
    expect(get(notices).find(({ key }) => key === 'start-run')).toBeUndefined();

    finishStarted();
    await waitFor(() => expect(button).toBeEnabled());
  });

  it('shows a safe keyed notice when the server refuses the start', async () => {
    const fetcher = vi.fn(async () => json({ error: 'private server detail', code: 'nothing_scheduled' }, 409));
    render(RunNow, { fetcher });

    await userEvent.setup().click(screen.getByRole('button', { name: 'Run now' }));

    await waitFor(() => expect(get(notices).find(({ key }) => key === 'start-run')).toMatchObject({
      tone: 'error', text: 'The chain is empty. Add a prompt first.'
    }));
    expect(get(notices)[0].text).not.toContain('private server detail');
  });

  it('leaves the reason to a page that shows it itself', async () => {
    const onproblem = vi.fn();
    const fetcher = vi.fn(async () => json({ error: 'private server detail', code: 'run_active' }, 409));
    render(RunNow, { fetcher, onproblem });
    await userEvent.setup().click(screen.getByRole('button', { name: 'Run now' }));
    await waitFor(() => expect(onproblem).toHaveBeenCalledWith('A run is already in progress.'));
    expect(get(notices)).toEqual([]);
  });

  it('resolves the notice without calling the page after it was left', async () => {
    let finish!: (response: Response) => void;
    const fetcher = vi.fn(() => new Promise<Response>((resolve) => { finish = resolve; }));
    const onstarted = vi.fn();
    notify({ tone: 'error', text: 'Old refusal', key: 'start-run' });
    const page = render(RunNow, { fetcher, onstarted });

    await fireEvent.click(screen.getByRole('button', { name: 'Run now' }));
    await waitFor(() => expect(fetcher).toHaveBeenCalledOnce());
    page.unmount();
    finish(json(run, 201));

    await waitFor(() => expect(get(notices).find(({ key }) => key === 'start-run')).toBeUndefined());
    expect(onstarted).not.toHaveBeenCalled();
  });

  it('keeps the page callback outside start failure handling', () => {
    expect(runNowSource).toMatch(/catch \(caught\)[\s\S]*await onstarted\(run\)/);
    expect(runNowSource).not.toMatch(/try \{[\s\S]*await onstarted\(run\);[\s\S]*\} catch \(caught\)/);
  });
});
