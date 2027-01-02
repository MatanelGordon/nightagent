import { createEvent, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { tick } from 'svelte';
import { get } from 'svelte/store';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { dismiss, notices } from '../../lib/notices';
import { nightly } from '../../lib/format';
import type { When } from '../../lib/queue';
import { parseHash } from '../../lib/router';
import { runAgainHash } from '../run/presentation';
import { keepEditedText } from '../runs/edited-text';
import { goBack, visit } from '../../lib/ui/test-history';
import { pressAddPrompt } from './test-bar';
import { posts as sent } from '../../lib/uilog/test-posts';
import PromptsPage from './PromptsPage.svelte';
import promptsPageSource from './PromptsPage.svelte?raw';
import '../../lib/flow/FlowCanvas.svelte';

const revision = 'aaaaaaaaaaaaaaaa';
const entries = [
  { id: '1111111111111111', name: 'budget.md', chain: 'a', label: '1a', title: 'Fix the budget', after: [], last: false, digest: 'a', bytes: 20, added: '2026-12-22T20:00:00Z', from: 'source', file: 'budget.md', links: { raw: '/api/queue/1111111111111111/raw' } },
  { id: '2222222222222222', name: 'follow-up.md', chain: 'a', label: '2a', title: 'Check the result', after: ['1111111111111111'], last: true, digest: 'b', bytes: 24, added: '2026-12-22T20:01:00Z', from: 'source', file: 'follow-up.md', links: { raw: '/api/queue/2222222222222222/raw' } },
  { id: '3333333333333333', name: 'review.md', chain: 'b', label: '1b', title: 'Review independently', after: [], last: true, digest: 'c', bytes: 18, added: '2026-12-22T20:02:00Z', from: 'upload', links: { raw: '/api/queue/3333333333333333/raw' } }
];
const queue = {
  revision,
  chains: [{ id: 'a', entries: ['1111111111111111', '2222222222222222'] }, { id: 'b', entries: ['3333333333333333'] }],
  entries,
  by_name: { source: '', waiting: 2, runs: 1 },
  issue: null
};
const waiting = {
  source: '', by_name: false,
  items: [
    { name: 'merge.md', bytes: 42, modified: '2026-12-22T21:00:00Z', title: 'Merge both answers', issue: '', queued: false },
    { name: 'budget.md', bytes: 20, modified: '2026-12-22T20:00:00Z', title: 'Fix the budget', issue: '', queued: true }
  ]
};

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json', ETag: `"${revision}"` } });
}

const opening = '2026-12-23T22:30:00Z';
const whenItStarts = () => screen.getByRole('status', { name: 'When it starts' });
const whatItWaitsFor = () => screen.getByRole('status', { name: 'What it waits for' });
const addPrompt = () => screen.getByRole('button', { name: 'Add to queue' });
// leave: the file leaves from for to (null: it leaves the window). jsdom has no DragEvent to carry relatedTarget.
async function leave(from: Element, to: Element | null) {
  const event = createEvent.dragLeave(from, { dataTransfer: { types: ['Files'], files: [] } });
  Object.defineProperty(event, 'relatedTarget', { value: to });
  await fireEvent(from, event);
}
// jsdom applies no CSS, so the graph and its list for a phone both name a prompt: these take the first.
const details = async (name: string) => (await screen.findAllByRole('button', { name: `Details ${name}` }))[0];

// when: what the service says of a prompt that is added or checked.
function mockAPI(when: When = { code: 'hours', at: opening }) {
  return vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    const method = init?.method ?? 'GET';
    if (url.endsWith('/api/queue') && method === 'GET') return json(queue);
    if (url.includes('/api/queue/waiting') && method === 'GET') return json(waiting);
    if (url.endsWith('/api/status')) return json({ next: opening, timezone: 'UTC', start: { ok: true }, hours: { open: false, opens: opening } });
    if (url.endsWith('/api/runs') && method === 'POST') return json({ id: '2026-12-23_2230' }, 201);
    if (url.endsWith('/api/queue') && method === 'POST') {
      const body = JSON.parse(String(init?.body));
      return json({ entry: { ...entries[2], id: '4444444444444444', name: body.name ?? body.file ?? 'merge.md', when }, queue }, body.dry_run ? 200 : 201);
    }
    if (url.endsWith('/api/queue/2222222222222222') && method === 'GET') return json({ ...entries[1], content: '# Follow up', utf8: true, too_large: false, options: {} });
    if (url.endsWith('/api/queue/2222222222222222') && method === 'PUT') return json({ ...entries[1], name: 'renamed.md' });
    if (url.endsWith('/api/queue/2222222222222222') && method === 'DELETE') return json({ ...queue, entries: [entries[0], entries[2]] });
    if (url.endsWith('/api/prompts/merge.md') && method === 'GET') return json({ name: 'merge.md', content: '# Merge both answers' });
    if (url.includes('/api/history?') && method === 'GET') return json({ items: [], next_cursor: '', keep_days: 7, kept_since: '2026-12-01T00:00:00Z' });
    return json({});
  });
}

