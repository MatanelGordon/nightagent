import { render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { get } from 'svelte/store';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { elapsed } from '../../lib/format';
import { dismiss, notices } from '../../lib/notices';
import { runAgainHash } from '../run/presentation';
import { takeEditedText } from './edited-text';
import RunsPage from './RunsPage.svelte';
import source from './RunsPage.svelte?raw';

const step = (name: string, status = 'done') => ({
  name, chain: 'a', slug: name, status, attempts: 1, failures: 0, waits: 0, started: '2026-12-21T22:39:04Z', finished: '2026-12-21T22:45:52Z',
  next: '0001-01-01T00:00:00Z', events: [], report: 'ready', page: false, options: {}
});
const run = (id: string, names: string[], more = {}) => ({
  id, started: '2026-12-21T22:39:02Z', finished: '2026-12-21T22:46:00Z', stop: '0001-01-01T00:00:00Z', cutoff: '0001-01-01T00:00:00Z', paused: false,
  steps: names.map((name) => step(name)), ...more
});
const one = run('2026-12-21_2239', ['review.md']);
const seven = run('2026-12-20_2200', ['test-prompt.md', 'b.md', 'c.md', 'd.md', 'e.md', 'f.md', 'g.md'], { started: '2026-12-20T22:00:00Z' });
const failed = { ...run('2026-12-19_2200', ['broken.md', 'after.md'], { started: '2026-12-19T22:00:00Z' }), steps: [step('broken.md', 'failed'), step('after.md', 'skipped')] };
const removed = run('2026-12-01_2200', ['old.md'], { started: '2026-12-01T22:00:00Z', archive: { state: 'removed', at: '2026-12-08T22:00:00Z', keep_days: 7 } });

const kept = {
  run: one.id, step: 'review.md', chain: 'a', slug: 'review', trigger: 'manual', schedule: '', source: '', rerun_of: null, status: 'done', attempts: 1,
  started: '2026-12-21T22:39:00Z', finished: '2026-12-21T22:40:00Z', run_finished: '2026-12-21T22:40:00Z', prompt: 'kept', removes_at: '2026-12-28T22:40:00Z',
  title: 'Review', bytes: 8, report: '', page: false, output: null, links: {}, content: '# Review', utf8: true, too_large: false, digest: '1234567890abcdef', options: {}, issue: ''
};

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
}

// What By run reads: the list of runs and the status.
function api(runs: unknown[] = [one, seven, failed, removed]) {
  return vi.fn(async (input: RequestInfo | URL) => String(input).includes('/api/status')
    ? json({ runs: [], timezone: 'UTC', healthy: true })
    : json({ items: runs, next_cursor: null }));
}

// What By prompt reads itself.
function stubHistory() {
  const calls = vi.fn(async (input: RequestInfo | URL) => {
    const url = new URL(String(input));
    if (url.pathname.endsWith('/api/sources')) return json({ items: [] });
    if (url.pathname.endsWith('/api/history')) return json({ items: [kept], next_cursor: '', keep_days: 7, kept_since: '2026-12-01T00:00:00Z' });
    if (url.pathname.endsWith(`/api/history/${kept.run}/${kept.step}`)) return json(kept);
    return json({});
  });
  vi.stubGlobal('fetch', calls);
  return calls;
}

const show = (hash: string, fetcher = api()) => {
  window.location.hash = hash;
  return render(RunsPage, { fetcher, poll: false });
};
const table = () => screen.findByRole('table', { name: 'Runs' });
const view = (name: string) => within(screen.getByRole('group', { name: 'Runs view' })).getByRole('button', { name });

