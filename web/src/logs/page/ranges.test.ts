import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createLogsDatabase, createLogsPageHooks, type LogRange } from '../engine';
import LogsPage from './LogsPage.svelte';

const small = () => Response.json({ rows: 50_000, bytes: 20 * 1_048_576 });

const run = { id: 'r1', started: '2026-12-21T22:00:00Z', finished: '2026-12-21T23:00:00Z', steps: [{ name: 'test.md', started: '2026-12-21T22:00:00Z' }] };

function frame(size: () => Promise<Response> = async () => small(), scope: 'all' | 'run' | 'step' = 'all', runs = [run]) {
  window.history.replaceState(null, '', scope === 'all' ? '#logs' : scope === 'run' ? '#logs/run/r1' : '#logs/step/r1/test.md');
  const db = createLogsDatabase({ supported: true });
  const page = createLogsPageHooks(db);
  const chat = { stop: vi.fn(async () => undefined) };
  const loadCalls: LogRange[] = [];
  const loadWaiters = new Map<number, (range: LogRange) => void>();
  const loaded = (count: number) => loadCalls[count - 1]
    ? Promise.resolve(loadCalls[count - 1])
    : new Promise<LogRange>((resolve) => loadWaiters.set(count, resolve));
  const load = vi.spyOn(db, 'load').mockImplementation(async (range: LogRange) => {
    db.state.load++;
    db.state.range = range;
    loadCalls.push(range);
    loadWaiters.get(loadCalls.length)?.(range);
    loadWaiters.delete(loadCalls.length);
    return { rows: 0, damaged: 0, reason: null };
  });
  vi.spyOn(db, 'counts').mockResolvedValue({ total: 0, levels: {}, events: {}, runs: {}, steps: {}, sources: {} });
  vi.spyOn(db, 'view').mockResolvedValue({ count: 0 });
  const fetcher = async (input: RequestInfo | URL) => String(input).includes('/logs/size?') ? size() : Response.json({ events: [], runs });
  render(LogsPage, { scope, engineFactory: () => ({ db, page, chat: chat as never }), fetcher, poll: false });
  return { db, page, load, loaded };
}

afterEach(() => {
  window.history.replaceState(null, '', '#');
  localStorage.clear();
  vi.restoreAllMocks();
});

