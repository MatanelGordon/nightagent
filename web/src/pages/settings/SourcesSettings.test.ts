import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { get } from 'svelte/store';
import { dismiss, notices } from '../../lib/notices';
import SourcesSettings from './SourcesSettings.svelte';
import type { SourceList } from '../../lib/sources';

const kinds = [
  { name: 'folder', label: 'Shared folder', fields: [
    { key: 'path', label: 'Folder', help: 'The mounted folder.', type: 'string', default: '', required: true },
    { key: 'inbox', label: 'Prompts in', help: 'Below the folder.', type: 'string', default: 'inbox' },
    { key: 'outputs', label: 'Answers go to', help: 'Empty keeps answers local.', type: 'string', default: 'outputs' }
  ] },
  { name: 's3', label: 'S3-compatible storage', fields: [
    { key: 'endpoint', label: 'Endpoint', help: 'Empty means AWS.', type: 'string', default: '' },
    { key: 'bucket', label: 'Bucket', help: '', type: 'string', default: '', required: true },
    { key: 'secret_access_key', label: 'Secret access key', help: '', type: 'string', default: '', secret: true },
    { key: 'addressing', label: 'Addressing', help: '', type: 'string', default: 'auto', choices: ['auto', 'path', 'virtual'] }
  ] }
] satisfies SourceList['kinds'];

const share = {
  id: 'default', kind: 'folder', name: 'Inbox', enabled: true, priority: 50,
  schedule_by_name: false, snapshot: '', read_only: false, timeout: '30s', builtin: true,
  fields: { path: 'share', inbox: 'inbox', outputs: '' }, environment: {},
  status: { health: 'ok', last_read_at: '2026-12-24T11:59:50Z', last_read_ms: 2, publishing: 0, copies_waiting: 0, waiting: 2 }
} satisfies SourceList['items'][number];

const team = {
  id: 'team', kind: 'folder', name: 'Team share', enabled: true, priority: 70,
  schedule_by_name: true, snapshot: 'move', read_only: false, timeout: '30s', builtin: false,
  fields: { path: '/mnt/team', inbox: 'inbox', outputs: 'outputs' }, environment: { path: 'NIGHTAGENT_SOURCE_TEAM_PATH' },
  status: { health: 'slow', last_read_at: '2026-12-24T11:59:00Z', last_read_ms: 17000, publishing: 0, copies_waiting: 2, waiting: 3 }
} satisfies SourceList['items'][number];

const bucket = {
  id: 'bucket', kind: 's3', name: 'Release bucket', enabled: true, priority: 60,
  schedule_by_name: false, snapshot: 'move', read_only: false, timeout: '30s', builtin: false,
  fields: { endpoint: 'https://store.example.com', bucket: 'release', secret_access_key: '••••••••', addressing: 'auto' }, environment: {},
  status: { health: 'down', last_error: 'Cannot be reached.', last_error_at: '2026-12-24T11:58:00Z', publishing: 0, copies_waiting: 0, waiting: 1 }
} satisfies SourceList['items'][number];

const list = (): SourceList => ({ etag: '"one"', saved_in: '/srv/nightagent/config/nightagent.yaml', kinds, items: [share, team, bucket] });

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
}

