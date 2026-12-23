import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createLogsDatabase, createLogsPageHooks, type LogRange } from '../engine';
import LogsPage from './LogsPage.svelte';

const small = () => Response.json({ rows: 50_000, bytes: 20 * 1_048_576 });

function frame(size: () => Promise<Response> = async () => small()) {
  window.history.replaceState(null, '', '#logs');
  const db = createLogsDatabase({ supported: true });
  const page = createLogsPageHooks(db);
  const chat = { stop: vi.fn(async () => undefined) };
  const load = vi.spyOn(db, 'load').mockImplementation(async (range: LogRange) => {
    db.state.load++;
    db.state.range = range;
    return { rows: 0, damaged: 0, reason: null };
  });
  vi.spyOn(db, 'counts').mockResolvedValue({ total: 0, levels: {}, events: {}, runs: {}, steps: {} });
  vi.spyOn(db, 'view').mockResolvedValue({ count: 0 });
  const fetcher = async (input: RequestInfo | URL) => String(input).includes('/logs/size?') ? size() : Response.json({ events: [], runs: [] });
  render(LogsPage, { engineFactory: () => ({ db, page, chat: chat as never }), fetcher, poll: false });
  return { db, page, load };
}

afterEach(() => {
  window.history.replaceState(null, '', '#');
  localStorage.clear();
  vi.restoreAllMocks();
});

describe('Logs range requests', () => {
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