afterEach(() => {
  for (const notice of get(notices)) dismiss(notice.id);
  window.location.hash = '';
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe('Runs, by run', () => {
  it('leads each row with the names of its prompts, with the id of the run under them', async () => {
    show('#runs');
    expect(within(await table()).getAllByRole('columnheader').map((header) => header.textContent)).toEqual(['Prompts', 'Started', 'Duration', 'Steps', 'Trigger', 'Status', 'Actions']);
    expect(screen.getByRole('heading', { name: 'Runs' })).toBeInTheDocument();
    const single = screen.getByRole('link', { name: 'review.md' });
    expect(single).toHaveAttribute('href', `#run/${one.id}`);
    expect(single.closest('td')).toHaveTextContent(one.id);
    const many = screen.getByRole('link', { name: 'test-prompt.md +6' });
    expect(many).toHaveAttribute('href', `#run/${seven.id}`);
    // The names that +6 stands for are one hover away.
    expect(many).toHaveAttribute('title', 'test-prompt.md, b.md, c.md, d.md, e.md, f.md, g.md');
    expect(screen.queryByRole('link', { name: one.id })).toBeNull();
  });

  it('opens the run from anywhere on its row', async () => {
    show('#runs');
    const link = within(await table()).getByRole('link', { name: 'review.md' });
    // The link covers its row; what the row offers besides stands above it.
    expect(link.closest('tr')).toHaveClass('relative');
    expect(link).toHaveClass('after:absolute', 'after:inset-0');
    expect(within(link.closest('tr')!).getByRole('button', { name: 'Run again' }).closest('.z-10')).not.toBeNull();
  });

  it('keeps Run again on one line, and lets the names give way on a phone', async () => {
    show('#runs');
    const link = within(await table()).getByRole('link', { name: 'review.md' });
    expect(within(link.closest('tr')!).getByRole('button', { name: 'Run again' }).closest('td')).toHaveClass('min-[360px]:whitespace-nowrap');
    expect(link.closest('td')).toHaveClass('min-[360px]:max-desk:w-full', 'min-[360px]:max-desk:max-w-0');
    expect(link.firstElementChild).toHaveClass('truncate');
  });

  it('says how long the run took in the line under the name, which a narrow window shows', async () => {
    show('#runs', api([one, run('2026-12-18_2200', ['later.md'], { started: '0001-01-01T00:00:00Z' }), run('2026-12-17_2200', ['nightly.md'], { started: '2026-12-17T22:00:00Z', trigger: 'schedule', schedule: 'weekly_dependency_audit_full' })]));
    const line = (name: string) => screen.getByRole('link', { name }).closest('td')!.querySelector('.desk\\:hidden')!;
    await table();
    expect(line('review.md').textContent).toContain(` · ${elapsed(one.started, one.finished)} · `);
    // A run without a duration has no gap in its line.
    expect(line('later.md').textContent).not.toMatch(/· —|·\s*·/);
    // A time, a duration and a trigger stay whole; only a long schedule name without a space breaks inside its cell.
    const facts = [...line('nightly.md').querySelector('[data-run-facts]')!.children];
    for (const fact of facts.slice(0, -1)) expect(fact).toHaveClass('whitespace-pre');
    expect(facts.at(-1)).toHaveClass('min-w-0', '[overflow-wrap:anywhere]');
    expect(facts.at(-1)).toHaveTextContent('weekly_dependency_audit_full');
  });

  it('cuts only the file name short, never the count of the other prompts', async () => {
    show('#runs');
    const many = within(await table()).getByRole('link', { name: 'test-prompt.md +6' });
    const [name, count] = many.children;
    expect(name).toHaveTextContent('test-prompt.md');
    expect(name).toHaveClass('truncate');
    expect(count.textContent).toBe(' +6');
    expect(count).toHaveClass('flex-none', 'whitespace-pre');
    expect(many).not.toHaveClass('truncate');
    // One prompt has no count.
    expect(within(await table()).getByRole('link', { name: 'review.md' }).children).toHaveLength(1);
  });

  it('has nothing in its toolbar but the switch and the filters', async () => {
    const { container } = show('#runs');
    await table();
    expect(screen.queryByText('Newest first')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Run now' })).toBeNull();
    expect(container.querySelector('[data-run-actions]')).toBeNull();
    expect(source).not.toContain('RunNow');
  });

  it('sends an empty list to Prompts and offers no Run now', async () => {
    show('#runs', api([]));
    expect(await screen.findByText('No runs yet')).toBeVisible();
    expect(screen.getByRole('link', { name: 'Open Prompts' })).toHaveAttribute('href', '#prompts');
    expect(screen.queryByRole('button', { name: 'Run now' })).toBeNull();
  });

  it('keeps its filter in the address', async () => {
    const user = userEvent.setup();
    show('#runs?filter=failed');
    await table();
    expect(screen.getByRole('button', { name: /Failed/ })).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getAllByRole('row')).toHaveLength(2);
    expect(screen.getByRole('link', { name: 'broken.md +1' })).toBeVisible();

    await user.click(screen.getByRole('button', { name: /All/ }));
    await waitFor(() => expect(window.location.hash).toBe('#runs'));
    expect(screen.getAllByRole('row')).toHaveLength(5);
    await user.click(screen.getByRole('button', { name: /This week/ }));
    await waitFor(() => expect(window.location.hash).toBe('#runs?filter=week'));
  });

  it('names the id of a run without prompts once', async () => {
    const bare = run('2026-12-18_2200', [], { started: '2026-12-18T22:00:00Z' });
    show('#runs', api([bare]));
    const row = within(await table()).getByRole('link', { name: 'No prompts' }).closest('tr')!;
    expect(within(row).getAllByText(bare.id)).toHaveLength(1);
  });

  it('runs a row again with the menu of the run page, never through a file-choosing screen', async () => {
    const user = userEvent.setup();
    show('#runs');
    const row = within(await table()).getByRole('link', { name: 'broken.md +1' }).closest('tr')!;
    expect(within(row).queryByRole('link', { name: 'Run again' })).toBeNull();
    await user.click(within(row).getByRole('button', { name: 'Run again' }));
    const menu = within(row).getByRole('menu', { name: 'Run again' });
    expect(within(menu).getAllByRole('menuitem').map((item) => item.textContent)).toEqual(['All prompts', 'Failed and skipped', 'Choose…']);
    await user.click(within(menu).getByRole('menuitem', { name: 'Failed and skipped' }));
    // history/<run>/<steps> opens Add a prompt at its second step, with these prompts as the files.
    expect(window.location.hash).toBe(runAgainHash(failed, failed.steps));
  });

  it('leads Choose… to the prompts of that run, by prompt', async () => {
    const user = userEvent.setup();
    stubHistory();
    show('#runs');
    const row = within(await table()).getByRole('link', { name: 'review.md' }).closest('tr')!;
    await user.click(within(row).getByRole('button', { name: 'Run again' }));
    await user.click(within(row).getByRole('menuitem', { name: 'Choose…' }));
    expect(window.location.hash).toBe(`#runs/prompts?in=${one.id}`);
  });

  it('keeps the reason of a run whose prompts were removed', async () => {
    show('#runs');
    const row = within(await table()).getByRole('link', { name: 'old.md' }).closest('tr')!;
    const button = within(row).getByRole('button', { name: 'Run again' });
    expect(button).toBeDisabled();
    expect(button).toHaveAttribute('title', 'Prompts removed after 7 days.');
    expect(row).toHaveTextContent('Prompts removed after 7 days.');
  });
});

describe('Runs, by prompt', () => {
  it('switches between the two views and writes the view into the address', async () => {
    const user = userEvent.setup();
    const history = stubHistory();
    const runs = api();
    show('#runs', runs);
    await table();
    expect(view('By run')).toHaveAttribute('aria-pressed', 'true');
    expect(history).not.toHaveBeenCalled();

    await user.click(view('By prompt'));
    await waitFor(() => expect(window.location.hash).toBe('#runs/prompts'));
    expect(view('By prompt')).toHaveAttribute('aria-pressed', 'true');
    expect(await screen.findByRole('checkbox', { name: `Select ${kept.step} from ${kept.run}` })).toBeVisible();
    expect(screen.queryByRole('table', { name: 'Runs' })).toBeNull();
    expect(screen.queryByRole('group', { name: 'Filter runs' })).toBeNull();

    await user.click(view('By run'));
    await waitFor(() => expect(window.location.hash).toBe('#runs'));
    expect(await table()).toBeVisible();
  });

  it('opens at By prompt without reading the list of runs', async () => {
    stubHistory();
    const runs = api();
    show('#runs/prompts', runs);
    expect(await screen.findByRole('checkbox', { name: `Select ${kept.step} from ${kept.run}` })).toBeVisible();
    expect(view('By prompt')).toHaveAttribute('aria-pressed', 'true');
    expect(runs).not.toHaveBeenCalled();
  });

  it('leads Run again to Add a prompt on the Prompts page', async () => {
    const user = userEvent.setup();
    stubHistory();
    show('#runs/prompts');
    await user.click(await screen.findByRole('checkbox', { name: `Select ${kept.step} from ${kept.run}` }));
    await user.click(screen.getByRole('button', { name: 'Run again' }));
    const expected = runAgainHash({ id: kept.run }, [{ name: kept.step }]);
    await waitFor(() => expect(window.location.hash).toBe(expected));
    expect(takeEditedText(expected)).toBeNull();
  });

  it('opens the details of the prompt its address names and hands the text to edit to the Prompts page', async () => {
    const user = userEvent.setup();
    stubHistory();
    show(`#runs/prompts/${kept.run}/${kept.step}`);
    const dialog = await screen.findByRole('dialog', { name: kept.step });
    await user.click(await within(dialog).findByRole('button', { name: 'Edit, then run' }));
    const expected = runAgainHash({ id: kept.run }, [{ name: kept.step }]);
    await waitFor(() => expect(window.location.hash).toBe(expected));
    // Once, and only for the address it was kept for.
    expect(takeEditedText('#prompts/add/history/other/a.md')).toBeNull();
    expect(takeEditedText(expected)).toBeNull();
  });

  it('keeps the text to edit for its address', async () => {
    const user = userEvent.setup();
    stubHistory();
    show(`#runs/prompts/${kept.run}/${kept.step}`);
    await user.click(await within(await screen.findByRole('dialog', { name: kept.step })).findByRole('button', { name: 'Edit, then run' }));
    expect(takeEditedText(runAgainHash({ id: kept.run }, [{ name: kept.step }]))).toBe('# Review');
  });
});
