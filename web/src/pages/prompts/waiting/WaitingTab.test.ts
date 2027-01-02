import { render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { get } from 'svelte/store';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { dismiss, notices } from '../../../lib/notices';
import type { WaitingItem, WaitingList } from '../../../lib/queue';
import { noNextRun, type NextRun } from '../../../lib/runs/hours';
import { posts } from '../../../lib/uilog/test-posts';
import WaitingTab from './WaitingTab.svelte';

const item = (name: string, more: Partial<WaitingItem> = {}): WaitingItem => ({
  name, bytes: 20, modified: '2026-12-22T21:00:00Z', title: `Title of ${name}`, issue: '', queued: false, runs: false, ...more
});
const list = (items: WaitingItem[], by_name = false): WaitingList => ({ source: '', by_name, items });
const planned: NextRun = { read: true, at: '2026-12-26T10:00:00Z', timezone: 'UTC', nightly: { ok: true } };
const noDays: NextRun = { read: true, at: '', timezone: 'UTC', nightly: { ok: false, code: 'no_days' } };
const draftLine = 'Drafts are prompts that are not queued. Pick one to edit, queue or run.';

const row = (name: string) => within(screen.getByRole('button', { name: `Edit ${name}` }).closest('li')!);
const editor = () => within(screen.getByRole('region', { name: 'plan.md' }));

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
    // Every row of this tab is a draft: the row does not say so again.
    expect(row('plan.md').queryByText('Draft')).toBeNull();
    expect(row('plan.md').getByRole('button', { name: 'Edit plan.md' })).toBeVisible();
    expect(row('1a-plan.md').getByText('Starts Sat 26 Dec 10:00 UTC')).toBeVisible();
    expect(row('copied.md').getByText('copy in the queue')).toBeVisible();
    expect(row('copied.md').queryByText('Draft')).toBeNull();

    await view.rerender({ next: noDays });
    expect(row('1a-plan.md').getByText('Nothing starts it')).toBeVisible();
    expect(row('plan.md').queryByText('Draft')).toBeNull();
  });

  it('draws the rules under a row and under the editor header as wide as their text, not wider', async () => {
    render(WaitingTab, { props: { waiting: list([item('plan.md')]), name: 'plan.md' } });
    const header = (await screen.findByRole('heading', { name: 'plan.md' })).closest('header')!;
    for (const ruled of [screen.getByRole('button', { name: 'Edit plan.md' }).closest('li')!, header]) {
      // The rule is inset by what the text is inset by, at each width.
      expect(ruled).not.toHaveClass('border-b');
      expect(ruled).toHaveClass('px-4', 'after:inset-x-4', 'tab:px-6', 'tab:after:inset-x-6', 'after:border-b');
    }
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
    expect(await screen.findByText('1 line')).toBeVisible();
  });

  it('uses configured defaults and constrained options', async () => {
    vi.mocked(fetch).mockImplementation(async (input) => {
      if (String(input).endsWith('/settings')) return Response.json({ values: { harness: { model: 'default-model', workdir: '/srv/work', timeout: '2h' }, budget: { max_retries: 3 } } });
      if (String(input).endsWith('/models')) return Response.json({ items: [{ fields: { model: 'other-model' } }] });
      return Response.json({ name: 'plan.md', content: '# Plan' });
    });
    const user = userEvent.setup();
    render(WaitingTab, { props: { waiting: list([item('plan.md')]) } });
    await user.click(screen.getByRole('button', { name: 'Edit plan.md' }));
    await user.click(await screen.findByText('Options'));
    expect(await screen.findByRole('option', { name: 'Default (default-model)' })).toBeVisible();
    expect(screen.getByRole('combobox', { name: 'Model' })).toHaveValue('');
    expect(screen.getByRole('option', { name: 'other-model' })).toBeVisible();
    expect(screen.getByLabelText('Working folder')).toHaveAttribute('placeholder', '/srv/work');
    expect(screen.getByRole('spinbutton', { name: 'Timeout' })).toBeVisible();
    expect(screen.getByRole('combobox', { name: 'Timeout unit' })).toBeVisible();
    expect(screen.getByRole('spinbutton', { name: 'Max retries' })).toHaveAttribute('min', '0');
  });

  it('says when the defaults cannot be read', async () => {
    vi.mocked(fetch).mockImplementation(async (input) => String(input).endsWith('/settings')
      ? Response.json({ error: 'down' }, { status: 500 }) : Response.json({ name: 'plan.md', content: '# Plan', items: [] }));
    const user = userEvent.setup();
    render(WaitingTab, { props: { waiting: list([item('plan.md')]) } });
    await user.click(screen.getByRole('button', { name: 'Edit plan.md' }));
    await user.click(await screen.findByText('Options'));
    expect(await screen.findByText(/^The defaults could not be read\./)).toBeVisible();
  });

  it('opens a draft at the next click when the first read failed', async () => {
    let reads = 0;
    vi.mocked(fetch).mockImplementation(async (input) => !String(input).includes('plan.md') ? Response.json({ items: [] })
      : ++reads === 1 ? Response.json({ error: 'The share is busy.' }, { status: 503 }) : Response.json({ name: 'plan.md', content: '# Plan' }));
    const user = userEvent.setup();
    const props = { waiting: list([item('plan.md')]), name: '' };
    const view = render(WaitingTab, { props: { ...props, onselect: (name: string) => void view.rerender({ name }) } });
    await user.click(screen.getByRole('button', { name: 'Edit plan.md' }));
    expect(await screen.findByText('The share is busy.')).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Edit plan.md' }));
    expect(await screen.findByLabelText('Prompt text')).toHaveValue('# Plan');
  });

  it('refuses invalid timeout and retry options before saving', async () => {
    const user = userEvent.setup();
    render(WaitingTab, { props: { waiting: list([item('plan.md')]) } });
    await user.click(screen.getByRole('button', { name: 'Edit plan.md' }));
    await user.click(await screen.findByText('Options'));
    const timeout = await screen.findByLabelText('Timeout');
    const retries = screen.getByLabelText('Max retries');
    const save = screen.getByRole('button', { name: 'Save' });
    await user.type(timeout, '-1');
    await user.type(retries, '-5');
    expect(timeout).toHaveAttribute('aria-invalid', 'true');
    expect(retries).toHaveAttribute('aria-invalid', 'true');
    expect(timeout).toHaveAccessibleDescription('Timeout must be a positive duration, such as 25m or 1h15m.');
    expect(retries).toHaveAccessibleDescription('Max retries must be zero or a positive whole number.');
    expect(save).toBeDisabled();
    expect(vi.mocked(fetch).mock.calls.some(([, init]) => init?.method === 'PUT')).toBe(false);
    await user.clear(timeout);
    await user.type(timeout, '90');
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
    // The result is a message box, not a line that moves the page.
    await waitFor(() => expect(get(notices).some((notice) => notice.tone === 'success' && notice.text === 'Prompt saved.')).toBe(true));
    expect(screen.queryByText('Prompt saved.')).toBeNull();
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
    await user.click(await screen.findByText('Options'));
    const timeout = await screen.findByLabelText('Timeout');
    await user.type(timeout, '999999999999');
    await user.selectOptions(screen.getByLabelText('Timeout unit'), 'h');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    expect(await screen.findByText('Timeout is invalid.')).toHaveClass('text-bad');
    expect(timeout).toHaveAttribute('aria-invalid', 'true');
    expect(timeout).toHaveValue(999999999999);
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
    await user.clear(timeout);
    await user.type(timeout, '1');
    expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled();
  });

  it('uses danger styling and keeps the prompt on Enter in the delete dialog', async () => {
    const user = userEvent.setup();
    render(WaitingTab, { props: { waiting: list([item('plan.md')]) } });
    await user.click(screen.getByRole('button', { name: 'Edit plan.md' }));
    const button = await screen.findByRole('button', { name: 'Delete' });
    expect(button).toHaveClass('btn-danger');
    await user.click(button);
    const dialog = within(screen.getByRole('alertdialog'));
    expect(dialog.getByRole('button', { name: 'Delete' })).toHaveClass('btn-danger');
    expect(dialog.getByRole('button', { name: 'Keep draft' })).toHaveFocus();
    await user.keyboard('{Enter}');
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(vi.mocked(fetch).mock.calls.some(([, init]) => init?.method === 'DELETE')).toBe(false);
  });

  it('runs one file by itself and goes to its run', async () => {
    const user = userEvent.setup();
    render(WaitingTab, { props: { waiting: { ...list([item('plan.md')]), source: 'lab' }, source: 'lab', next: noDays } });
    await user.click(await screen.findByRole('button', { name: 'Edit plan.md' }));
    expect(row('plan.md').queryByRole('button', { name: 'Run now' })).toBeNull();
    await user.click(editor().getByRole('button', { name: 'Run now' }));
    await waitFor(() => expect(location.hash).toBe('#run/2026-12-25_1200'));
    expect(String(posts()[0][0])).toMatch(/\/api\/runs$/);
    expect(JSON.parse(String(posts()[0][1]?.body))).toEqual({ source: 'lab', file: 'plan.md' });
    expect(get(notices)).toEqual([]);
  });

  it('says so when that run waits behind another one', async () => {
    vi.mocked(fetch).mockImplementation(async (_input, init) => init?.method === 'POST' ? Response.json({ id: '2026-12-25_1200', behind: '2026-12-25_1000' }, { status: 201 }) : Response.json({ name: 'plan.md', content: '# Plan' }));
    render(WaitingTab, { props: { waiting: list([item('plan.md')]), next: planned } });
    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: 'Edit plan.md' }));
    await user.click(await screen.findByRole('button', { name: 'Run now' }));
    await waitFor(() => expect(get(notices)[0]).toMatchObject({ tone: 'info', text: 'This run starts after 2026-12-25_1000 finishes.' }));
    expect(location.hash).toBe('#run/2026-12-25_1200');
  });

  it('stays and says what to do when the run cannot start', async () => {
    vi.mocked(fetch).mockImplementation(async (_input, init) => init?.method === 'POST' ? Response.json({ error: 'fork/exec: no such file', code: 'start_failed' }, { status: 500 }) : Response.json({ name: 'plan.md', content: '# Plan' }));
    render(WaitingTab, { props: { waiting: list([item('plan.md')]), next: planned } });
    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: 'Edit plan.md' }));
    await user.click(await screen.findByRole('button', { name: 'Run now' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('The run could not start. The Activity page has the details.');
    expect(location.hash).toBe('#prompts/waiting');
    await user.click(screen.getByRole('button', { name: 'Edit plan.md' }));
    expect(await screen.findByRole('button', { name: 'Run now' })).toBeEnabled();
  });

  it('asks before Run now drops unsaved text, and starts nothing until then', async () => {
    const user = userEvent.setup();
    vi.mocked(fetch).mockImplementation(async (_input, init) => init?.method === 'POST'
      ? Response.json({ error: 'busy', code: 'start_busy' }, { status: 409 })
      : Response.json({ name: 'plan.md', content: '# Plan' }));
    render(WaitingTab, { props: { waiting: list([item('plan.md')]), next: planned } });
    await user.click(screen.getByRole('button', { name: 'Edit plan.md' }));
    await user.type(await screen.findByRole('textbox', { name: 'Prompt text' }), ' more');
    await user.click(editor().getByRole('button', { name: 'Run now' }));
    expect(screen.getByRole('alertdialog', { name: 'Discard unsaved prompt changes?' })).toBeVisible();
    expect(posts()).toHaveLength(0);
    await user.click(screen.getByRole('button', { name: 'Discard and leave' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('NightAgent is still collecting prompts. Try again in a moment.');
    expect(posts()).toHaveLength(1);
    // What was discarded is not shown on as if it had been saved.
    expect(screen.queryByRole('textbox', { name: 'Prompt text' })).toBeNull();
  });

  it('disables Run now and explains a state fault', async () => {
    const next = { ...noDays, nightly: { ok: false, code: 'fault' as const } };
    render(WaitingTab, { props: { waiting: list([item('plan.md')]), next } });
    await userEvent.setup().click(screen.getByRole('button', { name: 'Edit plan.md' }));
    expect(await screen.findByRole('button', { name: 'Run now' })).toBeDisabled();
    expect(screen.getByText(/Restart it/)).toBeVisible();
  });

  it('offers no Run now for a file that cannot run', async () => {
    render(WaitingTab, { props: { waiting: list([item('broken.md', { issue: 'The front matter is not valid.' })]), next: planned } });
    vi.mocked(fetch).mockImplementation(async () => Response.json({ name: 'broken.md', content: '# Broken' }));
    await userEvent.setup().click(screen.getByRole('button', { name: 'Edit broken.md' }));
    expect(await screen.findByRole('button', { name: 'Add to the queue…' })).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Run now' })).toBeNull();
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

  it('keeps a readable width for the heading beside the button on a phone', () => {
    render(WaitingTab, { props: { waiting: list([item('plan.md')], true), next: noDays } });
    // The heading and its sentence wrap above the button and its reason before they get narrower than 16rem.
    expect(screen.getByRole('heading', { name: 'Drafts' }).parentElement).toHaveClass('basis-64');
    // As in Queue: the tab already shows the name, so the heading is for screen readers only.
    expect(screen.getByRole('heading', { name: 'Drafts' })).toHaveClass('sr-only');
  });

  it('adds files by name when working hours come', () => {
    render(WaitingTab, { props: { waiting: list([item('1a-plan.md', { runs: true })], true), next: planned } });
    const button = screen.getByRole('button', { name: 'Add all by name' });
    expect(button).toBeEnabled();
    expect(button).not.toHaveAccessibleDescription();
  });
});
