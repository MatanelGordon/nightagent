import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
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
    const view = render(PromptFilePicker, { props: { sources } });

    expect(within(screen.getByRole('group', { name: 'Prompt source' })).getByRole('button', { name: 'Write' })).toHaveAttribute('aria-pressed', 'true');
    expect(screen.queryByText('Lab share')).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Drafts/Shares' }));
    expect(await screen.findByRole('heading', { name: 'Drafts' })).toBeVisible();
    expect(within(screen.getByRole('group', { name: 'Drafts' })).getByRole('option', { name: /waiting\.md/ })).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Upload' }));
    expect(screen.getByText('NightAgent copies it to its own machine, never to a share or bucket.')).toBeVisible();
    expect(screen.queryByRole('option', { name: /waiting\.md/ })).not.toBeInTheDocument();

    const input = screen.getByLabelText('Choose a Markdown file');
    await user.upload(input, new File(['# Device title\nMore'], 'device.md', { type: 'text/markdown' }));
    expect(input).toHaveValue('');
    await view.rerender({
      sources, device: { name: 'device.md', bytes: 19, title: 'Device title' }
    });
    expect(screen.getByText('device.md')).toBeVisible();
    expect(screen.getByText('19 B · Device title')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Change' })).toBeVisible();
  });

  it('collapses a chosen draft to one row until Change is pressed', async () => {
    const user = userEvent.setup();
    const onclear = vi.fn();
    vi.stubGlobal('fetch', vi.fn(async () => json({ source: '', by_name: false, items: [item('chosen.md', 'First line'), item('other.md', 'Other prompt')] })));
    render(PromptFilePicker, { props: { selectedFile: 'chosen.md', onclear } });
    const row = await screen.findByRole('group', { name: 'Chosen prompt' });
    expect(row).toHaveTextContent('chosen.md');
    expect(await within(row).findByText('42 B · First line')).toBeVisible();
    expect(screen.queryByRole('option')).not.toBeInTheDocument();
    await user.click(within(row).getByRole('button', { name: 'Change' }));
    expect(onclear).toHaveBeenCalledOnce();
  });

  it('shows the device choice supplied by Add a prompt', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => json({ source: '', by_name: false, items: [] })));

    const view = render(PromptFilePicker, { props: {
      sources, device: { name: 'queued-drop.md', bytes: 25, title: 'Arrived from Queue' }
    } });

    expect(screen.getByText('25 B · Arrived from Queue')).toBeVisible();
    await view.rerender({ device: { name: 'tiny.md', bytes: 1, title: 'Tiny' } });
    expect(screen.getByText('1 B · Tiny')).toBeVisible();
  });

  it('takes a dropped device file even while shared files are shown', async () => {
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
      const id = new URL(String(input)).searchParams.get('source') ?? '';
      return json({ source: id, by_name: false, items: [] });
    }));
    const onupload = vi.fn();
    render(PromptFilePicker, { props: { sources, onupload } });
    await userEvent.setup().click(screen.getByRole('button', { name: 'Drafts/Shares' }));

    const section = screen.getByRole('heading', { name: 'The prompt' }).closest('section');
    if (!section) throw new Error('The file section was not found.');
    const file = new File(['# Dropped'], 'dropped.md', { type: 'text/markdown' });
    await fireEvent.drop(section, { dataTransfer: { files: [file] } });

    expect(screen.getByRole('button', { name: 'Upload' })).toHaveAttribute('aria-pressed', 'true');
    expect(onupload).toHaveBeenCalledWith(file);
  });

  it('does not flash an Inbox read and does not read an Inbox that is switched off', async () => {
    let finish!: (response: Response) => void;
    vi.stubGlobal('fetch', vi.fn(() => new Promise<Response>((resolve) => { finish = resolve; })));
    const view = render(PromptFilePicker, { props: { sources: [] } });
    expect(screen.queryByText('Reading the Inbox…')).not.toBeInTheDocument();
    finish(json({ source: '', by_name: false, items: [] }));
    await waitFor(() => expect(fetch).toHaveBeenCalledOnce());
    view.unmount();

    const disabled = [{ ...sources[0], enabled: false }, sources[1]];
    vi.mocked(fetch).mockClear();
    vi.mocked(fetch).mockImplementation(async (input) => {
      const id = new URL(String(input)).searchParams.get('source') ?? '';
      return id ? json({ source: id, by_name: false, items: [] }) : json({ error: 'off' }, 503);
    });
    render(PromptFilePicker, { props: { sources: disabled } });
    await waitFor(() => expect(fetch).toHaveBeenCalledOnce());
    expect(new URL(String(vi.mocked(fetch).mock.calls[0][0])).searchParams.get('source')).toBe('lab');
    expect(screen.queryByText(/Inbox could not be read/)).not.toBeInTheDocument();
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
    render(PromptFilePicker, { props: { sources, onwaiting } });

    await waitFor(() => expect([...pending.keys()].sort()).toEqual(['', 'lab', 'team']));
    await user.click(screen.getByRole('button', { name: 'Drafts/Shares' }));
    expect(screen.getByRole('button', { name: 'Drafts/Shares' })).toHaveAttribute('aria-pressed', 'true');
    pending.get('')!(json({ source: '', by_name: false, items: [] }));
    pending.get('lab')!(json({ source: 'lab', by_name: false, items: [item('same.md', 'Quarterly plan')] }));
    pending.get('team')!(json({ source: 'team', by_name: false, items: [item('same.md', 'Forecast details')] }));

    const search = await screen.findByRole('searchbox', { name: 'Search prompts' });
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
    await user.click(screen.getByRole('button', { name: 'Drafts/Shares' }));

    expect(await screen.findByRole('option', { name: /ready\.md/ })).toBeVisible();
    expect(screen.getByText('Lab share cannot be reached now.')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeVisible();
  });
});
