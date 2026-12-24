import { render, screen, waitFor } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { expect, it, vi } from 'vitest';
import type { Source } from '../../lib/sources';
import SourceNotice from './SourceNotice.svelte';

const lab = {
  id: 'lab', kind: 'folder', name: 'Lab', enabled: true, builtin: false, timeout: '30s',
  fields: { path: '/mnt/lab', inbox: 'inbox' }, status: { health: 'down', publishing: 0, copies_waiting: 0 }
} as unknown as Source;

it('leads straight to Settings › Sources from a source that is off or cannot be read', async () => {
  const view = render(SourceNotice, { sources: [lab], id: 'lab', block: 'off' });
  expect(screen.getByRole('link', { name: 'Open Settings' })).toHaveAttribute('href', '#settings/sources');
  await view.rerender({ block: '', error: 'refused' });
  expect(screen.getByRole('link', { name: 'Open Settings' })).toHaveAttribute('href', '#settings/sources');
});

it('keeps Refresh usable while the page reads on its own, and asks once at a time', async () => {
  const user = userEvent.setup();
  let answer!: () => void;
  const refresh = vi.fn(() => new Promise<void>((resolve) => { answer = resolve; }));
  const view = render(SourceNotice, { sources: [lab], id: 'lab', listed: true, loading: true, onrefresh: refresh });
  await user.click(screen.getByRole('button', { name: 'Refresh' }));
  const busy = screen.getByRole('button', { name: 'Refreshing…' });
  expect(busy).toHaveFocus();
  await user.click(busy);
  expect(refresh).toHaveBeenCalledOnce();
  // The read failed: the way to go on takes the place of Refresh and its focus.
  await view.rerender({ error: 'refused', loading: false });
  answer();
  await waitFor(() => expect(screen.getByRole('button', { name: 'Try again' })).toHaveFocus());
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
