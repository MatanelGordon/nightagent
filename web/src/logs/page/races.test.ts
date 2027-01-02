import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import LogsPage from './LogsPage.svelte';
import { chat, database, hooks, row } from './page-test-data';

type Answer = { columns: string[]; rows: (string | number)[][]; more: boolean; ms: number };
const stepAnswer: Answer = { columns: ['started', 'finished', 'session'], rows: [[1, 2, 'kept']], more: false, ms: 0 };
const sessionCount: Answer = { columns: ['count(*)'], rows: [[1]], more: false, ms: 0 };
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
    const gates: { pass: () => void; fail: () => void }[] = [];
    vi.mocked(db.view).mockImplementation(() => new Promise((resolve, reject) => { gates.push({ pass: () => resolve({ count: 1 }), fail: () => reject(new Error('no')) }); }));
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

  it('does not draw Failed commands over a filter set by SQL or Ask', async () => {
    window.history.replaceState(null, '', '#activity');
    let answerStep!: (answer: Answer) => void;
    const step = new Promise<Answer>((resolve) => { answerStep = resolve; });
    const db = database([row(2)], { query: vi.fn(async (sql: string) => sql.includes('from steps') ? step : sessionCount), view: vi.fn(async () => ({ count: 1 })) });
    const page = hooks(db);
    const fetcher = vi.fn(async () => Response.json({ rows: 0, bytes: 0, events: [], runs: [] }));
    render(LogsPage, { controlsOpen: true, engineFactory: () => ({ db, page, chat: chat as never }), fetcher, poll: false });
    await fireEvent.click(await screen.findByText('message 2'));
    await fireEvent.click(await screen.findByRole('button', { name: 'Failed commands of this step' }));

    await page.setFilter({ sql: 'select id from logs where id = 2' });
    answerStep(stepAnswer);
    await step;
    await settle();
    expect(page.setFilter).not.toHaveBeenCalledWith(failedFilter);
    expect(screen.queryByText(said)).toBeNull();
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
});
