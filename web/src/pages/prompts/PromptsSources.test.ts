import { render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { get } from 'svelte/store';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { instant } from '../../lib/format';
import { dismiss, notices } from '../../lib/notices';
import { visit } from '../../lib/ui/test-history';
import PromptsPage from './PromptsPage.svelte';
import { confirmTiming } from './add/test-fixtures';
import { pressAddPrompt } from './test-bar';
import '../../lib/flow/FlowCanvas.svelte';

type Reply = { body: unknown; status?: number };
type Handler = (url: URL, init?: RequestInit) => Reply | Promise<Reply> | undefined;

const revision = 'aaaaaaaaaaaaaaaa';
const ago = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString();

function source(id: string, name: string, more: Record<string, unknown> = {}, status: Record<string, unknown> = {}) {
  return {
    id, kind: 'folder', name, enabled: true, priority: 50, schedule_by_name: false, snapshot: 'move', read_only: false, timeout: '30s',
    fields: { path: `/mnt/${id}`, inbox: 'inbox', outputs: 'outputs' }, builtin: id === 'default', environment: {},
    status: { health: 'ok', publishing: 0, copies_waiting: 0, last_read_at: ago(3), listed_at: ago(0.5), ...status }, ...more
  };
}
const share = source('default', 'Inbox', {}, { waiting: 1 });
const lab = source('lab', 'Lab', {}, { waiting: 2 });
const vault = source('vault', 'Vault', { read_only: true }, { waiting: 1 });
const broken = source('broken', 'Broken', {}, { health: 'down', waiting: 4, last_error: 'connection refused' });

const item = (name: string, title = `Title of ${name}`) => ({ name, bytes: 42, modified: '2026-12-22T21:00:00Z', title, issue: '', queued: false });
const files: Record<string, ReturnType<typeof item>[]> = {
  '': [item('share.md')], lab: [item('1a-lab.md'), item('2a-lab.md')], vault: [item('vault.md')]
};
const entry = (id: string, more: Record<string, unknown>) => ({
  id, name: `${id}.md`, chain: id, label: `1${id}`, title: `Prompt ${id}`, after: [], last: true, digest: id, bytes: 20,
  added: '2026-12-22T20:00:00Z', from: 'source', links: { raw: `/api/queue/${id}/raw` }, ...more
});
let entries: ReturnType<typeof entry>[] = [];
let sources: ReturnType<typeof source>[] = [];
let handlers: Handler[] = [];

const down: Reply = { status: 503, body: { error: 'This source cannot be reached now.', code: 'source_unavailable', retryable: true } };

function answer(url: URL, init?: RequestInit): Reply {
  const method = init?.method ?? 'GET';
  const queue = { revision, chains: entries.map((value) => ({ id: value.chain, entries: [value.id] })), entries, by_name: { source: '', waiting: 1 }, issue: null };
  if (url.pathname === '/api/sources') return { body: { etag: '"s1"', saved_in: '/etc/nightagent.yaml', kinds: [], items: sources } };
  if (url.pathname === '/api/queue' && method === 'GET') return { body: queue };
  if (url.pathname === '/api/queue' && method === 'POST') return { body: { entry: entry('n', {}), queue } };
  if (url.pathname === '/api/status') return { body: { next: '2026-12-23T22:30:00Z' } };
  if (url.pathname === '/api/queue/waiting') {
    const id = url.searchParams.get('source') ?? '';
    if (id === 'broken') return down;
    const found = sources.find((value) => value.id === id);
    return { body: { source: id, by_name: found?.schedule_by_name ?? false, items: files[id] ?? [] } };
  }
  if (/\/prompts\/[^/]+$/.test(url.pathname) && method === 'GET') return { body: { name: decodeURIComponent(url.pathname.split('/').at(-1)!), content: '# Text' } };
  return { body: { ok: true } };
}

function calls(method: string, path: RegExp | string) {
  return vi.mocked(fetch).mock.calls.filter(([input, init]) => {
    const url = new URL(String(input));
    const target = url.pathname + url.search;
    return (init?.method ?? 'GET') === method && (typeof path === 'string' ? target === path : path.test(target));
  });
}
const picker = () => screen.getByRole('group', { name: 'Draft locations' });
const pick = (name: RegExp) => within(picker()).getByRole('button', { name });
// It waits for the status: without working hours nothing would start the files.
async function scheduleAll(user: ReturnType<typeof userEvent.setup>) {
  const button = await screen.findByRole('button', { name: 'Add all by name' });
  await waitFor(() => expect(button).toBeEnabled());
  await user.click(button);
}
function show(params: Record<string, string> = {}, poll = false) { return render(PromptsPage, { props: { params, poll } }); }

// A step that the leave guard refused is undone a moment later. A test that ends before that would hand it to the
// next one, which then opens at the wrong address.
async function addressAtRest() {
  for (let seen = location.hash, still = 0; still < 3; still = location.hash === seen ? still + 1 : 0, seen = location.hash) {
    await new Promise((resolve) => setTimeout(resolve, 5));
  }
}

beforeEach(async () => {
  // These tests read the Flow's list for a phone, also with a few steps: they store that choice.
  localStorage.setItem('nightagent.flow.view.queue', 'flow');
  location.hash = '#prompts';
  await addressAtRest();
  entries = []; handlers = [];
  sources = [share, lab, vault, broken];
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input));
    let reply: Reply | undefined;
    for (const handler of handlers) { reply = await handler(url, init); if (reply) break; }
    reply ??= answer(url, init);
    return new Response(JSON.stringify(reply.body), { status: reply.status ?? 200, headers: { 'Content-Type': 'application/json', ETag: `"${revision}"` } });
  }));
});
afterEach(async () => { localStorage.removeItem('nightagent.flow.view.queue'); vi.useRealTimers(); await addressAtRest(); vi.unstubAllGlobals(); });
// A saved or deleted draft says so in a message box: none stays for the next test.
afterEach(() => { for (const notice of get(notices)) dismiss(notice.id); });

