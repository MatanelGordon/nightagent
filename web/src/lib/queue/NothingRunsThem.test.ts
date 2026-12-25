import { render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { QueueState } from './types';
import NothingRunsThem from './NothingRunsThem.svelte';

const queue: QueueState = { revision: 'aaaaaaaaaaaaaaaa', chains: [], entries: [], by_name: { source: '', waiting: 0 }, issue: null };
const run = { id: '2026-12-25_1200' };
const json = (body: unknown, status = 200) => Response.json(body, { status });

function show(more: Record<string, unknown> = {}) {
  const props = {
    queue, count: 3, reason: 'No weekday is selected in the schedule.', start: { ok: true },
    onstarted: vi.fn(), onmoved: vi.fn(), ...more
  };
  return { ...render(NothingRunsThem, { props }), props };
}
const posts = () => vi.mocked(fetch).mock.calls.filter(([, init]) => init?.method === 'POST');

beforeEach(() => vi.stubGlobal('fetch', vi.fn(async () => json({ drafts: [], queue }))));
afterEach(() => vi.unstubAllGlobals());

describe('NothingRunsThem', () => {
  it('counts the prompts and gives the reason', async () => {
    const view = show();
    expect(screen.getByText('3 prompts are queued and nothing will run them. No weekday is selected in the schedule.')).toBeVisible();
    await view.rerender({ count: 1 });
    expect(screen.getByText('1 prompt is queued and nothing will run it. No weekday is selected in the schedule.')).toBeVisible();
  });

  it('starts the queue and hands over the new run', async () => {
    vi.mocked(fetch).mockResolvedValue(json(run, 201));
    const { props } = show();
    await userEvent.setup().click(screen.getByRole('button', { name: 'Run now' }));
    await waitFor(() => expect(props.onstarted).toHaveBeenCalledWith(run));
    expect(String(posts()[0][0])).toMatch(/\/api\/runs$/);
  });

  it('disables Run now with the reason while a run is in progress', () => {
    show({ start: { ok: false, code: 'run_active' } });
    expect(screen.getByRole('button', { name: 'Run now' })).toBeDisabled();
    expect(screen.getByText('A run is in progress')).toBeVisible();
  });

  it('asks before it moves the prompts to the drafts', async () => {
    const user = userEvent.setup();
    const { props } = show();
    await user.click(screen.getByRole('button', { name: 'Move to drafts' }));
    const question = screen.getByRole('alertdialog', { name: 'Move queued prompts to drafts' });
    expect(question).toHaveTextContent('Move 3 prompts to drafts?');
    expect(question).toHaveTextContent('The order between prompts is lost.');
    await user.click(within(question).getByRole('button', { name: 'Keep queued' }));
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(posts()).toHaveLength(0);

    await user.click(screen.getByRole('button', { name: 'Move to drafts' }));
    await user.click(screen.getByRole('button', { name: 'Move prompts' }));
    await waitFor(() => expect(props.onmoved).toHaveBeenCalledOnce());
    expect(String(posts()[0][0])).toMatch(/\/api\/queue\/drafts$/);
    expect(posts()[0][1]?.body).toBe('{}');
    expect(new Headers(posts()[0][1]?.headers).get('If-Match')).toBe('"aaaaaaaaaaaaaaaa"');
    expect(screen.queryByRole('alertdialog')).toBeNull();
  });

  it('speaks of no order when there is only one prompt', async () => {
    show({ count: 1 });
    await userEvent.setup().click(screen.getByRole('button', { name: 'Move to drafts' }));
    expect(screen.getByRole('alertdialog')).toHaveTextContent('Move 1 prompt to drafts?');
    expect(screen.getByRole('alertdialog')).not.toHaveTextContent('order');
    expect(screen.getByRole('button', { name: 'Move prompt' })).toBeVisible();
  });

  it.each([
    ['the queue changed', { error: 'The queue changed. Read it again and merge your change.', code: 'queue_changed' }, 412, 'Nothing was moved: the queue changed meanwhile. Look at it and try again.'],
    ['the Inbox is off', { error: 'The Inbox is switched off.', code: 'source_off' }, 409, 'Nothing was moved. The Inbox is switched off.'],
    ['the server fails', { error: 'open /srv/x: permission denied' }, 500, 'Nothing was moved. Try again or check the Logs page.']
  ])('keeps the question open and says what to do when %s', async (_name, body, status, text) => {
    vi.mocked(fetch).mockResolvedValue(json(body, status));
    const user = userEvent.setup();
    const { props } = show();
    await user.click(screen.getByRole('button', { name: 'Move to drafts' }));
    await user.click(screen.getByRole('button', { name: 'Move prompts' }));
    expect(await within(screen.getByRole('alertdialog')).findByRole('alert')).toHaveTextContent(text);
    expect(screen.getByRole('button', { name: 'Move prompts' })).toBeEnabled();
    expect(props.onmoved).not.toHaveBeenCalled();
  });

  it('cannot move a queue that was not read', () => {
    show({ queue: null });
    expect(screen.getByRole('button', { name: 'Move to drafts' })).toBeDisabled();
  });
});
