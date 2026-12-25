import { get } from 'svelte/store';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { dismiss, notices } from '../../../lib/notices';
import type { QueueEntry, QueueState } from '../../../lib/queue';
import AddPrompt from './AddPrompt.svelte';

const revision = 'aaaaaaaaaaaaaaaa';
const tail: QueueEntry = {
  id: '1111111111111111', name: 'first.md', chain: 'a', label: '1a', title: 'First prompt', after: [], last: true,
  digest: 'a', bytes: 20, added: '2026-12-22T20:00:00Z', from: 'source', file: 'first.md', links: { raw: '/api/queue/1111111111111111/raw' }
};
const queued: QueueState = {
  revision, chains: [{ id: 'a', entries: [tail.id] }], entries: [tail], by_name: { source: '', waiting: 1 }, issue: null
};
const empty = { ...queued, chains: [], entries: [] };
const noTail: QueueState = { ...queued, entries: [{ ...tail, last: false }] };
const waiting = {
  source: '', by_name: false,
  items: [{ name: 'next.md', bytes: 42, modified: '2026-12-22T21:00:00Z', title: 'Next prompt', issue: '', queued: false }]
};
const share = {
  id: 'default', kind: 'folder', name: 'Inbox', enabled: true, priority: 50, schedule_by_name: false,
  snapshot: 'move', read_only: false, timeout: '30s', fields: {}, builtin: true, environment: {},
  status: { health: 'ok' as const, publishing: 0, copies_waiting: 0 }
};
const inboxNamedSource = { ...share, id: 'inbox', name: 'Named inbox', builtin: false };
const lab = { ...share, id: 'lab', name: 'Lab share', builtin: false };

const history = [
  {
    run: '2026-12-22_2300', step: '1a-budget.md', chain: 'a', slug: 'budget', trigger: 'schedule', schedule: 'Nightly', source: '',
    rerun_of: null, status: 'done', attempts: 1, started: '2026-12-22T21:00:00Z', finished: '2026-12-22T21:02:00Z',
    run_finished: '2026-12-22T21:04:00Z', prompt: 'kept', removes_at: '2026-12-29T21:04:00Z', title: 'Check the budget',
    bytes: 1536, files: { count: 2, bytes: 20, digest: 'files' }, report: '', page: false, output: null, links: {},
    content: '# Check the budget', utf8: true, too_large: false, digest: '1234567890abcdef', options: {}, issue: ''
  },
  {
    run: '2026-12-22_2300', step: '2a-follow-up.md', chain: 'a', slug: 'follow-up', trigger: 'schedule', schedule: 'Nightly', source: '',
    rerun_of: null, status: 'done', attempts: 1, started: '2026-12-22T21:02:00Z', finished: '2026-12-22T21:04:00Z',
    run_finished: '2026-12-22T21:04:00Z', prompt: 'kept', removes_at: '2026-12-29T21:04:00Z', title: 'Check the result',
    bytes: 47, report: '', page: false, output: null, links: {}, content: '# Check the result', utf8: true, too_large: false,
    digest: 'abcdef1234567890', options: {}, issue: ''
  }
];
const thirdHistory = {
  ...history[1], step: '3a-verify.md', slug: 'verify', title: 'Verify the result', content: '# Verify the result'
};
const historyThree = [...history, thirdHistory];

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json', ETag: `"${revision}"` } });
}

function api() {
  return vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input));
    const method = init?.method ?? 'GET';
    const found = history.find((item) => url.pathname.endsWith(`/api/history/${item.run}/${item.step}`));
    if (found) return json(found);
    if (url.pathname.endsWith('/api/queue') && method === 'POST') return json({ entry: tail, queue: queued }, 200);
    if (url.pathname.endsWith('/api/queue/waiting')) return json(waiting);
    if (url.pathname.endsWith('/api/runs') && method === 'POST') {
      return json({ id: '2026-12-24_1015', started: '', finished: '', stop: '', cutoff: '', paused: false, steps: [], behind: '2026-12-24_1000' }, 201);
    }
    if (url.pathname.endsWith('/api/runs/2026-12-22_2300')) return json({ steps: history.map((item) => ({ name: item.step, source: '' })) });
    return json({});
  });
}

