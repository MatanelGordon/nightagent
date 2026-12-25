import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { instant } from '../../../lib/format';
import type { QueueState } from '../../../lib/queue';
import type { NextRun } from '../../../lib/runs/nightly';
import { share, team } from '../../settings/source-test-data';
import QueueTab from './QueueTab.svelte';

const entry = {
  id: '2222222222222222', name: 'follow-up.md', chain: 'a', label: '2a', title: 'Check the result', after: [], last: true,
  digest: 'b', bytes: 24, added: '2026-12-22T20:01:00Z', from: 'source' as const, file: 'follow-up.md', links: { raw: '/api/queue/2222222222222222/raw' }
};
const queue: QueueState = {
  revision: 'aaaaaaaaaaaaaaaa', chains: [{ id: 'a', entries: [entry.id] }], entries: [entry],
  by_name: { source: '', waiting: 0 }, issue: null
};
const planned: NextRun = { read: true, at: '2026-12-26T10:00:00Z', timezone: 'UTC', nightly: { ok: true } };
const noDays: NextRun = { read: true, at: '', timezone: 'UTC', nightly: { ok: false, code: 'no_days' } };

function json(body: unknown, etag = `"${queue.revision}"`) {
  return new Response(JSON.stringify(body), { headers: { 'Content-Type': 'application/json', ETag: etag } });
}

const card = () => screen.getByRole('button', { name: 'Details 2a follow-up.md' }).closest('li')!;

