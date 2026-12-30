import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import LiveLogViewer from './LiveLogViewer.svelte';
import type { SSEEvent } from '../api';

async function* events(...items: SSEEvent[]) {
  for (const item of items) yield item;
}

describe('LiveLogViewer', () => {
  it('shows loading, streams lines and sends Last-Event-ID on reconnect', async () => {
    const connect = vi.fn((_endpoint: string, options: { lastEventID?: string }) => options.lastEventID
      ? events()
      : events({ id: '17', event: 'message', data: JSON.stringify('first line\nsecond line\n') }));
    render(LiveLogViewer, { run: 'run-one', step: '1a.md', connect, reconnect: false });
    expect(screen.getByRole('status')).toHaveTextContent('Connecting to the live log');
    await waitFor(() => expect(screen.getByText('first line')).toBeVisible());
    expect(connect).toHaveBeenCalledWith(expect.stringContaining('run-one/1a.md/stream'), expect.objectContaining({ lastEventID: undefined }));
    expect(screen.getByLabelText('Log lines')).toHaveAttribute('tabindex', '0');
  });

  it('renders known harness records as a transcript and retains raw lines', async () => {
    const line = JSON.stringify({ type: 'item.completed', item: { type: 'agent_message', text: 'Readable answer' } });
    const started = JSON.stringify({ type: 'thread.started', thread_id: 't' });
    render(LiveLogViewer, { run: 'run', step: 'step', connect: () => events({ id: '1', event: 'message', data: JSON.stringify(started + '\n' + line + '\n\nunknown text\n') }), reconnect: false });
    expect(await screen.findByText('Readable answer')).toBeVisible();
    expect(screen.getByText('unknown text')).toBeVisible();
    expect(screen.queryByText(started)).toBeNull();
    expect(screen.getByLabelText('Log lines').children).toHaveLength(3);
    await userEvent.setup().click(screen.getByRole('switch', { name: 'Raw' }));
    expect(screen.getByText(line)).toBeVisible();
    expect(screen.getByText(started)).toBeVisible();
  });

  it('does not repeat an event replayed at a stream boundary', async () => {
    const connect = () => events(
      { id: '17', event: 'message', data: JSON.stringify('only once\n') },
      { id: '17', event: 'message', data: JSON.stringify('only once\n') }
    );
    render(LiveLogViewer, { run: 'run', step: 'step', connect, reconnect: false });
    await waitFor(() => expect(screen.getByText('only once')).toBeVisible());
    expect(screen.getAllByText('only once')).toHaveLength(1);
  });

  it('supports search, wrap and follow without stealing focus', async () => {
    const connect = () => events({ id: '1', event: 'message', data: JSON.stringify('alpha\nbeta alpha\n') });
    render(LiveLogViewer, { run: 'run', step: 'step', connect, reconnect: false });
    const search = screen.getByRole('searchbox', { name: 'Search the log' });
    expect(search).toHaveAttribute('placeholder', 'Search log');
    // Previous and next are told apart without hovering: the chevron of Previous points up. Each has a tooltip.
    const [previous, next] = ['Previous match', 'Next match'].map((name) => screen.getByRole('button', { name }));
    expect(previous.closest('[data-match="previous"]')).toHaveClass('[&_svg]:rotate-180');
    expect(next.closest('[data-match]')).toBeNull();
    for (const [button, name] of [[previous, 'Previous match'], [next, 'Next match'], [screen.getByRole('button', { name: 'Download the log' }), 'Download the log']] as const) expect(button).toHaveAttribute('title', name);
    await waitFor(() => expect(screen.getByText('beta alpha')).toBeVisible());
    await userEvent.setup().type(search, 'alpha');
    expect(search).toHaveFocus();
    expect(screen.getByText('1 of 2')).toBeVisible();
    await userEvent.setup().click(screen.getByRole('button', { name: 'Wrap' }));
    expect(screen.getByRole('button', { name: 'Wrap' })).toHaveAttribute('aria-pressed', 'true');
    await fireEvent.keyDown(search, { key: 'Enter' });
    expect(screen.getByText('2 of 2')).toBeVisible();
  });

  it('preserves log and search state when a live step becomes terminal', async () => {
    let release!: () => void;
    const pending = new Promise<void>((resolve) => { release = resolve; });
    const signals: AbortSignal[] = [];
    const connect = vi.fn((_endpoint: string, options: { signal?: AbortSignal }) => {
      if (options.signal) signals.push(options.signal);
      return (async function* () {
        yield { id: '1', event: 'message', data: JSON.stringify('kept line\n') };
        await pending;
      })();
    });
    const view = render(LiveLogViewer, { run: 'run', step: 'step', connect, reconnect: false });
    await screen.findByText('kept line');
    const search = screen.getByRole('searchbox', { name: 'Search the log' });
    await userEvent.setup().type(search, 'kept');

    await view.rerender({ run: 'run', step: 'step', connect, reconnect: false, finished: true });

    expect(connect).toHaveBeenCalledTimes(1);
    expect(signals[0]?.aborted).toBe(false);
    expect(screen.getByText('kept line')).toBeVisible();
    expect(search).toHaveValue('kept');
    release();
  });

  it('labels a combined multi-attempt log without offering inactive controls', () => {
    render(LiveLogViewer, { run: 'run', step: 'step', attempts: 3, currentAttempt: 3, connect: () => events(), reconnect: false });
    const attempts = screen.getByRole('group', { name: 'Attempts' });
    expect(attempts).toHaveTextContent('Attempts 1–3 · combined log');
    expect(within(attempts).queryByRole('button')).not.toBeInTheDocument();
  });

  it('uses alert semantics when the stream fails and announces an empty completed log', async () => {
    async function* failed(): AsyncGenerator<SSEEvent> { throw new Error('stream unavailable'); }
    const view = render(LiveLogViewer, { run: 'run', step: 'step', connect: failed, reconnect: false });
    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('stream unavailable'));
    await view.rerender({ run: 'run', step: 'step', connect: () => events(), reconnect: false, finished: true });
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('This step has no log output'));
  });

  it('aborts obsolete streams but waits for a completed tail before declaring it empty', async () => {
    const signals: AbortSignal[] = [];
    const releases: Array<() => void> = [];
    const connect = vi.fn((_endpoint: string, options: { signal?: AbortSignal }) => {
      if (options.signal) signals.push(options.signal);
      return (async function* () {
        await new Promise<void>((resolve) => {
          releases.push(resolve);
          options.signal?.addEventListener('abort', () => resolve(), { once: true });
        });
      })();
    });
    const view = render(LiveLogViewer, { run: 'run', step: 'first', connect, reconnect: false });
    await waitFor(() => expect(connect).toHaveBeenCalledTimes(1));

    await view.rerender({ run: 'run', step: 'second', connect, reconnect: false });
    await waitFor(() => expect(signals[0]?.aborted).toBe(true));
    expect(signals[1]?.aborted).toBe(false);

    await view.rerender({ run: 'run', step: 'second', connect, reconnect: false, finished: true });
    expect(connect).toHaveBeenCalledTimes(2);
    expect(signals[1]?.aborted).toBe(false);
    expect(screen.getByRole('status')).toHaveTextContent('Connecting to the completed log');
    releases[1]();
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('This step has no log output'));
    view.unmount();
    expect(signals.at(-1)?.aborted).toBe(true);
  });
});
