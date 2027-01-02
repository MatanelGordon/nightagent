import { render, screen, waitFor } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { get } from 'svelte/store';
import { afterEach, expect, it, vi } from 'vitest';
import NoticeHost from '../../lib/notices/NoticeHost.svelte';
import { dismiss, notices } from '../../lib/notices';
import type { Source } from '../../lib/sources';
import SourceNotice from './SourceNotice.svelte';

const lab = {
  id: 'lab', kind: 'folder', name: 'Lab', enabled: true, builtin: false, timeout: '30s',
  fields: { path: '/mnt/lab', inbox: 'inbox' }, status: { health: 'down', publishing: 0, copies_waiting: 0 }
} as unknown as Source;

afterEach(() => {
  for (const notice of get(notices)) dismiss(notice.id);
});

it('leads straight to Settings › Sources from a source that is off or cannot be read', async () => {
  const view = render(SourceNotice, { sources: [lab], id: 'lab', block: 'off' });
  expect(screen.getByRole('link', { name: 'Open Settings' })).toHaveAttribute('href', '#settings/sources');
  await view.rerender({ block: '', error: 'refused' });
  expect(screen.getByRole('link', { name: 'Open Settings' })).toHaveAttribute('href', '#settings/sources');
});

it('keeps Refresh usable while the page reads on its own, and asks once at a time', async () => {
  const user = userEvent.setup();
  render(NoticeHost);
  let answer!: () => void;
  const refresh = vi.fn(() => new Promise<void>((resolve) => { answer = resolve; }));
  const view = render(SourceNotice, { sources: [lab], id: 'lab', listed: true, loading: true, onrefresh: refresh });
  await user.click(screen.getByRole('button', { name: 'Refresh' }));
  const busy = screen.getByRole('button', { name: 'Refreshing…' });
  expect(busy).toHaveFocus();
  await user.click(busy);
  expect(refresh).toHaveBeenCalledOnce();
  // The read failed after content was shown, so the retry stays outside the page content.
  await view.rerender({ error: 'refused', loading: false });
  answer();
  expect(get(notices)[0]).toMatchObject({
    text: 'Lab could not be updated',
    detail: 'refused',
    key: 'load:waiting:lab'
  });
  const retry = await screen.findByRole('button', { name: 'Try again' });
  await user.click(retry);
  expect(refresh).toHaveBeenCalledTimes(2);
});

it('does not hold up the next source behind a slow one', async () => {
  const user = userEvent.setup();
  const refresh = vi.fn(() => new Promise<void>(() => undefined));
  const view = render(SourceNotice, { sources: [lab, { ...lab, id: 'team', name: 'Team' }], id: 'lab', listed: true, onrefresh: refresh });
  await user.click(screen.getByRole('button', { name: 'Refresh' }));
  await view.rerender({ id: 'team' });
  await user.click(screen.getByRole('button', { name: 'Refresh' }));
  expect(refresh).toHaveBeenCalledTimes(2);
});

it('says when the list was read only once it is older than a minute', async () => {
  const read = (seconds: number) => ({ ...lab, status: { health: 'ok', publishing: 0, copies_waiting: 0, listed_at: new Date(Date.now() - seconds * 1000).toISOString() } }) as unknown as Source;
  const view = render(SourceNotice, { sources: [read(20)], id: 'lab', listed: true });
  expect(screen.queryByText(/listed/)).toBeNull();
  expect(screen.getByRole('button', { name: 'Refresh' })).toBeVisible();
  await view.rerender({ sources: [read(300)] });
  expect(screen.getByText(/listed 5 minutes ago/)).toBeVisible();
});
