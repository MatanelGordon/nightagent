import { render, screen, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it } from 'vitest';
import type { Route } from '../lib/router';
import PhoneTabs from './PhoneTabs.svelte';

const route: Route = { id: 'runs', title: 'Runs', section: 'runs', hash: '#runs', params: {}, unknown: false };

afterEach(() => { window.location.hash = ''; });

describe('PhoneTabs', () => {
  it('opens a sheet from More with the pages that are not in the bar, and does not leave the page', async () => {
    const user = userEvent.setup();
    window.location.hash = '#runs';
    render(PhoneTabs, { route });
    const bar = screen.getByRole('navigation', { name: 'Main' });
    expect(within(bar).queryByRole('link', { name: 'More' })).not.toBeInTheDocument();
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();

    await user.click(within(bar).getByRole('button', { name: 'More' }));

    expect(window.location.hash).toBe('#runs');
    const sheet = screen.getByRole('dialog', { name: 'More' });
    expect(within(sheet).getByRole('link', { name: 'Settings' })).toHaveAttribute('href', '#settings');

    await user.click(within(sheet).getByRole('link', { name: 'Settings' }));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('lists Projects before Settings in More', async () => {
    render(PhoneTabs, { route });
    await userEvent.setup().click(screen.getByRole('button', { name: 'More' }));
    const links = within(screen.getByRole('dialog', { name: 'More' })).getAllByRole('link');
    expect(links.map((link) => [link.textContent?.trim(), link.getAttribute('href')])).toEqual([['Projects', '#projects'], ['Settings', '#settings']]);
  });

  it('closes the sheet with its Close button', async () => {
    const user = userEvent.setup();
    render(PhoneTabs, { route });
    await user.click(screen.getByRole('button', { name: 'More' }));
    await user.click(screen.getByRole('button', { name: 'Close' }));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });
});