function props(overrides: Record<string, unknown> = {}) {
  return {
    queue: queued, waiting, params: {}, nextStart: '2026-12-25T22:30:00Z', onrefresh: vi.fn(async () => undefined),
    ondone: vi.fn(), oncancel: vi.fn(), ...overrides
  };
}

describe('AddPrompt', () => {
  beforeEach(() => {
    location.hash = '#prompts/add';
    vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });
    vi.stubGlobal('fetch', api());
  });

  afterEach(() => {
    for (const notice of get(notices)) dismiss(notice.id);
    vi.unstubAllGlobals();
  });

  it('shows every kept prompt instead of file picking controls on Run again', async () => {
    const user = userEvent.setup();
    render(AddPrompt, { props: props({ params: { run: history[0].run, steps: history.map((item) => item.step).join(',') } }) });

    expect(await screen.findByRole('heading', { name: 'Run again' })).toBeVisible();
    expect(screen.queryByText('Drop one, or pick a waiting file')).not.toBeInTheDocument();
    expect(screen.queryByLabelText('Choose a Markdown file')).not.toBeInTheDocument();
    const first = await screen.findByRole('listitem', { name: history[0].step });
    expect(await within(first).findByText('Check the budget')).toBeVisible();
    expect(first).toHaveTextContent('1.5 KB');
    expect(first).toHaveTextContent('2 files');
    const second = screen.getByRole('listitem', { name: history[1].step });
    expect(await within(second).findByText('Check the result')).toBeVisible();
    expect(second).toHaveTextContent('No files');
    expect(screen.getByRole('radio', { name: /Next nightly run/ })).toBeChecked();
    expect(screen.getByRole('switch', { name: 'New chain' })).toHaveAttribute('aria-checked', 'true');
    expect(screen.getByRole('switch', { name: 'New chain' })).toBeDisabled();
    await waitFor(() => expect(screen.getByRole('button', { name: 'Schedule' })).toBeEnabled());

    await user.click(within(first).getByRole('button', { name: 'View text' }));
    expect(within(first).getByText('# Check the budget')).toBeVisible();
    expect(within(first).getByRole('link', { name: 'Download original' })).toHaveAttribute('href', expect.stringContaining('/raw'));

    await user.click(screen.getByRole('radio', { name: /Run immediately/ }));
    expect(screen.getByRole('button', { name: 'Run immediately' })).toBeEnabled();
    await user.click(screen.getByRole('radio', { name: /Keep it waiting/ }));
    expect(screen.getByRole('button', { name: 'Keep it waiting' })).toBeEnabled();
    await user.click(screen.getByRole('radio', { name: /Run immediately/ }));
    await user.click(screen.getByRole('button', { name: 'Run immediately' }));
    const post = vi.mocked(fetch).mock.calls.find(([url, init]) => new URL(String(url)).pathname.endsWith('/api/runs') && init?.method === 'POST');
    expect(JSON.parse(String(post?.[1]?.body))).toEqual({ history_steps: { run: history[0].run, steps: history.map((item) => item.step) } });
  });

  it('renames each conflicting kept prompt without putting back successful prompts again', async () => {
    const user = userEvent.setup();
    const normal = api();
    const ondone = vi.fn();
    let attempts = 0;
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      const url = new URL(String(input));
      if (url.pathname.endsWith('/api/history/enqueue')) {
        attempts += 1;
        if (attempts === 1) return json({
          items: [{ run: history[0].run, step: history[0].step, name: history[0].step, source: '', renamed: false, edited: false }],
          failed: { run: history[1].run, step: history[1].step, index: 1, code: 'name_taken', error: `${history[1].step} is already waiting.`, fields: { name: history[1].step } }
        });
        return json({
          items: [{ run: history[1].run, step: history[1].step, name: '2a-retry.md', source: '', renamed: true, edited: false }],
          failed: null
        });
      }
      return normal(input, init);
    });
    render(AddPrompt, { props: props({
      params: { run: history[0].run, steps: history.map((item) => item.step).join(',') }, ondone
    }) });

    await user.click(await screen.findByRole('radio', { name: /Keep it waiting/ }));
    await user.click(screen.getByRole('button', { name: 'Keep it waiting' }));
    expect(await screen.findByRole('alert')).toHaveTextContent(`1 of 2 put back. ${history[1].step} is already waiting.`);
    const rename = screen.getByLabelText('Use another name');
    expect(rename).toHaveValue(history[1].step);
    await user.clear(rename);
    await user.type(rename, '2a-retry.md');
    await user.click(screen.getByRole('button', { name: 'Keep it waiting' }));

    await waitFor(() => expect(ondone).toHaveBeenCalledWith('waiting', ''));
    const requests = vi.mocked(fetch).mock.calls.filter(([url]) => new URL(String(url)).pathname.endsWith('/api/history/enqueue'));
    expect(JSON.parse(String(requests[0][1]?.body))).toEqual({
      items: history.map((item) => ({ run: item.run, step: item.step })), on_conflict: 'fail'
    });
    expect(JSON.parse(String(requests[1][1]?.body))).toEqual({
      items: [{ run: history[1].run, step: history[1].step, name: '2a-retry.md' }], on_conflict: 'fail'
    });
  });

  it('keeps every prompt after a refused Keep it waiting item through later conflicts', async () => {
    const user = userEvent.setup();
    const normal = api();
    const ondone = vi.fn();
    let attempts = 0;
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      const url = new URL(String(input));
      const found = historyThree.find((item) => url.pathname.endsWith(`/api/history/${item.run}/${item.step}`));
      if (found) return json(found);
      if (url.pathname.endsWith('/api/history/enqueue')) {
        attempts += 1;
        const request = JSON.parse(String(init?.body)) as { items: Array<{ step: string }> };
        if (attempts === 1) return json({
          items: [{ run: historyThree[0].run, step: historyThree[0].step, name: historyThree[0].step, source: '', renamed: false, edited: false }],
          failed: { run: historyThree[1].run, step: historyThree[1].step, index: 1, code: 'name_taken', error: `${historyThree[1].step} is already waiting.`, fields: {} }
        });
        if (attempts === 2) {
          expect(request.items.map(({ step }) => step)).toEqual([historyThree[1].step, historyThree[2].step]);
          return json({
            items: [{ run: historyThree[1].run, step: historyThree[1].step, name: '2b-follow-up.md', source: '', renamed: true, edited: false }],
            failed: { run: historyThree[2].run, step: historyThree[2].step, index: 1, code: 'name_taken', error: `${historyThree[2].step} is already waiting.`, fields: {} }
          });
        }
        expect(request.items.map(({ step }) => step)).toEqual([historyThree[2].step]);
        return json({ items: [{ run: historyThree[2].run, step: historyThree[2].step, name: '3b-verify.md', source: '', renamed: true, edited: false }], failed: null });
      }
      return normal(input, init);
    });
    render(AddPrompt, { props: props({
      params: { run: historyThree[0].run, steps: historyThree.map((item) => item.step).join(',') }, ondone
    }) });

    await user.click(await screen.findByRole('radio', { name: /Keep it waiting/ }));
    await user.click(screen.getByRole('button', { name: 'Keep it waiting' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('1 of 3 put back');
    await user.click(screen.getByRole('button', { name: 'Keep it waiting' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('1 of 2 put back');
    await user.click(screen.getByRole('button', { name: 'Keep it waiting' }));

    await waitFor(() => expect(ondone).toHaveBeenCalledWith('waiting', ''));
    expect(attempts).toBe(3);
  });

  it('schedules all selected kept prompts together after validation', async () => {
    const user = userEvent.setup();
    const normal = api();
    const ondone = vi.fn();
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      const url = new URL(String(input));
      const found = historyThree.find((item) => url.pathname.endsWith(`/api/history/${item.run}/${item.step}`));
      return found ? json(found) : normal(input, init);
    });
    render(AddPrompt, { props: props({
      params: { run: historyThree[0].run, steps: historyThree.map((item) => item.step).join(',') }, ondone
    }) });

    await waitFor(() => expect(screen.getByRole('button', { name: 'Schedule' })).toBeEnabled());
    await user.click(screen.getByRole('button', { name: 'Schedule' }));

    const posts = vi.mocked(fetch).mock.calls.filter(([url, init]) => new URL(String(url)).pathname.endsWith('/api/queue') && init?.method === 'POST');
    expect(posts.length).toBeGreaterThanOrEqual(2);
    for (const [, init] of posts) {
      expect(JSON.parse(String(init?.body)).history_steps).toEqual({ run: historyThree[0].run, steps: historyThree.map((item) => item.step) });
    }
    await waitFor(() => expect(ondone).toHaveBeenCalledWith('queue'));
  });

  it('uses native radios with visible explanations and turns on the only chain choice', async () => {
    const user = userEvent.setup();
    render(AddPrompt, { props: props({ queue: empty }) });

    const group = await screen.findByRole('radiogroup', { name: 'When it runs' });
    expect(screen.getByRole('heading', { name: 'Add a prompt' })).toBeVisible();
    expect(screen.queryByText('A waiting file runs after you schedule it.')).not.toBeInTheDocument();
    const radios = within(group).getAllByRole('radio');
    expect(radios.map((radio) => radio.getAttribute('value'))).toEqual(['immediate', 'schedule', 'wait']);
    expect(radios[0]).toHaveAccessibleName('Run immediately');
    expect(radios[1]).toHaveAccessibleName('Next nightly run');
    expect(radios[1]).toHaveAccessibleDescription('Starts in the next nightly run, Fri 25 Dec 22:30.');
    expect(radios[2]).toHaveAccessibleName('Keep it waiting');
    expect(radios[2]).toHaveAccessibleDescription('Stays as a waiting file until you schedule it.');
    for (const radio of radios) {
      const description = radio.getAttribute('aria-describedby');
      expect(description).toBeTruthy();
      expect(document.getElementById(description!)).toBeVisible();
      expect(radio).toHaveClass('field-radio');
    }
    expect(screen.getByRole('switch', { name: 'New chain' })).toHaveAttribute('aria-checked', 'true');
    const waitsHeading = screen.getByRole('heading', { name: 'What it waits for' });
    expect(waitsHeading.parentElement).toHaveClass('gap-2');
    expect(waitsHeading.parentElement).not.toHaveClass('gap-3');
    expect(screen.getByText('Nothing else is queued, so this starts a new chain.')).toHaveClass('py-3');
    const waitLabel = (radios[2] as HTMLInputElement).labels?.[0];
    expect(waitLabel).toHaveClass('after:absolute', 'after:inset-0');
    await user.click(waitLabel!);
    expect(radios[2]).toBeChecked();
    radios[1].focus();
    await user.keyboard('[ArrowDown]');
    expect(radios[2]).toBeChecked();

    await user.click(await screen.findByRole('option', { name: /next\.md/ }));
    await user.click(radios[1]);
    await waitFor(() => expect(screen.getByRole('button', { name: 'Schedule' })).toBeEnabled());
  });

  it('schedules device text directly without leaving a file in the Inbox', async () => {
    const user = userEvent.setup();
    const ondone = vi.fn();
    render(AddPrompt, { props: props({ queue: empty, ondone }) });

    await user.upload(await screen.findByLabelText('Choose a Markdown file'), new File(['# Direct\nDo the work.'], 'direct.md', { type: 'text/markdown' }));
    expect(screen.getByText('direct.md')).toBeVisible();
    expect(screen.getByText(/bytes · Direct/)).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Schedule' }));

    await waitFor(() => expect(ondone).toHaveBeenCalledWith('queue'));
    const queuePosts = vi.mocked(fetch).mock.calls.filter(([url, init]) => new URL(String(url)).pathname.endsWith('/api/queue') && init?.method === 'POST');
    expect(queuePosts.map(([, init]) => JSON.parse(String(init?.body)))).toEqual([
      { name: 'direct.md', content: '# Direct\nDo the work.', new_chain: true, dry_run: true },
      { name: 'direct.md', content: '# Direct\nDo the work.', new_chain: true, dry_run: true },
      { name: 'direct.md', content: '# Direct\nDo the work.', new_chain: true, dry_run: false }
    ]);
    expect(vi.mocked(fetch).mock.calls.some(([url, init]) => new URL(String(url)).pathname.endsWith('/api/prompts/direct.md') && init?.method === 'PUT')).toBe(false);
  });

  it('runs a new device file immediately with the C6 request and action label', async () => {
    const user = userEvent.setup();
    render(AddPrompt, { props: props({ queue: empty }) });
    await user.upload(await screen.findByLabelText('Choose a Markdown file'), new File(['# Now'], 'now.md', { type: 'text/markdown' }));
    await user.click(screen.getByRole('radio', { name: 'Run immediately' }));
    expect(screen.queryByRole('heading', { name: 'What it waits for' })).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Run immediately' }));

    await waitFor(() => expect(location.hash).toBe('#run/2026-12-24_1015'));
    const post = vi.mocked(fetch).mock.calls.find(([url, init]) => new URL(String(url)).pathname.endsWith('/api/runs') && init?.method === 'POST');
    expect(JSON.parse(String(post?.[1]?.body))).toEqual({ name: 'now.md', content: '# Now' });
  });

  it('runs edited kept text immediately and explains both a missing nightly run and an active run', async () => {
    const user = userEvent.setup();
    render(AddPrompt, { props: props({
      params: { run: history[0].run, steps: history[0].step }, initialHistoryContent: history[0].content,
      nextStart: '', activeRun: '2026-12-24_1000'
    }) });

    const group = await screen.findByRole('radiogroup', { name: 'When it runs' });
    const radios = within(group).getAllByRole('radio');
    expect(radios.map((radio) => radio.getAttribute('value'))).toEqual(['immediate', 'schedule', 'wait']);
    expect(radios[0]).toHaveAccessibleName('Run immediately');
    expect(radios[0]).toHaveAccessibleDescription('Starts as soon as run 2026-12-24_1000 finishes.');
    expect(radios[1]).toHaveAccessibleName('Next nightly run');
    expect(radios[1]).toHaveAccessibleDescription('No nightly run scheduled. It waits in the queue until you press Run now. Set a schedule');
    expect(radios[0]).toBeChecked();
    expect(screen.getByText('Starts as soon as run 2026-12-24_1000 finishes.')).toBeVisible();
    expect(screen.getByText('No nightly run scheduled. It waits in the queue until you press Run now.')).toBeVisible();
    const scheduleLink = screen.getByRole('link', { name: 'Set a schedule' });
    expect(scheduleLink).toHaveAttribute('href', '#settings');
    expect(scheduleLink.closest('label')).toBeNull();
    await user.click(radios[1]);
    await user.click(scheduleLink);
    expect(radios[1]).toBeChecked();
    await user.click(radios[0]);
    expect(screen.queryByRole('heading', { name: 'What it waits for' })).not.toBeInTheDocument();

    await user.type(await screen.findByLabelText('Prompt text'), '\nUse the latest figures.');
    await user.click(screen.getByRole('button', { name: 'Run immediately' }));
    await waitFor(() => expect(location.hash).toBe('#run/2026-12-24_1015'));
    const post = vi.mocked(fetch).mock.calls.find(([url, init]) => new URL(String(url)).pathname.endsWith('/api/runs') && init?.method === 'POST');
    expect(JSON.parse(String(post?.[1]?.body))).toEqual({
      history: { run: history[0].run, step: history[0].step, content: '# Check the budget\nUse the latest figures.' }
    });
    expect(get(notices)[0]).toMatchObject({ tone: 'info', text: 'This run starts after 2026-12-24_1000 finishes.' });
  });

  it('keeps a new prompt on the next nightly run but defaults a rerun without one to immediate', async () => {
    const view = render(AddPrompt, { props: props({ queue: empty, nextStart: '' }) });
    expect(await screen.findByRole('radio', { name: 'Next nightly run' })).toBeChecked();

    await view.rerender(props({
      queue: empty, params: { run: history[0].run, steps: history[0].step }, nextStart: '', statusRead: true
    }));
    expect(await screen.findByRole('radio', { name: 'Run immediately' })).toBeChecked();
  });

  it('keeps a shared file where it is and resolves an inbox address after sources arrive', async () => {
    const user = userEvent.setup();
    const view = render(AddPrompt, { props: props({
      queue: empty, params: { source: 'inbox', name: 'next.md' }, sources: []
    }) });
    expect(await screen.findByRole('radio', { name: 'Keep it waiting' })).toHaveAccessibleDescription(
      'Stays as a waiting file until you schedule it.'
    );

    await view.rerender(props({
      queue: empty, params: { source: 'inbox', name: 'next.md' }, sources: [share, inboxNamedSource]
    }));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Schedule' })).toBeEnabled());
    await user.click(screen.getByRole('button', { name: 'Schedule' }));
    const posts = vi.mocked(fetch).mock.calls.filter(([url, init]) => new URL(String(url)).pathname.endsWith('/api/queue') && init?.method === 'POST');
    expect(JSON.parse(String(posts.at(-1)?.[1]?.body))).toMatchObject({ source: 'inbox', file: 'next.md', dry_run: false });
  });

  it('reads an accepted device file once, derives its title, and never shows a refused file', async () => {
    const user = userEvent.setup();
    render(AddPrompt, { props: props({ queue: empty, sources: [share, lab] }) });
    const markdown = new File(['---\nmodel: fast\n---\n\n## Device title\nMore'], 'device.md', { type: 'text/markdown' });
    const text = vi.spyOn(markdown, 'text');
    await user.upload(await screen.findByLabelText('Choose a Markdown file'), markdown);
    expect(await screen.findByText(/bytes · Device title/)).toBeVisible();
    expect(text).toHaveBeenCalledOnce();

    const picker = screen.getByRole('heading', { name: 'The file' }).closest('section');
    if (!picker) throw new Error('The file picker was not found.');
    await fireEvent.drop(picker, { dataTransfer: { files: [new File(['pixels'], 'picture.png', { type: 'image/png' })] } });
    expect(await screen.findByRole('alert')).toHaveTextContent('Choose a Markdown file whose name ends in .md.');
    expect(screen.queryByText('picture.png')).not.toBeInTheDocument();
  });

  it('shows where an immediate rerun answer goes as section 3 and hides it while waiting', async () => {
    const user = userEvent.setup();
    render(AddPrompt, { props: props({
      params: { run: history[0].run, steps: history[0].step }, sources: [share]
    }) });

    const scheduled = await screen.findByRole('heading', { name: 'Where the answer goes' });
    expect(within(scheduled.closest('section')!).getByText('4')).toBeVisible();

    await user.click(screen.getByRole('radio', { name: /Run immediately/ }));
    expect(screen.queryByRole('heading', { name: 'What it waits for' })).not.toBeInTheDocument();
    const immediate = screen.getByRole('heading', { name: 'Where the answer goes' });
    expect(within(immediate.closest('section')!).getByText('3')).toBeVisible();

    await user.click(screen.getByRole('radio', { name: /Keep it waiting/ }));
    expect(screen.queryByRole('heading', { name: 'Where the answer goes' })).not.toBeInTheDocument();
  });

  it('reacts when the queue becomes empty but keeps a choice the person made', async () => {
    const user = userEvent.setup();
    const view = render(AddPrompt, { props: props({ params: { source: 'inbox', name: 'next.md' } }) });
    const chain = await screen.findByRole('switch', { name: 'New chain' });
    expect(chain).toHaveAttribute('aria-checked', 'false');

    await view.rerender(props({ queue: empty, params: { source: 'inbox', name: 'next.md' } }));
    await waitFor(() => expect(chain).toHaveAttribute('aria-checked', 'true'));
    await user.click(chain);
    expect(chain).toHaveAttribute('aria-checked', 'false');
    await view.rerender(props({ queue: empty, params: { source: 'inbox', name: 'next.md' } }));
    expect(chain).toHaveAttribute('aria-checked', 'false');
  });

  it('starts a new chain when no queued chain is available to wait for', async () => {
    render(AddPrompt, { props: props({ queue: noTail }) });

    expect(await screen.findByRole('switch', { name: 'New chain' })).toHaveAttribute('aria-checked', 'true');
    expect(screen.getByText('No chain is available to wait for, so this starts a new chain.')).toBeVisible();
  });

  it('keeps prompt corrections inline and puts other start failures in a keyed notice', async () => {
    const user = userEvent.setup();
    const normal = api();
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      if (new URL(String(input)).pathname.endsWith('/api/runs')) {
        return json({ error: '1a-budget.md cannot run: prompt text is empty.', code: 'invalid_prompt', retryable: false }, 409);
      }
      return normal(input, init);
    });
    const view = render(AddPrompt, { props: props({ params: { run: history[0].run, steps: history[0].step }, nextStart: '' }) });
    await user.click(await screen.findByRole('radio', { name: 'Run immediately' }));
    await user.click(screen.getByRole('button', { name: 'Run immediately' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('1a-budget.md cannot run: prompt text is empty.');
    expect(get(notices)).toHaveLength(0);

    vi.mocked(fetch).mockImplementation(async (input, init) => {
      if (new URL(String(input)).pathname.endsWith('/api/runs')) {
        return json({ error: 'internal detail', code: 'start_failed', retryable: false }, 500);
      }
      return normal(input, init);
    });
    await view.rerender(props({ params: { run: history[0].run, steps: history[0].step }, nextStart: '' }));
    await user.click(screen.getByRole('radio', { name: 'Run immediately' }));
    await user.click(screen.getByRole('button', { name: 'Run immediately' }));
    await waitFor(() => expect(get(notices)[0]).toMatchObject({
      tone: 'error', key: 'add-prompt', text: 'The run could not start. The Logs page has the details.'
    }));
  });

  it('puts a submit-time scheduling failure in the add-prompt notice', async () => {
    const user = userEvent.setup();
    const normal = api();
    let failValidation = false;
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      const body = init?.body ? JSON.parse(String(init.body)) : {};
      if (failValidation && new URL(String(input)).pathname.endsWith('/api/queue') && body.dry_run) {
        return json({ error: 'internal detail', code: 'queue_failed' }, 500);
      }
      return normal(input, init);
    });
    render(AddPrompt, { props: props({ queue: empty, params: { source: 'inbox', name: 'next.md' } }) });
    await waitFor(() => expect(screen.getByRole('button', { name: 'Schedule' })).toBeEnabled());

    failValidation = true;
    await user.click(screen.getByRole('button', { name: 'Schedule' }));

    await waitFor(() => expect(get(notices)[0]).toMatchObject({
      tone: 'error', key: 'add-prompt', text: 'The prompt could not be scheduled. Try again or check the Logs page.'
    }));
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });
});
