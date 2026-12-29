import { render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { get } from 'svelte/store';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import NoticeHost from '../../../lib/notices/NoticeHost.svelte';
import { dismiss, notices } from '../../../lib/notices';
import type { Source } from '../../../lib/sources';
import { posts } from '../../../lib/uilog/test-posts';
import ByPrompt from './ByPrompt.svelte';

const row = (step: string, source: string) => ({
  run: 'r1', step, chain: 'a', slug: step, trigger: 'schedule', schedule: '', source, rerun_of: null, status: 'done', attempts: 1,
  started: '2026-12-22T21:00:00Z', finished: '2026-12-22T21:02:00Z', run_finished: '2026-12-22T21:04:00Z', prompt: 'kept',
  removes_at: null, title: `Title ${step}`, bytes: 47, report: '', page: false, output: null, links: {}
});
const items = [row('share.md', ''), row('lab.md', 'lab'), row('old.md', 'gone')];
const source = (id: string, name: string): Source => ({
  id, kind: 'folder', name, enabled: true, priority: 50, schedule_by_name: false, snapshot: 'move', read_only: false, timeout: '30s',
  fields: {}, builtin: id === 'default', environment: {}, status: { health: 'ok', publishing: 0, copies_waiting: 0 }
});
const sources = [source('default', 'Inbox'), source('lab', 'Lab')];
let refusal: { status: number; code: string; error: string } | null = null;
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
const sent = () => posts().map(([, init]) => JSON.parse(String(init?.body)).items);

beforeEach(() => {
  refusal = null;
  location.hash = '#runs/prompts';
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input));
    if (url.pathname === '/api/history') return json({ items, next_cursor: '', keep_days: 7, kept_since: '' });
    if (url.pathname === '/api/history/enqueue') {
      const asked = JSON.parse(String(init?.body)).items;
      if (refusal && asked[0].source === undefined) return json(refusal, refusal.status);
      return json({ items: asked.map((value: { run: string; step: string; source?: string }) => ({ ...value, name: value.step, source: value.source ?? items.find((item) => item.step === value.step)!.source })), failed: null });
    }
    return json({ ...items[1], content: 'x', utf8: true, too_large: false, digest: '1234567890abcdef', options: {}, issue: '' });
  }));
});
afterEach(() => {
  for (const notice of get(notices)) dismiss(notice.id);
  vi.unstubAllGlobals();
});

