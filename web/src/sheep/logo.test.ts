// What the logo does when the sheep cannot be fetched (the app was updated, or the connection was lost).
import { fireEvent, render, screen } from '@testing-library/svelte';
import { expect, it, vi } from 'vitest';
import NoticeHost from '../lib/notices/NoticeHost.svelte';
import { parseHash } from '../lib/router';
import Rail from '../shell/Rail.svelte';

vi.mock('./open', () => { throw new Error('the chunk is gone'); });

it('says that the page could not load, and stays where it is', async () => {
  window.history.replaceState(null, '', '/#settings');
  render(NoticeHost);
  render(Rail, { route: parseHash('#settings'), online: true });
  const logo = screen.getByRole('link', { name: 'NightAgent' });
  await fireEvent.click(logo, { detail: 1 });
  await fireEvent.click(logo, { detail: 2 });
  expect(await screen.findByText('The sheep page could not load')).toBeVisible();
  expect(window.location.hash).toBe('#settings');
});
