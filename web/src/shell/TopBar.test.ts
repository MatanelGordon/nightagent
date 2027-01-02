import { render, screen, within } from '@testing-library/svelte';
import { describe, expect, it } from 'vitest';
import { parseHash } from '../lib/router';
import { pageAction } from './navigation';
import TopBar from './TopBar.svelte';
import type { Run } from '../lib/timeline/run-data';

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

// The action comes from the address alone, so that it is there with the first paint.
describe('the page action of the top bar', () => {
  it.each([
    ['#prompts', 'Add a prompt', '#prompts/add'],
    ['#prompts/waiting', 'Add a prompt', '#prompts/add'],
    ['#prompts/waiting/inbox/a.md', 'Add a prompt', '#prompts/add'],
    ['#schedules', 'New schedule', '#schedules/new']
  ])('shows one plain link on %s', (hash, label, href) => {
    render(TopBar, { route: parseHash(hash) });
    const link = screen.getByRole('link', { name: label, exact: true });
    expect(link).toHaveAttribute('href', href);
    expect(link).toHaveAttribute('data-page-action');
    expect(link).toHaveClass('btn-primary', 'flex-none', 'max-tab:min-h-11');
    expect(link.querySelector('svg')).not.toBeNull();
    expect(document.querySelectorAll('[data-page-action]')).toHaveLength(1);
    expect(pageAction(parseHash(hash))).toEqual({ label, href });
  });

  it.each([
    '#prompts/add', '#prompts/add/waiting/inbox/a.md', '#schedules/new', '#schedules/s1', '#runs', '#activity',
    '#settings', '#settings/sources', '#run/r1', '#step/r1/1a-x.md', '#nowhere'
  ])('has none on %s', (hash) => {
    render(TopBar, { route: parseHash(hash) });
    expect(document.querySelector('[data-page-action]')).toBeNull();
    expect(pageAction(parseHash(hash))).toBeNull();
  });

  it('stands after the active-run pill and before the Settings button', () => {
    const run = { id: 'r1', steps: [], paused: false } as unknown as Run;
    render(TopBar, { route: parseHash('#prompts'), run });
    const bar = screen.getByRole('banner');
    const pill = within(bar).getByRole('link', { name: /Open active run r1/ });
    const action = bar.querySelector('[data-page-action]')!;
    const settings = bar.querySelector('[data-top-settings]')!;
    expect(pill.compareDocumentPosition(action) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(action.compareDocumentPosition(settings) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });
});
