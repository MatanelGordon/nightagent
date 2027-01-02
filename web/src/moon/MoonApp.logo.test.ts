// The logo of the Moon home when the sheep cannot be fetched (the app was updated, or the connection was lost).
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { expect, it, vi } from 'vitest';
import MoonApp from './MoonApp.svelte';

vi.mock('../sheep/open', () => { throw new Error('the chunk is gone'); });
vi.mock('../lib/page-reads', async (original) => ({ ...await original<object>(), readStatus: vi.fn(async () => ({ healthy: true, runs: [], timezone: 'UTC' })) }));

it('says that the page could not load, and leaves the home working', async () => {
  window.scrollTo = vi.fn() as never;
  window.history.replaceState(null, '', '/?ui=moon&nowebgl');
  render(MoonApp, { loaders: {} as never });
  const logo = screen.getByRole('button', { name: 'NightAgent' });
  await fireEvent.click(logo, { detail: 1 });
  await fireEvent.click(logo, { detail: 2 });
  expect(await screen.findByText('The sheep page could not load')).toBeVisible();
  await waitFor(() => expect(document.querySelector('.moon-home')).not.toHaveAttribute('inert'));
});
