import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { CountsResult } from '../engine';
import Details from './Details.svelte';
import Filters from './Filters.svelte';
import LogList from './LogList.svelte';
import LogsPage from './LogsPage.svelte';
import { chat, database, hooks, info, row } from './page-test-data';

afterEach(() => { window.location.hash = ''; localStorage.clear(); vi.restoreAllMocks(); });

describe('The Source filter of Logs', () => {
  it('offers the sources of the loaded range and combines them with the other filters', async () => {
    const counts: CountsResult = { levels: {}, events: {}, runs: {}, steps: {}, sources: { team: 1200, lab: 1 }, total: 1201 };
    const change = vi.fn();
    const showSql = vi.fn();
    const view = render(Filters, { counts, value: { levels: ['warn'], run: 'r1' }, onchange: change, onshowSql: showSql });
    const source = screen.getByRole('combobox', { name: 'Source' });
    const options = () => within(source).getAllByRole('option').map(option => option.textContent);
    expect(options()).toEqual(['All sources', 'lab (1)', 'team (1,200)']);
    await userEvent.setup().selectOptions(source, 'team');
    const chosen = { levels: ['warn'], run: 'r1', source: 'team' };
    expect(change).toHaveBeenLastCalledWith(chosen);
    await view.rerender({ value: chosen });
    expect(source).toHaveValue('team');
    await userEvent.setup().click(screen.getByRole('button', { name: 'Show as SQL' }));
    expect(showSql).toHaveBeenLastCalledWith(chosen);
    await view.rerender({ counts: { ...counts, sources: { team: 1200, bucket: 2, lab: 1 } } });
    expect(options()).toEqual(['All sources', 'bucket (2)', 'lab (1)', 'team (1,200)']);
    expect(source).toHaveValue('team');
    await userEvent.setup().selectOptions(source, '');
    expect(change).toHaveBeenLastCalledWith({ levels: ['warn'], run: 'r1' });
  });

  it('switches the Source filter on only when a row has a source or one is chosen', async () => {
    const counts: CountsResult = { levels: {}, events: {}, runs: {}, steps: {}, sources: {}, total: 3 };
    const view = render(Filters, { counts, value: {} });
    expect(screen.getByRole('combobox', { name: 'Source' })).toBeDisabled();
    await view.rerender({ value: { source: 'team' } });
    expect(screen.getByRole('combobox', { name: 'Source' })).toHaveValue('team');
    expect(screen.getByRole('option', { name: 'team' })).toBeInTheDocument();
  });
});

describe('The Source column of Logs', () => {
  it('leaves out the Step and Session columns that no loaded row fills', async () => {
    const db = database([row(1), row(2)]);
    render(LogList, { db, count: 2, showStep: false, showSession: false });
    await waitFor(() => expect(screen.getByText('message 2')).toBeInTheDocument());
    expect(screen.getAllByRole('columnheader').map(cell => cell.textContent)).toEqual(['Time', 'Level', 'Event', 'Message']);
    const line = document.querySelector<HTMLElement>('[role=row][data-id]')!;
    expect(line.className).toContain('desk:grid-cols-[92px_56px_160px_minmax(0,1fr)]');
    expect(line.querySelector('.logs-step')).toBeNull();
    expect(line.querySelector('.logs-message')).toHaveClass('max-desk:col-span-full');
    expect(line.querySelector('[data-col=session]')).not.toHaveClass('desk:block');
  });

  it('leaves Step, Source and Session out beside open details, so the message keeps its width', async () => {
    const db = database([row(1), row(2, { source: 'team', data: { source: 'team' } })]);
    const view = render(LogList, { db, count: 2, showSource: true });
    await waitFor(() => expect(screen.getByText('message 2')).toBeInTheDocument());
    expect(document.querySelector('.logs-fields')).toBeNull();
    await view.rerender({ selected: row(1) });
    await waitFor(() => expect(document.querySelector('[data-id="2"] .logs-fields')).toHaveTextContent('source=team'));
    expect(screen.getAllByRole('columnheader').map(cell => cell.textContent)).toEqual(['Time', 'Level', 'Event', 'Message']);
    const line = document.querySelector<HTMLElement>('[role=row][data-id]')!;
    expect(line.className).toContain('minmax(300px,1fr)');
    for (const name of ['.logs-step', '[data-col=source]']) expect(line.querySelector(name)).toHaveClass('desk:hidden');
    expect(line.querySelector('[data-col=session]')).not.toHaveClass('desk:block');
  });

  it('shows the source of each row only when a loaded row has one', async () => {
    const db = database([row(1), row(2, { source: 'team', data: { source: 'team', tries: 2 } })]);
    const view = render(LogList, { db, count: 2 });
    await waitFor(() => expect(screen.getByText('message 2')).toBeInTheDocument());
    expect(screen.queryByRole('columnheader', { name: 'Source' })).toBeNull();
    expect(document.querySelector('[data-col=source]')).toBeNull();
    await view.rerender({ showSource: true });
    expect(screen.getAllByRole('columnheader').map(cell => cell.textContent)).toEqual(['Time', 'Level', 'Event', 'Step', 'Source', 'Session', 'Message']);
    const cells = () => [...document.querySelectorAll<HTMLElement>('[role=row][data-id]')].map(item => [...item.querySelectorAll('[role=gridcell]')].map(cell => cell.textContent?.trim())[4]);
    expect(cells()).toEqual(['team', '—']);
    expect(document.querySelector('[data-id="2"] .logs-fields')).toHaveTextContent(/^tries=2$/);
  });
});

