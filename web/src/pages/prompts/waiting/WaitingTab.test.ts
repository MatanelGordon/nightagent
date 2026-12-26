import { render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { get } from 'svelte/store';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { dismiss, notices } from '../../../lib/notices';
import type { WaitingItem, WaitingList } from '../../../lib/queue';
import { noNextRun, type NextRun } from '../../../lib/runs/hours';
import WaitingTab from './WaitingTab.svelte';

const item = (name: string, more: Partial<WaitingItem> = {}): WaitingItem => ({
  name, bytes: 20, modified: '2026-12-22T21:00:00Z', title: `Title of ${name}`, issue: '', queued: false, runs: false, ...more
});
const list = (items: WaitingItem[], by_name = false): WaitingList => ({ source: '', by_name, items });
const planned: NextRun = { read: true, at: '2026-12-26T10:00:00Z', timezone: 'UTC', nightly: { ok: true } };
const noDays: NextRun = { read: true, at: '', timezone: 'UTC', nightly: { ok: false, code: 'no_days' } };
const draftLine = 'A file marked Draft waits in its source. Nothing runs it until you choose when.';

const row = (name: string) => within(screen.getByRole('button', { name: `Edit ${name}` }).closest('li')!);
const posts = () => vi.mocked(fetch).mock.calls.filter(([, init]) => init?.method === 'POST');

beforeEach(() => {
  location.hash = '#prompts/waiting';
  vi.stubGlobal('fetch', vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => init?.method === 'POST'
    ? Response.json({ id: '2026-12-25_1200' }, { status: 201 })
    : Response.json({ name: 'plan.md', content: '# Plan' })));
});
afterEach(() => {
  for (const notice of get(notices)) dismiss(notice.id);
  vi.unstubAllGlobals();
});

