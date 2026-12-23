import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { QueueState } from '../../../lib/queue';
import QueueTab from './QueueTab.svelte';

const entry = {
  id: '2222222222222222', name: 'follow-up.md', chain: 'a', label: '2a', title: 'Check the result', after: [], last: true,
  digest: 'b', bytes: 24, added: '2026-12-22T20:01:00Z', from: 'source' as const, file: 'follow-up.md', links: { raw: '/api/queue/2222222222222222/raw' }
};
const queue: QueueState = {
  revision: 'aaaaaaaaaaaaaaaa', chains: [{ id: 'a', entries: [entry.id] }], entries: [entry],
  by_name: { source: '', waiting: 0 }, issue: null
};

function json(body: unknown, etag = `"${queue.revision}"`) {
  return new Response(JSON.stringify(body), { headers: { 'Content-Type': 'application/json', ETag: etag } });
}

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

  it('reloads a queue entry before retrying a rejected save', async () => {
    const user = userEvent.setup();
    let writes = 0;
    let reads = 0;
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).endsWith(`/api/queue/${entry.id}`) && (!init?.method || init.method === 'GET')) {
        reads += 1;
        return reads === 1
          ? json({ ...entry, content: '# Follow up', utf8: true, too_large: false, options: {} })
          : json({ ...entry, name: 'other-tab.md', content: '# Other tab', utf8: true, too_large: false, options: {} }, '"bbbbbbbbbbbbbbbb"');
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

    await user.click(within(dialog).getByRole('button', { name: 'Save changes' }));
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('queue changed');
    await waitFor(() => expect(within(dialog).getByLabelText('Queued file name')).toHaveValue('other-tab.md'));
    expect(within(dialog).getByLabelText('Prompt text')).toHaveValue('# Other tab');
    await user.type(within(dialog).getByLabelText('Prompt text'), ' updated');
    await user.click(within(dialog).getByRole('button', { name: 'Save changes' }));
    await waitFor(() => expect(writes).toBe(2));

    const puts = vi.mocked(fetch).mock.calls.filter(([, init]) => init?.method === 'PUT');
    expect(new Headers(puts[0][1]?.headers).get('If-Match')).toBe('"aaaaaaaaaaaaaaaa"');
    expect(new Headers(puts[1][1]?.headers).get('If-Match')).toBe('"bbbbbbbbbbbbbbbb"');
    expect(JSON.parse(String(puts[1][1]?.body))).toEqual({ name: 'other-tab.md', content: '# Other tab updated' });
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