describe('The source in the log details', () => {
  it('narrows to the source of a row', async () => {
    const narrow = vi.fn();
    const view = render(Details, { row: row(2, { source: 'team', data: { source: 'team' } }), info, open: true, filter: { text: 'x' }, onnarrow: narrow });
    await fireEvent.click(screen.getByRole('button', { name: 'Only this source' }));
    expect(narrow).toHaveBeenCalledWith({ text: 'x', source: 'team' });
    await view.rerender({ row: row(1) });
    expect(screen.queryByRole('button', { name: 'Only this source' })).toBeNull();
  });

  it('leads from a row to the settings of its source, unless that was removed', async () => {
    const view = render(Details, { row: row(2, { source: 'team' }), info, open: true });
    expect(screen.getByRole('link', { name: 'Open its settings' })).toHaveAttribute('href', '#settings/sources');
    await view.rerender({ sourceGone: true });
    expect(screen.queryByRole('link', { name: 'Open its settings' })).toBeNull();
    await view.rerender({ sourceGone: false, row: row(1) });
    expect(screen.queryByRole('link', { name: 'Open its settings' })).toBeNull();
  });
});

describe('Sources on the Activity page', () => {
  it('adds the Source column and switches its filter on when following brings the first row of a source', async () => {
    window.history.replaceState(null, '', '#activity');
    const rows = [row(1)];
    const none: CountsResult = { levels: { info: 1 }, events: { 'step.started': 1 }, runs: {}, steps: {}, sources: {}, total: 1 };
    const db = database(rows, { counts: vi.fn(async () => rows.length > 1 ? { ...none, sources: { team: 1 }, total: 2 } : none) });
    Object.assign(db.state, { load: 0, range: null });
    const page = hooks(db);
    vi.mocked(page.more).mockImplementation(async () => {
      if (rows.length === 1) rows.push(row(3, { source: 'team', data: { source: 'team' } }));
      Object.assign(db.state, { rows: rows.length, shown: rows.length });
      return { rows: 1, damaged: 0, reason: null };
    });
    const fetcher = vi.fn(async () => Response.json({ rows: 1, bytes: 100, events: [], runs: [] }));
    render(LogsPage, { controlsOpen: true, engineFactory: () => ({ db, page, chat: chat as never }), fetcher, poll: false });
    await screen.findByText('message 1');
    const source = screen.getByRole('combobox', { name: 'Source' });
    expect(source).toBeDisabled();
    expect(screen.queryByRole('columnheader', { name: 'Source' })).toBeNull();
    await fireEvent.click(screen.getByRole('button', { name: 'Follow' }));
    await waitFor(() => expect(source).toBeEnabled());
    expect(screen.getByRole('columnheader', { name: 'Source' })).toBeInTheDocument();
    await userEvent.setup().selectOptions(source, 'team');
    await waitFor(() => expect(page.setFilter).toHaveBeenLastCalledWith({ source: 'team' }));
  });

  it('asks which sources there are only for a row that has one', async () => {
    window.history.replaceState(null, '', '#activity');
    const db = database([row(1), row(3, { source: 'gone' }), row(4, { source: 'team' })], { query: vi.fn(async () => ({ columns: [], rows: [], more: false, ms: 0 })) });
    const page = hooks(db);
    const fetcher = vi.fn(async (input: RequestInfo | URL) => String(input).endsWith('/api/sources')
      ? Response.json({ etag: '"1"', saved_in: '', kinds: [], items: [{ id: 'team' }] })
      : Response.json({ rows: 1, bytes: 100, events: [], runs: [] }));
    const asked = () => fetcher.mock.calls.filter(([input]) => String(input).endsWith('/api/sources')).length;
    render(LogsPage, { controlsOpen: true, engineFactory: () => ({ db, page, chat: chat as never }), fetcher, poll: false });
    await fireEvent.click(await screen.findByText('message 1'));
    expect(asked()).toBe(0);
    await fireEvent.click(screen.getByText('message 3', { selector: '.logs-viewport *' }));
    await waitFor(() => expect(asked()).toBe(1));
    await waitFor(() => expect(screen.queryByRole('link', { name: 'Open its settings' })).toBeNull());
    await fireEvent.click(screen.getByText('message 4', { selector: '.logs-viewport *' }));
    expect(await screen.findByRole('link', { name: 'Open its settings' })).toBeVisible();
  });

  it('closes Ask for the details of a row and the details for Ask, and keeps the question that is being written', async () => {
    const db = database([row(1), row(2)], { query: vi.fn(async () => ({ columns: [], rows: [], more: false, ms: 0 })) });
    const fetcher = vi.fn(async () => Response.json({ rows: 1, bytes: 100, events: [], runs: [] }));
    render(LogsPage, { engineFactory: () => ({ db, page: hooks(db), chat: chat as never }), fetcher, poll: false });
    await screen.findByText('message 1');
    await waitFor(() => expect(document.querySelector('[data-log-page]')).toHaveAttribute('data-scope-loaded', 'true'));
    const line = () => document.querySelector<HTMLElement>('[role=row][data-id="1"]');
    const ask = screen.getByRole('button', { name: 'Ask about these rows' });
    await fireEvent.click(ask);
    await fireEvent.input(await waitFor(() => document.querySelector<HTMLTextAreaElement>('[data-chat-field]')!), { target: { value: 'why did it fail' } });
    await fireEvent.click(screen.getByText('message 1', { selector: '.logs-viewport *' }));
    await waitFor(() => expect(line()).toHaveAttribute('aria-selected', 'true'));
    expect(ask).toHaveAttribute('aria-expanded', 'false');
    await fireEvent.click(ask);
    await waitFor(() => expect(line()).toHaveAttribute('aria-selected', 'false'));
    expect(document.querySelector<HTMLTextAreaElement>('[data-chat-field]')).toHaveValue('why did it fail');
  });
});