describe('Waiting with several sources', () => {
  it('restores a selected draft from its address', async () => {
    const user = userEvent.setup();
    const view = show({ tab: 'waiting', source: 'lab' });
    await user.click(await screen.findByRole('button', { name: 'Edit 1a-lab.md' }));
    expect(await screen.findByLabelText('Prompt text')).toHaveValue('# Text');
    expect(location.hash).toBe('#prompts/waiting/lab/1a-lab.md');
    expect(screen.getByRole('button', { name: 'Edit 1a-lab.md' })).toHaveAttribute('aria-current', 'page');
    view.unmount();
    show({ tab: 'waiting', source: 'lab', name: '1a-lab.md' });
    expect(await screen.findByLabelText('Prompt text')).toHaveValue('# Text');
    expect(screen.getByRole('button', { name: 'Edit 1a-lab.md' })).toHaveAttribute('aria-current', 'page');
  });

  it('picks a source, shows its age and place, and refreshes past the cache', async () => {
    const user = userEvent.setup();
    show({ tab: 'waiting' });
    expect(await screen.findByRole('button', { name: 'Edit share.md' })).toBeVisible();
    await waitFor(() => expect(picker()).toBeVisible());
    // 1 in the share, 2 in Lab, 1 in Vault; the one that is down does not count.
    expect(screen.getByRole('tab', { name: /Drafts\s*4/ })).toBeVisible();
    await user.click(pick(/Lab/));
    expect(await screen.findByRole('button', { name: 'Edit 1a-lab.md' })).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Edit share.md' })).toBeNull();
    expect(location.hash).toBe('#prompts/waiting/lab');
    expect(pick(/Lab/)).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByText('/mnt/lab/inbox')).toBeVisible();
    // Read half a minute ago: a list that fresh does not say its age.
    expect(screen.queryByText(/listed/)).toBeNull();

    expect(calls('GET', '/api/queue/waiting?source=lab')).toHaveLength(1);
    await user.click(screen.getByRole('button', { name: 'Refresh' }));
    await waitFor(() => expect(calls('GET', '/api/sources/lab/prompts?refresh=1')).toHaveLength(1));
    await waitFor(() => expect(calls('GET', '/api/queue/waiting?source=lab')).toHaveLength(2));
  });

  it('says that one source is down while the others still work', async () => {
    const user = userEvent.setup();
    show({ tab: 'waiting', source: 'broken' });
    const alert = await screen.findByRole('alert');
    await waitFor(() => expect(alert).toHaveTextContent('Broken cannot be reached now.'));
    expect(alert).toHaveTextContent('connection refused');
    expect(alert).toHaveTextContent('Last read 3 minutes ago, with 4 files waiting.');
    expect(alert).toHaveTextContent('the other locations still work');
    expect(alert).not.toHaveTextContent('restart NightAgent');
    expect(pick(/Broken/)).toHaveAccessibleName(/down/);

    await user.click(within(alert).getByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(calls('GET', '/api/sources/broken/prompts?refresh=1')).toHaveLength(1));
    await user.click(pick(/Lab/));
    expect(await screen.findByRole('button', { name: 'Edit 1a-lab.md' })).toBeVisible();
    expect(screen.queryByRole('alert')).toBeNull();
    await user.click(screen.getByRole('tab', { name: /Queue/ }));
    expect(await screen.findByRole('heading', { name: 'Queue' })).toBeInTheDocument();
  });

  it('drops the late answer of a source that is no longer shown', async () => {
    const user = userEvent.setup();
    let release: (reply: Reply) => void = () => undefined;
    handlers = [(url) => url.searchParams.get('source') === 'lab' ? new Promise<Reply>((resolve) => { release = resolve; }) : undefined];
    show({ tab: 'waiting' });
    await screen.findByRole('button', { name: 'Edit share.md' });
    await user.click(await waitFor(() => pick(/Lab/)));
    expect(await screen.findByText(/Reading Lab…/)).toBeVisible();
    await user.click(pick(/Vault/));
    expect(await screen.findByRole('button', { name: 'Edit vault.md' })).toBeVisible();
    release({ body: { source: 'lab', by_name: false, items: files.lab } });
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(screen.getByRole('button', { name: 'Edit vault.md' })).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Edit 1a-lab.md' })).toBeNull();
    expect(pick(/Vault/)).toHaveAttribute('aria-pressed', 'true');
  });

  it('drops the text of a prompt that was opened in a source left since', async () => {
    const user = userEvent.setup();
    let release: (reply: Reply) => void = () => undefined;
    handlers = [(url) => url.pathname === '/api/sources/lab/prompts/1a-lab.md' ? new Promise<Reply>((resolve) => { release = resolve; }) : undefined];
    show({ tab: 'waiting', source: 'lab' });
    await user.click(await screen.findByRole('button', { name: 'Edit 1a-lab.md' }));
    await user.click(await waitFor(() => pick(/Vault/)));
    await screen.findByRole('button', { name: 'Edit vault.md' });
    release({ body: { name: '1a-lab.md', content: 'late' } });
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(screen.queryByRole('heading', { name: '1a-lab.md' })).toBeNull();
  });

  it('does not pile up polls behind a slow source, nor retry a source that is down', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    handlers = [(url) => url.searchParams.get('source') === 'lab' ? new Promise<Reply>(() => undefined) : undefined];
    const view = show({ tab: 'waiting', source: 'lab' }, true);
    await waitFor(() => expect(calls('GET', '/api/queue/waiting?source=lab')).toHaveLength(1));
    await vi.advanceTimersByTimeAsync(20_000);
    expect(calls('GET', '/api/queue/waiting?source=lab')).toHaveLength(1);
    expect(calls('GET', '/api/queue').length).toBeGreaterThan(2);
    view.unmount();

    show({ tab: 'waiting', source: 'broken' }, true);
    await screen.findByRole('alert');
    await vi.advanceTimersByTimeAsync(20_000);
    expect(calls('GET', '/api/queue/waiting?source=broken')).toHaveLength(1);
  });

  it('edits and deletes through the API of the source shown', async () => {
    const user = userEvent.setup();
    show({ tab: 'waiting', source: 'lab' });
    await user.click(await screen.findByRole('button', { name: 'Edit 1a-lab.md' }));
    const text = await screen.findByRole('textbox', { name: 'Prompt text' });
    await user.type(text, ' more');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(calls('PUT', '/api/sources/lab/prompts/1a-lab.md')).toHaveLength(1));
    expect(JSON.parse(String(calls('PUT', /lab/)[0][1]?.body))).toEqual({ content: '# Text more', original: '1a-lab.md' });
    await user.click(screen.getByRole('button', { name: 'Delete' }));
    const dialog = screen.getByRole('alertdialog');
    expect(dialog).toHaveTextContent('from Lab?');
    await user.click(within(dialog).getByRole('button', { name: 'Delete' }));
    await waitFor(() => expect(calls('DELETE', '/api/sources/lab/prompts/1a-lab.md')).toHaveLength(1));
    expect(calls('PUT', /^\/api\/prompts/)).toHaveLength(0);
  });

  it('asks before a source switch drops unsaved text', async () => {
    const user = userEvent.setup();
    show({ tab: 'waiting', source: 'lab' });
    await user.click(await screen.findByRole('button', { name: 'Edit 1a-lab.md' }));
    await user.type(await screen.findByRole('textbox', { name: 'Prompt text' }), ' more');
    await user.click(pick(/Vault/));
    expect(screen.getByRole('alertdialog')).toHaveTextContent('Discard unsaved prompt changes?');
    expect(location.hash).not.toBe('#prompts/waiting/vault');
    await user.click(screen.getByRole('button', { name: 'Discard and leave' }));
    expect(await screen.findByRole('button', { name: 'Edit vault.md' })).toBeVisible();
    expect(screen.queryByRole('textbox', { name: 'Prompt text' })).toBeNull();
  });

  it('lets a read-only source be read and added to the queue, not changed', async () => {
    const user = userEvent.setup();
    sources = [share, { ...vault, schedule_by_name: true }];
    files.vault = [item('1a-x.md'), item('2a-y.md')];
    show({ tab: 'waiting', source: 'vault' });
    expect(await screen.findByText(/Read only: you can add these prompts to the queue/)).toBeVisible();
    expect(await screen.findByRole('button', { name: 'Move 2a-y.md earlier' })).toBeDisabled();
    await user.click(screen.getByRole('button', { name: 'Edit 1a-x.md' }));
    expect(await screen.findByRole('textbox', { name: 'Prompt text' })).toHaveAttribute('readonly');
    expect(screen.getByRole('button', { name: 'Add to the queue…' })).toBeEnabled();
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Delete' })).toBeDisabled();
    files.vault = [item('vault.md')];
  });

  it('reorders the steps of a by-name folder through its API', async () => {
    const user = userEvent.setup();
    sources = [share, { ...lab, schedule_by_name: true }];
    show({ tab: 'waiting', source: 'lab' });
    expect(await screen.findByText(/also run by their names at each start/)).toBeVisible();
    const metadata = within(screen.getByRole('button', { name: 'Edit 1a-lab.md' })).getByText(/42 B/);
    expect(metadata.textContent).toBe(`42 B · ${instant(files.lab[0].modified)} · chain a, step 1`);
    expect(screen.getByRole('button', { name: 'Move 1a-lab.md earlier' })).toBeDisabled();
    await user.click(screen.getByRole('button', { name: 'Move 2a-lab.md earlier' }));
    await waitFor(() => expect(calls('POST', '/api/sources/lab/prompts/reorder')).toHaveLength(1));
    expect(JSON.parse(String(calls('POST', /reorder/)[0][1]?.body))).toEqual({ first: '2a-lab.md', second: '1a-lab.md' });
  });

  it.each([
    ['a failed read', down],
    ['no weekdays', { body: { nightly: { ok: false, code: 'no_days' } } }]
  ])('reads the working hours again before adding by name and stops after %s', async (_name, status) => {
    sources = [share, { ...lab, schedule_by_name: true }];
    show({ tab: 'waiting', source: 'lab' });
    await waitFor(() => expect(screen.getByRole('button', { name: 'Add all by name' })).toBeEnabled());
    handlers = [(url) => url.pathname === '/api/status' ? status : undefined];
    await scheduleAll(userEvent.setup());
    expect(calls('POST', '/api/queue/import')).toHaveLength(0);
    expect(await screen.findByRole('alert')).toHaveTextContent('Nothing was added.');
  });

  it('offers the choices per file when the working hours go away while it adds by name', async () => {
    sources = [share, { ...lab, schedule_by_name: true }];
    handlers = [(url) => url.pathname === '/api/queue/import' ? { status: 409, body: { code: 'no_run', error: 'raw refusal' } } : undefined];
    show({ tab: 'waiting', source: 'lab' });
    await scheduleAll(userEvent.setup());
    expect(await screen.findByRole('alert')).toHaveTextContent(/Nothing was added.*run it now or keep it as a draft/);
  });

  it('adds nothing when the service finds no working hours for the prompt any more', async () => {
    sources = [share, lab];
    show({ tab: 'add', source: 'lab', name: '1a-lab.md' });
    await waitFor(() => expect(screen.getByRole('button', { name: 'Add to queue' })).toBeEnabled());
    handlers = [(url, init) => url.pathname === '/api/queue' && init?.method === 'POST' ? { status: 409, body: { code: 'no_run', error: 'raw refusal' } } : undefined];
    await userEvent.setup().click(screen.getByRole('button', { name: 'Add to queue' }));
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('Nothing was added.');
    expect(alert).not.toHaveTextContent('raw refusal');
    expect(screen.getByRole('status', { name: 'When it starts' })).toHaveTextContent('Nothing starts it.');
    expect(get(notices).filter(({ tone }) => tone === 'success')).toEqual([]);
  });

  it('adds all files of the shown source to the queue by name', async () => {
    const user = userEvent.setup();
    sources = [share, { ...lab, schedule_by_name: true }, vault];
    handlers = [(url) => url.pathname === '/api/queue/import' ? { body: { entries: [entry('1a-lab', { source: 'lab' })], queue: { revision, chains: [], entries: [], by_name: { source: 'lab', waiting: 1 }, issue: null } } } : undefined];
    show({ tab: 'waiting', source: 'lab' });
    await scheduleAll(user);
    await waitFor(() => expect(get(notices).some((notice) => notice.tone === 'success' && notice.text === '1 prompt added to the queue by name.')).toBe(true));
    expect(JSON.parse(String(calls('POST', '/api/queue/import')[0][1]?.body))).toEqual({ source: 'lab', require_run: true });
    await user.click(pick(/Vault/));
    await screen.findByRole('button', { name: 'Edit vault.md' });
    expect(screen.queryByRole('button', { name: 'Add all by name' })).toBeNull();
  });

  it('says so when adding by name fails or finds nothing', async () => {
    const user = userEvent.setup();
    sources = [share, { ...lab, schedule_by_name: true }];
    let reply: Reply = { status: 409, body: { error: 'The queue already has 1000 prompts.', code: 'queue_full' } };
    handlers = [(url) => url.pathname === '/api/queue/import' ? reply : undefined];
    show({ tab: 'waiting', source: 'lab' });
    await scheduleAll(user);
    expect(await screen.findByRole('alert')).toHaveTextContent('The queue already has 1000 prompts.');
    expect(screen.queryByText(/added to the queue by name\./)).toBeNull();
    expect(screen.queryByText(/Lab cannot be/)).toBeNull();
    reply = { body: { entries: [], queue: {} } };
    await scheduleAll(user);
    expect(await screen.findByText('No prompt was added: none here has a name such as 1a-plan.md that is not in the queue yet.')).toBeVisible();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('explains a source that is off, and one that is gone, without asking for its files', async () => {
    sources = [share, { ...lab, enabled: false }];
    const view = show({ tab: 'waiting', source: 'lab' });
    expect(await screen.findByText('Lab is switched off')).toBeVisible();
    expect(within(picker()).queryByRole('button', { name: /Lab/ })).toBeNull();
    view.unmount();
    show({ tab: 'waiting', source: 'gone' });
    expect(await screen.findByText('gone is no longer set up')).toBeVisible();
  });

  it('shows the first source that is on when the share is off, and says so when all are off', async () => {
    sources = [{ ...share, enabled: false }, lab];
    const view = show({ tab: 'waiting' });
    expect(await screen.findByRole('button', { name: 'Edit 1a-lab.md' })).toBeVisible();
    view.unmount();
    sources = [{ ...share, enabled: false }, { ...lab, enabled: false }];
    show({ tab: 'waiting' });
    expect(await screen.findByText('Every location is switched off')).toBeVisible();
  });

  it('never lets a poll move the page or drop a draft when the share is switched off', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    show({ tab: 'waiting' }, true);
    await waitFor(() => expect(picker()).toBeVisible());
    await user.click(await screen.findByRole('button', { name: 'Edit share.md' }));
    await user.type(await screen.findByRole('textbox', { name: 'Prompt text' }), ' more');
    sources = [{ ...share, enabled: false }, lab];
    await vi.advanceTimersByTimeAsync(13_000);
    expect(await screen.findByText('Inbox is switched off')).toBeVisible();
    expect(screen.getAllByRole('status').map((line) => line.textContent)).toContain('share.md is still open below, with your changes.');
    expect(screen.getByRole('textbox', { name: 'Prompt text' })).toHaveValue('# Text more');
    await user.click(pick(/Lab/));
    expect(screen.getByRole('alertdialog')).toHaveTextContent('Discard unsaved prompt changes?');
    await user.click(screen.getByRole('button', { name: 'Keep editing' }));
    sources = [share, lab];
    await vi.advanceTimersByTimeAsync(13_000);
    expect(screen.queryByText('Inbox is switched off')).toBeNull();
    expect(screen.getByRole('textbox', { name: 'Prompt text' })).toHaveValue('# Text more');
  });

  it('stays at the source that stands in for the share when the share comes back', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    sources = [{ ...share, enabled: false }, lab];
    show({ tab: 'waiting' }, true);
    await user.click(await screen.findByRole('button', { name: 'Edit 1a-lab.md' }));
    await user.type(await screen.findByRole('textbox', { name: 'Prompt text' }), ' more');
    sources = [share, lab];
    await vi.advanceTimersByTimeAsync(13_000);
    expect(pick(/Lab/)).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByRole('textbox', { name: 'Prompt text' })).toHaveValue('# Text more');
    await user.click(pick(/Inbox/));
    await user.click(screen.getByRole('button', { name: 'Discard and leave' }));
    expect(await screen.findByRole('button', { name: 'Edit share.md' })).toBeVisible();
  });

  it('keeps a draft in the share when the sources are read only later', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    let offline = true;
    handlers = [(url) => offline && url.pathname === '/api/sources' ? { status: 500, body: { error: 'offline' } } : undefined];
    sources = [{ ...share, enabled: false }, lab];
    show({ tab: 'waiting' }, true);
    await user.click(await screen.findByRole('button', { name: 'Edit share.md' }));
    await user.type(await screen.findByRole('textbox', { name: 'Prompt text' }), ' more');
    offline = false;
    await vi.advanceTimersByTimeAsync(13_000);
    expect(await screen.findByText('Inbox is switched off')).toBeVisible();
    expect(screen.getByRole('textbox', { name: 'Prompt text' })).toHaveValue('# Text more');
  });

  it('keeps an open draft when its file leaves the list', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    let taken = false;
    handlers = [(url) => taken && url.searchParams.get('source') === 'lab' ? { body: { source: 'lab', by_name: false, items: [] } } : undefined];
    show({ tab: 'waiting', source: 'lab' }, true);
    await user.click(await screen.findByRole('button', { name: 'Edit 1a-lab.md' }));
    await user.type(await screen.findByRole('textbox', { name: 'Prompt text' }), ' more');
    taken = true;
    await vi.advanceTimersByTimeAsync(13_000);
    expect(screen.queryByRole('button', { name: 'Edit 1a-lab.md' })).toBeNull();
    expect(screen.getByRole('textbox', { name: 'Prompt text' })).toHaveValue('# Text more');
  });

  it('says inside the question why a file was not deleted', async () => {
    const user = userEvent.setup();
    handlers = [(_url, init) => init?.method === 'DELETE' ? { status: 409, body: { error: 'The Lab is read only.', code: 'read_only' } } : undefined];
    show({ tab: 'waiting', source: 'lab' });
    await user.click(await screen.findByRole('button', { name: 'Edit 1a-lab.md' }));
    await user.click(await screen.findByRole('button', { name: 'Delete' }));
    const dialog = screen.getByRole('alertdialog');
    await user.click(within(dialog).getByRole('button', { name: 'Delete' }));
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('The Lab is read only.');
    expect(screen.getAllByRole('alert')).toHaveLength(1);
    await user.click(within(dialog).getByRole('button', { name: 'Keep draft' }));
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('does not call off a deletion that is under way', async () => {
    const user = userEvent.setup();
    let release: (reply: Reply) => void = () => undefined;
    handlers = [(_url, init) => init?.method === 'DELETE' ? new Promise<Reply>((resolve) => { release = resolve; }) : undefined];
    show({ tab: 'waiting', source: 'lab' });
    await user.click(await screen.findByRole('button', { name: 'Edit 1a-lab.md' }));
    await user.click(await screen.findByRole('button', { name: 'Delete' }));
    const dialog = screen.getByRole('alertdialog');
    await user.click(within(dialog).getByRole('button', { name: 'Delete' }));
    expect(within(dialog).getByRole('button', { name: 'Keep draft' })).toBeDisabled();
    await user.keyboard('{Escape}');
    expect(dialog).toBeVisible();
    release({ body: { ok: true } });
    await waitFor(() => expect(get(notices).some((notice) => notice.tone === 'success' && notice.text === 'Draft deleted.')).toBe(true));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
  });

  it('opens no prompt while two files change places', async () => {
    const user = userEvent.setup();
    sources = [share, { ...lab, schedule_by_name: true }];
    let release: (reply: Reply) => void = () => undefined;
    handlers = [(url) => url.pathname.endsWith('/reorder') ? new Promise<Reply>((resolve) => { release = resolve; }) : undefined];
    show({ tab: 'waiting', source: 'lab' });
    await user.click(await screen.findByRole('button', { name: 'Move 2a-lab.md earlier' }));
    await user.click(screen.getByRole('button', { name: 'Edit 1a-lab.md' }));
    expect(calls('GET', '/api/sources/lab/prompts/1a-lab.md')).toHaveLength(0);
    expect(screen.getByText('Wait until the new order is saved, then open a prompt.')).toBeVisible();
    release({ body: { ok: true } });
    await waitFor(() => expect(get(notices).some((notice) => notice.tone === 'success' && notice.text === '2a-lab.md and 1a-lab.md changed places.')).toBe(true));
  });

  it('keeps the share working when the list of sources cannot be read', async () => {
    handlers = [(url) => url.pathname === '/api/sources' ? { status: 500, body: { error: 'The sources cannot be read.' } } : undefined];
    show({ tab: 'waiting' });
    expect(await screen.findByRole('button', { name: 'Edit share.md' })).toBeVisible();
    expect(await screen.findByText(/The sources cannot be read\. Only the Inbox is shown\./)).toBeVisible();
  });
});

