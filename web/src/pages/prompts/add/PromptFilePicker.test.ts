import { render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Source } from '../../../lib/sources';
import PromptFilePicker from './PromptFilePicker.svelte';

const source = (id: string, name: string, fields: Record<string, unknown> = {}): Source => ({
  id, kind: fields.bucket ? 's3' : 'folder', name, enabled: true, priority: 50, schedule_by_name: false,
  snapshot: 'move', read_only: false, timeout: '30s', fields, builtin: id === 'default', environment: {},
  status: { health: 'ok', publishing: 0, copies_waiting: 0 }
});
const sources = [
  source('default', 'Inbox', { path: '/var/lib/nightagent', inbox: 'inbox' }),
  source('lab', 'Lab share', { path: '/mnt/lab', inbox: 'prompts' }),
  source('team', 'Team bucket', { bucket: 'night', prefix: 'team', inbox: 'prompts' })
];
const item = (name: string, title: string) => ({ name, title, bytes: 42, modified: '2026-12-24T10:00:00Z', issue: '', queued: false });
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });

afterEach(() => vi.unstubAllGlobals());

describe('PromptFilePicker', () => {
  it('keeps device files separate and shows an uploaded file before it is submitted', async () => {
    const user = userEvent.setup();
    vi.stubGlobal('fetch', vi.fn(async () => json({ source: '', by_name: false, items: [item('waiting.md', 'Inbox work')] })));
    render(PromptFilePicker, { props: { sources } });

    expect(screen.getByRole('button', { name: 'From this device' })).toHaveAttribute('aria-pressed', 'true');
    expect(screen.queryByText('Lab share')).not.toBeInTheDocument();
    expect(await screen.findByRole('heading', { name: 'In the inbox' })).toBeVisible();
    expect(screen.getByRole('option', { name: /waiting\.md/ })).toBeVisible();

    await user.upload(screen.getByLabelText('Choose a Markdown file'), new File(['# Device title\nMore'], 'device.md', { type: 'text/markdown' }));
    expect(screen.getByText('device.md')).toBeVisible();
    expect(screen.getByText(/bytes · # Device title/)).toBeVisible();
    expect(screen.getByRole('button', { name: 'Choose another file' })).toBeVisible();
  });

  it('previews the first line of a file dropped on the Queue tab', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => json({ source: '', by_name: false, items: [] })));
    const initialFile = new File(['# Arrived from Queue\nMore'], 'queued-drop.md', { type: 'text/markdown' });

    render(PromptFilePicker, { props: { sources, initialFile } });

    expect(await screen.findByText(/bytes · # Arrived from Queue/)).toBeVisible();
  });

  it('reads enabled shares concurrently, searches every group, and keeps source with the choice', async () => {
    const user = userEvent.setup();
    const pending = new Map<string, (response: Response) => void>();
    const fetcher = vi.fn((input: RequestInfo | URL) => {
      const url = new URL(String(input));
      const id = url.searchParams.get('source') ?? '';
      return new Promise<Response>((resolve) => pending.set(id, resolve));
    });
    vi.stubGlobal('fetch', fetcher);
    const onwaiting = vi.fn();
    render(PromptFilePicker, { props: { sources, selectedSource: 'team', selectedFile: 'same.md', onwaiting } });

    await waitFor(() => expect([...pending.keys()].sort()).toEqual(['', 'lab', 'team']));
    expect(screen.getByRole('button', { name: 'From a share or bucket' })).toHaveAttribute('aria-pressed', 'true');
    pending.get('')!(json({ source: '', by_name: false, items: [] }));
    pending.get('lab')!(json({ source: 'lab', by_name: false, items: [item('same.md', 'Quarterly plan')] }));
    pending.get('team')!(json({ source: 'team', by_name: false, items: [item('same.md', 'Forecast details')] }));

    const search = await screen.findByRole('searchbox', { name: 'Search shared files' });
    expect(screen.getByRole('heading', { name: 'Lab share' })).toBeVisible();
    expect(screen.getByText('/mnt/lab/prompts')).toBeVisible();
    expect(screen.getByText('s3://night/team/prompts')).toBeVisible();
    await user.type(search, 'forecast');
    expect(screen.queryByRole('heading', { name: 'Lab share' })).not.toBeInTheDocument();
    const team = screen.getByRole('group', { name: 'Team bucket' });
    await user.click(within(team).getByRole('option', { name: /same\.md/ }));
    expect(onwaiting).toHaveBeenCalledWith(expect.objectContaining({ name: 'same.md' }), 'team');
  });

  it('shows one source failure without holding up another source', async () => {
    const user = userEvent.setup();
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
      const id = new URL(String(input)).searchParams.get('source') ?? '';
      if (id === 'lab') return json({ error: 'unavailable', code: 'source_unavailable' }, 503);
      return json({ source: id, by_name: false, items: id === 'team' ? [item('ready.md', 'Ready now')] : [] });
    }));
    render(PromptFilePicker, { props: { sources } });
    await user.click(screen.getByRole('button', { name: 'From a share or bucket' }));

    expect(await screen.findByRole('option', { name: /ready\.md/ })).toBeVisible();
    expect(screen.getByText('Lab share cannot be reached now.')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeVisible();
  });
});