describe('PromptsPage', () => {
  beforeEach(() => {
    location.hash = '#prompts';
    vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });
    vi.stubGlobal('fetch', mockAPI());
  });
  afterEach(() => {
    vi.useRealTimers();
    for (const notice of get(notices)) dismiss(notice.id);
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it('refreshes the Inbox on other tabs so the Waiting count stays current', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    render(PromptsPage, { props: { poll: true } });
    await screen.findByRole('heading', { name: 'Queue' });
    const reads = () => vi.mocked(fetch).mock.calls.filter(([url]) => String(url).includes('/api/queue/waiting'));
    await waitFor(() => expect(reads()).toHaveLength(1));

    await vi.advanceTimersByTimeAsync(6000);
    await waitFor(() => expect(reads().length).toBeGreaterThan(1));
  });

  it('reads the queue every moment while a run is at work or a prompt is about to start, and seldom otherwise', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const normal = mockAPI();
    let atWork = true;
    let when: When = { code: 'hours', at: opening };
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      const url = String(input);
      if (url.endsWith('/api/status')) return json({ next: opening, timezone: 'UTC', start: { ok: true }, hours: { open: false, opens: opening }, runs: atWork ? [
        { id: '2026-12-24_1000', started: '2026-12-24T10:00:00Z', finished: '', paused: false, steps: [] }
      ] : [] });
      const answer = await normal(input, init);
      if (!url.endsWith('/api/queue') || (init?.method ?? 'GET') !== 'GET') return answer;
      const queue = await answer.json();
      return json({ ...queue, entries: queue.entries.map((entry: object) => ({ ...entry, when })) });
    });
    render(PromptsPage, { props: { poll: true } });
    await screen.findByRole('link', { name: '2026-12-24_1000' });
    const reads = () => vi.mocked(fetch).mock.calls.filter(([url]) => String(url).endsWith('/api/status')).length;
    const first = reads();

    // The run ends, and the prompt that waited behind it starts at the next tick.
    atWork = false;
    when = { code: 'next' };
    await vi.advanceTimersByTimeAsync(1500);
    await waitFor(() => expect(reads()).toBe(first + 1));
    await waitFor(() => expect(screen.queryByRole('link', { name: '2026-12-24_1000' })).toBeNull());
    await waitFor(() => expect(screen.getAllByText('Next').length).toBeGreaterThan(0));
    when = { code: 'hours', at: opening };
    await vi.advanceTimersByTimeAsync(1500);
    await waitFor(() => expect(reads()).toBe(first + 2));
    await waitFor(() => expect(screen.queryAllByText('Next')).toHaveLength(0));
    // The next quick look finds nothing to watch; the slow one is not due yet.
    await vi.advanceTimersByTimeAsync(1500);
    expect(reads()).toBe(first + 2);
  });

  it('reads the drafts again once when a run appears that was not there, so no prompt is counted in both tabs', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const normal = mockAPI();
    let started = false;
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      const url = String(input);
      if (url.endsWith('/api/status')) return json({ next: opening, timezone: 'UTC', start: { ok: true }, hours: { open: false, opens: opening }, runs: started ? [
        { id: '2026-12-24_1000', started: '2026-12-24T10:00:00Z', finished: '', paused: false, steps: [] }
      ] : [] });
      const answer = await normal(input, init);
      if (!url.endsWith('/api/queue') || (init?.method ?? 'GET') !== 'GET') return answer;
      const queue = await answer.json();
      return json({ ...queue, entries: queue.entries.map((entry: object) => ({ ...entry, when: { code: 'next' } })) });
    });
    render(PromptsPage, { props: { poll: true } });
    await screen.findByRole('heading', { name: 'Queue' });
    const reads = () => vi.mocked(fetch).mock.calls.filter(([url]) => String(url).includes('/api/queue/waiting')).length;
    // The first load is no start: it reads the drafts once, as it always did.
    await waitFor(() => expect(reads()).toBe(1));
    await vi.advanceTimersByTimeAsync(1500);
    expect(reads()).toBe(1);

    started = true;
    await vi.advanceTimersByTimeAsync(1500);
    await screen.findByRole('link', { name: '2026-12-24_1000' });
    await waitFor(() => expect(reads()).toBe(2));
    // The same run on the next look is nothing new. The poll that always reads the drafts comes after six seconds.
    const looks = () => vi.mocked(fetch).mock.calls.filter(([url]) => String(url).endsWith('/api/status')).length;
    const before = looks();
    await vi.advanceTimersByTimeAsync(1500);
    expect(looks()).toBeGreaterThan(before);
    expect(reads()).toBe(2);
  });

  it('counts an unfinished step in the Queue even after it leaves the queue entries', async () => {
    const normal = mockAPI();
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      if (String(input).endsWith('/api/queue')) return json({ ...queue, entries: [], chains: [] });
      if (String(input).endsWith('/api/status')) return json({ runs: [
        { id: 'run', started: opening, finished: '', steps: [{ name: 'work.md', status: 'running', events: [] }] },
        { id: 'previous', started: opening, finished: opening, steps: [{ name: 'done.md', status: 'done', events: [] }] }
      ] });
      return normal(input, init);
    });
    render(PromptsPage, { props: { poll: false } });
    expect(await screen.findByRole('tab', { name: /Queue\s*1/ })).toBeVisible();
  });

  it('uses the shared start state type', () => {
    expect(promptsPageSource).toContain("import type { StartState } from '../../lib/runs';");
    expect(promptsPageSource).toContain('let start: StartState | undefined;');
    expect(promptsPageSource).not.toContain('let start: { ok: boolean; code?: string }');
  });

  it('opens in the queue, with counts and route-backed tabs', async () => {
    const user = userEvent.setup();
    render(PromptsPage, { props: { poll: false } });
    expect(await screen.findByRole('heading', { name: 'Queue' })).toBeInTheDocument();
    expect(screen.getAllByRole('heading', { level: 2, name: 'Queue' })).toHaveLength(1);
    expect(await details('2a follow-up.md')).toBeVisible();
    // What ran is on the Runs page, By prompt.
    expect(screen.getAllByRole('tab').map((tab) => tab.textContent?.replace(/\s*\d+$/, '').trim())).toEqual(['Queue', 'Drafts']);
    expect(screen.getByRole('tab', { name: /Queue\s*3/ })).toHaveAttribute('aria-selected', 'true');
    expect(screen.getByRole('tab', { name: /Drafts\s*2/ })).toBeVisible();

    await user.click(screen.getByRole('tab', { name: /Drafts\s*2/ }));
    expect(location.hash).toBe('#prompts/waiting');
    expect(await screen.findByRole('heading', { name: 'Drafts' })).toBeVisible();

    const waitingTab = screen.getByRole('tab', { name: /Drafts\s*2/ });
    waitingTab.focus();
    await fireEvent.keyDown(waitingTab, { key: 'Home' });
    expect(screen.getByRole('tab', { name: /Queue\s*3/ })).toHaveFocus();
    await waitFor(() => expect(location.hash).toBe('#prompts'));
  });

  it('says when the working hours open, and starts the whole chain before that with Run now', async () => {
    const user = userEvent.setup();
    render(PromptsPage, { props: { poll: false } });

    expect(await screen.findByText(/^Queued prompts start Wed 23 Dec 22:30 UTC\./)).toBeVisible();
    expect(screen.getByText(/Run now starts every prompt of the queue and 1 prompt that runs by its name\./)).toBeVisible();
    // Run now stands alone: Add a prompt is in the top bar. On a phone it is on the line of the tabs, 44 px high.
    const actions = document.querySelector<HTMLElement>('[data-page-actions]')!;
    expect(within(actions).getAllByRole('button').map((button) => button.textContent?.trim())).toEqual(['Run now']);
    expect(screen.queryByRole('button', { name: 'Add a prompt' })).toBeNull();
    expect(actions).toHaveClass('max-tab:[&>button]:min-h-11');
    expect(actions).not.toHaveClass('max-tab:w-full');
    expect(actions).not.toHaveClass('max-tab:[&>button]:flex-1');
    expect(actions.parentElement).toHaveClass('max-tab:min-h-11');
    const reads = () => vi.mocked(fetch).mock.calls.filter(([url]) => String(url).endsWith('/api/status')).length;
    const before = reads();
    await user.click(screen.getByRole('button', { name: 'Run now' }));

    // The run shows on the chain, so the page stays and reads what runs.
    await waitFor(() => expect(reads()).toBeGreaterThan(before));
    expect(location.hash).toBe('#prompts');
    const post = vi.mocked(fetch).mock.calls.find(([url, init]) => String(url).endsWith('/api/runs') && init?.method === 'POST');
    expect(JSON.parse(String(post?.[1]?.body))).toEqual({});
  });

  it.each<[string, object, object[]]>([
    ['inside working hours, where the queue starts by itself', { hours: { open: true, closes: opening } }, []],
    ['with nothing to start, which the empty chain says', { start: { ok: false, code: 'nothing_scheduled' } }, []],
    ['while a run is at work', {}, [{ id: '2026-12-24_1000', started: '2026-12-24T10:00:00Z', finished: '', paused: false, steps: [] }]]
  ])('offers no Run now %s', async (_name, status, runs) => {
    const normal = mockAPI();
    vi.mocked(fetch).mockImplementation(async (input, init) => String(input).endsWith('/api/status')
      ? json({ next: opening, timezone: 'UTC', start: { ok: true }, hours: { open: false, opens: opening }, runs, ...status }) : normal(input, init));
    render(PromptsPage, { props: { poll: false } });

    await details('2a follow-up.md');
    await waitFor(() => expect(screen.getByText(/Queued prompts start|Working hours|2026-12-24_1000/)).toBeVisible());
    expect(screen.queryByRole('button', { name: 'Run now' })).toBeNull();
    expect(screen.queryByText(/Run now starts/)).toBeNull();
  });

  it('chooses no tab while a prompt is added, also for a waiting file', async () => {
    const view = render(PromptsPage, { props: { params: { tab: 'add' }, poll: false } });
    expect(await screen.findByRole('heading', { name: 'Add a prompt' })).toBeVisible();
    // The tabs of the page; Write and Preview belong to the prompt's own editor.
    const chosen = () => within(screen.getByRole('tab', { name: /^Queue/ }).parentElement!).getAllByRole('tab').filter((tab) => tab.getAttribute('aria-selected') === 'true');
    expect(chosen()).toEqual([]);
    // The keyboard still reaches the tabs, at the first one.
    expect(screen.getByRole('tab', { name: /^Queue/ })).toHaveAttribute('tabindex', '0');
    // The panel is named by one heading of the second level, as Queue and Drafts are.
    expect(screen.getAllByRole('heading', { level: 2, name: 'Add a prompt' })).toHaveLength(1);
    // Add a prompt is open already, and nothing starts from here.
    expect(document.querySelector('[data-page-actions]')).toBeNull();

    await view.rerender({ params: { tab: 'add', source: 'inbox', name: 'merge.md' } });
    await waitFor(() => expect(chosen()).toEqual([]));
  });

  it('explains how to recover when the queue is unavailable', async () => {
    const normal = mockAPI();
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      if (String(input).endsWith('/api/queue') && (init?.method ?? 'GET') === 'GET') {
        return json({ error: 'The queue could not be read.', code: 'queue_unavailable', retryable: true }, 503);
      }
      return normal(input, init);
    });

    render(PromptsPage, { props: { poll: false } });

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'The queue could not be read. Fix the problem and restart NightAgent.'
    );
  });

  it('keeps Add a prompt usable while the first waiting read is still running', async () => {
    let finishWaiting!: (response: Response) => void;
    const pendingWaiting = new Promise<Response>((resolve) => { finishWaiting = resolve; });
    const normal = mockAPI();
    vi.mocked(fetch).mockImplementation((input, init) => String(input).includes('/api/queue/waiting')
      ? pendingWaiting.then((response) => response.clone())
      : normal(input, init));

    render(PromptsPage, { props: { params: { tab: 'add' }, poll: false } });

    expect(await screen.findByRole('heading', { name: 'Add a prompt' })).toBeVisible();
    expect(screen.queryByText('Reading the Inbox…')).not.toBeInTheDocument();
    expect(screen.getByLabelText('Prompt text')).toBeEnabled();
    await userEvent.setup().click(screen.getByRole('button', { name: 'Drafts' }));
    finishWaiting(json(waiting));
    expect(await screen.findByRole('option', { name: /merge\.md/ })).toBeVisible();
  });

  it('shows a failed waiting read in the picker and lets it be tried again', async () => {
    const user = userEvent.setup();
    const normal = mockAPI();
    let waitingReads = 0;
    vi.mocked(fetch).mockImplementation((input, init) => {
      if (String(input).includes('/api/queue/waiting') && (init?.method ?? 'GET') === 'GET' && ++waitingReads === 1) return Promise.reject(new Error('offline'));
      return normal(input, init);
    });

    render(PromptsPage, { props: { params: { tab: 'add' }, poll: false } });

    expect(await screen.findByLabelText('Prompt text')).toBeEnabled();
    await user.click(screen.getByRole('button', { name: 'Drafts' }));
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('Drafts could not be read. Try again.');
    await user.click(within(alert).getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('option', { name: /merge\.md/ })).toBeVisible();
    expect(waitingReads).toBe(2);
  });

  it('dry-runs every chain choice before adding a waiting file', async () => {
    const user = userEvent.setup();
    render(PromptsPage, { props: { poll: false } });
    await details('2a follow-up.md');
    await pressAddPrompt(user);
    const add = (await screen.findByRole('heading', { name: 'Add a prompt' })).closest('section');
    expect(location.hash).toBe('#prompts/add');
    if (!add) throw new Error('The Add a prompt section was not found.');
    await user.click(within(add).getByRole('button', { name: 'Drafts' }));
    const option = await within(add).findByRole('option', { name: /merge\.md/ });
    await user.click(option);
    await waitFor(() => expect(within(add).getByRole('group', { name: 'Chosen prompt' })).toHaveTextContent('merge.md'));
    await waitFor(() => expect(whatItWaitsFor()).toHaveTextContent('Waits for nothing.'));
    expect(whenItStarts()).toHaveTextContent('Starts Wed 23 Dec 22:30 UTC, when working hours begin.');
    await user.click(addPrompt());

    await waitFor(() => expect(location.hash).toBe('#prompts'));
    expect(get(notices)).toMatchObject([{ tone: 'success', text: 'merge.md was added. Starts Wed 23 Dec 22:30 UTC, when working hours begin.' }]);
    const posts = vi.mocked(fetch).mock.calls.filter(([url, init]) => String(url).endsWith('/api/queue') && init?.method === 'POST');
    expect(posts.length).toBeGreaterThanOrEqual(2);
    expect(posts.slice(0, -1).every(([, init]) => JSON.parse(String(init?.body)).dry_run === true)).toBe(true);
    expect(JSON.parse(String(posts.at(-1)?.[1]?.body)).dry_run).toBe(false);
    expect(new Headers(posts.at(-1)?.[1]?.headers).get('If-Match')).toBe(`"${revision}"`);
  });

  it('keeps every run-again step name intact through the Add prompt route', async () => {
    const names = ['1a-fix,tests.md', '2a-percent%.md', '3a-hash#.md', '4a-space name.md', '5a-שלום.md'];
    const route = parseHash(runAgainHash({ id: '2026-12-21_2239' }, names.map((name) => ({ name }))));

    render(PromptsPage, { props: { params: route.params, poll: false } });
    await screen.findByRole('heading', { name: 'Run again' });
    await waitFor(() => expect(sent()).not.toHaveLength(0));

    const post = sent()[0];
    expect(JSON.parse(String(post?.[1]?.body)).history_steps).toEqual({ run: '2026-12-21_2239', steps: names });
  });

  it('keeps old comma-separated run-again links working', async () => {
    const names = ['1a-old.md', '2a-space name.md'];
    const encoded = names.map(encodeURIComponent).join(',');
    const route = parseHash(`#prompts/add/history/2026-12-21_2239/${encoded}`);

    render(PromptsPage, { props: { params: route.params, poll: false } });
    await waitFor(() => expect(sent()).not.toHaveLength(0));

    const post = sent()[0];
    expect(JSON.parse(String(post?.[1]?.body)).history_steps).toEqual({ run: '2026-12-21_2239', steps: names });
  });

  it('keeps a comma-containing prompt intact when By prompt opens Run again', async () => {
    const normal = mockAPI();
    const item = {
      run: '2026-12-21_2239', step: '1a-fix,tests.md', chain: 'a', slug: 'fix-tests', trigger: 'schedule', schedule: 'Chain', source: '',
      rerun_of: null, status: 'done', attempts: 1, started: '2026-12-21T22:39:00Z', finished: '2026-12-21T22:40:00Z',
      run_finished: '2026-12-21T22:40:00Z', prompt: 'kept', removes_at: '2026-12-28T22:40:00Z', title: 'Fix tests',
      bytes: 11, report: '', page: false, output: null, links: {}, content: '# Fix tests', utf8: true, too_large: false,
      digest: '1234567890abcdef', options: {}, issue: ''
    };
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      const url = new URL(String(input));
      if (url.pathname.endsWith('/api/history') && (init?.method ?? 'GET') === 'GET') {
        return json({ items: [item], next_cursor: '', keep_days: 7, kept_since: '2026-12-01T00:00:00Z' });
      }
      if (decodeURIComponent(url.pathname).endsWith(`/api/history/${item.run}/${item.step}`)) return json(item);
      return normal(input, init);
    });
    // The address that Run again of By prompt leads to (RunsPage.test.ts).
    location.hash = runAgainHash({ id: item.run }, [{ name: item.step }]);
    render(PromptsPage, { props: { poll: false } });

    expect(await screen.findByRole('heading', { name: 'Run again' })).toBeVisible();
    await waitFor(() => expect(sent()).not.toHaveLength(0));
    const post = sent()[0];
    expect(JSON.parse(String(post?.[1]?.body)).history).toMatchObject({ run: item.run, step: item.step });
  });

  it('keeps what it knew of the working hours through a failed status poll and resolves the notice after recovery', async () => {
    let poll!: () => void;
    vi.spyOn(window, 'setInterval').mockImplementation((handler, timeout) => {
      if (timeout === 6000) poll = handler as () => void;
      return 1 as unknown as ReturnType<typeof setInterval>;
    });
    const normal = mockAPI();
    let status = 0;
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      if (String(input).endsWith('/api/status')) {
        status += 1;
        if (status === 1) return json({ next: opening, timezone: 'UTC', hours: { open: false, opens: opening }, runs: [
          { id: '2026-12-24_1000', started: '2026-12-24T10:00:00Z', finished: '', steps: [] }
        ] });
        if (status === 2 || status >= 4) throw new Error('offline');
        return json({ next: opening, timezone: 'UTC', hours: { open: false, opens: opening }, runs: [] });
      }
      if (String(input).includes('/api/history/2026-12-21_2239/1a-old.md')) return json({
        run: '2026-12-21_2239', step: '1a-old.md', title: 'Old prompt', bytes: 12, content: '# Old prompt', files: { count: 1 }
      });
      return normal(input, init);
    });
    const view = render(PromptsPage, { props: { params: { tab: 'add', run: '2026-12-21_2239', steps: '1a-old.md' } } });
    const runNow = await screen.findByRole('radio', { name: 'Run now' });
    expect(runNow).toHaveAccessibleDescription('Starts as soon as run 2026-12-24_1000 finishes.');

    poll();
    await waitFor(() => expect(get(notices).find(({ key }) => key === 'load:prompts-status')).toMatchObject({
      text: 'Prompt timing could not be updated. Try again or check the Activity page.'
    }));
    expect(runNow).toHaveAccessibleDescription('Starts as soon as run 2026-12-24_1000 finishes.');

    poll();
    await waitFor(() => expect(get(notices).find(({ key }) => key === 'load:prompts-status')).toBeUndefined());
    await waitFor(() => expect(screen.getByRole('radio', { name: 'Run now' })).toHaveAccessibleDescription('Starts now, as a run of its own.'));

    view.unmount();
    expect(get(notices).find(({ key }) => key === 'load:prompts-status')).toBeUndefined();
  });

  it('says that the working hours could not be read when the first status request fails', async () => {
    const normal = mockAPI();
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      if (String(input).endsWith('/api/status')) throw new Error('offline');
      return normal(input, init);
    });

    render(PromptsPage, { props: { poll: false } });

    expect(await screen.findByText(/^The working hours could not be read\./)).toBeVisible();
    expect(screen.queryByText(/No working hours are set|No weekday/)).toBeNull();
    await waitFor(() => expect(get(notices).find(({ key }) => key === 'load:prompts-status')).toMatchObject({
      text: 'Prompt timing could not be updated. Try again or check the Activity page.'
    }));
  });

  it('does not let a poll overtake a running page load', async () => {
    let poll!: () => void;
    let releaseStatus!: (response: Response) => void;
    const pendingStatus = new Promise<Response>((resolve) => { releaseStatus = resolve; });
    vi.spyOn(window, 'setInterval').mockImplementation((handler, timeout) => {
      if (timeout === 6000) poll = handler as () => void;
      return 1 as unknown as ReturnType<typeof setInterval>;
    });
    const normal = mockAPI();
    let statusCalls = 0;
    vi.mocked(fetch).mockImplementation((input, init) => {
      if (String(input).endsWith('/api/status')) {
        statusCalls += 1;
        return statusCalls === 1 ? pendingStatus : Promise.resolve(json({ next: '2026-12-26T01:30:00Z', timezone: 'UTC', runs: [] }));
      }
      return normal(input, init);
    });
    render(PromptsPage);
    await tick();
    await Promise.resolve();
    await waitFor(() => expect(statusCalls).toBe(1));

    poll();
    await tick();
    const callsBeforeRelease = statusCalls;
    releaseStatus(json({ next: '2026-12-25T01:30:00Z', timezone: 'UTC', runs: [] }));

    await screen.findByRole('heading', { name: 'Queue' });
    expect(callsBeforeRelease).toBe(1);
  });

  it('uses live status to explain when an immediate rerun can start', async () => {
    const normal = mockAPI();
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      const url = String(input);
      if (url.endsWith('/api/status')) return json({
        runs: [{ id: '2026-12-24_1000', started: '2026-12-24T10:00:00Z', finished: '', stop: '', cutoff: '', paused: false, steps: [] }],
        timezone: 'UTC', healthy: true
      });
      if (url.includes('/api/history/2026-12-21_2239/1a-old.md')) return json({
        run: '2026-12-21_2239', step: '1a-old.md', title: 'Old prompt', bytes: 12, content: '# Old prompt', files: { count: 1 }
      });
      return normal(input, init);
    });

    render(PromptsPage, { props: { params: { tab: 'add', run: '2026-12-21_2239', steps: '1a-old.md' }, poll: false } });
    expect(await screen.findByRole('radio', { name: 'Run now' })).toHaveAccessibleDescription('Starts as soon as run 2026-12-24_1000 finishes.');
  });

  it("says when working hours begin in the service's time zone", async () => {
    const localZone = Intl.DateTimeFormat().resolvedOptions().timeZone;
    const timezone = localZone === 'America/Los_Angeles' ? 'Pacific/Auckland' : 'America/Los_Angeles';
    const next = '2026-12-25T01:30:00Z';
    const normal = mockAPI({ code: 'hours', at: next });
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      if (String(input).endsWith('/api/status')) return json({ runs: [], next, timezone, healthy: true, hours: { open: false, opens: next } });
      return normal(input, init);
    });

    render(PromptsPage, { props: { params: { tab: 'add', source: 'inbox', name: 'merge.md' }, poll: false } });

    expect(timezone).not.toBe(localZone);
    const expected = nightly(next, { timeZone: timezone });
    await waitFor(() => expect(whenItStarts()).toHaveTextContent(`Starts ${expected}, when working hours begin.`));
  });

  it('opens kept text for editing and sends it only after it changes', async () => {
    const user = userEvent.setup();
    const normal = mockAPI();
    const historical = {
      run: '2026-12-21_2239', step: '1a-archived.md', chain: 'a', slug: 'archived', trigger: 'manual', schedule: '', source: '',
      rerun_of: null, status: 'done', attempts: 1, started: '2026-12-21T22:39:00Z', finished: '2026-12-21T22:40:00Z',
      run_finished: '2026-12-21T22:40:00Z', prompt: 'kept', removes_at: '2026-12-28T22:40:00Z', title: 'Archived prompt',
      bytes: 11, report: '', page: false, output: null, links: {}, content: '# Archived', utf8: true, too_large: false,
      digest: '1234567890abcdef', options: {}, issue: ''
    };
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith(`/api/history/${historical.run}/${historical.step}`)) return json(historical);
      return normal(input, init);
    });
    // Edit, then run of By prompt keeps the text for this address (RunsPage.test.ts).
    location.hash = runAgainHash({ id: historical.run }, [{ name: historical.step }]);
    keepEditedText(location.hash, historical.content);
    render(PromptsPage, { props: { poll: false } });

    expect(await screen.findByRole('heading', { name: 'Run again' })).toBeVisible();
    const editor = screen.getByLabelText('Prompt text');
    expect(editor).toHaveValue('# Archived');
    await waitFor(() => expect(sent()).not.toHaveLength(0));
    let post = sent().at(-1);
    expect(JSON.parse(String(post?.[1]?.body)).history).toEqual({ run: historical.run, step: historical.step });

    await user.type(editor, '\nChanged');
    await waitFor(() => {
      post = sent().at(-1);
      expect(JSON.parse(String(post?.[1]?.body)).history.content).toBe('# Archived\nChanged');
    });
    await user.click(addPrompt());
    await waitFor(() => {
      const final = sent().at(-1);
      const body = JSON.parse(String(final?.[1]?.body));
      expect(body.dry_run).toBe(false);
      expect(body.history.content).toBe('# Archived\nChanged');
    });
  });

  it('shows no drop zone at rest, and an overlay only while a file is dragged over the page', async () => {
    const { container } = render(PromptsPage, { props: { poll: false } });
    await screen.findByRole('heading', { name: 'Queue' });
    const page = container.querySelector<HTMLElement>('[data-route="prompts"]')!;
    const inside = screen.getByRole('tab', { name: /^Queue/ });
    const overlay = () => container.querySelector('[data-drop-overlay]');
    const files = { dataTransfer: { types: ['Files'], files: [] } };
    expect(overlay()).toBeNull();
    expect(container.querySelector('input[type="file"]')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Add a prompt' })).toBeNull();

    // A text selection that is dragged is no file.
    await fireEvent.dragEnter(page, { dataTransfer: { types: ['text/plain'], files: [] } });
    expect(overlay()).toBeNull();

    // Going from the page onto one of its children enters the child before it leaves the page.
    await fireEvent.dragEnter(page, files);
    expect(overlay()).toHaveTextContent('Drop the Markdown file to add it as a prompt');
    await fireEvent.dragEnter(inside, files);
    await leave(page, inside);
    expect(overlay()).not.toBeNull();
    await leave(inside, document.body);
    expect(overlay()).toBeNull();

    // An element that is removed under the pointer never says that the file left it: the page does not count
    // on it, and the file that leaves the window (it goes to nothing) hides the overlay.
    await fireEvent.dragEnter(page, files);
    await fireEvent.dragEnter(inside, files);
    await leave(page, null);
    expect(overlay()).toBeNull();
    // A file that is still held over the page shows the overlay again.
    await fireEvent.dragOver(inside, files);
    expect(overlay()).not.toBeNull();
    await leave(inside, null);
    expect(overlay()).toBeNull();

    await fireEvent.dragEnter(page, files);
    await fireEvent.keyDown(window, { key: 'Escape' });
    expect(overlay()).toBeNull();
  });

  it('takes a file dropped on Drafts, and leaves a file dropped on Add a prompt to its picker', async () => {
    location.hash = '#prompts/waiting';
    const { container } = render(PromptsPage, { props: { params: { tab: 'waiting' }, poll: false } });
    await screen.findByRole('button', { name: 'Edit merge.md' });
    const page = container.querySelector<HTMLElement>('[data-route="prompts"]')!;
    const dataTransfer = { types: ['Files'], files: [new File(['# Dropped'], 'dropped.md', { type: 'text/markdown' })] };
    await fireEvent.dragEnter(page, { dataTransfer });
    expect(container.querySelector('[data-drop-overlay]')).not.toBeNull();
    await fireEvent.drop(page, { dataTransfer });
    const heading = await screen.findByRole('heading', { name: 'Add a prompt' });
    await waitFor(() => expect(within(heading.closest('section')!).getByRole('group', { name: 'Chosen prompt' })).toHaveTextContent('dropped.md'));

    // On Add a prompt the page takes nothing: no overlay, and the drop is left to the picker.
    const other = { types: ['Files'], files: [new File(['# Other'], 'other.md', { type: 'text/markdown' })] };
    await fireEvent.dragEnter(page, { dataTransfer: other });
    expect(container.querySelector('[data-drop-overlay]')).toBeNull();
    const drop = createEvent.drop(page, { dataTransfer: other });
    await fireEvent(page, drop);
    expect(drop.defaultPrevented).toBe(false);
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(within(heading.closest('section')!).getByRole('group', { name: 'Chosen prompt' })).toHaveTextContent('dropped.md');
  });

  it('forgets a dropped file when the person keeps editing, so a draft queued later is that draft', async () => {
    const user = userEvent.setup();
    location.hash = '#prompts/waiting';
    const { container } = render(PromptsPage, { props: { params: { tab: 'waiting' }, poll: false } });
    await user.click(await screen.findByRole('button', { name: 'Edit merge.md' }));
    await user.type(await screen.findByLabelText('Prompt text'), ' and more');
    const page = container.querySelector<HTMLElement>('[data-route="prompts"]')!;
    const dataTransfer = { types: ['Files'], files: [new File(['# A'], 'a.md', { type: 'text/markdown' })] };
    await fireEvent.drop(page, { dataTransfer });
    const question = await screen.findByRole('alertdialog', { name: 'Discard unsaved prompt changes?' });

    // Under the question the page takes no file and shows no overlay.
    await fireEvent.dragEnter(page, { dataTransfer });
    expect(container.querySelector('[data-drop-overlay]')).toBeNull();
    await fireEvent.drop(page, { dataTransfer });
    expect(screen.getAllByRole('alertdialog')).toHaveLength(1);

    await user.click(within(question).getByRole('button', { name: 'Keep editing' }));
    expect(screen.getByLabelText('Prompt text')).toHaveValue('# Merge both answers and more');
    await user.click(screen.getByRole('button', { name: 'Add to the queue…' }));
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Discard and leave' }));
    const heading = await screen.findByRole('heading', { name: 'Add a prompt' });
    const chosenPrompt = () => within(heading.closest('section')!).getByRole('group', { name: 'Chosen prompt' });
    await waitFor(() => expect(chosenPrompt()).toHaveTextContent('merge.md'));
    expect(chosenPrompt()).not.toHaveTextContent('a.md');
  });

  it('does not bring back a dropped file when Add a prompt is pressed in the top bar after leaving it', async () => {
    const user = userEvent.setup();
    await visit('#runs', '#prompts');
    const { container } = render(PromptsPage, { props: { poll: false } });
    await screen.findByRole('heading', { name: 'Queue' });
    const page = container.querySelector<HTMLElement>('[data-route="prompts"]')!;
    const dataTransfer = { types: ['Files'], files: [new File(['# Dropped'], 'dropped.md', { type: 'text/markdown' })] };
    await fireEvent.drop(page, { dataTransfer });
    const heading = await screen.findByRole('heading', { name: 'Add a prompt' });
    await waitFor(() => expect(within(heading.closest('section')!).getByRole('group', { name: 'Chosen prompt' })).toHaveTextContent('dropped.md'));

    await user.click(screen.getByRole('tab', { name: /^Queue/ }));
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Discard and leave' }));
    await screen.findByRole('heading', { name: 'Queue' });
    await waitFor(() => expect(location.hash).toBe('#prompts'));

    await pressAddPrompt(user);
    const again = await screen.findByRole('heading', { name: 'Add a prompt' });
    expect(location.hash).toBe('#prompts/add');
    expect(within(again.closest('section')!).queryByRole('group', { name: 'Chosen prompt' })).toBeNull();
    expect(screen.queryByText('dropped.md')).toBeNull();
  });

  it('forgets the edited text of a prompt that is run again when the address leaves Add a prompt', async () => {
    const normal = mockAPI();
    const historical = {
      run: '2026-12-21_2239', step: '1a-archived.md', chain: 'a', slug: 'archived', trigger: 'manual', schedule: '', source: '',
      rerun_of: null, status: 'done', attempts: 1, started: '2026-12-21T22:39:00Z', finished: '2026-12-21T22:40:00Z',
      run_finished: '2026-12-21T22:40:00Z', prompt: 'kept', removes_at: '2026-12-28T22:40:00Z', title: 'Archived prompt',
      bytes: 11, report: '', page: false, output: null, links: {}, content: '# Archived', utf8: true, too_large: false,
      digest: '1234567890abcdef', options: {}, issue: ''
    };
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).endsWith(`/api/history/${historical.run}/${historical.step}`)) return json(historical);
      return normal(input, init);
    });
    const address = runAgainHash({ id: historical.run }, [{ name: historical.step }]);
    await visit(address);
    keepEditedText(address, '# Archived, edited');
    render(PromptsPage, { props: { poll: false } });
    expect(await screen.findByLabelText('Prompt text')).toHaveValue('# Archived, edited');
    // Once the kept original is read, the form knows that the text was edited.
    await waitFor(() => expect(JSON.parse(String(sent().at(-1)?.[1]?.body)).history.content).toBe('# Archived, edited'));

    // The address leaves Add a prompt by a link that openAdd and the tabs never see.
    await visit('#prompts');
    await userEvent.setup().click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Discard and leave' }));
    await screen.findByRole('heading', { name: 'Queue' });
    await waitFor(() => expect(location.hash).toBe('#prompts'));
    await visit(address);
    expect(await screen.findByLabelText('Prompt text')).toHaveValue('# Archived');
  });

  it('asks before the top bar leaves a dirty draft for Add a prompt, and goes there after Discard and leave', async () => {
    const user = userEvent.setup();
    await visit('#runs', '#prompts/waiting');
    render(PromptsPage, { props: { poll: false } });
    await user.click(await screen.findByRole('button', { name: 'Edit merge.md' }));
    await user.type(await screen.findByLabelText('Prompt text'), ' and more');

    await pressAddPrompt(user);
    const question = await screen.findByRole('alertdialog', { name: 'Discard unsaved prompt changes?' });
    await user.click(within(question).getByRole('button', { name: 'Keep editing' }));
    expect(screen.getByLabelText('Prompt text')).toHaveValue('# Merge both answers and more');
    expect(location.hash).toBe('#prompts/waiting/default/merge.md');

    await pressAddPrompt(user);
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Discard and leave' }));
    await waitFor(() => expect(location.hash).toBe('#prompts/add'));
    expect(await screen.findByRole('heading', { name: 'Add a prompt' })).toBeVisible();
  });

  it('carries a file dropped on the page into the Add flow', async () => {
    const { container } = render(PromptsPage, { props: { poll: false } });
    await screen.findByRole('heading', { name: 'Queue' });
    const page = container.querySelector<HTMLElement>('[data-route="prompts"]')!;
    const dataTransfer = { types: ['Files'], files: [new File(['# Dropped'], 'dropped.md', { type: 'text/markdown' })] };
    await fireEvent.dragEnter(page, { dataTransfer });
    await fireEvent.drop(page, { dataTransfer });
    expect(await screen.findByRole('heading', { name: 'Add a prompt' })).toBeVisible();
    expect(container.querySelector('[data-drop-overlay]')).toBeNull();
    await waitFor(() => expect(whatItWaitsFor()).toHaveTextContent('Waits for nothing.'));
  });

  it('shows the uploaded prompt in the graph as soon as its file is read', async () => {
    const user = userEvent.setup();
    render(PromptsPage, { props: { params: { tab: 'add' }, poll: false } });
    const graph = await screen.findByRole('list', { name: /as a vertical flow/ });
    await user.click(screen.getByRole('button', { name: 'Upload' }));
    await user.upload(screen.getByLabelText('Choose a Markdown file'), new File(['# Review'], 'notes.md', { type: 'text/markdown' }));
    await waitFor(() => expect(whatItWaitsFor()).toHaveTextContent('Waits for nothing.'));
    expect(graph).toHaveTextContent('new notes.md');
  });

  it('draws the dependency arrow when the parent is picked before the file', async () => {
    const user = userEvent.setup();
    render(PromptsPage, { props: { params: { tab: 'add' }, poll: false } });
    const canvas = await screen.findByLabelText(/waits for flow canvas/);
    await waitFor(() => expect(canvas.querySelector('[data-flow-canvas]')).toBeInTheDocument());
    await user.click(screen.getAllByRole('button', { name: 'Run after 2a follow-up.md' }).at(-1)!);
    const heads = () => canvas.querySelectorAll('marker').length;
    const before = heads();
    await user.click(screen.getByRole('button', { name: 'Drafts' }));
    await user.click(await screen.findByRole('option', { name: /merge\.md/ }));
    await waitFor(() => expect(addPrompt()).toBeEnabled());
    // Every arrow has a head, and a dependency arrow has one of its own. The chain has no joins yet.
    await waitFor(() => expect(heads()).toBe(before + 1));
  });

  it('describes and validates a multi-parent join on the accessible list', async () => {
    const user = userEvent.setup();
    render(PromptsPage, { props: { params: { tab: 'add', source: 'inbox', name: 'merge.md' }, poll: false } });
    await screen.findByRole('heading', { name: 'Add a prompt' });
    // jsdom applies no CSS, so the canvas's List view and the phone list are both present: each pick is the same toggle.
    const tailA = () => screen.getAllByRole('button', { name: 'Run after 2a follow-up.md' });
    const tailB = () => screen.getAllByRole('button', { name: 'Run after 1b review.md' });
    await user.click(tailA().at(-1)!);
    await waitFor(() => tailA().forEach((button) => expect(button).toHaveAttribute('aria-pressed', 'true')));
    await user.click(tailB().at(-1)!);
    await waitFor(() => tailB().forEach((button) => expect(button).toHaveAttribute('aria-pressed', 'true')));
    // A prompt that already has a next step can be picked too.
    expect(screen.queryByRole('button', { name: /cannot be picked/ })).toBeNull();
    expect(screen.getAllByRole('button', { name: 'Run after 1a budget.md' }).at(-1)).toBeEnabled();
    const summary = whatItWaitsFor();
    await waitFor(() => expect(summary).toHaveTextContent('A join. It waits for 2a and 1b'));
    expect(summary).toHaveTextContent('new session given every one of their answers');
    expect(addPrompt()).toBeEnabled();
  });

  it('offers every prompt in the phone parent picker, also those that a join follows', async () => {
    const joined = {
      id: '4444444444444444', name: 'merge.md', chain: 'a', label: '3a', title: 'Merge both answers',
      after: ['2222222222222222', '3333333333333333'], last: true, digest: 'd', bytes: 42,
      added: '2026-12-22T20:03:00Z', from: 'source', file: 'merge.md', links: { raw: '/api/queue/4444444444444444/raw' }
    };
    const joinedQueue = {
      ...queue,
      chains: [{ id: 'a', entries: ['1111111111111111', '2222222222222222', joined.id] }, { id: 'b', entries: ['3333333333333333'] }],
      entries: [...entries.map((entry) => ({ ...entry, last: false })), joined]
    };
    const normal = mockAPI();
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).endsWith('/api/queue') && (!init?.method || init.method === 'GET')) return json(joinedQueue);
      return normal(input, init);
    });

    render(PromptsPage, { props: { params: { tab: 'add', source: 'inbox', name: 'budget.md' }, poll: false } });
    await screen.findByRole('heading', { name: 'Add a prompt' });
    expect(screen.getAllByRole('button', { name: 'Run after 3a merge.md' })).toHaveLength(2);
    const phone = screen.getAllByRole('button', { name: 'Run after 1b review.md' }).at(-1)!;
    expect(phone).toHaveTextContent('next: 3a merge.md');
  });

  it('asks before leaving a waiting prompt with unsaved edits', async () => {
    const user = userEvent.setup();
    render(PromptsPage, { props: { params: { tab: 'waiting' }, poll: false } });
    await user.click(await screen.findByRole('button', { name: `Edit ${waiting.items[0].name}` }));
    const text = await screen.findByLabelText('Prompt text');
    await user.type(text, ' and more');
    const away = document.createElement('a');
    away.href = '#runs';
    away.textContent = 'Runs';
    document.body.append(away);
    await user.click(away);
    expect(await screen.findByRole('alertdialog', { name: 'Discard unsaved prompt changes?' })).toBeVisible();
    away.remove();
  });

  it('asks once before leaving a chosen prompt using a tab or Escape', async () => {
    const user = userEvent.setup();
    render(PromptsPage, { props: { params: { tab: 'add' }, poll: false } });
    await user.click(await screen.findByRole('button', { name: 'Upload' }));
    await user.upload(screen.getByLabelText('Choose a Markdown file'), new File(['# Review'], 'notes.md', { type: 'text/markdown' }));
    await screen.findByText('notes.md');
    await user.click(screen.getByRole('tab', { name: /Drafts/ }));
    const dialog = await screen.findByRole('alertdialog', { name: 'Discard unsaved prompt changes?' });
    await user.click(within(dialog).getByRole('button', { name: 'Keep editing' }));
    expect(screen.getByText('notes.md')).toBeVisible();
    await user.keyboard('{Escape}');
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Discard and leave' }));
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(await screen.findByRole('heading', { name: 'Queue' })).toBeVisible();
  });

  it('guards tab, add, and phone-back buttons while a waiting prompt is dirty', async () => {
    const user = userEvent.setup();
    await visit('#runs', '#prompts/waiting');
    render(PromptsPage, { props: { poll: false } });
    await user.click(await screen.findByRole('button', { name: 'Edit merge.md' }));
    await user.type(await screen.findByLabelText('Prompt text'), ' and more');

    await user.click(screen.getByRole('tab', { name: /Queue/ }));
    expect(screen.getByRole('alertdialog', { name: 'Discard unsaved prompt changes?' })).toBeVisible();
    expect(screen.getByLabelText('Prompt text')).toHaveValue('# Merge both answers and more');
    await user.click(screen.getByRole('button', { name: 'Keep editing' }));

    await pressAddPrompt(user);
    expect(await screen.findByRole('alertdialog', { name: 'Discard unsaved prompt changes?' })).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Keep editing' }));

    await user.click(screen.getByRole('button', { name: 'Back to drafts' }));
    expect(screen.getByRole('alertdialog', { name: 'Discard unsaved prompt changes?' })).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Discard and leave' }));
    expect(screen.queryByLabelText('Prompt text')).not.toBeInTheDocument();
    await waitFor(() => expect(location.hash).toBe('#prompts/waiting'));
  });

  it('guards a browser-history hash change while a waiting prompt is dirty', async () => {
    const user = userEvent.setup();
    await visit('#runs', '#prompts/waiting');
    render(PromptsPage, { props: { poll: false } });
    await user.click(await screen.findByRole('button', { name: 'Edit merge.md' }));
    await user.type(await screen.findByLabelText('Prompt text'), ' and more');

    await goBack();

    expect(await screen.findByRole('alertdialog', { name: 'Discard unsaved prompt changes?' })).toBeVisible();
    expect(location.hash).toBe('#prompts/waiting/default/merge.md');
    await user.click(screen.getByRole('button', { name: 'Discard and leave' }));
    await waitFor(() => expect(location.hash).toBe('#prompts/waiting'));
  });

  it('does not reuse permission from navigation to the current hash', async () => {
    const user = userEvent.setup();
    await visit('#prompts/waiting');
    render(PromptsPage, { props: { poll: false } });
    await screen.findByRole('heading', { name: 'Drafts' });
    await user.click(screen.getByRole('tab', { name: /Drafts/ }));
    await tick();

    await visit('#runs');
    await user.click(await screen.findByRole('button', { name: 'Edit merge.md' }));
    await user.type(await screen.findByLabelText('Prompt text'), ' and more');

    await goBack();

    expect(await screen.findByRole('alertdialog', { name: 'Discard unsaved prompt changes?' })).toBeVisible();
    expect(location.hash).toBe('#prompts/waiting/default/merge.md');
  });

  it('does not reuse permission from a cancelled navigation', async () => {
    const user = userEvent.setup();
    const cancelNavigation = (event: MouseEvent) => {
      if ((event.target as HTMLAnchorElement | null)?.hidden) event.preventDefault();
    };
    window.addEventListener('click', cancelNavigation, { capture: true });
    await visit('#prompts/waiting', '#prompts');
    render(PromptsPage, { props: { poll: false } });
    await screen.findByRole('heading', { name: 'Queue' });
    await user.click(screen.getByRole('tab', { name: /Drafts/ }));
    await tick();
    window.removeEventListener('click', cancelNavigation, { capture: true });
    expect(location.hash).toBe('#prompts');
    await screen.findByRole('heading', { name: 'Drafts' });

    await visit('#runs');
    await user.click(await screen.findByRole('button', { name: 'Edit merge.md' }));
    await user.type(await screen.findByLabelText('Prompt text'), ' and more');

    await goBack();

    expect(await screen.findByRole('alertdialog', { name: 'Discard unsaved prompt changes?' })).toBeVisible();
    expect(location.hash).toBe('#prompts/waiting/default/merge.md');
  });

  it('preserves supported front matter when editing a waiting prompt body', async () => {
    const user = userEvent.setup();
    const normal = mockAPI();
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).endsWith('/api/prompts/merge.md') && (!init?.method || init.method === 'GET')) {
        return json({
          name: 'merge.md',
          content: '---\nmodel: sonnet\nextra_args: [--safe, "two words"]\nskip_report: true\n---\n# Merge both answers'
        });
      }
      return normal(input, init);
    });
    render(PromptsPage, { props: { params: { tab: 'waiting' }, poll: false } });
    await user.click(await screen.findByRole('button', { name: 'Edit merge.md' }));
    await user.type(await screen.findByLabelText('Prompt text'), '\nKeep the evidence.');
    await user.click(screen.getByRole('button', { name: 'Save' }));

    await waitFor(() => expect(fetch).toHaveBeenCalledWith(expect.stringContaining('/api/prompts/merge.md'), expect.objectContaining({ method: 'PUT' })));
    const put = vi.mocked(fetch).mock.calls.find(([url, init]) => String(url).endsWith('/api/prompts/merge.md') && init?.method === 'PUT');
    expect(JSON.parse(String(put?.[1]?.body)).content).toBe(
      '---\nmodel: sonnet\nextra_args: [--safe, "two words"]\nskip_report: true\n---\n# Merge both answers\nKeep the evidence.'
    );
  });

  it('edits and removes a prompt of the queue with revision protection and an in-page confirmation', async () => {
    const user = userEvent.setup();
    render(PromptsPage, { props: { poll: false } });
    await user.click(await details('2a follow-up.md'));
    const dialog = await screen.findByRole('dialog', { name: '2a follow-up.md' });
    await user.clear(within(dialog).getByLabelText('File name'));
    await user.type(within(dialog).getByLabelText('File name'), 'renamed.md');
    await user.click(within(dialog).getByRole('button', { name: 'Save changes' }));
    await waitFor(() => expect(fetch).toHaveBeenCalledWith(expect.stringContaining('/api/queue/2222222222222222'), expect.objectContaining({ method: 'PUT' })));
    const put = vi.mocked(fetch).mock.calls.find(([url, init]) => String(url).endsWith('2222222222222222') && init?.method === 'PUT');
    expect(new Headers(put?.[1]?.headers).get('If-Match')).toBe(`"${revision}"`);

    await user.click(within(dialog).getByRole('button', { name: 'Remove from the queue' }));
    const confirmation = within(dialog).getByRole('alertdialog', { name: 'Remove renamed.md?' });
    expect(confirmation).toHaveTextContent('The steps after it will wait for what this one waited for.');
    await user.click(within(confirmation).getByRole('button', { name: 'Remove prompt' }));
    await waitFor(() => expect(fetch).toHaveBeenCalledWith(expect.stringContaining('/api/queue/2222222222222222'), expect.objectContaining({ method: 'DELETE' })));
  });

  it('keeps a choice and rechecks in place when the queue changed', async () => {
    const user = userEvent.setup();
    const normal = mockAPI();
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? 'GET';
      if (url.endsWith('/api/queue') && method === 'POST') {
        return json({ error: 'The queue changed.', code: 'queue_changed', retryable: false }, 412);
      }
      return normal(input, init);
    });
    render(PromptsPage, { props: { params: { tab: 'add', source: 'inbox', name: 'merge.md' }, poll: false } });
    await screen.findByRole('heading', { name: 'Add a prompt' });
    await waitFor(() => expect(get(notices)[0]?.text).toContain('The queue changed while you were choosing'));
    expect(screen.getByRole('group', { name: 'Chosen prompt' })).toHaveTextContent('merge.md');
  });

  it('redraws the selected parent label after the queue is read again', async () => {
    const user = userEvent.setup();
    const normal = mockAPI();
    const refreshed = {
      ...queue,
      revision: 'bbbbbbbbbbbbbbbb',
      entries: queue.entries.map((entry) => entry.id === '2222222222222222' ? { ...entry, label: '9a' } : entry)
    };
    let validations = 0;
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? 'GET';
      if (url.endsWith('/api/queue') && method === 'GET' && validations > 0) return json(refreshed);
      if (url.endsWith('/api/queue') && method === 'POST' && ++validations === 1) {
        return json({ error: 'The queue changed.', code: 'queue_changed', retryable: false }, 412);
      }
      return normal(input, init);
    });
    render(PromptsPage, { props: { params: { tab: 'add', source: 'inbox', name: 'merge.md' }, poll: false } });
    await screen.findByRole('heading', { name: 'Add a prompt' });
    await user.click(screen.getAllByRole('button', { name: 'Run after 2a follow-up.md' }).at(-1)!);
    await waitFor(() => expect(get(notices)[0]?.text).toContain('The queue changed while you were choosing'));
    await waitFor(() => expect(whatItWaitsFor()).toHaveTextContent('Runs after 9a'));
    expect(addPrompt()).toBeEnabled();
  });

  it('drops a selected parent that has left the queue after the queue is read again', async () => {
    const user = userEvent.setup();
    const normal = mockAPI();
    const successor = {
      id: '4444444444444444', name: 'new-tail.md', chain: 'a', label: '3a', title: 'Newest tail',
      after: [], last: true, digest: 'd', bytes: 19,
      added: '2026-12-22T20:03:00Z', from: 'upload', links: { raw: '/api/queue/4444444444444444/raw' }
    };
    const refreshed = {
      ...queue,
      revision: 'bbbbbbbbbbbbbbbb',
      chains: [{ id: 'a', entries: [successor.id] }, queue.chains[1]],
      entries: [...queue.entries.filter((entry) => entry.chain !== 'a'), successor]
    };
    let validations = 0;
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? 'GET';
      if (url.endsWith('/api/queue') && method === 'GET' && validations > 0) return json(refreshed);
      // The chain changes between the check without a pick and the one with it.
      if (url.endsWith('/api/queue') && method === 'POST' && JSON.parse(String(init?.body)).after && ++validations === 1) {
        return json({ error: 'The queue changed.', code: 'queue_changed', retryable: false }, 412);
      }
      return normal(input, init);
    });

    render(PromptsPage, { props: { params: { tab: 'add', source: 'inbox', name: 'merge.md' }, poll: false } });
    await screen.findByRole('heading', { name: 'Add a prompt' });
    await waitFor(() => expect(whatItWaitsFor()).toHaveTextContent('Waits for nothing.'));
    await user.click(screen.getAllByRole('button', { name: 'Run after 2a follow-up.md' }).at(-1)!);
    await waitFor(() => expect(get(notices)[0]?.text).toContain('The queue changed while you were choosing'));
    // The pick is gone and the notice says so. What is left is a prompt that waits for nothing.
    await waitFor(() => expect(whatItWaitsFor()).toHaveTextContent('Waits for nothing.'));

    await user.click(screen.getAllByRole('button', { name: 'Run after 3a new-tail.md' }).at(-1)!);
    await waitFor(() => expect(addPrompt()).toBeEnabled());
    const posts = vi.mocked(fetch).mock.calls.filter(([url, init]) => String(url).endsWith('/api/queue') && init?.method === 'POST');
    expect(JSON.parse(String(posts.at(-1)?.[1]?.body)).after).toEqual([successor.id]);
  });
});
