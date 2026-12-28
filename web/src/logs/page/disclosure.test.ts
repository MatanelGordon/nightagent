import { render, screen, waitFor } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { LogFilter } from '../engine';
import LogsPage from './LogsPage.svelte';
import { chat, database, hooks } from './page-test-data';
import { tuckedCount } from './filter-view';

afterEach(() => { window.location.hash = ''; localStorage.clear(); vi.restoreAllMocks(); });

const CONTROLS = 'button, select, input, summary, a[href]';
const shown = (root: Element) => [...root.querySelectorAll<HTMLElement>(CONTROLS)]
  .filter((item) => !item.closest('[hidden], details:not([open]) > :not(summary), [role=tabpanel][hidden]') && item.style.visibility !== 'hidden' && !item.closest('[data-slot]') && !item.closest('[role=status]') && !item.closest('[role=row], [role=grid]'));

async function open() {
  window.location.hash = '#activity';
  const db = database();
  db.state.range = { ...db.state.range!, preset: 'day' };
  const page = hooks(db);
  const fetcher = vi.fn(async () => new Response(JSON.stringify({ timezone: 'UTC', events: [], runs: [] }), { headers: { 'Content-Type': 'application/json' } }));
  const view = render(LogsPage, { fetcher, poll: false, engineFactory: () => ({ db, page, chat }) as never });
  await waitFor(() => expect(view.container.querySelector('[data-scope-loaded=true]')).not.toBeNull());
  return { view, page };
}

describe('The controls of Activity', () => {
  it('shows at most eight controls until Filters is opened', async () => {
    const { view } = await open();
    await userEvent.setup().selectOptions(screen.getByRole('combobox', { name: 'Range' }), 'day'); // The rows of the test have a range of their own.
    const bar = view.container.querySelector('[data-log-page]')!;
    expect(shown(bar).map((item) => item.getAttribute('aria-label') || item.textContent?.trim())).toEqual(['List', 'SQL', 'Filters', 'Ask about these rows', 'Follow', 'Range', 'Level', 'Search the rows']);
    const filters = screen.getByRole('button', { name: 'Filters' });
    expect(filters).toHaveAttribute('aria-expanded', 'false');
    for (const id of filters.getAttribute('aria-controls')!.split(' ')) expect(document.getElementById(id)).toHaveAttribute('hidden');
    expect(screen.queryByRole('combobox', { name: 'Run' })).toBeNull();
    await userEvent.setup().click(filters);
    expect(filters).toHaveAttribute('aria-expanded', 'true');
    for (const id of filters.getAttribute('aria-controls')!.split(' ')) expect(document.getElementById(id)).not.toHaveAttribute('hidden');
    expect(screen.getByRole('combobox', { name: 'Run' })).toBeVisible();
    expect(screen.getByRole('button', { name: 'Show as SQL' })).toBeVisible();
  });

  it('opens the levels from one button that names the chosen level', async () => {
    const { page } = await open();
    const level = screen.getByRole('button', { name: 'Level' });
    expect(screen.queryByRole('group', { name: 'Level' })).toBeNull();
    await userEvent.setup().click(level);
    await userEvent.setup().click(screen.getByRole('button', { name: /^Problems/ }));
    expect(page.setFilter).toHaveBeenLastCalledWith({ levels: ['error', 'warn'] });
    await userEvent.setup().click(level);
    await waitFor(() => expect(level).toHaveTextContent('Level: Problems'));
    expect(screen.getByRole('button', { name: 'Clear filters' })).toBeVisible();
  });

  it('counts the set filters that Filters holds, and shows Clear filters only then', async () => {
    const { page } = await open();
    expect(screen.queryByRole('button', { name: 'Clear filters' })).toBeNull();
    await page.setFilter({ run: '2026-12-21_2239', step: '1a-check.md' } as LogFilter);
    await waitFor(() => expect(screen.getByRole('button', { name: 'Filters 2' })).toBeVisible());
    expect(screen.getByRole('button', { name: 'Clear filters' })).toBeVisible();
    expect(tuckedCount({ levels: ['error'], text: 'x' })).toBe(0);
    expect(tuckedCount({ events: ['a'], from: 1, to: 2 }, { app: true, ui: false, allSteps: true })).toBe(3);
  });
});
