import { render, screen } from '@testing-library/svelte';
import { describe, expect, it } from 'vitest';
import { parseHash } from '../lib/router';
import TopBar from './TopBar.svelte';

describe('the Settings button of the top bar', () => {
  it('is named and drawn as the page it opens, and a phone does not show it', () => {
    render(TopBar, { route: parseHash('#runs') });
    const button = screen.getByRole('button', { name: 'Settings' });
    expect(button).toHaveAttribute('title', 'Settings');
    expect(button.innerHTML).toContain('settings');
    expect(button.closest('[data-top-settings]')).toHaveClass('hidden', 'tab:flex', 'desk:hidden');
    expect(screen.queryByRole('button', { name: 'More' })).toBeNull();
  });
});

describe('the breadcrumb of the top bar', () => {
  it.each([
    ['#run/r1', ['Runs'], 'r1'],
    ['#run/2026-12-21_2239', ['Runs'], '2026-12-21_2239'],
    ['#step/r1/1a-x.md', ['Runs', 'r1'], '1a-x.md'],
    ['#step/r1/1a-x.md/rerun', ['Runs', 'r1'], '1a-x.md'],
    ['#report/r1/1a-x.md', ['Runs', 'r1'], '1a-x.md'],
    ['#run/r1/1a%20x.md/report', ['Runs', 'r1'], '1a x.md'],
    ['#page/r1/1a-x.md', ['Runs', 'r1'], '1a-x.md'],
    ['#schedules/new', ['Schedules'], 'New schedule'],
    ['#schedules/s1', ['Schedules'], 'Schedule'],
    ['#schedules/s1/edit', ['Schedules'], 'Edit schedule']
  ])('leads back from %s', (hash, parents, current) => {
    render(TopBar, { route: parseHash(hash) });
    expect(screen.getAllByRole('link').map(link => link.textContent)).toEqual(parents);
    expect(screen.getByText(current)).toHaveAttribute('aria-current', 'page');
  });

  // These pages name a run in their address, and are no pages of that run.
  it.each(['#runs/prompts?in=r1', '#runs/prompts/r1/1a-x.md', '#prompts/add/history/r1/1a-x.md', '#activity/run/r1', '#activity/step/r1/1a-x.md', '#runs'])('has none on %s', (hash) => {
    render(TopBar, { route: parseHash(hash) });
    expect(screen.queryByRole('navigation', { name: 'Breadcrumb' })).toBeNull();
  });
});
