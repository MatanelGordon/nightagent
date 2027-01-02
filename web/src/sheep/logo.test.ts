// What the logo does when the sheep cannot be fetched (the app was updated, or the connection was lost).
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { expect, it, vi } from 'vitest';
import { firstPage, parseHash } from '../lib/router';
import Rail from '../shell/Rail.svelte';

vi.mock('./open', () => { throw new Error('the chunk is gone'); });

it('goes to the first page, as the plain link does', async () => {
  window.history.replaceState(null, '', '/#settings');
  render(Rail, { route: parseHash('#settings'), online: true });
  await fireEvent.click(screen.getByRole('link', { name: 'NightAgent' }));
  await waitFor(() => expect(window.location.hash).toBe(firstPage));
});