describe('Logs range requests', () => {
  it.each([false, true])('loads the newest run with the selected sources (active: %s)', async active => {
    const newest = { ...run, id: 'r2', started: '2026-12-22T02:00:00Z', finished: active ? '0001-01-01T00:00:00Z' : '2026-12-22T03:00:00Z' };
    const { db, load, loaded } = frame(undefined, 'all', [run, newest]);
    await loaded(1);
    const agent = document.querySelector<HTMLButtonElement>('[data-source="agent"]');
    expect(agent).not.toBeNull();
    await fireEvent.click(agent!);
    await loaded(2);
    const preset = document.querySelector<HTMLSelectElement>('[data-log="preset"]');
    expect([...preset!.options].some((option) => option.value === 'run' && option.text === 'Last run')).toBe(true);
    await fireEvent.change(preset!, { target: { value: 'run' } });
    await loaded(3);
    expect(load).toHaveBeenCalledTimes(3);
    expect(db.state.range).toMatchObject({
      from: Date.parse(newest.started) - 60_000, to: active ? null : Date.parse(newest.finished) + 60_000,
      app: true, allSteps: false, steps: []
    });
    expect(document.querySelector<HTMLButtonElement>('[data-log="follow"]')).toHaveProperty('disabled', !active);
    expect(window.location.hash).toBe('#logs');
  });

  it('omits Last run when no runs exist', async () => {
    const { load } = frame(undefined, 'all', []);
    await waitFor(() => expect(load).toHaveBeenCalledOnce());
    expect(screen.queryByRole('option', { name: 'Last run' })).toBeNull();
  });

  it('drops the moment and query restrictions on Load from but keeps the level', async () => {
    const { db, page, load } = frame();
    await waitFor(() => expect(load).toHaveBeenCalledOnce());
    vi.spyOn(db, 'loadFrom').mockResolvedValue({ rows: 1, damaged: 0, reason: null });
    await page.setFilter({ from: 100, to: 200, sql: 'select id from logs', levels: ['error'] });
    expect(screen.getByRole('button', { name: 'All times' })).toBeVisible();
    db.state.moreFrom = '2026-12-21T22:00:00Z';
    await page.more('from');
    expect(db.loadFrom).toHaveBeenCalledOnce();
    expect(screen.queryByRole('button', { name: 'All times' })).toBeNull();
    expect(screen.queryByText(/Only the rows of a query/)).toBeNull();
    const sql = vi.spyOn(db, 'sqlOf');
    await fireEvent.click(screen.getByRole('button', { name: 'Show as SQL' }));
    expect(sql).toHaveBeenCalledWith({ levels: ['error'] });
  });

  it.each(['hour', 'week', 'day'])('can still follow the %s preset two minutes later', async preset => {
    const { db, load } = frame();
    const add = vi.spyOn(db, 'add').mockResolvedValue({ rows: 0, damaged: 0, reason: null });
    await waitFor(() => expect(load).toHaveBeenCalledOnce());
    if (preset !== 'day') {
      await fireEvent.change(screen.getByRole('combobox', { name: 'Range' }), { target: { value: preset } });
      await waitFor(() => expect(load).toHaveBeenCalledTimes(2));
    }
    vi.spyOn(Date, 'now').mockReturnValue(Date.now() + 120_000);
    await fireEvent.click(screen.getByRole('button', { name: 'Follow' }));
    expect(add).toHaveBeenCalledWith(expect.objectContaining({ to: null }), expect.any(Function));
  });

  it('can follow an active scoped run after the page has been open for two minutes', async () => {
    const active = { ...run, finished: '0001-01-01T00:00:00Z' };
    const { db, load } = frame(undefined, 'run', [active]);
    const add = vi.spyOn(db, 'add').mockResolvedValue({ rows: 0, damaged: 0, reason: null });
    await waitFor(() => expect(load).toHaveBeenCalledOnce());
    vi.spyOn(Date, 'now').mockReturnValue(Date.now() + 120_000);
    await fireEvent.click(screen.getByRole('button', { name: 'Follow' }));
    expect(add).toHaveBeenCalledWith(expect.objectContaining({ to: null }), expect.any(Function));
  });

  it('disables Follow for a historical custom range', async () => {
    const { page, load } = frame();
    await waitFor(() => expect(load).toHaveBeenCalledOnce());
    await page.load({ from: 1, to: 1000, preset: 'custom' });
    expect(screen.getByRole('button', { name: 'Follow' })).toBeDisabled();
  });

  it.each(['run', 'step'] as const)('clears the %s scope in the address, selectors and query together', async scope => {
    const { db, load } = frame(undefined, scope);
    await waitFor(() => expect(db.view).toHaveBeenCalledWith(expect.objectContaining({ run: 'r1' })));
    await fireEvent.click(screen.getByRole('button', { name: 'Clear filters' }));
    expect(db.view).toHaveBeenLastCalledWith({});
    expect(window.location.hash).toBe('#logs');
    expect(screen.getByRole('combobox', { name: 'Run' })).toHaveValue('');
    expect(screen.getByRole('combobox', { name: 'Step' })).toHaveValue('');
    expect(load).toHaveBeenCalledOnce();
  });

  it.each(['small', 'large', 'failed'])('ignores a late %s estimate after a newer range loads', async (kind) => {
    let resolve!: (value: Response) => void;
    const slow = new Promise<Response>(done => { resolve = done; });
    const size = vi.fn(async () => small()).mockResolvedValueOnce(small()).mockReturnValueOnce(slow);
    const { load } = frame(size);
    await waitFor(() => expect(load).toHaveBeenCalledOnce());
    const preset = screen.getByRole('combobox', { name: 'Range' });
    await fireEvent.change(preset, { target: { value: 'week' } });
    expect(size).toHaveBeenCalledTimes(2);
    await fireEvent.change(preset, { target: { value: 'hour' } });
    await waitFor(() => expect(load).toHaveBeenCalledTimes(2));
    resolve(kind === 'failed' ? new Response('', { status: 503 }) : kind === 'large' ? Response.json({ rows: 500_000, bytes: 10 }) : small());
    await new Promise(done => window.setTimeout(done, 0));
    expect(load).toHaveBeenCalledTimes(2);
    expect(preset).toHaveValue('hour');
    expect(screen.queryByRole('button', { name: 'Load' })).toBeNull();
  });

  it.each([
    ['above the row limit', () => Response.json({ rows: 50_001, bytes: 100 })],
    ['above the byte limit', () => Response.json({ rows: 1, bytes: 20 * 1_048_576 + 1 })],
    ['unavailable', () => Response.json({ error: 'offline' }, { status: 503 })],
    ['incomplete', () => Response.json({ rows: 1 })]
  ] as const)('waits for confirmation when the estimate is %s', async (_, estimate) => {
    const { load } = frame(async () => estimate());
    const confirm = await screen.findByRole('button', { name: 'Load' });
    expect(load).not.toHaveBeenCalled();
    await fireEvent.click(confirm);
    await waitFor(() => expect(load).toHaveBeenCalledOnce());
  });

  it('loads at both limits without confirmation', async () => {
    const { load } = frame();
    await waitFor(() => expect(load).toHaveBeenCalledOnce());
  });
});
