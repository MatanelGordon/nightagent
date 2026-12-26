import { fireEvent, render, screen, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { dismiss, notices } from '../../lib/notices';
import type { CountsResult } from '../engine';
import { compact } from './filter-view';
import Filters from './Filters.svelte';
import LogList from './LogList.svelte';
import { database } from './page-test-data';
import TimeBar from './TimeBar.svelte';

const EMPTY: CountsResult = { levels: {}, events: {}, runs: {}, steps: {}, sources: {}, total: 0 };
const said = () => { let now: string[] = []; notices.subscribe((list) => { now = list.map((item) => item.text); })(); return now; };

afterEach(() => { vi.useRealTimers(); notices.subscribe((list) => list.forEach((item) => dismiss(item.id)))(); });

describe('The bars above the list of Logs', () => {
  it.each([[0, '0'], [187, '187'], [999, '999'], [1000, '1k'], [1234, '1.2k'], [9999, '9.9k'], [12_345, '12k'], [123_456, '123k'], [999_999, '999k'], [1_000_000, '1M'], [1_950_000, '1.9M'], [123_456_789, '123M']])(
    'writes the count %d in at most four characters, as %s', (count, text) => {
      expect(compact(count)).toBe(text);
      expect(text.length).toBeLessThanOrEqual(4);
    });

  it('shows a large count short, with the whole number in the name and on hover', () => {
    render(Filters, { counts: { ...EMPTY, levels: { error: 4, warn: 1200, info: 123_456 }, total: 124_660 }, value: {} });
    const all = screen.getByRole('button', { name: 'All 124,660' });
    expect(all).toHaveAttribute('title', '124,660');
    expect(all.querySelector('[data-count]')).toHaveAttribute('data-count', '124k');
    expect(screen.getByRole('button', { name: 'Problems 1,204' }).querySelector('[data-count]')).toHaveAttribute('data-count', '1.2k');
    expect(screen.getByRole('button', { name: 'error 4' })).not.toHaveAttribute('title');
    expect(screen.getByRole('button', { name: 'info 123,456' }).querySelector('[data-count]')).toHaveClass('w-[4ch]');
  });

  it('says no number while the counts are not there yet, and 0 for a range without rows', async () => {
    const view = render(Filters, { counts: EMPTY, counted: false, value: {} });
    const all = screen.getByRole('button', { name: 'All' });
    expect(all.querySelector('[data-count]')).toHaveAttribute('data-count', '');
    expect(all.querySelector('[data-count]')).toHaveClass('w-[4ch]');
    await view.rerender({ counted: true });
    expect(screen.getByRole('button', { name: 'All 0' }).querySelector('[data-count]')).toHaveAttribute('data-count', '0');
  });

  it('has every control before the counts arrive, and switches off what has nothing to choose', async () => {
    const view = render(Filters, { counts: EMPTY, value: {} });
    const names = () => within(screen.getByRole('group', { name: 'Level' })).getAllByRole('button').map((button) => button.textContent);
    const before = names();
    expect(before).toEqual(['All', 'Problems', 'error', 'warn', 'info', 'debug']);
    for (const name of ['Run', 'Step', 'Source']) expect(screen.getByRole('combobox', { name })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Clear filters' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Show as SQL' })).toBeEnabled();
    expect(screen.getByText('No events in this range.')).toBeInTheDocument();
    await view.rerender({ counts: { ...EMPTY, levels: { info: 123_456 }, runs: { r1: 2 }, steps: { 'r1/a.md': 2 }, sources: { team: 2 }, total: 123_456 } });
    expect(names()).toEqual(before);
    for (const name of ['Run', 'Step', 'Source']) expect(screen.getByRole('combobox', { name })).toBeEnabled();
  });

  it('keeps a chosen run, step and source as options when the counts do not name them, and shows them on the buttons', async () => {
    const change = vi.fn();
    render(Filters, { counts: { ...EMPTY, runs: { r2: 5 }, steps: { 'r2/b.md': 5 } }, value: { run: 'r1', step: 'a.md', source: 'team' }, onchange: change });
    const options = (name: string) => within(screen.getByRole('combobox', { name })).getAllByRole('option').map((option) => option.textContent);
    expect(options('Run')).toEqual(['All runs', 'r1', 'r2 (5)']);
    expect(options('Step')).toEqual(['All steps', 'a']);
    expect(options('Source')).toEqual(['All sources', 'team']);
    expect(screen.getByRole('combobox', { name: 'Run' })).toHaveValue('r1');
    expect(screen.getByRole('combobox', { name: 'Run' }).parentElement).toHaveTextContent(/^r1/);
    expect(screen.getByRole('combobox', { name: 'Step' }).parentElement).toHaveAttribute('data-set');
    await userEvent.setup().selectOptions(screen.getByRole('combobox', { name: 'Step' }), '');
    expect(change).toHaveBeenLastCalledWith({ run: 'r1', source: 'team' });
  });

  it('highlights Problems alone, and narrows to one level from there', async () => {
    const change = vi.fn();
    const view = render(Filters, { counts: EMPTY, value: { levels: ['error', 'warn'] }, onchange: change });
    const pressed = () => within(screen.getByRole('group', { name: 'Level' })).getAllByRole('button', { pressed: true }).map((button) => button.textContent);
    expect(pressed()).toEqual(['Problems']);
    await fireEvent.click(screen.getByRole('button', { name: 'warn 0' }));
    expect(change).toHaveBeenLastCalledWith({ levels: ['warn'] });
    await view.rerender({ value: { levels: ['warn'] } });
    expect(pressed()).toEqual(['warn']);
    await fireEvent.click(screen.getByRole('button', { name: 'info 0' }));
    expect(change).toHaveBeenLastCalledWith({ levels: ['warn', 'info'] });
  });

  it('names a time or query limit in the row of the filters, where it can be taken away', async () => {
    const change = vi.fn();
    render(Filters, { counts: EMPTY, zone: 'UTC', value: { from: Date.parse('2026-12-21T22:00:05Z'), to: Date.parse('2026-12-21T22:04:06Z'), sql: 'select id from logs' }, onchange: change });
    expect(screen.getByText('Rows from 21 Dec 22:00:05 UTC to 21 Dec 22:04:06 UTC').closest('[data-filters] > div')).toContainElement(screen.getByRole('combobox', { name: 'Run' }));
    await fireEvent.click(screen.getByRole('button', { name: 'All times' }));
    expect(change).toHaveBeenLastCalledWith({ sql: 'select id from logs' });
    expect(screen.getByText('Only the rows of a query')).toBeVisible();
    await fireEvent.click(screen.getByRole('button', { name: 'All rows' }));
    expect(change).toHaveBeenLastCalledWith(expect.not.objectContaining({ sql: expect.anything() }));
  });

  it('keeps the bar of sources as it is while rows load, and says why the last source stays on', async () => {
    const change = vi.fn();
    render(TimeBar, { value: { from: 0, to: null, preset: 'day', app: true, ui: false, allSteps: false, steps: [], zone: 'UTC' }, zones: ['UTC'], onchange: change });
    const sources = within(screen.getByRole('group', { name: 'Sources' })).getAllByRole('button');
    expect(sources.map((button) => button.textContent)).toEqual(['System', 'UI', 'Agent']);
    for (const button of sources) expect(button).not.toHaveAttribute('title');
    expect(screen.queryByRole('button', { name: 'Stop' })).toBeNull();
    expect(sources[0]).toHaveAccessibleDescription('At least one source stays on.');
    expect(sources[1]).not.toHaveAccessibleDescription();
    await fireEvent.click(sources[0]);
    expect(change).not.toHaveBeenCalled();
    expect(said()).toEqual(['At least one source stays on.']);
  });

  it('offers Stop under the list only when a load takes longer than a second', async () => {
    vi.useFakeTimers();
    const stop = vi.fn();
    const view = render(LogList, { db: database(), count: 3, total: 3, loading: true, onstop: stop });
    await vi.advanceTimersByTimeAsync(900);
    expect(screen.queryByRole('button', { name: 'Stop' })).toBeNull();
    await view.rerender({ loading: false });
    await view.rerender({ loading: true });
    await vi.advanceTimersByTimeAsync(900);
    expect(screen.queryByRole('button', { name: 'Stop' })).toBeNull();
    await vi.advanceTimersByTimeAsync(200);
    expect(screen.getByText('Loading…')).toBeVisible();
    await fireEvent.click(screen.getByRole('button', { name: 'Stop' }));
    expect(stop).toHaveBeenCalledOnce();
    await view.rerender({ loading: false });
    expect(screen.queryByRole('button', { name: 'Stop' })).toBeNull();
  });
});