describe('WaitingTab', () => {
  it('says of every file whether and when it runs', async () => {
    const waiting = list([item('plan.md'), item('1a-plan.md', { runs: true }), item('copied.md', { queued: true })], true);
    const view = render(WaitingTab, { props: { waiting, next: planned } });
    expect(screen.getAllByText(draftLine)).toHaveLength(1);
    expect(row('plan.md').getByText('Draft')).toBeVisible();
    expect(row('1a-plan.md').getByText('Starts Sat 26 Dec 10:00 UTC')).toBeVisible();
    expect(row('copied.md').getByText('copy in the queue')).toBeVisible();
    expect(row('copied.md').queryByText('Draft')).toBeNull();

    await view.rerender({ next: noDays });
    expect(row('1a-plan.md').getByText('Nothing starts it')).toBeVisible();
    expect(row('plan.md').getByText('Draft')).toBeVisible();
  });

  it('distinguishes a blocked file from a draft', () => {
    const waiting = list([item('1a-plan.md', { blocked: true })], true);
    render(WaitingTab, { props: { waiting, next: planned } });
    expect(row('1a-plan.md').queryByText('Draft')).toBeNull();
    expect(row('1a-plan.md').getByText(/name fits.*skip/i)).toBeVisible();
  });

  it('formats byte sizes and counts one line in the singular', async () => {
    render(WaitingTab, { props: { waiting: list([item('plan.md', { bytes: 1 }), item('long.md', { bytes: 1234 })]) } });
    expect(row('plan.md').getByText(/^1 B ·/)).toBeVisible();
    expect(row('long.md').getByText(/^1\.2 KB ·/)).toBeVisible();
    await userEvent.setup().click(screen.getByRole('button', { name: 'Edit plan.md' }));
    expect(await screen.findByText('Markdown · 1 line')).toBeVisible();
  });

  it('refuses invalid timeout and retry options before saving', async () => {
    const user = userEvent.setup();
    render(WaitingTab, { props: { waiting: list([item('plan.md')]) } });
    await user.click(screen.getByRole('button', { name: 'Edit plan.md' }));
    const timeout = await screen.findByLabelText('Timeout');
    const retries = screen.getByLabelText('Max retries');
    const save = screen.getByRole('button', { name: 'Save' });
    await user.type(timeout, 'abc');
    await user.type(retries, '-5');
    expect(timeout).toHaveAttribute('aria-invalid', 'true');
    expect(retries).toHaveAttribute('aria-invalid', 'true');
    expect(timeout).toHaveAccessibleDescription('Timeout must be a positive duration, such as 25m or 1h15m.');
    expect(retries).toHaveAccessibleDescription('Max retries must be zero or a positive whole number.');
    expect(save).toBeDisabled();
    expect(vi.mocked(fetch).mock.calls.some(([, init]) => init?.method === 'PUT')).toBe(false);
    await user.clear(timeout);
    await user.type(timeout, '1h30m');
    expect(save).toBeDisabled();
    await user.clear(retries);
    await user.type(retries, '0');
    expect(save).toBeEnabled();
  });

  it('preserves valid YAML options when editing only the body', async () => {
    const user = userEvent.setup();
    const content = '---\ntimeout: !!str 1h\nmax_retries: !!int 0\n---\n# Plan';
    vi.mocked(fetch).mockImplementation(async (_input, init) => init?.method === 'PUT'
      ? Response.json({ ok: true })
      : Response.json({ name: 'plan.md', content }));
    render(WaitingTab, { props: { waiting: list([item('plan.md')]) } });
    await user.click(screen.getByRole('button', { name: 'Edit plan.md' }));
    await user.type(await screen.findByLabelText('Prompt text'), ' more');
    const save = screen.getByRole('button', { name: 'Save' });
    expect(save).toBeEnabled();
    await user.click(save);
    await screen.findByText('Prompt saved.');
    const put = vi.mocked(fetch).mock.calls.find(([, init]) => init?.method === 'PUT');
    expect(JSON.parse(String(put?.[1]?.body)).content).toBe(content + ' more');
  });

  it('shows a server refusal under the option field and keeps the edit', async () => {
    const user = userEvent.setup();
    vi.mocked(fetch).mockImplementation(async (_input, init) => init?.method === 'PUT'
      ? Response.json({ code: 'invalid_prompt', error: 'Timeout is invalid.', fields: { timeout: 'Timeout is invalid.' } }, { status: 422 })
      : Response.json({ name: 'plan.md', content: '# Plan' }));
    render(WaitingTab, { props: { waiting: list([item('plan.md')]) } });
    await user.click(screen.getByRole('button', { name: 'Edit plan.md' }));
    const timeout = await screen.findByLabelText('Timeout');
    await user.type(timeout, '999999999999h');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    expect(await screen.findByText('Timeout is invalid.')).toHaveClass('text-bad');
    expect(timeout).toHaveAttribute('aria-invalid', 'true');
    expect(timeout).toHaveValue('999999999999h');
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
    await user.clear(timeout);
    await user.type(timeout, '1h');
    expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled();
  });

  it('runs one file by itself and goes to its run', async () => {
    const user = userEvent.setup();
    render(WaitingTab, { props: { waiting: { ...list([item('plan.md')]), source: 'lab' }, source: 'lab', next: noDays } });
    await user.click(row('plan.md').getByRole('button', { name: 'Run now' }));
    await waitFor(() => expect(location.hash).toBe('#run/2026-12-25_1200'));
    expect(String(posts()[0][0])).toMatch(/\/api\/runs$/);
    expect(JSON.parse(String(posts()[0][1]?.body))).toEqual({ source: 'lab', file: 'plan.md' });
    expect(get(notices)).toEqual([]);
  });

  it('says so when that run waits behind another one', async () => {
    vi.mocked(fetch).mockResolvedValue(Response.json({ id: '2026-12-25_1200', behind: '2026-12-25_1000' }, { status: 201 }));
    render(WaitingTab, { props: { waiting: list([item('plan.md')]), next: planned } });
    await userEvent.setup().click(row('plan.md').getByRole('button', { name: 'Run now' }));
    await waitFor(() => expect(get(notices)[0]).toMatchObject({ tone: 'info', text: 'This run starts after 2026-12-25_1000 finishes.' }));
    expect(location.hash).toBe('#run/2026-12-25_1200');
  });

  it('stays and says what to do when the run cannot start', async () => {
    vi.mocked(fetch).mockResolvedValue(Response.json({ error: 'fork/exec: no such file', code: 'start_failed' }, { status: 500 }));
    render(WaitingTab, { props: { waiting: list([item('plan.md')]), next: planned } });
    await userEvent.setup().click(row('plan.md').getByRole('button', { name: 'Run now' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('The run could not start. The Activity page has the details.');
    expect(location.hash).toBe('#prompts/waiting');
    expect(row('plan.md').getByRole('button', { name: 'Run now' })).toBeEnabled();
  });

  it('asks before Run now drops unsaved text, and starts nothing until then', async () => {
    const user = userEvent.setup();
    vi.mocked(fetch).mockImplementation(async (_input, init) => init?.method === 'POST'
      ? Response.json({ error: 'busy', code: 'start_busy' }, { status: 409 })
      : Response.json({ name: 'plan.md', content: '# Plan' }));
    render(WaitingTab, { props: { waiting: list([item('plan.md')]), next: planned } });
    await user.click(screen.getByRole('button', { name: 'Edit plan.md' }));
    await user.type(await screen.findByRole('textbox', { name: 'Prompt text' }), ' more');
    await user.click(row('plan.md').getByRole('button', { name: 'Run now' }));
    expect(screen.getByRole('alertdialog', { name: 'Discard unsaved prompt changes?' })).toBeVisible();
    expect(posts()).toHaveLength(0);
    await user.click(screen.getByRole('button', { name: 'Discard and leave' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('NightAgent is still collecting prompts. Try again in a moment.');
    expect(posts()).toHaveLength(1);
    // What was discarded is not shown on as if it had been saved.
    expect(screen.queryByRole('textbox', { name: 'Prompt text' })).toBeNull();
  });

  it('disables Run now and explains a state fault', () => {
    const next = { ...noDays, nightly: { ok: false, code: 'fault' as const } };
    render(WaitingTab, { props: { waiting: list([item('plan.md')]), next } });
    expect(row('plan.md').getByRole('button', { name: 'Run now' })).toBeDisabled();
    expect(screen.getByText(/Restart it/)).toBeVisible();
  });

  it('offers no Run now for a file that cannot run', () => {
    render(WaitingTab, { props: { waiting: list([item('broken.md', { issue: 'The front matter is not valid.' })]), next: planned } });
    expect(row('broken.md').queryByRole('button', { name: 'Run now' })).toBeNull();
    expect(row('broken.md').getByRole('button', { name: 'Add to the queue…' })).toBeVisible();
  });

  it.each([
    ['no weekday', noDays, 'No weekday is chosen for the working hours.'],
    ['a status that was never read', noNextRun, 'The working hours could not be read.']
  ])('does not add files by name while no working hours come: %s', (_name, next, reason) => {
    render(WaitingTab, { props: { waiting: list([item('plan.md')], true), next } });
    const button = screen.getByRole('button', { name: 'Add all by name' });
    expect(button).toBeDisabled();
    expect(button).toHaveAccessibleDescription(reason);
  });

  it('adds files by name when working hours come', () => {
    render(WaitingTab, { props: { waiting: list([item('1a-plan.md', { runs: true })], true), next: planned } });
    const button = screen.getByRole('button', { name: 'Add all by name' });
    expect(button).toBeEnabled();
    expect(button).not.toHaveAccessibleDescription();
  });
});
