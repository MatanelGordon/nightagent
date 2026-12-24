import { render, screen } from '@testing-library/svelte';
import { expect, it } from 'vitest';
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
