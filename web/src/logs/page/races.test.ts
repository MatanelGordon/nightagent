import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import LogsPage from './LogsPage.svelte';
import { chat, database, hooks, row } from './page-test-data';

type Answer = { columns: string[]; rows: (string | number)[][]; more: boolean; ms: number };
const stepAnswer: Answer = { columns: ['started', 'finished', 'session'], rows: [[1, 2, 'kept']], more: false, ms: 0 };
const sessionCount: Answer = { columns: ['count(*)'], rows: [[1]], more: false, ms: 0 };
const ids: Answer = { columns: ['id'], rows: [[2]], more: false, ms: 0 };
const sqlFilter = { sql: 'select id from logs where id = 2' };
const query = (sql: string, options?: { owner?: string }) => Promise.resolve(options?.owner === 'sql' ? ids : sql.includes('from steps') ? stepAnswer : sessionCount);
const failedFilter = { run: '2026-12-21_2239', step: '1a-check.md', events: ['session.tool_failed'] };
const said = /The command that failed in the session of 1a-check/;
const frame = () => screen.getByRole('region', { name: 'Activity' });

afterEach(() => {
  window.location.hash = '';
  localStorage.clear();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('Activity page races', () => {
  it('keeps one Follow loop across a change to another running run', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    vi.setSystemTime(Date.parse('2026-12-24T12:00:00Z'));
    const running = (id: string) => ({ id, started: '2026-12-24T11:00:00Z', finished: '0001-01-01T00:00:00Z', steps: [] });
    const db = database([]);
    const page = hooks(db);
    let finish!: (result: { rows: number; damaged: number; reason: null }) => void;
    const firstPoll = new Promise<{ rows: number; damaged: number; reason: null }>((resolve) => { finish = resolve; });
    vi.mocked(page.more).mockReturnValueOnce(firstPoll).mockResolvedValue({ rows: 0, damaged: 0, reason: null });
    const fetcher = vi.fn(async (input: RequestInfo | URL) => Response.json(
      String(input).includes('/logs/size?') ? { rows: 0, bytes: 0 } : { events: [], runs: [running('r1'), running('r2')], timezone: 'UTC' }
    ));
    window.history.replaceState(null, '', '#activity/run/r1');
    const view = render(LogsPage, { controlsOpen: true, scope: 'run', engineFactory: () => ({ db, page, chat: chat as never }), fetcher, poll: false });
    await waitFor(() => expect(frame()).toHaveAttribute('data-scope-loaded', 'true'));
    const follow = screen.getByRole('button', { name: 'Follow' });
    await fireEvent.click(follow);
    expect(page.more).toHaveBeenCalledOnce();

    // The read of the first run is still open when the address names the second run.
    window.history.replaceState(null, '', '#activity/run/r2');
    window.dispatchEvent(new HashChangeEvent('hashchange'));
    await waitFor(() => expect(page.load).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(frame()).toHaveAttribute('data-scope-loaded', 'true'));
    finish({ rows: 0, damaged: 0, reason: null });
    await firstPoll;

    await vi.advanceTimersByTimeAsync(2_000);
    expect(follow).toHaveAttribute('aria-pressed', 'true');
    expect(page.more).toHaveBeenCalledTimes(2);
    await vi.advanceTimersByTimeAsync(4_000);
    expect(page.more).toHaveBeenCalledTimes(4);
    view.unmount();
  });

  it('keeps the note of Failed commands when a range that was loading ends after it', async () => {
    window.history.replaceState(null, '', '#activity');
    const db = database([row(2)], {
      query: vi.fn(async (sql: string) => sql.includes('from steps') ? stepAnswer : sessionCount),
      view: vi.fn(async () => ({ count: 1 }))
    });
    const page = hooks(db);
    const fetcher = vi.fn(async () => Response.json({ rows: 0, bytes: 0, events: [], runs: [] }));
    render(LogsPage, { controlsOpen: true, engineFactory: () => ({ db, page, chat: chat as never }), fetcher, poll: false });
    await waitFor(() => expect(frame()).toHaveAttribute('data-scope-loaded', 'true'));
    vi.mocked(page.load).mockClear();
    let finish!: () => void;
    vi.mocked(db.load).mockImplementation(async (range) => {
      db.state.range = range;
      await new Promise<void>((resolve) => { finish = resolve; });
      return { rows: 1, damaged: 0, reason: null };
    });

    await userEvent.setup().selectOptions(screen.getByRole('combobox', { name: 'Range' }), 'week');
    await waitFor(() => expect(page.load).toHaveBeenCalledOnce());
    await fireEvent.click(await screen.findByText('message 2'));
    await fireEvent.click(await screen.findByRole('button', { name: 'Failed commands of this step' }));
    expect(await screen.findByText(said)).toBeVisible();

    // The range ends now and applies the filter that is set: Failed commands, which keeps its note.
    finish();
    await waitFor(() => expect(frame()).toHaveAttribute('aria-busy', 'false'));
    expect(page.setFilter).toHaveBeenLastCalledWith(failedFilter);
    expect(screen.getByText(said)).toBeVisible();
  });

  it('takes the note of Failed commands away when a new range is chosen', async () => {
    window.history.replaceState(null, '', '#activity');
    const db = database([row(2)], {
      query: vi.fn(async (sql: string) => sql.includes('from steps') ? stepAnswer : sessionCount),
      view: vi.fn(async () => ({ count: 1 }))
    });
    const page = hooks(db);
    const fetcher = vi.fn(async () => Response.json({ rows: 0, bytes: 0, events: [], runs: [] }));
    render(LogsPage, { controlsOpen: true, engineFactory: () => ({ db, page, chat: chat as never }), fetcher, poll: false });
    await fireEvent.click(await screen.findByText('message 2'));
    await fireEvent.click(await screen.findByRole('button', { name: 'Failed commands of this step' }));
    expect(await screen.findByText(said)).toBeVisible();
    vi.mocked(page.load).mockClear();

    await userEvent.setup().selectOptions(screen.getByRole('combobox', { name: 'Range' }), 'week');
    await waitFor(() => expect(page.load).toHaveBeenCalledOnce());
    await waitFor(() => expect(frame()).toHaveAttribute('aria-busy', 'false'));
    expect(screen.queryByText(said)).toBeNull();
  });

  it('does not draw Failed commands over a filter that was chosen while it read the step', async () => {
    window.history.replaceState(null, '', '#activity');
    let answerStep!: (answer: Answer) => void;
    const step = new Promise<Answer>((resolve) => { answerStep = resolve; });
    const db = database([row(2)], {
      query: vi.fn(async (sql: string) => sql.includes('from steps') ? step : sessionCount),
      view: vi.fn(async () => ({ count: 1 }))
    });
    const page = hooks(db);
    const fetcher = vi.fn(async () => Response.json({ rows: 0, bytes: 0, events: [], runs: [] }));
    render(LogsPage, { controlsOpen: true, engineFactory: () => ({ db, page, chat: chat as never }), fetcher, poll: false });
    await fireEvent.click(await screen.findByText('message 2'));
    await fireEvent.click(await screen.findByRole('button', { name: 'Failed commands of this step' }));

    // The newer choice: a search, applied while Failed commands still waits for the step.
    const search = screen.getByRole('searchbox', { name: 'Search the rows' });
    await fireEvent.focus(search);
    await fireEvent.input(search, { target: { value: 'boom' } });
    await fireEvent.keyDown(search, { key: 'Enter' });
    await waitFor(() => expect(page.setFilter).toHaveBeenLastCalledWith({ text: 'boom' }));

    answerStep(stepAnswer);
    await step;
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(page.setFilter).toHaveBeenLastCalledWith({ text: 'boom' });
    expect(page.setFilter).not.toHaveBeenCalledWith(failedFilter);
    expect(screen.queryByText(said)).toBeNull();
  });

  // The database answers in order, each answer let through by the test.
  async function opened() {
    window.history.replaceState(null, '', '#activity');
    const db = database([row(2)], { query: vi.fn(async (sql: string) => sql.includes('from steps') ? stepAnswer : sessionCount) });
    const page = hooks(db);
    const fetcher = vi.fn(async () => Response.json({ rows: 0, bytes: 0, events: [], runs: [] }));
    render(LogsPage, { controlsOpen: true, engineFactory: () => ({ db, page, chat: chat as never }), fetcher, poll: false });
    await waitFor(() => expect(frame()).toHaveAttribute('data-scope-loaded', 'true'));
    const gates: { pass: () => void; fail: (error?: unknown) => void }[] = [];
    vi.mocked(db.view).mockImplementation(() => new Promise((resolve, reject) => { gates.push({ pass: () => resolve({ count: 1 }), fail: (error: unknown = new Error('no')) => reject(error) }); }));
    return { db, page, gates };
  }
  const box = (name: RegExp) => screen.getByRole('checkbox', { name, hidden: true }) as HTMLInputElement;
  const settle = () => new Promise((resolve) => setTimeout(resolve, 30));

  it('keeps the controls on the newest filter while an older answer arrives', async () => {
    const { page, gates } = await opened();
    await fireEvent.click(screen.getByText(/^Events/));
    await fireEvent.click(box(/^step\.started/));
    await fireEvent.click(box(/^step\.failed/));
    expect(gates).toHaveLength(2);

    gates[0].pass();
    await settle();
    expect(box(/^step\.started/).checked).toBe(true);
    expect(box(/^step\.failed/).checked).toBe(true);

    await fireEvent.click(screen.getByRole('button', { name: /^Problems/, hidden: true }));
    expect(page.setFilter).toHaveBeenLastCalledWith(expect.objectContaining({ events: ['step.started', 'step.failed'], levels: ['error', 'warn'] }));
  });

  it('does not cancel a search that is being typed when an older answer arrives', async () => {
    const { page, gates } = await opened();
    const search = screen.getByRole('searchbox', { name: 'Search the rows' });
    await fireEvent.focus(search);
    await fireEvent.input(search, { target: { value: 'bo' } });
    await fireEvent.keyDown(search, { key: 'Enter' });
    await fireEvent.input(search, { target: { value: 'boom' } });
    await fireEvent.keyDown(search, { key: 'Enter' });
    await fireEvent.input(search, { target: { value: 'boom!' } });
    expect(gates).toHaveLength(2);

    gates[0].pass();
    await settle();
    await waitFor(() => expect(page.setFilter).toHaveBeenLastCalledWith({ text: 'boom!' }));
  });

  // The SQL panel asks like a person would: write a query, run it, press Show in list.
  async function sqlRows() {
    await fireEvent.click(screen.getByRole('tab', { name: 'SQL' }));
    await fireEvent.input(document.querySelector<HTMLTextAreaElement>('#logs-sql-text')!, { target: { value: sqlFilter.sql } });
    await fireEvent.click(screen.getByRole('button', { name: /^Run/ }));
    return await screen.findByRole('button', { name: 'Show in list' });
  }

  it('does not draw Failed commands over a filter set by SQL or Ask', async () => {
    window.history.replaceState(null, '', '#activity');
    let answerStep!: (answer: Answer) => void;
    const step = new Promise<Answer>((resolve) => { answerStep = resolve; });
    const db = database([row(2)], { query: vi.fn((sql: string, options?: { owner?: string }) => sql.includes('from steps') ? step : query(sql, options)), view: vi.fn(async () => ({ count: 1 })) });
    const page = hooks(db);
    const fetcher = vi.fn(async () => Response.json({ rows: 0, bytes: 0, events: [], runs: [] }));
    render(LogsPage, { controlsOpen: true, engineFactory: () => ({ db, page, chat: chat as never }), fetcher, poll: false });
    await fireEvent.click(await screen.findByText('message 2'));
    await fireEvent.click(await screen.findByRole('button', { name: 'Failed commands of this step' }));

    await fireEvent.click(await sqlRows());
    answerStep(stepAnswer);
    await step;
    await settle();
    expect(page.setFilter).toHaveBeenLastCalledWith(sqlFilter);
    expect(page.setFilter).not.toHaveBeenCalledWith(failedFilter);
    expect(screen.queryByText(said)).toBeNull();
  });

  it('lets Failed commands win over a filter of SQL that is still out when it is pressed', async () => {
    const { db, page, gates } = await opened();
    let answerStep!: () => void;
    const step = new Promise<Answer>((resolve) => { answerStep = () => resolve(stepAnswer); });
    vi.mocked(db.query).mockImplementation(((sql: string, options?: { owner?: string }) => sql.includes('from steps') ? step : query(sql, options)) as never);
    await fireEvent.click(await sqlRows());
    expect(gates).toHaveLength(1);
    await fireEvent.click(screen.getByRole('tab', { name: 'List' }));
    await fireEvent.click(await screen.findByText('message 2'));
    await fireEvent.click(await screen.findByRole('button', { name: 'Failed commands of this step' }));

    // The read of the step waits behind the query of SQL, so SQL answers first.
    gates[0].pass();
    await settle();
    answerStep();
    await waitFor(() => expect(gates).toHaveLength(2));
    gates[1].pass();
    await settle();
    expect(page.setFilter).toHaveBeenLastCalledWith(failedFilter);
    expect(screen.getByText(said)).toBeVisible();
  });

  it('does not draw Failed commands over rows that SQL asked for while it read the session', async () => {
    const { db, page, gates } = await opened();
    let count!: () => void;
    const held = new Promise<Answer>((resolve) => { count = () => resolve(sessionCount); });
    vi.mocked(db.query).mockImplementation(((sql: string, options?: { owner?: string }) => sql.includes('ref like') ? held : query(sql, options)) as never);
    await fireEvent.click(await screen.findByText('message 2'));
    await fireEvent.click(await screen.findByRole('button', { name: 'Failed commands of this step' }));
    await fireEvent.click(await sqlRows());
    expect(gates).toHaveLength(1);

    // The session count answers while the filter of SQL is still out.
    count();
    await settle();
    expect(page.setFilter).not.toHaveBeenCalledWith(failedFilter);
    gates[0].pass();
    await settle();
    expect(page.setFilter).toHaveBeenLastCalledWith(sqlFilter);
    expect(page.setFilter).not.toHaveBeenCalledWith(failedFilter);
    expect(screen.queryByText(said)).toBeNull();
  });

  it('keeps a filter of SQL that was asked during the last part of a range', async () => {
    window.history.replaceState(null, '', '#activity');
    let answerSql!: () => void;
    const held = new Promise<{ count: number }>((resolve) => { answerSql = () => resolve({ count: 1 }); });
    const db = database([row(2)], { query: vi.fn(query as never), view: vi.fn(async (filter: { sql?: string }) => filter.sql ? held : { count: 1 }) as never });
    const page = hooks(db);
    const fetcher = vi.fn(async () => Response.json({ rows: 0, bytes: 0, events: [], runs: [] }));
    render(LogsPage, { controlsOpen: true, engineFactory: () => ({ db, page, chat: chat as never }), fetcher, poll: false });
    await waitFor(() => expect(frame()).toHaveAttribute('data-scope-loaded', 'true'));
    const show = await sqlRows();
    let finish!: () => void;
    vi.mocked(db.load).mockImplementation(async (range) => {
      db.state.range = range;
      await new Promise<void>((resolve) => { finish = resolve; });
      return { rows: 1, damaged: 0, reason: null };
    });
    await userEvent.setup().selectOptions(screen.getByRole('combobox', { name: 'Range' }), 'week');
    await waitFor(() => expect(finish).toBeDefined());

    // SQL asks while the range still loads; its answer is still out when the range ends.
    await fireEvent.click(show);
    finish();
    await settle();
    answerSql();
    await waitFor(() => expect(frame()).toHaveAttribute('aria-busy', 'false'));
    await settle();
    expect(page.setFilter).toHaveBeenLastCalledWith(sqlFilter);
  });

  it('does not wait for a filter that failed', async () => {
    const { page, gates } = await opened();
    await fireEvent.click(screen.getByText(/^Events/));
    await fireEvent.click(box(/^step\.started/));
    await fireEvent.click(box(/^step\.failed/));
    gates[0].pass();
    await settle();
    gates[1].fail();
    await settle();

    void page.setFilter({ events: ['step.started'] });
    gates[2].pass();
    await waitFor(() => expect(box(/^step\.failed/).checked).toBe(false));
    expect(box(/^step\.started/).checked).toBe(true);
  });

  it('puts the controls back on the filter of the rows when a newer filter fails', async () => {
    const { page, gates } = await opened();
    await fireEvent.click(screen.getByText(/^Events/));
    await fireEvent.click(box(/^step\.started/));
    await fireEvent.click(box(/^step\.failed/));
    gates[0].pass();
    await settle();
    gates[1].fail();
    await settle();
    expect(box(/^step\.started/).checked).toBe(true);
    expect(box(/^step\.failed/).checked).toBe(false);

    await fireEvent.click(screen.getByRole('button', { name: /^Problems/, hidden: true }));
    expect(page.setFilter).toHaveBeenLastCalledWith(expect.objectContaining({ events: ['step.started'], levels: ['error', 'warn'] }));
  });

  it('asks the chosen filter again after Load from… replaced it', async () => {
    const { db, page, gates } = await opened();
    vi.mocked(db.load).mockImplementation(async (range) => {
      db.state.range = range;
      Object.assign(db.state, { reason: 'limit', moreFrom: '2026-12-21T22:00:00Z' });
      return { rows: 1, damaged: 0, reason: 'limit', moreFrom: '2026-12-21T22:00:00Z' } as never;
    });
    await userEvent.setup().selectOptions(screen.getByRole('combobox', { name: 'Range' }), 'week');
    await waitFor(() => expect(gates).toHaveLength(1));
    gates[0].pass();
    const more = await screen.findByRole('button', { name: /^Load from/ });
    await fireEvent.click(screen.getByText(/^Events/));
    await fireEvent.click(box(/^step\.started/));
    expect(gates).toHaveLength(2);

    // The new range replaces the rows and turns the waiting filter away.
    vi.mocked(page.more).mockImplementation(async () => {
      gates[1].fail(Object.assign(new Error('replaced'), { kind: 'replaced' }));
      await settle();
      return { rows: 1, damaged: 0, reason: null };
    });
    await fireEvent.click(more);
    await waitFor(() => expect(gates).toHaveLength(3));
    gates[2].pass();
    await settle();
    expect(page.setFilter).toHaveBeenLastCalledWith({ events: ['step.started'] });
    expect(box(/^step\.started/).checked).toBe(true);
  });

  // A page whose range is held: SQL can ask while it loads. The view of a filter of SQL is let through by the test.
  async function loadingRange(address: string, scope: 'all' | 'run') {
    window.history.replaceState(null, '', address);
    let sql!: { pass: () => void; fail: () => void };
    let finish!: () => void;
    const range = new Promise<void>((resolve) => { finish = resolve; });
    const db = database([row(2)], { query: vi.fn(query as never), view: vi.fn((filter: { sql?: string }) => filter.sql
      ? new Promise((resolve, reject) => { sql = { pass: () => resolve({ count: 1 }), fail: () => reject(new Error('no such column: id')) }; }) : Promise.resolve({ count: 1 })) as never });
    vi.mocked(db.load).mockImplementation(async (next) => { db.state.range = next; await range; return { rows: 1, damaged: 0, reason: null }; });
    if (scope === 'run') Object.assign(db.state, { load: 0 });
    const page = hooks(db);
    const run = { id: 'r1', started: '2026-12-21T22:00:00Z', finished: '2026-12-21T23:00:00Z', steps: [] };
    const fetcher = vi.fn(async () => Response.json({ rows: 0, bytes: 0, events: [], runs: [run] }));
    render(LogsPage, { controlsOpen: true, scope, engineFactory: () => ({ db, page, chat: chat as never }), fetcher, poll: false });
    if (scope === 'all') {
      await waitFor(() => expect(frame()).toHaveAttribute('data-scope-loaded', 'true'));
      await userEvent.setup().selectOptions(screen.getByRole('combobox', { name: 'Range' }), 'week');
    }
    await waitFor(() => expect(page.load).toHaveBeenCalledOnce());
    await fireEvent.click(await sqlRows());
    finish();
    await settle();
    return { page, sql: { pass: () => sql.pass(), fail: () => sql.fail() } }; // The newest request of SQL.
  }

  it('ends a range with its own filter when a filter of SQL fails at its end', async () => {
    const { page, sql } = await loadingRange('#activity/run/r1', 'run');
    sql.fail();
    await waitFor(() => expect(frame()).toHaveAttribute('data-scope-loaded', 'true'));
    await settle();
    expect(page.setFilter).toHaveBeenLastCalledWith({ run: 'r1' });
    expect(frame()).toHaveAttribute('aria-busy', 'false');
    expect(window.location.hash).toBe('#activity/run/r1');
  });

  it('leaves the address of the run when a filter of SQL is answered at the end of its range', async () => {
    const { page, sql } = await loadingRange('#activity/run/r1', 'run');
    sql.pass();
    await settle();
    sql.pass(); // The end of the range asks it once more.
    await waitFor(() => expect(window.location.hash).toMatch(/^#activity\?/));
    expect(page.setFilter).toHaveBeenLastCalledWith(sqlFilter);
  });

  it('does not draw a filter of the old range over a new range', async () => {
    const { db, page, gates } = await opened();
    await fireEvent.click(screen.getByText(/^Events/));
    await fireEvent.click(box(/^step\.started/));
    expect(gates).toHaveLength(1);
    let finish!: () => void;
    vi.mocked(db.load).mockImplementation(async (next) => { db.state.range = next; await new Promise<void>((resolve) => { finish = resolve; }); return { rows: 1, damaged: 0, reason: null }; });
    vi.mocked(page.load).mockClear();
    await userEvent.setup().selectOptions(screen.getByRole('combobox', { name: 'Range' }), 'week');
    await waitFor(() => expect(page.load).toHaveBeenCalledOnce());

    // The old filter is answered before the new range has emptied the database.
    gates[0].pass();
    await settle();
    expect(box(/^step\.started/).checked).toBe(false);
    finish();
    await waitFor(() => expect(gates).toHaveLength(2));
    expect(page.setFilter).toHaveBeenLastCalledWith({});
    gates[1].pass();
    await waitFor(() => expect(frame()).toHaveAttribute('aria-busy', 'false'));
  });

  it('keeps the note and the button of Load from… when a filter of SQL fails at its end', async () => {
    const { db, page, gates } = await opened();
    vi.mocked(db.query).mockImplementation(query as never);
    const limit = { rows: 1, damaged: 0, reason: 'limit', moreFrom: '2026-12-21T22:00:00Z' } as never;
    vi.mocked(db.load).mockImplementation(async (next) => { db.state.range = next; Object.assign(db.state, { reason: 'limit', moreFrom: '2026-12-21T22:00:00Z' }); return limit; });
    await userEvent.setup().selectOptions(screen.getByRole('combobox', { name: 'Range' }), 'week');
    await waitFor(() => expect(gates).toHaveLength(1));
    gates[0].pass();
    const more = await screen.findByRole('button', { name: /^Load from/ });
    const show = await sqlRows();
    vi.mocked(page.more).mockImplementation(async () => { await fireEvent.click(show); return limit; });
    await fireEvent.click(more);
    await waitFor(() => expect(gates).toHaveLength(2));
    gates[1].fail();
    await settle();
    expect(screen.getByText(/^Loaded up to/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /^Load from/ })).toBeInTheDocument();
  });
});