describe('Adding from any source', () => {
  it('adds a file of another source and says where the answer goes', async () => {
    const user = userEvent.setup();
    show({ tab: 'waiting', source: 'lab' });
    await user.click(await screen.findByRole('button', { name: 'Edit 1a-lab.md' }));
    await user.click(await screen.findByRole('button', { name: 'Add to the queue…' }));
    expect(location.hash).toBe('#prompts/add/waiting/lab/1a-lab.md');
    expect(await screen.findByRole('group', { name: 'Chosen prompt' })).toHaveTextContent('1a-lab.md');
    expect(screen.getByText('Answer goes back to Lab')).toBeVisible();
    await user.click(await waitFor(() => { const button = screen.getByRole('button', { name: 'Add to queue' }); expect(button).toBeEnabled(); return button; }));
    await waitFor(() => expect(location.hash).toBe('#prompts'));
    expect(JSON.parse(String(calls('POST', '/api/queue').at(-1)?.[1]?.body))).toMatchObject({ source: 'lab', file: '1a-lab.md', new_chain: true, dry_run: false });
  });

  it('switches source in the picker and forgets a file of the old one', async () => {
    const user = userEvent.setup();
    show({ tab: 'add' });
    await user.click(await screen.findByRole('button', { name: 'Drafts' }));
    await user.click(await screen.findByRole('option', { name: /share\.md/ }));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Add to queue' })).toBeEnabled());
    await user.click(screen.getByRole('button', { name: 'Upload' }));
    expect(screen.getByRole('button', { name: 'Add to queue' })).toBeDisabled();
    await user.click(screen.getByRole('button', { name: 'Drafts' }));
    const labGroup = await screen.findByRole('group', { name: 'Lab' });
    expect(within(labGroup).getByRole('option', { name: /1a-lab\.md/ })).toHaveAttribute('aria-selected', 'false');
    expect(screen.getByRole('button', { name: 'Add to queue' })).toBeDisabled();
    expect(await screen.findByRole('alert')).toHaveTextContent('Broken cannot be reached now.');
    expect(within(screen.getByRole('group', { name: 'Vault' })).getByRole('option', { name: /vault\.md/ })).toBeVisible();
  });

  it('says that nothing was added when the source does not answer', async () => {
    const user = userEvent.setup();
    handlers = [(url, init) => url.pathname === '/api/queue' && init?.method === 'POST' ? down : undefined];
    show({ tab: 'add', source: 'lab', name: '1a-lab.md' });
    const message = await screen.findByText(/Nothing was added\. Lab did not answer/);
    const alert = message.closest('[role="alert"]');
    if (!alert) throw new Error('The error was not shown as an alert.');
    expect(alert).toHaveTextContent('Nothing was added. Lab did not answer');
    expect(alert).not.toHaveTextContent('restart');
  });

  it('keeps a dropped file waiting in the share, whichever source is shown', async () => {
    const user = userEvent.setup();
    await visit('#prompts/waiting/lab');
    show();
    await screen.findByRole('button', { name: 'Edit 1a-lab.md' });
    await pressAddPrompt(user);
    await user.click(await screen.findByRole('button', { name: 'Upload' }));
    await user.upload(await screen.findByLabelText('Choose a Markdown file'), new File(['# Dropped'], 'dropped.md', { type: 'text/markdown' }));
    expect(screen.getByText(/Nothing runs it until you choose when\./)).toBeVisible();
    await confirmTiming(user, 'Save draft');
    await waitFor(() => expect(calls('PUT', '/api/prompts/dropped.md')).toHaveLength(1));
    expect(JSON.parse(String(calls('PUT', '/api/prompts/dropped.md')[0][1]?.body))).toMatchObject({ draft: true });
    expect(calls('PUT', /\/api\/sources\//)).toHaveLength(0);
    expect(await screen.findByRole('button', { name: 'Edit share.md' })).toBeVisible();
    expect(location.hash).toBe('#prompts/waiting');
  });

  it('names the source of a kept copy that runs again, and offers the share when that source is gone', async () => {
    const user = userEvent.setup();
    let refused = false;
    handlers = [(url, init) => {
      if (url.pathname === '/api/runs/r1') return { body: { id: 'r1', steps: [{ name: '1a-old.md', source: 'lab' }] } };
      if (url.pathname === '/api/history/enqueue') {
        const [first] = JSON.parse(String(init?.body)).items;
        if (first.source === undefined) { refused = true; return { status: 409, body: { error: 'This source is no longer available for waiting files.', code: 'source_gone' } }; }
        return { body: { items: [{ run: 'r1', step: '1a-old.md', name: '1a-old.md', source: '' }], failed: null } };
      }
      return undefined;
    }];
    show({ tab: 'add', run: 'r1', steps: '1a-old.md' });
    expect(await screen.findByText('From Lab')).toBeVisible();
    await confirmTiming(user, 'Save draft');
    await waitFor(() => expect(refused).toBe(true));
    await user.click(await screen.findByRole('button', { name: 'Save it in Drafts instead' }));
    expect(await screen.findByRole('button', { name: 'Edit share.md' })).toBeVisible();
    expect(JSON.parse(String(calls('POST', '/api/history/enqueue')[1][1]?.body)).items[0].source).toBe('');
  });
});

describe('Run again from a source that was removed and added again', () => {
  it('says that the answer stays here, as the queue will', async () => {
    handlers = [(url) => url.pathname === '/api/runs/r1' ? { body: { id: 'r1', steps: [{ name: '1a-old.md', source: 'lab', detached: true }] } } : undefined];
    show({ tab: 'add', run: 'r1', steps: '1a-old.md' });
    expect(await screen.findByText('Source removed: answer stays in NightAgent')).toBeVisible();
    expect(screen.queryByText(/goes back to Lab/)).toBeNull();
    expect(screen.getByText('From lab (removed)')).toBeVisible();
  });
});

describe('A source called inbox', () => {
  const box = source('inbox', 'Box', {}, { waiting: 1 });

  it('opens at its own address, and never the share once it was removed', async () => {
    files.inbox = [item('1a-box.md')];
    sources = [share, box];
    const shown = show({ tab: 'waiting', source: 'inbox' });
    expect(await screen.findByRole('button', { name: 'Edit 1a-box.md' })).toBeVisible();
    shown.unmount();
    vi.mocked(fetch).mockClear();
    sources = [share, lab];
    show({ tab: 'waiting', source: 'inbox' });
    await waitFor(() => expect(picker()).toBeVisible());
    expect(screen.queryByRole('button', { name: 'Edit share.md' })).toBeNull();
    expect(calls('GET', '/api/queue/waiting')).toHaveLength(0);
  });
});

describe('Put back with only the share left', () => {
  it('asks the source of the prompt first and then offers the share', async () => {
    const user = userEvent.setup();
    sources = [share];
    handlers = [(url, init) => {
      if (url.pathname !== '/api/history/enqueue') return undefined;
      const [first] = JSON.parse(String(init?.body)).items;
      return first.source === undefined ? { status: 409, body: { error: 'This source is no longer available for waiting files.', code: 'source_gone' } }
        : { body: { items: [{ run: 'r1', step: '1a-old.md', name: '1a-old.md', source: '' }], failed: null } };
    }];
    show({ tab: 'add', run: 'r1', steps: '1a-old.md' });
    await confirmTiming(user, 'Save draft');
    await user.click(await screen.findByRole('button', { name: 'Save it in Drafts instead' }));
    expect(await screen.findByRole('button', { name: 'Edit share.md' })).toBeVisible();
  });
});

// The graph and its list for a phone both name a prompt; these look at the list.
const flow = () => screen.findByRole('list', { name: 'Queue as a vertical flow' });
const row = async (name: string) => (await within(await flow()).findByRole('button', { name })).closest('li')!;

describe('The queue with several sources', () => {
  it('shows where each prompt came from', async () => {
    entries = [
      entry('a', { source: 'lab', file: 'a.md' }), entry('b', { file: 'b.md' }), entry('c', { from: 'upload' }),
      entry('d', { source: 'gone', file: 'd.md', detached: true })
    ];
    sources = [share, { ...lab, schedule_by_name: true }];
    show();
    await waitFor(async () => expect(await row('Details 1a a.md')).toHaveTextContent('Lab'));
    expect(await row('Details 1b b.md')).toHaveTextContent('Inbox');
    // An uploaded prompt is the usual case and has no badge.
    expect(await row('Details 1c c.md')).not.toHaveTextContent('Uploaded');
    expect(await row('Details 1d d.md')).toHaveTextContent('gone (removed)');
    expect(screen.getByText('When working hours open, and with each prompt that starts, NightAgent also takes the files in Lab by their names.')).toBeVisible();
  });

  it('says in the details of a prompt where its answer goes', async () => {
    entries = [entry('a', { source: 'lab', file: 'a.md' })];
    handlers = [(url) => url.pathname === '/api/queue/a' ? { body: { ...entries[0], content: '# Text' } } : undefined];
    show();
    await userEvent.setup().click(within(await row('Details 1a a.md')).getByRole('button', { name: 'Details 1a a.md' }));
    const dialog = await screen.findByRole('dialog', { name: '1a a.md' });
    expect(within(dialog).getByText('Lab')).toBeVisible();
    expect(within(dialog).getByText('Answer goes back to Lab')).toBeVisible();
  });
});

describe('A prompt of the queue whose source was removed', () => {
  it.each([['only the share is left', () => [share]], ['another source has its ID now', () => [share, lab]]])('says so, and where its answer stays, when %s', async (_when, left) => {
    const user = userEvent.setup();
    sources = left();
    entries = [
      entry('a', { source: 'lab', file: 'a.md', detached: true }),
      entry('b', { from: 'history', source: 'lab', detached: true, rerun_of: { run: 'r1', step: '1b-old.md' } })
    ];
    handlers = [(url) => url.pathname === '/api/queue/a' ? { body: { ...entries[0], content: '# Text' } } : undefined];
    show();
    await waitFor(() => expect(calls('GET', '/api/sources').length).toBeGreaterThan(0));
    const first = await row('Details 1a a.md');
    await waitFor(() => expect(first).toHaveTextContent('lab (removed)'));
    expect(first).not.toHaveTextContent('Source lab');
    expect(await row('Details 1b b.md')).toHaveTextContent('Rerun · r1/1b-old.md · from lab (removed)');
    await user.click(within(first).getByRole('button', { name: 'Details 1a a.md' }));
    const dialog = await screen.findByRole('dialog', { name: '1a a.md' });
    expect(within(dialog).getByText('lab (removed)')).toBeVisible();
    expect(within(dialog).getByText('Source removed: answer stays in NightAgent')).toBeVisible();
  });
});

describe('With only the share', () => {
  it('looks as before: no picker, no source labels, no state', async () => {
    const user = userEvent.setup();
    sources = [share];
    entries = [entry('a', { file: 'a.md' })];
    show();
    const only = await row('Details 1a a.md');
    expect(only).not.toHaveTextContent('Inbox');
    expect(only).not.toHaveTextContent('Answer');
    await user.click(screen.getByRole('tab', { name: /Drafts\s*1/ }));
    expect(await screen.findByRole('button', { name: 'Edit share.md' })).toBeVisible();
    expect(screen.queryByRole('group', { name: 'Draft locations' })).toBeNull();
    expect(screen.queryByText(/listed/)).toBeNull();
    expect(screen.queryByRole('button', { name: 'Refresh' })).toBeNull();
    await user.click(await screen.findByRole('button', { name: 'Edit share.md' }));
    await user.click(await screen.findByRole('button', { name: 'Add to the queue…' }));
    expect(location.hash).toBe('#prompts/add/waiting/inbox/share.md');
    expect(await screen.findByRole('group', { name: 'Chosen prompt' })).toHaveTextContent('share.md');
    expect(screen.queryByText('Where the answer goes')).toBeNull();
    expect(within(screen.getByRole('group', { name: 'Prompt source' })).getAllByRole('button')).toHaveLength(3);
  });
});