describe('History with several sources', () => {
  it('filters by source from a list when the sources are more than the chips of one row', async () => {
    const user = userEvent.setup();
    // The choices are the sources of the prompts that were kept: six of them here.
    const kept = [...items, row('a.md', 'a'), row('b.md', 'b'), row('c.md', 'c')];
    vi.stubGlobal('fetch', vi.fn(async () => json({ items: kept, next_cursor: '', keep_days: 7, kept_since: '' })));
    render(ByPrompt, { props: { sources } });
    const list = await screen.findByRole('combobox', { name: 'Filter by where it came from' });
    expect(screen.queryByRole('group', { name: 'Filter by where it came from' })).toBeNull();
    await user.selectOptions(list, 'Lab');
    expect(location.hash).toBe('#runs/prompts?source=lab');
    expect(screen.queryByText('share.md')).toBeNull();
    expect(screen.getByText('lab.md')).toBeVisible();
  });

  it('names the source of every prompt and filters the ones shown', async () => {
    const user = userEvent.setup();
    const view = render(ByPrompt, { props: { sources } });
    const filter = () => screen.getByRole('group', { name: 'Filter by where it came from' });
    await screen.findByRole('group', { name: 'Filter by where it came from' });
    const line = (step: string) => screen.getByText(step).closest('tr')!;
    expect(line('share.md')).toHaveTextContent('Inbox');
    expect(line('lab.md')).toHaveTextContent('Lab');
    expect(line('old.md')).toHaveTextContent('gone (removed)');
    await user.click(within(filter()).getByRole('button', { name: 'Lab' }));
    expect(location.hash).toBe('#runs/prompts?source=lab');
    expect(screen.queryByText('share.md')).toBeNull();
    expect(line('lab.md')).toBeVisible();
    await user.click(within(filter()).getByRole('button', { name: 'Inbox' }));
    expect(location.hash).toBe('#runs/prompts?source=inbox');
    expect(line('share.md')).toBeVisible();
    // With a tick the actions stand where the filters were, so only the address can filter now.
    await user.click(screen.getByRole('checkbox', { name: 'Select share.md from r1' }));
    expect(screen.queryByRole('group', { name: 'Filter by where it came from' })).toBeNull();
    await view.rerender({ sources, params: { view: 'prompts', source: 'lab' } });
    expect(screen.queryByText('share.md')).toBeNull();
    expect(line('lab.md')).toBeVisible();
    // A hidden prompt must not run again or be put back.
    expect(screen.queryByRole('region', { name: 'Selected prompt actions' })).toBeNull();
    await user.click(within(filter()).getByRole('button', { name: 'From anywhere' }));
    expect(line('share.md')).toBeVisible();
    expect(screen.getByRole('checkbox', { name: 'Select share.md from r1' })).not.toBeChecked();
  });

  it('keeps the source filter when a search finds nothing', async () => {
    const user = userEvent.setup();
    const normal = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input, init) => new URL(String(input)).searchParams.get('q')
      ? json({ items: [], next_cursor: '', keep_days: 7, kept_since: '' })
      : normal(input, init));
    render(ByPrompt, { props: { sources } });
    await user.type(await screen.findByRole('searchbox', { name: 'Search prompts' }), 'nothing');
    expect(await screen.findByText('No matching prompts')).toBeVisible();
    expect(within(screen.getByRole('group', { name: 'Filter by where it came from' })).getByRole('button', { name: 'Lab' })).toBeVisible();
    expect(screen.getByRole('button', { name: 'Clear search' })).toBeVisible();
  });

  it('says when a filter finds nothing among the loaded prompts and offers to load more', async () => {
    const user = userEvent.setup();
    vi.mocked(fetch).mockImplementation(async (input) => new URL(String(input)).searchParams.get('cursor')
      ? json({ items: [items[1]], next_cursor: '', keep_days: 7, kept_since: '' })
      : json({ items: [items[0], items[2]], next_cursor: 'older', keep_days: 7, kept_since: '' }));
    render(ByPrompt, { props: { sources, params: { view: 'prompts', source: 'lab' } } });
    expect(await screen.findByText('None among the 2 prompts loaded')).toBeVisible();
    expect(screen.queryByText('No matching prompts')).toBeNull();
    expect(screen.getByRole('searchbox', { name: 'Search prompts' })).toHaveAttribute('placeholder', 'Run, prompt, schedule or share…');
    await user.click(screen.getByRole('button', { name: 'Show 50 more' }));
    expect(await screen.findByText('lab.md')).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Show 50 more' })).toBeNull();
  });

  it('puts a prompt back into its own source and links there', async () => {
    const user = userEvent.setup();
    render(NoticeHost);
    render(ByPrompt, { props: { sources } });
    await user.click(await screen.findByRole('checkbox', { name: 'Select lab.md from r1' }));
    await user.click(screen.getByRole('button', { name: 'Put back as a draft' }));
    const notice = await within(screen.getByRole('region', { name: 'Notices' })).findByRole('status');
    expect(sent()).toEqual([[{ run: 'r1', step: 'lab.md' }]]);
    expect(notice).toHaveTextContent('lab.md is a draft. Nothing runs it until you choose when.');
    expect(within(notice).getByRole('link', { name: 'Open Lab' })).toHaveAttribute('href', '#prompts/waiting/lab');
  });

  it.each([
    ['with several sources', sources, 'Lab'],
    ['with only the Inbox', [], 'lab']
  ])('separates the source from what started the run in the details %s', async (_when, known, text) => {
    render(ByPrompt, { props: { sources: known, params: { run: 'r1', step: 'lab.md' } } });
    const dialog = await screen.findByRole('dialog', { name: 'lab.md' });
    expect((await within(dialog).findByText('Trigger')).nextElementSibling?.textContent).toBe('Queued');
    expect(within(dialog).getByText('From').nextElementSibling?.textContent).toBe(text);
  });

  it.each([['source_gone', 409], ['source_unavailable', 503]])('offers the share when the source answers %s', async (code, status) => {
    const user = userEvent.setup();
    refusal = { status, code, error: 'This source cannot take it now.' };
    render(ByPrompt, { props: { sources } });
    await user.click(await screen.findByRole('checkbox', { name: 'Select lab.md from r1' }));
    await user.click(screen.getByRole('button', { name: 'Put back as a draft' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('This source cannot take it now.');
    await user.click(screen.getByRole('button', { name: 'Save it in Drafts instead' }));
    await waitFor(() => expect(sent()[1]).toEqual([{ run: 'r1', step: 'lab.md', source: '' }]));
  });

  it('asks the source first, also when only the share is known, and never sends a prompt to the share unasked', async () => {
    const user = userEvent.setup();
    refusal = { status: 409, code: 'source_gone', error: 'This source is no longer available for waiting files.' };
    render(ByPrompt);
    await user.click(await screen.findByRole('checkbox', { name: 'Select lab.md from r1' }));
    await user.click(screen.getByRole('button', { name: 'Put back as a draft' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('no longer available');
    expect(sent()).toEqual([[{ run: 'r1', step: 'lab.md' }]]);
    await user.click(screen.getByRole('button', { name: 'Save it in Drafts instead' }));
    await waitFor(() => expect(sent()[1]).toEqual([{ run: 'r1', step: 'lab.md', source: '' }]));
  });

  it('does not offer the share for a prompt of the share that cannot be reached', async () => {
    const user = userEvent.setup();
    refusal = { status: 503, code: 'source_unavailable', error: 'This source cannot be reached now.' };
    render(ByPrompt, { props: { sources } });
    await user.click(await screen.findByRole('checkbox', { name: 'Select share.md from r1' }));
    await user.click(screen.getByRole('button', { name: 'Put back as a draft' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('cannot be reached now');
    expect(screen.queryByRole('button', { name: /in Drafts instead/ })).toBeNull();
  });

  it('says for each source which prompts are drafts there', async () => {
    const user = userEvent.setup();
    render(NoticeHost);
    render(ByPrompt, { props: { sources } });
    await user.click(await screen.findByRole('checkbox', { name: 'Select share.md from r1' }));
    await user.click(screen.getByRole('checkbox', { name: 'Select lab.md from r1' }));
    await user.click(screen.getByRole('button', { name: 'Put back as a draft' }));
    const shown = await within(screen.getByRole('region', { name: 'Notices' })).findAllByRole('status');
    expect(shown).toHaveLength(2);
    expect(shown.some((notice) => notice.textContent?.includes('share.md is a draft.'))).toBe(true);
    expect(shown.some((notice) => notice.textContent?.includes('lab.md is a draft.'))).toBe(true);
    expect(screen.getByRole('link', { name: 'Open Inbox' })).toHaveAttribute('href', '#prompts/waiting');
    expect(screen.getByRole('link', { name: 'Open Lab' })).toHaveAttribute('href', '#prompts/waiting/lab');
  });

  it('has no source filter with only the share', async () => {
    render(ByPrompt);
    expect(await screen.findByText('lab.md')).toBeVisible();
    expect(screen.queryByRole('group', { name: 'Filter by where it came from' })).toBeNull();
  });
});
