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
