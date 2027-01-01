import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { get } from 'svelte/store';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { dismiss, notices } from '../../lib/notices';
import LogsPage from './LogsPage.svelte';
import { chat, database, hooks, info, row } from './page-test-data';

afterEach(() => {
  window.location.hash = '';
  localStorage.clear();
  for (const notice of get(notices)) dismiss(notice.id);
  vi.useRealTimers();
  vi.restoreAllMocks();
});

function metadata(input: RequestInfo | URL): Response {
  return Response.json(
    String(input).includes('/logs/size?') ? { rows: 0, bytes: 0 }
      : String(input).includes('/logs/events') ? { events: info.events }
        : String(input).includes('/status?') ? { runs: [] }
          : { timezone: 'UTC' }
  );
}

describe('Activity page lifecycle', () => {
  it('uses a notice for an info failure after returning to retained rows', async () => {
    const db = database([row(1)]);
    const page = hooks(db);
    const engine = { db, page, chat: chat as never };
    let failing = false;
    const fetcher = vi.fn(async (input: RequestInfo | URL) => {
      if (failing && !String(input).includes('/status?')) {
        return Response.json({ error: 'private metadata failure' }, { status: 503 });
      }
      return Response.json(String(input).includes('/events') ? { events: info.events } : { runs: [], timezone: 'UTC' });
    });
    window.history.replaceState(null, '', '#activity');
    const first = render(LogsPage, { controlsOpen: true, engineFactory: () => engine, fetcher, poll: false });
    await waitFor(() => expect(page.setInfo).toHaveBeenCalledOnce());
    first.unmount();

    failing = true;
    window.history.replaceState(null, '', '#runs');
    window.history.replaceState(null, '', '#activity');
    render(LogsPage, { controlsOpen: true, engineFactory: () => engine, fetcher, poll: false });

    await waitFor(() => expect(get(notices).map(item => item.text)).toContain(
      'Log information could not be updated. Try again or check the Activity page.'
    ));
    expect(screen.queryByText('private metadata failure')).not.toBeInTheDocument();
    expect(screen.getByRole('grid', { name: 'Log rows' })).toBeInTheDocument();
  });

  it('continues exactly one follow loop after two quick source changes', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    vi.setSystemTime(Date.parse('2026-12-24T12:00:00Z'));
    const db = database([]);
    Object.assign(db.state, {
      range: { from: Date.now() - 3_600_000, to: Date.now(), app: true, ui: true, allSteps: true, steps: [], preset: 'hour', zone: 'UTC' }
    });
    const page = hooks(db);
    let finish!: (result: { rows: number; damaged: number; reason: null }) => void;
    const firstPoll = new Promise<{ rows: number; damaged: number; reason: null }>((resolve) => { finish = resolve; });
    vi.mocked(page.more)
      .mockReturnValueOnce(firstPoll)
      .mockResolvedValue({ rows: 0, damaged: 0, reason: null });
    window.history.replaceState(null, '', '#activity');
    const view = render(LogsPage, { controlsOpen: true,
      engineFactory: () => ({ db, page, chat: chat as never }), fetcher: vi.fn(async input => metadata(input)), poll: false
    });
    const follow = await screen.findByRole('button', { name: 'Follow' });
    await fireEvent.click(follow);
    expect(page.more).toHaveBeenCalledTimes(1);

    const system = screen.getByRole('button', { name: /System/ });
    await fireEvent.click(system);
    await fireEvent.click(system);
    expect(follow).toHaveAttribute('aria-pressed', 'true');
    expect(page.more).toHaveBeenCalledTimes(1);

    finish({ rows: 0, damaged: 0, reason: null });
    await firstPoll;
    await vi.advanceTimersByTimeAsync(2_000);
    expect(page.more).toHaveBeenCalledTimes(2);
    view.unmount();
  });

  it('resumes one follow loop when turned off and on during a read', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    vi.setSystemTime(Date.parse('2026-12-24T12:00:00Z'));
    const db = database([]);
    Object.assign(db.state, {
      range: { from: Date.now() - 3_600_000, to: Date.now(), app: true, ui: true, allSteps: true, steps: [], preset: 'hour', zone: 'UTC' }
    });
    const page = hooks(db);
    let finish!: (result: { rows: number; damaged: number; reason: null }) => void;
    const firstPoll = new Promise<{ rows: number; damaged: number; reason: null }>((resolve) => { finish = resolve; });
    vi.mocked(page.more)
      .mockReturnValueOnce(firstPoll)
      .mockResolvedValue({ rows: 0, damaged: 0, reason: null });
    window.history.replaceState(null, '', '#activity');
    const view = render(LogsPage, { controlsOpen: true,
      engineFactory: () => ({ db, page, chat: chat as never }), fetcher: vi.fn(async input => metadata(input)), poll: false
    });
    const follow = await screen.findByRole('button', { name: 'Follow' });
    await fireEvent.click(follow);
    await fireEvent.click(follow);
    await fireEvent.click(follow);

    expect(follow).toHaveAttribute('aria-pressed', 'true');
    expect(page.more).toHaveBeenCalledOnce();
    finish({ rows: 0, damaged: 0, reason: null });
    await firstPoll;
    await vi.advanceTimersByTimeAsync(6_000);
    expect(page.more).toHaveBeenCalledTimes(4);
    view.unmount();
  });

  it('does not continue Follow when turned off during a read', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    vi.setSystemTime(Date.parse('2026-12-24T12:00:00Z'));
    const db = database([]);
    Object.assign(db.state, {
      range: { from: Date.now() - 3_600_000, to: Date.now(), app: true, ui: true, allSteps: true, steps: [], preset: 'hour', zone: 'UTC' }
    });
    const page = hooks(db);
    let finish!: (result: { rows: number; damaged: number; reason: null }) => void;
    const firstPoll = new Promise<{ rows: number; damaged: number; reason: null }>((resolve) => { finish = resolve; });
    vi.mocked(page.more).mockReturnValueOnce(firstPoll);
    window.history.replaceState(null, '', '#activity');
    const view = render(LogsPage, { controlsOpen: true,
      engineFactory: () => ({ db, page, chat: chat as never }), fetcher: vi.fn(async input => metadata(input)), poll: false
    });
    const follow = await screen.findByRole('button', { name: 'Follow' });
    await fireEvent.click(follow);
    await fireEvent.click(follow);

    finish({ rows: 0, damaged: 0, reason: null });
    await firstPoll;
    await vi.advanceTimersByTimeAsync(6_000);
    expect(follow).toHaveAttribute('aria-pressed', 'false');
    expect(page.more).toHaveBeenCalledOnce();
    view.unmount();
  });

  it('keeps one Follow timer while the page is hidden', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    vi.setSystemTime(Date.parse('2026-12-24T12:00:00Z'));
    const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true);
    const db = database([]);
    Object.assign(db.state, {
      range: { from: Date.now() - 3_600_000, to: Date.now(), app: true, ui: true, allSteps: true, steps: [], preset: 'hour', zone: 'UTC' }
    });
    const page = hooks(db);
    vi.mocked(page.more).mockResolvedValue({ rows: 0, damaged: 0, reason: null });
    window.history.replaceState(null, '', '#activity');
    const view = render(LogsPage, { controlsOpen: true,
      engineFactory: () => ({ db, page, chat: chat as never }), fetcher: vi.fn(async input => metadata(input)), poll: false
    });
    const follow = await screen.findByRole('button', { name: 'Follow' });
    await fireEvent.click(follow);
    await fireEvent.click(follow);
    await fireEvent.click(follow);
    await vi.advanceTimersByTimeAsync(2_000);
    expect(page.more).not.toHaveBeenCalled();

    hidden.mockReturnValue(false);
    await vi.advanceTimersByTimeAsync(6_000);
    expect(page.more).toHaveBeenCalledTimes(3);
    view.unmount();
  });

  it('does not ask for log information while the tab is hidden', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    vi.setSystemTime(Date.parse('2026-12-24T12:00:00Z'));
    const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(false);
    const db = database([]);
    const page = hooks(db);
    const fetcher = vi.fn(async (input: RequestInfo | URL) => metadata(input));
    const asked = () => fetcher.mock.calls.filter(([input]) => String(input).includes('/logs/events')).length;
    window.history.replaceState(null, '', '#activity');
    const view = render(LogsPage, { controlsOpen: true, engineFactory: () => ({ db, page, chat: chat as never }), fetcher, poll: true });
    await waitFor(() => expect(page.setInfo).toHaveBeenCalledOnce());
    expect(asked()).toBe(1);

    hidden.mockReturnValue(true);
    await vi.advanceTimersByTimeAsync(180_000);
    expect(asked()).toBe(1);

    hidden.mockReturnValue(false);
    document.dispatchEvent(new Event('visibilitychange'));
    await waitFor(() => expect(page.setInfo).toHaveBeenCalledTimes(2));
    expect(asked()).toBe(2);

    // One chain of polls goes on: a second one would ask twice in the next minute.
    await vi.advanceTimersByTimeAsync(60_000);
    await waitFor(() => expect(page.setInfo).toHaveBeenCalledTimes(3));
    await vi.advanceTimersByTimeAsync(1_000);
    expect(asked()).toBe(3);

    hidden.mockReturnValue(true);
    await vi.advanceTimersByTimeAsync(60_000);
    expect(asked()).toBe(3);
    const removed = vi.spyOn(document, 'removeEventListener');
    view.unmount();
    expect(removed).toHaveBeenCalledWith('visibilitychange', expect.any(Function));
    hidden.mockReturnValue(false);
    document.dispatchEvent(new Event('visibilitychange'));
    await vi.advanceTimersByTimeAsync(120_000);
    expect(asked()).toBe(3);
  });

  it('keeps one chain of polls when Try again is pressed, and none after leaving', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    vi.setSystemTime(Date.parse('2026-12-24T12:00:00Z'));
    const db = database([]);
    const page = hooks(db);
    const fetcher = vi.fn(async (input: RequestInfo | URL) => /\/logs$/.test(String(input).split('?')[0])
      ? Response.json({ timezone: 'UTC', log: { writable: false, error: 'the disk is full' } }) : metadata(input));
    const asked = () => fetcher.mock.calls.filter(([input]) => String(input).includes('/logs/events')).length;
    window.history.replaceState(null, '', '#activity');
    const view = render(LogsPage, { controlsOpen: true, engineFactory: () => ({ db, page, chat: chat as never }), fetcher, poll: true });
    const again = await screen.findByRole('button', { name: 'Try again' });
    expect(asked()).toBe(1);
    for (const count of [2, 3, 4]) {
      await fireEvent.click(again);
      await waitFor(() => expect(page.setInfo).toHaveBeenCalledTimes(count));
    }
    expect(asked()).toBe(4);

    await vi.advanceTimersByTimeAsync(5_500);
    await waitFor(() => expect(page.setInfo).toHaveBeenCalledTimes(5));
    expect(asked()).toBe(5);

    view.unmount();
    await vi.advanceTimersByTimeAsync(20_000);
    expect(asked()).toBe(5);
  });

  it.each([
    ['ends an hour after a record of three days ago', '2026-12-21T11:50:00Z', '2026-12-21T10:50:00Z', '2026-12-21T12:50:00Z'],
    ['has no end, and none in the future, around a record of a moment ago', '2026-12-24T11:50:00Z', '2026-12-24T10:50:00Z', null],
    ['has no end and starts in the past when the record is ahead of this clock', '2026-12-24T14:00:00Z', '2026-12-24T11:00:00Z', null]
  ])('Load around it %s', async (_name, newest, from, to) => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const now = Date.parse('2026-12-24T12:00:00Z');
    vi.setSystemTime(now);
    const db = database([]);
    const page = hooks(db);
    const fetcher = vi.fn(async (input: RequestInfo | URL) => /\/logs$/.test(String(input).split('?')[0])
      ? Response.json({ timezone: 'UTC', log: { newest } }) : metadata(input));
    window.history.replaceState(null, '', '#activity');
    const view = render(LogsPage, { controlsOpen: true, engineFactory: () => ({ db, page, chat: chat as never }), fetcher, poll: false });

    await fireEvent.click(await screen.findByRole('button', { name: 'Load around it' }));
    await waitFor(() => expect(page.load).toHaveBeenCalledOnce());

    const loaded = vi.mocked(page.load).mock.calls[0][0];
    // The address refuses a start or an end after now, and the server an end that is not after the start.
    expect(Number(loaded.from)).toBeLessThanOrEqual(Math.min(now, Date.parse(newest)));
    expect(new Date(Number(loaded.from)).toISOString()).toBe(new Date(from).toISOString());
    if (to === null) expect(loaded.to).toBeNull();
    else {
      expect(Number(loaded.to)).toBe(Date.parse(to));
      expect(Number(loaded.to)).toBeLessThanOrEqual(now);
    }
    expect(loaded.preset).toBe('custom');
    view.unmount();
  });

  it('releases Follow when a changed preset can no longer follow', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    vi.setSystemTime(Date.parse('2026-12-24T12:00:00Z'));
    const db = database([]);
    Object.assign(db.state, {
      range: { from: Date.now() - 86_400_000, to: Date.now(), app: true, ui: true, allSteps: true, steps: [], preset: 'day', zone: 'UTC' }
    });
    const page = hooks(db);
    let finish!: (result: { rows: number; damaged: number; reason: null }) => void;
    const firstPoll = new Promise<{ rows: number; damaged: number; reason: null }>((resolve) => { finish = resolve; });
    vi.mocked(page.more).mockReturnValueOnce(firstPoll);
    window.history.replaceState(null, '', '#activity');
    const view = render(LogsPage, { controlsOpen: true,
      engineFactory: () => ({ db, page, chat: chat as never }), fetcher: vi.fn(async input => metadata(input)), poll: false
    });
    const follow = await screen.findByRole('button', { name: 'Follow' });
    await fireEvent.click(follow);
    await userEvent.setup({ advanceTimers: vi.advanceTimersByTime }).selectOptions(screen.getByRole('combobox', { name: 'Range' }), 'custom');
    await fireEvent.input(screen.getByLabelText('End'), { target: { value: '2026-12-24T10:00' } });

    await waitFor(() => expect(follow).toHaveAttribute('aria-pressed', 'false'));
    finish({ rows: 0, damaged: 0, reason: null });
    await firstPoll;
    await vi.advanceTimersByTimeAsync(2_000);
    expect(page.more).toHaveBeenCalledOnce();
    view.unmount();
  });

  it('does not continue a follow poll after leaving Logs', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    vi.setSystemTime(Date.parse('2026-12-24T12:00:00Z'));
    const db = database([]);
    Object.assign(db.state, {
      range: { from: Date.now() - 3_600_000, to: Date.now(), app: true, ui: true, allSteps: true, steps: [], preset: 'hour', zone: 'UTC' }
    });
    const page = hooks(db);
    let finish!: (result: { rows: number; damaged: number; reason: null }) => void;
    const firstPoll = new Promise<{ rows: number; damaged: number; reason: null }>((resolve) => { finish = resolve; });
    vi.mocked(page.more).mockReturnValueOnce(firstPoll);
    window.history.replaceState(null, '', '#activity');
    const view = render(LogsPage, { controlsOpen: true,
      engineFactory: () => ({ db, page, chat: chat as never }), fetcher: vi.fn(async input => metadata(input)), poll: false
    });
    await fireEvent.click(await screen.findByRole('button', { name: 'Follow' }));
    view.unmount();
    finish({ rows: 0, damaged: 0, reason: null });
    await firstPoll;
    await vi.advanceTimersByTimeAsync(2_000);
    expect(page.more).toHaveBeenCalledOnce();
  });
});
