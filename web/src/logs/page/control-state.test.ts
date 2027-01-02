import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { LogRange } from '../engine';
import Filters from './Filters.svelte';
import LogsPage from './LogsPage.svelte';
import { chat, database, hooks } from './page-test-data';
import TimeBar from './TimeBar.svelte';

const DAY = 86_400_000;
const now = Date.parse('2026-12-24T12:00:00Z');
const week = (): LogRange => ({
  from: now - 7 * DAY, to: now, app: true, ui: true, allSteps: true, steps: [], zone: 'UTC', preset: 'week'
});
const answer = { rows: 0, damaged: 0, reason: null } as const;
const fetcher = vi.fn(async () => Response.json({ rows: 0, bytes: 0, events: [], runs: [] }));

afterEach(() => {
  window.location.hash = '';
  localStorage.clear();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('Logs time control ownership', () => {
  it('keeps a custom draft, its message, and source choices for the same range content', async () => {
    const change = vi.fn();
    const value = week();
    const view = render(TimeBar, { value, onchange: change, zones: ['UTC'] });
    const user = userEvent.setup();

    await user.selectOptions(screen.getByRole('combobox', { name: 'Range' }), 'custom');
    await fireEvent.input(screen.getByLabelText('Start'), { target: { value: '' } });
    await user.click(screen.getByRole('button', { name: /Agent/ }));
    expect(screen.getByRole('alert')).toHaveTextContent('Enter a valid start and end.');

    await view.rerender({ value: { ...value, steps: [] }, onchange: change, zones: ['UTC'] });

    expect(screen.getByRole('combobox', { name: 'Range' })).toHaveValue('custom');
    expect(screen.getByLabelText('Start')).toHaveValue('');
    expect(screen.getByRole('alert')).toHaveTextContent('Enter a valid start and end.');
    expect(screen.getByRole('button', { name: /Agent/ })).toHaveAttribute('aria-pressed', 'false');
  });

  it.each([
    ['address or shorter range', { from: now - DAY, to: now - 60_000 }, '2026-12-23T12:00', true],
    ['moving preset end', { to: now - 60_000 }, '2026-12-17T12:00', true],
    ['last run', { preset: 'run' }, '', false],
    ['time zone', { zone: 'Asia/Tokyo' }, '2026-12-17T21:00', true],
    ['sources', { allSteps: false }, '2026-12-17T12:00', true]
  ] as const)('takes over a changed %s and drops a half-typed draft', async (_name, changed, expectedStart, custom) => {
    const value = { ...week(), preset: 'custom' };
    const view = render(TimeBar, { value, zones: ['UTC', 'Asia/Tokyo'] });
    await fireEvent.input(screen.getByLabelText('Start'), { target: { value: '' } });

    await view.rerender({
      value: { ...value, ...changed },
      zones: ['UTC', 'Asia/Tokyo']
    });

    if (custom) expect(screen.getByLabelText('Start')).toHaveValue(expectedStart);
    else expect(screen.queryByLabelText('Start')).toBeNull();
    expect(screen.queryByRole('alert')).toBeNull();
    if (_name === 'sources') expect(screen.getByRole('button', { name: /Agent/ })).toHaveAttribute('aria-pressed', 'false');
  });
});

describe('Activity page time control ownership', () => {
  it('keeps Custom open when a Last 7 days load ends after the choice', async () => {
    const db = database([]);
    db.state.range = { ...week(), preset: 'day' };
    const page = hooks(db);
    render(LogsPage, { controlsOpen: true, engineFactory: () => ({ db, page, chat: chat as never }), fetcher, poll: false });
    await waitFor(() => expect(page.setFilter).toHaveBeenCalled());
    vi.mocked(page.load).mockClear();
    let finish!: () => void;
    vi.mocked(db.load).mockImplementation(async (range) => {
      db.state.range = range;
      await new Promise<void>((resolve) => { finish = resolve; });
      return answer;
    });

    await userEvent.setup().selectOptions(screen.getByRole('combobox', { name: 'Range' }), 'week');
    await waitFor(() => expect(page.load).toHaveBeenCalledOnce());
    await userEvent.setup().selectOptions(screen.getByRole('combobox', { name: 'Range' }), 'custom');
    finish();
    await waitFor(() => expect(screen.getByRole('region', { name: 'Activity' })).toHaveAttribute('aria-busy', 'false'));
    expect(screen.getByRole('combobox', { name: 'Range' })).toHaveValue('custom');
    expect(screen.getByLabelText('Start')).toBeVisible();
  });

  it('keeps a half-typed invalid date through a same-range refresh after loading', async () => {
    const db = database([]);
    db.state.range = { ...week(), preset: 'day' };
    const page = hooks(db);
    render(LogsPage, { controlsOpen: true, engineFactory: () => ({ db, page, chat: chat as never }), fetcher, poll: false });
    await waitFor(() => expect(page.setFilter).toHaveBeenCalled());
    vi.mocked(page.load).mockClear();

    await userEvent.setup().selectOptions(screen.getByRole('combobox', { name: 'Range' }), 'week');
    await waitFor(() => expect(page.load).toHaveBeenCalledOnce());
    await userEvent.setup().selectOptions(screen.getByRole('combobox', { name: 'Range' }), 'custom');
    await fireEvent.input(screen.getByLabelText('Start'), { target: { value: '' } });
    expect(screen.getByRole('alert')).toHaveTextContent('Enter a valid start and end.');

    await page.load({ ...db.state.range!, steps: [...(db.state.range?.steps || [])] });

    expect(screen.getByRole('combobox', { name: 'Range' })).toHaveValue('custom');
    expect(screen.getByLabelText('Start')).toHaveValue('');
    expect(screen.getByRole('alert')).toHaveTextContent('Enter a valid start and end.');
  });

  it('keeps a half-typed invalid date while Follow polls the same displayed range', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const db = database([]);
    db.state.range = { ...week(), to: Date.now(), preset: 'week' };
    const page = hooks(db);
    vi.mocked(page.more).mockImplementation(async () => {
      db.state.range = { ...db.state.range!, to: Date.now() };
      return answer;
    });
    render(LogsPage, { controlsOpen: true, engineFactory: () => ({ db, page, chat: chat as never }), fetcher, poll: false });

    await userEvent.setup({ advanceTimers: vi.advanceTimersByTime }).click(screen.getByRole('button', { name: 'Follow' }));
    await waitFor(() => expect(page.more).toHaveBeenCalledOnce());
    await userEvent.setup({ advanceTimers: vi.advanceTimersByTime }).selectOptions(screen.getByRole('combobox', { name: 'Range' }), 'custom');
    await fireEvent.input(screen.getByLabelText('Start'), { target: { value: '' } });
    await vi.advanceTimersByTimeAsync(2_000);

    expect(page.more).toHaveBeenCalledTimes(2);
    expect(screen.getByLabelText('Start')).toHaveValue('');
    expect(screen.getByRole('alert')).toHaveTextContent('Enter a valid start and end.');
  });
});

describe('Logs filter control ownership', () => {
  it('keeps a pending search when a refresh passes the same filter content', async () => {
    vi.useFakeTimers();
    const change = vi.fn();
    const view = render(Filters, { value: { levels: ['warn', 'error'], events: ['step.failed', 'ui.error'] }, onchange: change });
    const search = screen.getByRole('searchbox', { name: 'Search the rows' });
    await fireEvent.input(search, { target: { value: 'failed' } });

    await view.rerender({ value: { levels: ['error', 'warn'], events: ['ui.error', 'step.failed'] }, onchange: change });
    await vi.advanceTimersByTimeAsync(300);

    expect(change).toHaveBeenCalledWith({ levels: ['error', 'warn'], events: ['ui.error', 'step.failed'], text: 'failed' });
  });
});