describe('QueueTab', () => {
  beforeEach(() => {
    location.hash = '#prompts';
    vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).endsWith(`/api/queue/${entry.id}`) && (!init?.method || init.method === 'GET')) {
        return json({ ...entry, content: '# Follow up', utf8: true, too_large: false, options: {} });
      }
      return json({ ...entry, name: 'renamed.md' }, '"cccccccccccccccc"');
    }));
  });
  afterEach(() => vi.unstubAllGlobals());

  it('keeps Run now usable when status could not be read, and says so on the prompt', () => {
    render(QueueTab, { props: { queue } });

    expect(screen.getByRole('button', { name: 'Run now' })).toBeEnabled();
    expect(screen.getByText('Starts every prompt below now.')).toBeVisible();
    expect(card()).toHaveTextContent('The next run could not be read.');
    expect(screen.queryByRole('link', { name: 'Open schedule' })).toBeNull();
  });

  it('hides the start helper when nothing can start', () => {
    render(QueueTab, { props: { queue, start: { ok: false, code: 'nothing_scheduled' } } });

    expect(screen.getByRole('button', { name: 'Run now' })).toBeDisabled();
    expect(screen.getByRole('link', { name: 'Add a prompt' }).closest('p')).toHaveTextContent('Nothing is queued · Add a prompt');
    expect(screen.queryByText(/Starts every prompt below now/)).toBeNull();
  });

  it('names only what Run now really takes, also of the waiting files', async () => {
    const empty = { ...queue, chains: [], entries: [] };
    const view = render(QueueTab, { props: { queue: { ...empty, by_name: { source: '', waiting: 5, runs: 2 } } } });
    expect(screen.getByText('Starts 2 waiting files that run by their names now.')).toBeVisible();

    await view.rerender({ queue: { ...queue, by_name: { source: '', waiting: 5, runs: 1 } }, next: planned });
    expect(screen.getByText('Starts every prompt below and 1 waiting file that runs by its name now instead of at Sat 26 Dec 10:00.')).toBeVisible();

    await view.rerender({ queue: { ...queue, by_name: { source: '', waiting: 5, runs: 0 } } });
    expect(screen.getByText('Starts every prompt below now instead of at Sat 26 Dec 10:00.')).toBeVisible();

    await view.rerender({ queue: { ...empty, by_name: { source: '', waiting: 5, runs: 0 } } });
    expect(screen.queryByText(/^Starts/)).toBeNull();
  });

  it('leaves Run now for the whole queue to the banner while nothing will run the prompts', async () => {
    const view = render(QueueTab, { props: { queue, next: noDays, start: { ok: true } } });
    expect(screen.getAllByRole('button', { name: 'Run now' })).toEqual([within(card()).getByRole('button', { name: 'Run now' })]);
    expect(screen.queryByText(/^Starts/)).toBeNull();

    await view.rerender({ queue: { ...queue, chains: [], entries: [], by_name: { source: '', waiting: 1, runs: 1 } } });
    expect(screen.getByRole('button', { name: 'Run now' })).toBeEnabled();
    expect(screen.getByText('Starts 1 waiting file that runs by its name now.')).toBeVisible();
  });

  it('stacks the heading and Run now on a phone', () => {
    render(QueueTab, { props: { queue } });
    const top = screen.getByRole('heading', { name: 'Next run queue' }).parentElement!.parentElement!;
    expect(top).toHaveClass('flex-col', 'tab:flex-row');
    expect(screen.getByText('Starts every prompt below now.').parentElement).toHaveClass('tab:items-end');
  });

  it('says which sources a start takes by name only when a start comes, with the number only where it is known', async () => {
    const sources = [{ ...share, schedule_by_name: true }, { ...team, schedule_by_name: true }];
    const counted = { ...queue, by_name: { source: '', waiting: 5, runs: 2 } };
    const view = render(QueueTab, { props: { queue: counted, sources, next: planned } });
    expect(screen.getByText('The next start also takes the files in Inbox by name (2 so far), after these chains.')).toBeVisible();
    expect(screen.getByText('The next start also takes the files in Team by name, after these chains.')).toBeVisible();

    await view.rerender({ queue });
    expect(screen.getByText('The next start also takes the files in Inbox by name, after these chains.')).toBeVisible();
    await view.rerender({ queue: counted, next: noDays });
    expect(screen.queryByText(/The next start also takes/)).toBeNull();
  });

  it('calls an empty queue empty, not unscheduled', () => {
    render(QueueTab, { props: { queue: { ...queue, chains: [], entries: [] }, next: planned } });
    expect(screen.getByRole('heading', { name: 'Nothing is queued' })).toBeVisible();
    expect(screen.queryByText('Nothing is scheduled')).toBeNull();
  });

  it.each([
    ['a next start', planned, 'Runs at Sat 26 Dec 10:00 (next run)'],
    ['a run that goes on without it', { ...planned, nightly: { ok: true, behind: '2026-12-25_1000' } }, 'Waits for a run: the next one starts Sat 26 Dec 10:00']
  ])('says on the card and in its details when a prompt runs, with %s', async (_name, next, text) => {
    render(QueueTab, { props: { queue, next } });
    expect(within(card()).getByText(text)).toBeVisible();
    expect(within(card()).queryByRole('button', { name: /Run now/ })).toBeNull();
    await userEvent.setup().click(screen.getByRole('button', { name: 'Details 2a follow-up.md' }));
    expect(within(await screen.findByRole('dialog', { name: '2a follow-up.md' })).getByText(text)).toBeVisible();
  });

  it('says that nothing runs a prompt, why, and what to do, on its card', async () => {
    vi.mocked(fetch).mockResolvedValue(json({ id: '2026-12-25_1200' }));
    const user = userEvent.setup();
    render(QueueTab, { props: { queue, next: noDays, start: { ok: true } } });
    expect(within(card()).getByText('Waiting: no run scheduled')).toBeVisible();
    expect(within(card()).getByText('No weekday is selected in the schedule.')).toBeVisible();
    expect(within(card()).getByRole('link', { name: 'Open schedule' })).toHaveAttribute('href', '#settings');
    await user.click(within(card()).getByRole('button', { name: 'Run now' }));
    await waitFor(() => expect(location.hash).toBe('#run/2026-12-25_1200'));
    expect(fetch).toHaveBeenCalledWith(expect.stringMatching(/\/api\/runs$/), expect.objectContaining({ method: 'POST', body: '{}' }));
  });

  it('says in the details that nothing runs a prompt, until the prompt has left the queue', async () => {
    const user = userEvent.setup();
    render(QueueTab, { props: { queue, next: noDays } });
    await user.click(screen.getByRole('button', { name: 'Details 2a follow-up.md' }));
    const dialog = await screen.findByRole('dialog', { name: '2a follow-up.md' });
    expect(within(dialog).getByText('Waiting: no run scheduled')).toBeVisible();
    expect(within(dialog).getByText('No weekday is selected in the schedule.')).toBeVisible();

    vi.mocked(fetch).mockImplementation(async (_input, init) => new Response(JSON.stringify(init?.method === 'PUT'
      ? { error: 'The queue changed.', code: 'queue_changed' } : { error: 'Gone.', code: 'not_found' }), {
      status: init?.method === 'PUT' ? 412 : 404, headers: { 'Content-Type': 'application/json' }
    }));
    await user.click(within(dialog).getByRole('button', { name: 'Save changes' }));
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('may have started or been removed');
    expect(within(dialog).queryByText('Waiting: no run scheduled')).toBeNull();
  });

  it('says that Run now on one card starts the whole queue', () => {
    const second = { ...entry, id: '3333333333333333', name: 'review.md', chain: 'b', label: '1b' };
    const two = { ...queue, chains: [...queue.chains, { id: 'b', entries: [second.id] }], entries: [entry, second] };
    render(QueueTab, { props: { queue: two, next: noDays, start: { ok: true } } });
    expect(screen.getAllByRole('button', { name: 'Run now: starts all 2 queued prompts' })).toHaveLength(2);
    expect(within(card()).getByText('Run now')).toBeVisible();
  });

  it('gives the size of a prompt of one byte', async () => {
    vi.mocked(fetch).mockResolvedValue(json({ ...entry, bytes: 1, content: '#', utf8: true, options: {} }));
    render(QueueTab, { props: { queue } });
    await userEvent.setup().click(screen.getByRole('button', { name: 'Details 2a follow-up.md' }));
    expect(await screen.findByText('1 byte')).toBeVisible();
  });

  it('uses the shared instant format for the time a prompt was added', async () => {
    render(QueueTab, { props: { queue } });
    await userEvent.setup().click(screen.getByRole('button', { name: 'Details 2a follow-up.md' }));

    expect(await screen.findByText(instant(entry.added))).toBeVisible();
  });

  it('saves with the detail ETag even after the displayed queue revision changes', async () => {
    const user = userEvent.setup();
    const view = render(QueueTab, { props: { queue } });
    await user.click(screen.getByRole('button', { name: 'Details 2a follow-up.md' }));
    const dialog = await screen.findByRole('dialog', { name: '2a follow-up.md' });
    await user.clear(within(dialog).getByLabelText('Queued file name'));
    await user.type(within(dialog).getByLabelText('Queued file name'), 'renamed.md');
    await view.rerender({ queue: { ...queue, revision: 'bbbbbbbbbbbbbbbb' } });
    await user.click(within(dialog).getByRole('button', { name: 'Save changes' }));

    await waitFor(() => expect(fetch).toHaveBeenCalledWith(expect.stringContaining(`/api/queue/${entry.id}`), expect.objectContaining({ method: 'PUT' })));
    const put = vi.mocked(fetch).mock.calls.find(([url, init]) => String(url).endsWith(`/api/queue/${entry.id}`) && init?.method === 'PUT');
    expect(new Headers(put?.[1]?.headers).get('If-Match')).toBe('"aaaaaaaaaaaaaaaa"');
  });

  it('keeps the draft when another queue entry changed and retries with the new ETag', async () => {
    const user = userEvent.setup();
    let writes = 0;
    let reads = 0;
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).endsWith(`/api/queue/${entry.id}`) && (!init?.method || init.method === 'GET')) {
        reads += 1;
        return reads === 1
          ? json({ ...entry, content: '# Follow up', utf8: true, too_large: false, options: {} })
          : json({ ...entry, content: '# Follow up', utf8: true, too_large: false, options: {} }, '"bbbbbbbbbbbbbbbb"');
      }
      if (init?.method === 'PUT' && ++writes === 1) {
        return new Response(JSON.stringify({ error: 'The queue changed.', code: 'queue_changed' }), {
          status: 412, headers: { 'Content-Type': 'application/json' }
        });
      }
      return json({ ...entry, name: 'renamed.md' }, '"cccccccccccccccc"');
    });
    const refreshed = { ...queue, revision: 'bbbbbbbbbbbbbbbb' };
    const onrefresh = async () => refreshed;
    render(QueueTab, { props: { queue, onrefresh } });
    await user.click(screen.getByRole('button', { name: 'Details 2a follow-up.md' }));
    const dialog = await screen.findByRole('dialog', { name: '2a follow-up.md' });
    await user.clear(within(dialog).getByLabelText('Queued file name'));
    await user.type(within(dialog).getByLabelText('Queued file name'), 'renamed.md');
    await user.type(within(dialog).getByLabelText('Prompt text'), ' changed');

    await user.click(within(dialog).getByRole('button', { name: 'Save changes' }));
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('The queue changed while you were choosing');
    expect(within(dialog).getByLabelText('Queued file name')).toHaveValue('renamed.md');
    expect(within(dialog).getByLabelText('Prompt text')).toHaveValue('# Follow up changed');
    await user.click(within(dialog).getByRole('button', { name: 'Save changes' }));
    await waitFor(() => expect(writes).toBe(2));

    const puts = vi.mocked(fetch).mock.calls.filter(([, init]) => init?.method === 'PUT');
    expect(new Headers(puts[0][1]?.headers).get('If-Match')).toBe('"aaaaaaaaaaaaaaaa"');
    expect(new Headers(puts[1][1]?.headers).get('If-Match')).toBe('"bbbbbbbbbbbbbbbb"');
    expect(JSON.parse(String(puts[1][1]?.body))).toEqual({ name: 'renamed.md', content: '# Follow up changed' });
  });

  it('uses the latest version after the same queue entry changed', async () => {
    const user = userEvent.setup();
    let reads = 0;
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).endsWith(`/api/queue/${entry.id}`) && (!init?.method || init.method === 'GET')) {
        reads += 1;
        return reads === 1
          ? json({ ...entry, content: '# Follow up', utf8: true, too_large: false, options: {} })
          : json({ ...entry, name: 'other-tab.md', content: '# Other tab', utf8: true, too_large: false, options: {} }, '"bbbbbbbbbbbbbbbb"');
      }
      if (init?.method === 'PUT') {
        return new Response(JSON.stringify({ error: 'The queue changed.', code: 'queue_changed' }), {
          status: 412, headers: { 'Content-Type': 'application/json' }
        });
      }
      return json(queue);
    });
    render(QueueTab, { props: { queue, onrefresh: async () => ({ ...queue, revision: 'bbbbbbbbbbbbbbbb' }) } });
    await user.click(screen.getByRole('button', { name: 'Details 2a follow-up.md' }));
    const dialog = await screen.findByRole('dialog', { name: '2a follow-up.md' });
    await user.clear(within(dialog).getByLabelText('Queued file name'));
    await user.type(within(dialog).getByLabelText('Queued file name'), 'my-name.md');
    await user.click(within(dialog).getByRole('button', { name: 'Save changes' }));

    const conflict = await within(dialog).findByRole('region', { name: 'This prompt changed while you were editing' });
    expect(conflict).toHaveTextContent('other-tab.md');
    expect(conflict).toHaveTextContent('# Other tab');
    expect(within(dialog).getByLabelText('Queued file name')).toHaveValue('my-name.md');
    expect(within(dialog).getByLabelText('Prompt text')).toHaveValue('# Other tab');
    expect(within(dialog).getByRole('button', { name: 'Save changes' })).toBeDisabled();

    await user.click(within(conflict).getByRole('button', { name: 'Use latest version' }));
    expect(within(dialog).getByLabelText('Queued file name')).toHaveValue('other-tab.md');
    expect(within(dialog).getByLabelText('Prompt text')).toHaveValue('# Other tab');
    await user.click(within(dialog).getByRole('button', { name: 'Close' }));
    expect(screen.queryByRole('alertdialog', { name: 'Discard unsaved queue changes?' })).not.toBeInTheDocument();
  });

  it('keeps edits made during conflict reread and replaces the latest version only after confirmation', async () => {
    const user = userEvent.setup();
    let writes = 0;
    let reads = 0;
    let releaseRead!: (response: Response) => void;
    let signalReadStarted!: () => void;
    const readStarted = new Promise<void>((resolve) => { signalReadStarted = resolve; });
    const readResponse = new Promise<Response>((resolve) => { releaseRead = resolve; });
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).endsWith(`/api/queue/${entry.id}`) && (!init?.method || init.method === 'GET')) {
        reads += 1;
        if (reads === 1) return json({ ...entry, content: '# Follow up', utf8: true, too_large: false, options: {} });
        signalReadStarted();
        return readResponse;
      }
      if (init?.method === 'PUT' && ++writes === 1) {
        return new Response(JSON.stringify({ error: 'The queue changed.', code: 'queue_changed' }), {
          status: 412, headers: { 'Content-Type': 'application/json' }
        });
      }
      return json({ ...entry, name: 'my-name-later.md' }, '"cccccccccccccccc"');
    });
    render(QueueTab, { props: { queue, onrefresh: async () => ({ ...queue, revision: 'bbbbbbbbbbbbbbbb' }) } });
    await user.click(screen.getByRole('button', { name: 'Details 2a follow-up.md' }));
    const dialog = await screen.findByRole('dialog', { name: '2a follow-up.md' });
    const nameInput = within(dialog).getByLabelText('Queued file name');
    const promptInput = within(dialog).getByLabelText('Prompt text');
    await user.clear(nameInput);
    await user.type(nameInput, 'my-name.md');
    await user.type(promptInput, ' changed');
    await user.click(within(dialog).getByRole('button', { name: 'Save changes' }));
    await readStarted;
    await user.type(nameInput, '-later');
    await user.type(promptInput, ' later');
    releaseRead(json({ ...entry, name: 'other-tab.md', content: '# Other tab', utf8: true, too_large: false, options: {} }, '"bbbbbbbbbbbbbbbb"'));

    const conflict = await within(dialog).findByRole('region', { name: 'This prompt changed while you were editing' });
    expect(nameInput).toHaveValue('my-name.md-later');
    expect(promptInput).toHaveValue('# Follow up changed later');
    await user.click(within(conflict).getByRole('button', { name: 'Keep mine' }));
    await user.click(within(dialog).getByRole('button', { name: 'Save changes' }));
    await waitFor(() => expect(writes).toBe(2));

    const puts = vi.mocked(fetch).mock.calls.filter(([, init]) => init?.method === 'PUT');
    expect(new Headers(puts[1][1]?.headers).get('If-Match')).toBe('"bbbbbbbbbbbbbbbb"');
    expect(JSON.parse(String(puts[1][1]?.body))).toEqual({ name: 'my-name.md-later', content: '# Follow up changed later' });
  });

  it('keeps the draft readable when the queue entry is gone or has started', async () => {
    const user = userEvent.setup();
    let reads = 0;
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).endsWith(`/api/queue/${entry.id}`) && (!init?.method || init.method === 'GET')) {
        reads += 1;
        if (reads === 1) return json({ ...entry, content: '# Follow up', utf8: true, too_large: false, options: {} });
        return new Response(JSON.stringify({ error: 'This queue entry does not exist.', code: 'not_found' }), {
          status: 404, headers: { 'Content-Type': 'application/json' }
        });
      }
      if (init?.method === 'PUT') {
        return new Response(JSON.stringify({ error: 'The queue changed.', code: 'queue_changed' }), {
          status: 412, headers: { 'Content-Type': 'application/json' }
        });
      }
      return json(queue);
    });
    render(QueueTab, { props: { queue, onrefresh: async () => ({ ...queue, entries: [], chains: [] }) } });
    await user.click(screen.getByRole('button', { name: 'Details 2a follow-up.md' }));
    const dialog = await screen.findByRole('dialog', { name: '2a follow-up.md' });
    await user.type(within(dialog).getByLabelText('Prompt text'), ' changed');
    await user.click(within(dialog).getByRole('button', { name: 'Save changes' }));

    expect(await within(dialog).findByRole('alert')).toHaveTextContent('may have started or been removed');
    expect(within(dialog).getByLabelText('Prompt text')).toHaveValue('# Follow up changed');
    expect(within(dialog).getByRole('button', { name: 'Save changes' })).toBeDisabled();
  });

  it('keeps edits typed during a save dirty after the request succeeds', async () => {
    const user = userEvent.setup();
    let releasePut!: (response: Response) => void;
    let signalPutStarted!: () => void;
    const putStarted = new Promise<void>((resolve) => { signalPutStarted = resolve; });
    const putResponse = new Promise<Response>((resolve) => { releasePut = resolve; });
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).endsWith(`/api/queue/${entry.id}`) && (!init?.method || init.method === 'GET')) {
        return json({ ...entry, content: '# Follow up', utf8: true, too_large: false, options: {} });
      }
      if (init?.method === 'PUT') {
        signalPutStarted();
        return putResponse;
      }
      return json(queue);
    });
    render(QueueTab, { props: { queue } });
    await user.click(screen.getByRole('button', { name: 'Details 2a follow-up.md' }));
    const dialog = await screen.findByRole('dialog', { name: '2a follow-up.md' });
    const text = within(dialog).getByLabelText('Prompt text');
    await user.type(text, ' submitted');
    await user.click(within(dialog).getByRole('button', { name: 'Save changes' }));
    await putStarted;
    await user.type(text, ' later');
    releasePut(json({ ...entry, content: '# Follow up submitted' }, '"bbbbbbbbbbbbbbbb"'));
    await waitFor(() => expect(within(dialog).getByRole('button', { name: 'Save changes' })).toBeEnabled());

    await user.click(within(dialog).getByRole('button', { name: 'Close' }));
    expect(screen.getByRole('alertdialog', { name: 'Discard unsaved queue changes?' })).toBeVisible();
    expect(text).toHaveValue('# Follow up submitted later');
  });

  it('asks before Close, Escape, or hash navigation discards queue edits', async () => {
    const user = userEvent.setup();
    render(QueueTab, { props: { queue } });
    await user.click(screen.getByRole('button', { name: 'Details 2a follow-up.md' }));
    const dialog = await screen.findByRole('dialog', { name: '2a follow-up.md' });
    await user.type(within(dialog).getByLabelText('Prompt text'), ' changed');

    await user.click(within(dialog).getByRole('button', { name: 'Close' }));
    expect(screen.getByRole('alertdialog', { name: 'Discard unsaved queue changes?' })).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Keep editing' }));

    await fireEvent.keyDown(window, { key: 'Escape' });
    expect(screen.getByRole('alertdialog', { name: 'Discard unsaved queue changes?' })).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Keep editing' }));

    const away = document.createElement('a');
    away.href = '#runs';
    away.textContent = 'Runs';
    document.body.append(away);
    await user.click(away);
    expect(screen.getByRole('alertdialog', { name: 'Discard unsaved queue changes?' })).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Discard and leave' }));
    expect(location.hash).toBe('#runs');
    away.remove();
  });
});
