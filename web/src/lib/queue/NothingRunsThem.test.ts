import { render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { get } from 'svelte/store';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { dismiss, notices } from '../notices';
import { posts } from '../uilog/test-posts';
import type { QueueEntry, QueueState } from './types';
import NothingRunsThem from './NothingRunsThem.svelte';

const queued = (count: number): QueueState => ({
  revision: 'aaaaaaaaaaaaaaaa', chains: [], by_name: { source: '', waiting: 0 }, issue: null,
  entries: Array.from({ length: count }, (_, index) => ({ id: `${index}`, name: `${index}.md` }) as QueueEntry)
});
const run = { id: '2026-12-25_1200' };
const json = (body: unknown, status = 200) => Response.json(body, { status });

function show(more: Record<string, unknown> = {}) {
  const props = {
    queue: queued(3), reason: 'No weekday is chosen for the working hours.', start: { ok: true },
    onstarted: vi.fn(), onmoved: vi.fn(), ...more
  };
  return { ...render(NothingRunsThem, { props }), props };
}

beforeEach(() => vi.stubGlobal('fetch', vi.fn(async () => json({ drafts: [], queue: queued(0) }))));
afterEach(() => {
  for (const notice of get(notices)) dismiss(notice.id);
  vi.unstubAllGlobals();
});

describe('NothingRunsThem', () => {
  it('counts the prompts and gives the reason', async () => {
    const view = show();
    expect(screen.getByText('3 prompts are waiting and nothing will run them. No weekday is chosen for the working hours.')).toBeVisible();
    await view.rerender({ queue: queued(1) });
    expect(screen.getByText('1 prompt is waiting and nothing will run it. No weekday is chosen for the working hours.')).toBeVisible();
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

  it('says why Run now failed right here, and in no notice, until the next try works', async () => {
    const user = userEvent.setup();
    vi.mocked(fetch).mockResolvedValueOnce(json({ error: 'raw text', code: 'start_busy' }, 409));
    const { props } = show();
    await user.click(screen.getByRole('button', { name: 'Run now' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('NightAgent is still collecting prompts. Try again in a moment.');
    expect(props.onstarted).not.toHaveBeenCalled();
    expect(get(notices)).toEqual([]);

    vi.mocked(fetch).mockResolvedValueOnce(json(run, 201));
    await user.click(screen.getByRole('button', { name: 'Run now' }));
    await waitFor(() => expect(props.onstarted).toHaveBeenCalledWith(run));
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('asks before it moves the prompts to the drafts', async () => {
    const user = userEvent.setup();
    const { props } = show();
    await user.click(screen.getByRole('button', { name: 'Move to drafts' }));
    const question = screen.getByRole('alertdialog', { name: 'Move 3 prompts to drafts?' });
    expect(question).toHaveTextContent('Move 3 prompts to drafts?');
    expect(question).toHaveTextContent('The order between prompts is lost.');
    await user.click(within(question).getByRole('button', { name: 'Keep in the queue' }));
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

  it('names even a single original that can still run by name before moving it', async () => {
    const queue = queued(1);
    show({ queue: { ...queue, entries: [{ ...queue.entries[0], file: '1a-plan.md', from: 'source' }] } });
    await userEvent.setup().click(screen.getByRole('button', { name: 'Move to drafts' }));
    expect(posts()).toHaveLength(0);
    const question = screen.getByRole('alertdialog');
    expect(question).toHaveTextContent('1a-plan.md');
    expect(question).toHaveTextContent(/unchanged/i);
    expect(question).toHaveTextContent(/still run by name/);
    expect(question).not.toHaveTextContent('Nothing runs');
  });

  it('moves a single prompt at once, because no order is lost, and says why when it cannot', async () => {
    vi.mocked(fetch).mockResolvedValueOnce(json({ error: 'The Inbox is read only.', code: 'read_only' }, 409));
    const user = userEvent.setup();
    const { props } = show({ queue: queued(1) });
    await user.click(screen.getByRole('button', { name: 'Move to drafts' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Nothing was moved. The Inbox is read only.');
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(props.onmoved).not.toHaveBeenCalled();

    await user.click(screen.getByRole('button', { name: 'Move to drafts' }));
    await waitFor(() => expect(props.onmoved).toHaveBeenCalledOnce());
    expect(posts()).toHaveLength(2);
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it.each([
    ['the queue changed', { error: 'The queue changed. Read it again and merge your change.', code: 'queue_changed' }, 412, 'Nothing was moved: the queue changed meanwhile. Look at it and try again.'],
    ['the Inbox is off', { error: 'The Inbox is switched off.', code: 'source_off' }, 409, 'Nothing was moved. The Inbox is switched off.'],
    ['the server fails', { error: 'open /srv/x: permission denied' }, 500, 'Nothing was moved. Try again or check the Activity page.']
  ])('keeps the question open and says what to do when %s', async (_name, body, status, text) => {
    vi.mocked(fetch).mockResolvedValue(json(body, status));
    const user = userEvent.setup();
    const { props } = show();
    await user.click(screen.getByRole('button', { name: 'Move to drafts' }));
    await user.click(screen.getByRole('button', { name: 'Move prompts' }));
    expect(await within(screen.getByRole('alertdialog')).findByRole('alert')).toHaveTextContent(text);
    expect(screen.getAllByRole('alert')).toHaveLength(1);
    expect(get(notices)).toEqual([]);
    expect(screen.getByRole('button', { name: 'Move prompts' })).toBeEnabled();
    expect(props.onmoved).not.toHaveBeenCalled();
  });

  it('tells the warnings of the move in one notice, and says nothing new without them', async () => {
    const user = userEvent.setup();
    vi.mocked(fetch).mockResolvedValueOnce(json({ drafts: [], queue: queued(0), warnings: ['The folder of shop is missing now.', 'The project blog is not ready.'] }));
    show();
    await user.click(screen.getByRole('button', { name: 'Move to drafts' }));
    await user.click(screen.getByRole('button', { name: 'Move prompts' }));
    await waitFor(() => expect(get(notices)).toHaveLength(1));
    expect(get(notices)[0]).toMatchObject({ tone: 'warning', key: 'queue-drafts' });
    expect(get(notices)[0].text).toContain('The folder of shop is missing now. The project blog is not ready.');
    for (const notice of get(notices)) dismiss(notice.id);

    await user.click(screen.getByRole('button', { name: 'Move to drafts' }));
    await user.click(screen.getByRole('button', { name: 'Move prompts' }));
    await waitFor(() => expect(posts()).toHaveLength(2));
    expect(get(notices)).toEqual([]);
  });
});