describe('SourcesSettings', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-12-24T12:00:00Z'));
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = new URL(String(input)).pathname;
      if (path.endsWith('/api/sources') && (!init?.method || init.method === 'GET')) return json(list());
      if (path.endsWith('/api/queue')) return json({ revision: 'q1', entries: [{ id: 'q', source: 'team' }] });
      if (path.endsWith('/api/sources/test')) return json({ ok: true, test_id: 'passed', checks: [{ name: 'reach', ok: true, latency_ms: 4 }], warnings: ['Plain HTTP is not private.'] });
      if (path.endsWith('/api/sources/reorder') || init?.method === 'DELETE') return json({ etag: '"two"' });
      const body = JSON.parse(String(init?.body ?? '{}'));
      return json({ etag: '"two"', item: { ...team, ...body, builtin: false, environment: {}, status: team.status } });
    }));
  });
  afterEach(() => {
    for (const notice of get(notices)) dismiss(notice.id);
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it('shows loading, retryable error and share-only empty states with persistence wording', async () => {
    let reject!: (reason: Error) => void;
    vi.mocked(fetch).mockImplementationOnce(() => new Promise((_resolve, no) => { reject = no; }));
    const view = render(SourcesSettings);
    expect(screen.getByRole('status')).toHaveTextContent('Loading sources');
    reject(new Error('offline'));
    expect(await screen.findByRole('alert')).toHaveTextContent('offline');
    vi.mocked(fetch).mockResolvedValueOnce(json({ ...list(), items: [share] }));
    await userEvent.setup({ advanceTimers: vi.advanceTimersByTime }).click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('Prompts come from the inbox only')).toBeVisible();
    expect(screen.getByText(/kept across restarts and reinstalls/i)).toBeVisible();
    view.unmount();
  });

  it('renders Inbox first, source state, reading age, waiting copies, switches and arrow-only order', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    render(SourcesSettings);
    const rows = await screen.findAllByRole('listitem');
    expect(rows[0]).toHaveTextContent('Inbox');
    expect(rows[1]).toHaveTextContent(/Slow.*1 minute ago.*3 waiting.*2 answers to copy/i);
    expect(within(rows[0]).queryByRole('button', { name: /move/i })).not.toBeInTheDocument();
    expect(within(rows[1]).getByRole('button', { name: 'Move Team share up' })).toBeDisabled();
    expect(screen.queryByText(/priority/i)).not.toBeInTheDocument();
    await user.click(within(rows[1]).getByRole('switch', { name: 'Team share on' }));
    const off = screen.getByRole('alertdialog', { name: 'Switch off Team share?' });
    expect(off).toHaveTextContent(/held.*on again/i);
    await user.click(within(off).getByRole('button', { name: 'Switch off' }));
    await user.click(screen.getByRole('button', { name: 'Move Release bucket up' }));
    expect(fetch).toHaveBeenCalledWith(expect.stringContaining('/api/sources/reorder'), expect.objectContaining({
      method: 'POST', body: JSON.stringify({ ids: ['bucket', 'team'] })
    }));
    const moved = get(notices)[0];
    expect(moved).toMatchObject({ tone: 'success', text: 'Order saved: Release bucket is now above Team share.', action: { label: 'Undo' } });
    moved.action?.run();
    await waitFor(() => expect(fetch).toHaveBeenCalledWith(expect.stringContaining('/api/sources/reorder'), expect.objectContaining({
      method: 'POST', body: JSON.stringify({ ids: ['team', 'bucket'] })
    })));
  });

  it('builds the sheet from kind fields, masks keys and names environment locks', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    render(SourcesSettings);
    await user.click(await screen.findByRole('button', { name: 'Edit Team share' }));
    expect(screen.getByRole('dialog', { name: 'Edit Team share' })).toBeVisible();
    const path = screen.getByRole('textbox', { name: 'Folder' });
    expect(path).toBeDisabled();
    expect(screen.getByText('NIGHTAGENT_SOURCE_TEAM_PATH')).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Close' }));
    await user.click(screen.getByRole('button', { name: 'Edit Release bucket' }));
    expect(screen.getByText('••••••••')).toBeVisible();
    await user.click(screen.getByText('More options'));
    expect(screen.getByRole('combobox', { name: 'Addressing' })).toBeVisible();
  });

  it('adds a source from server-described kinds and fields', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    render(SourcesSettings);
    await user.click(await screen.findByRole('button', { name: 'Add source' }));
    const sheet = screen.getByRole('dialog', { name: 'Add source' });
    await user.click(within(sheet).getByRole('button', { name: /^S3-compatible storage/ }));
    await user.type(within(sheet).getByRole('textbox', { name: 'Name' }), 'Backups');
    await user.clear(within(sheet).getByRole('textbox', { name: 'ID' }));
    await user.type(within(sheet).getByRole('textbox', { name: 'ID' }), 'backups');
    await user.type(within(sheet).getByRole('textbox', { name: 'Bucket' }), 'backups');
    expect(within(sheet).getByLabelText('Secret access key')).toHaveAttribute('type', 'password');
    await user.click(within(sheet).getByRole('button', { name: 'Test connection' }));
    await within(sheet).findByText('It works');
    await user.click(within(sheet).getByRole('button', { name: 'Add source' }));
    expect(fetch).toHaveBeenCalledWith(expect.stringContaining('/api/sources'), expect.objectContaining({
      method: 'POST', body: expect.stringContaining('"kind":"s3"')
    }));
    await waitFor(() => expect(get(notices)[0]).toMatchObject({
      tone: 'success', text: 'Backups was added.', link: { label: 'See its files', href: '#prompts/waiting/backups' }
    }));
  });

  it('requires a passed connection test after connection edits and renders checks and warnings', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    render(SourcesSettings);
    await user.click(await screen.findByRole('button', { name: 'Edit Release bucket' }));
    const endpoint = screen.getByRole('textbox', { name: 'Endpoint' });
    await user.clear(endpoint);
    await user.type(endpoint, 'https://new.example.com');
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
    await user.click(screen.getByRole('button', { name: 'Test connection' }));
    expect(await screen.findByText('It works')).toBeVisible();
    expect(screen.getByText('Reach the source')).toBeVisible();
    expect(screen.getByText('4 ms')).toBeVisible();
    expect(screen.getByText('Plain HTTP is not private.')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled();
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(fetch).toHaveBeenCalledWith(expect.stringContaining('/api/sources/bucket'), expect.objectContaining({
      method: 'PUT', body: expect.stringContaining('"test_id":"passed"')
    })));
  });

  it('shows failed checks and maps credential errors into the test area', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    let attempts = 0;
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = new URL(String(input)).pathname;
      if (path.endsWith('/api/sources') && (!init?.method || init.method === 'GET')) return json(list());
      if (path.endsWith('/api/sources/test') && attempts++ === 0) return json({ ok: false, checks: [{ name: 'reach', ok: true, latency_ms: 3 }, { name: 'sign_in', ok: false, detail: 'Wrong key.', latency_ms: 8 }], warnings: [] });
      return json({ error: 'Enter the credentials again.', code: 'credentials_required' }, 409);
    });
    render(SourcesSettings);
    await user.click(await screen.findByRole('button', { name: 'Edit Release bucket' }));
    await user.clear(screen.getByRole('textbox', { name: 'Endpoint' }));
    await user.type(screen.getByRole('textbox', { name: 'Endpoint' }), 'https://new.example.com');
    await user.click(screen.getByRole('button', { name: 'Test connection' }));
    expect(await screen.findByText('It does not work yet')).toBeVisible();
    expect(screen.getByText(/Wrong key/)).toBeVisible();
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
    await user.click(screen.getByRole('button', { name: 'Test connection' }));
    expect(await screen.findByRole('alert')).toHaveTextContent(/credentials again.*masked credentials/i);
  });

  it('keeps typed values on a 412 and offers a merge reload', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = new URL(String(input)).pathname;
      if (path.endsWith('/api/sources') && (!init?.method || init.method === 'GET')) return json(list());
      return json({ error: 'The sources changed elsewhere.', code: 'revision_changed' }, 412);
    });
    render(SourcesSettings);
    await user.click(await screen.findByRole('button', { name: 'Edit Team share' }));
    const name = screen.getByRole('textbox', { name: 'Name' });
    await user.clear(name);
    await user.type(name, 'Renamed team');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    expect(await screen.findByRole('alert')).toHaveTextContent(/changed elsewhere.*still here/i);
    expect(name).toHaveValue('Renamed team');
    expect(screen.getByRole('button', { name: 'Reload and keep my changes' })).toBeVisible();
  });

  it('asks what happens to the prompts of the queue on removal and keeps the dialog when the queue changed', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = new URL(String(input)).pathname;
      if (path.endsWith('/api/sources') && (!init?.method || init.method === 'GET')) return json(list());
      if (path.endsWith('/api/queue')) return json({ revision: 'q1', entries: [{ id: 'q', source: 'team' }] });
      if (init?.method === 'DELETE') return json({ error: 'The queue changed.', code: 'queue_changed', queue_revision: 'q2' }, 412);
      return json({});
    });
    render(SourcesSettings);
    await user.click(await screen.findByRole('button', { name: 'Edit Team share' }));
    await user.click(screen.getByRole('button', { name: 'Remove this source…' }));
    const dialog = await screen.findByRole('alertdialog', { name: 'Remove Team share?' });
    expect(within(dialog).getByRole('radio', { name: /Let them run/i })).toBeChecked();
    expect(within(dialog).getByRole('radio', { name: /Take them out/i })).toBeVisible();
    await user.click(within(dialog).getByRole('button', { name: 'Remove source' }));
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('queue changed');
    expect(dialog).toBeVisible();
  });

  it('asks before closing a dirty sheet, then returns focus to its opener', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    render(SourcesSettings);
    const opener = await screen.findByRole('button', { name: 'Edit Team share' });
    await user.click(opener);
    await user.type(screen.getByRole('textbox', { name: 'Name' }), ' changed');
    await fireEvent.keyDown(window, { key: 'Escape' });
    const dialog = screen.getByRole('alertdialog', { name: 'Discard what you typed?' });
    await user.click(within(dialog).getByRole('button', { name: 'Keep editing' }));
    expect(screen.getByRole('dialog', { name: 'Edit Team share' })).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Close' }));
    await user.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Discard' }));
    expect(opener).toHaveFocus();
  });
});
