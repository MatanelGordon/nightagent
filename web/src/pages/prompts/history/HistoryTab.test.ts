import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { tick } from 'svelte';
import { get } from 'svelte/store';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import NoticeHost from '../../../lib/notices/NoticeHost.svelte';
import { dismiss, notices } from '../../../lib/notices';
import HistoryTab from './HistoryTab.svelte';

const kept = [
  {
    run: '2026-12-22_2300', step: '1a-budget.md', chain: 'a', slug: 'budget', trigger: 'schedule', schedule: 'Nightly audit',
    source: '', rerun_of: null, status: 'done', attempts: 1, started: '2026-12-22T21:00:00Z', finished: '2026-12-22T21:02:00Z',
    run_finished: '2026-12-22T21:04:00Z', prompt: 'kept', removes_at: '2026-12-29T21:04:00Z', title: 'Check the budget', bytes: 47,
    report: 'ready', page: true, output: null,
    links: { answer: '/results/2026-12-22_2300/1a-budget.md', report: '/responses/2026-12-22_2300/1a-budget.html', page: '/pages/2026-12-22_2300/1a-budget.html' }
  },
  {
    run: '2026-12-22_2300', step: '2a-follow-up.md', chain: 'a', slug: 'follow-up', trigger: 'schedule', schedule: 'Nightly audit',
    source: 'team', rerun_of: null, status: 'failed', attempts: 2, started: '2026-12-22T21:02:00Z', finished: '2026-12-22T21:04:00Z',
    run_finished: '2026-12-22T21:04:00Z', prompt: 'kept', removes_at: '2026-12-29T21:04:00Z', title: 'Follow up', bytes: 31,
    report: '', page: false, output: null, links: {}
  },
  {
    run: '2026-12-21_2300', step: '1b-missing.md', chain: 'b', slug: 'missing', trigger: 'manual', schedule: '',
    source: '', rerun_of: null, status: 'skipped', attempts: 0, started: '', finished: '', run_finished: '2026-12-21T21:04:00Z',
    prompt: 'missing', removes_at: '2026-12-28T21:04:00Z', title: 'Missing copy', bytes: 0, report: '', page: false, output: null, links: {}
  }
];

const exact = '---\r\nmodel: sonnet\r\n---\r\n# Check the budget\r\n';

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
}

function list(items = kept, next = 'older') {
  return { items, next_cursor: next, keep_days: 7, kept_since: '2026-12-01T00:00:00Z' };
}

function detail() {
  return { ...kept[0], content: exact, utf8: true, too_large: false, digest: '1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef', options: { model: 'sonnet' }, issue: '' };
}

// refuseNames answers a Put back with a taken name as long as refused says so.
function refuseNames(refused: (body: { on_conflict: string; items: { name?: string }[] }) => boolean) {
  const normal = vi.mocked(fetch).getMockImplementation()!;
  vi.mocked(fetch).mockImplementation(async (input, init) => (
    String(input).endsWith('/api/history/enqueue') && refused(JSON.parse(String(init?.body)))
      ? json({ error: 'A waiting file already has this name.', code: 'name_taken', retryable: false }, 409)
      : normal(input, init)
  ));
}

describe('HistoryTab', () => {
  beforeEach(() => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    vi.setSystemTime(new Date('2026-12-23T21:04:00Z'));
    location.hash = '#prompts/history';
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input));
      if (url.pathname.endsWith('/api/history') && (!init?.method || init.method === 'GET')) return json(list());
      if (url.pathname.endsWith('/api/history/2026-12-22_2300/1a-budget.md')) return json(detail());
      if (url.pathname.endsWith('/api/history/enqueue')) return json({ items: [{ run: kept[0].run, step: kept[0].step, name: kept[0].step, source: '', renamed: false, edited: false }], failed: null });
      return json({ error: 'not found', code: 'not_found', retryable: false }, 404);
    }));
  });

  afterEach(() => {
    for (const notice of get(notices)) dismiss(notice.id);
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it('lists history, filters on the API, and appends the next page', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    render(HistoryTab);
    expect(await screen.findByRole('table', { name: 'Prompt history' })).toBeVisible();
    expect(screen.getAllByRole('link', { name: kept[0].run })[0]).toHaveAttribute('href', `#run/${kept[0].run}`);
    expect(screen.getAllByText('Nightly audit').length).toBeGreaterThan(0);
    expect(screen.getAllByText('team').length).toBeGreaterThan(0);
    expect(screen.getAllByText('goes in 6 days').length).toBeGreaterThan(0);
    const teamRow = screen.getByRole('checkbox', { name: `Select ${kept[1].step} from ${kept[1].run}` }).closest('tr')!;
    expect(teamRow.querySelector('.tab\\:hidden')?.textContent).toBe('Nightly audit · team');

    await user.type(screen.getByRole('searchbox', { name: 'Search prompt history' }), 'follow up{Enter}');
    await waitFor(() => expect(fetch).toHaveBeenCalledWith(expect.stringMatching(/history\?.*q=follow\+up/), expect.anything()));
    await user.click(screen.getByRole('button', { name: /^Failed/ }));
    await waitFor(() => expect(fetch).toHaveBeenCalledWith(expect.stringMatching(/status=failed/), expect.anything()));

    vi.mocked(fetch).mockResolvedValueOnce(json(list([{ ...kept[0], run: '2026-12-20_2300', step: '1c-old.md' }], '')));
    await user.click(screen.getByRole('button', { name: 'Show 50 more' }));
    expect(await screen.findByText('1c-old.md')).toBeVisible();
  });

  it('lists only one run from #prompts/history/<run> and links back to every run', async () => {
    render(HistoryTab, { params: { tab: 'history', run: kept[0].run } });
    await waitFor(() => expect(fetch).toHaveBeenCalledWith(expect.stringMatching(new RegExp(`history\\?.*run=${kept[0].run}`)), expect.anything()));
    expect(screen.getByRole('link', { name: 'Show every run' })).toHaveAttribute('href', '#prompts/history');
  });

  it('lists nothing, without breaking, when the reply has no items', async () => {
    vi.mocked(fetch).mockResolvedValueOnce(json({ keep_days: 7 }));
    render(HistoryTab);
    await waitFor(() => expect(screen.getByRole('region', { name: 'Prompt history' })).toHaveAttribute('aria-busy', 'false'));
    expect(screen.queryByRole('table', { name: 'Prompt history' })).toBeNull();
  });

  it.each([[1, '1 day'], [7, '7 days']])('says how long prompts are kept when there are none: %i', async (keep_days, text) => {
    vi.mocked(fetch).mockResolvedValueOnce(json({ items: [], keep_days }));
    render(HistoryTab);
    expect(await screen.findByText(`Prompts appear here after a run takes them, for ${text} (Settings › Folders & history).`)).toBeVisible();
  });

  it('hands selected kept steps from one run to the scheduler', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    const onschedule = vi.fn();
    render(HistoryTab, { props: { onschedule } });
    await screen.findByText(kept[0].step);
    await user.click(screen.getByRole('checkbox', { name: `Select ${kept[0].step} from ${kept[0].run}` }));
    await user.click(screen.getByRole('checkbox', { name: `Select ${kept[1].step} from ${kept[1].run}` }));
    await user.click(screen.getByRole('button', { name: 'Run again' }));
    expect(onschedule).toHaveBeenCalledWith({ run: kept[0].run, steps: [kept[0].step, kept[1].step] });
    expect(screen.getByRole('checkbox', { name: `Select ${kept[2].step} from ${kept[2].run}` })).toBeDisabled();
    expect(screen.getByText(/copy is missing/i)).toBeVisible();
  });

  it('opens route details with exact text, provenance, outcome, and download', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    render(HistoryTab, { props: { params: { run: kept[0].run, step: kept[0].step } } });
    const dialog = await screen.findByRole('dialog', { name: kept[0].step });
    await within(dialog).findByText('Original prompt');
    expect(within(dialog).getByText('Original prompt').nextElementSibling?.textContent).toBe(exact);
    expect(within(dialog).getByText('1234567890ab')).toBeVisible();
    expect(within(dialog).getByText('Ran from').nextElementSibling).toHaveTextContent(/^Nightly audit$/);
    expect(within(dialog).getByText(/Done/)).toBeVisible();
    expect(within(dialog).getByRole('link', { name: 'Download original' })).toHaveAttribute('href', expect.stringContaining('/api/history/2026-12-22_2300/1a-budget.md/raw'));
    expect(within(dialog).getByRole('link', { name: 'Answer' })).toHaveAttribute('href', kept[0].links.answer);
    await user.click(within(dialog).getByRole('button', { name: 'Close' }));
    expect(location.hash).toBe('#prompts/history');
  });

  it('distinguishes editing a kept prompt from running its archived bytes', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    const onschedule = vi.fn();
    render(HistoryTab, { props: { params: { run: kept[0].run, step: kept[0].step }, onschedule } });
    const dialog = await screen.findByRole('dialog', { name: kept[0].step });

    await user.click(await within(dialog).findByRole('button', { name: 'Edit, then run' }));
    expect(onschedule).toHaveBeenLastCalledWith({ run: kept[0].run, steps: [kept[0].step], content: exact });
    await user.click(within(dialog).getByRole('button', { name: 'Run again' }));
    expect(onschedule).toHaveBeenLastCalledWith({ run: kept[0].run, steps: [kept[0].step] });
  });

  it('ignores a late detail response after another prompt is opened', async () => {
    let releaseFirst!: (response: Response) => void;
    let releaseSecond!: (response: Response) => void;
    let signalFirst!: () => void;
    let signalSecond!: () => void;
    const firstStarted = new Promise<void>((resolve) => { signalFirst = resolve; });
    const secondStarted = new Promise<void>((resolve) => { signalSecond = resolve; });
    const firstResponse = new Promise<Response>((resolve) => { releaseFirst = resolve; });
    const secondResponse = new Promise<Response>((resolve) => { releaseSecond = resolve; });
    vi.mocked(fetch).mockImplementation(async (input) => {
      const url = new URL(String(input));
      if (url.pathname.endsWith('/api/history')) return json(list([kept[0], kept[1]], ''));
      if (url.pathname.endsWith(`/api/history/${kept[0].run}/${kept[0].step}`)) {
        signalFirst();
        return firstResponse;
      }
      if (url.pathname.endsWith(`/api/history/${kept[1].run}/${kept[1].step}`)) {
        signalSecond();
        return secondResponse;
      }
      return json({}, 404);
    });
    const view = render(HistoryTab, { props: { params: { run: kept[0].run, step: kept[0].step } } });
    await firstStarted;
    const firstDialog = await screen.findByRole('dialog', { name: kept[0].step });
    await view.rerender({ params: {} });
    await waitFor(() => expect(firstDialog).not.toBeInTheDocument());
    await view.rerender({ params: { run: kept[1].run, step: kept[1].step } });
    await secondStarted;

    releaseFirst(json(detail()));
    let signalTurn!: () => void;
    const nextTurn = new Promise<void>((resolve) => { signalTurn = resolve; });
    setTimeout(signalTurn, 0);
    await vi.advanceTimersByTimeAsync(0);
    await nextTurn;
    await tick();
    const secondDialog = screen.getByRole('dialog', { name: kept[1].step });
    expect(await within(secondDialog).findByText('Loading kept prompt…')).toBeVisible();
    expect(within(secondDialog).queryByText(exact)).toBeNull();

    releaseSecond(json({ ...detail(), ...kept[1], content: '# Follow up' }));
    expect(await within(secondDialog).findByText('# Follow up')).toBeVisible();
  });

  it('puts exact archived bytes back by omitting content and links the notice to Waiting', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    render(NoticeHost);
    render(HistoryTab);
    await screen.findByText(kept[0].step);
    await user.click(screen.getByRole('checkbox', { name: `Select ${kept[0].step} from ${kept[0].run}` }));
    await user.click(screen.getByRole('button', { name: 'Put back as a draft' }));
    await waitFor(() => expect(fetch).toHaveBeenCalledWith(expect.stringContaining('/api/history/enqueue'), expect.objectContaining({
      method: 'POST', body: JSON.stringify({ items: [{ run: kept[0].run, step: kept[0].step }], on_conflict: 'fail', draft: true })
    })));
    const notice = await within(screen.getByRole('region', { name: 'Notices' })).findByRole('status');
    expect(notice).toHaveTextContent(`${kept[0].step} is a draft. Nothing runs it until you choose when.`);
    expect(within(notice).getByRole('link', { name: 'Open Waiting' })).toHaveAttribute('href', '#prompts/waiting');
    expect(screen.queryByLabelText('Put back complete')).toBeNull();
  });

  it('shows a conflict with its buttons in the open details, and on the page once they are closed', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    refuseNames((body) => !body.items[0].name);
    render(HistoryTab, { props: { params: { run: kept[0].run, step: kept[0].step } } });
    const dialog = await screen.findByRole('dialog', { name: kept[0].step });
    await user.click(await within(dialog).findByRole('button', { name: 'Put back as a draft' }));
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('A waiting file already has this name.');
    expect(screen.getAllByRole('alert')).toHaveLength(1);

    await user.click(within(dialog).getByRole('button', { name: 'Close' }));
    expect(screen.getByRole('alert')).toHaveTextContent('A waiting file already has this name.');
    await user.type(screen.getByLabelText('Another name'), 'budget-2.md');
    await user.click(screen.getByRole('button', { name: 'Try this name' }));
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
    expect(JSON.parse(String(vi.mocked(fetch).mock.calls.at(-1)?.[1]?.body)).items).toEqual([
      { run: kept[0].run, step: kept[0].step, name: 'budget-2.md' }
    ]);
  });

  it('solves a conflict inside the details and leaves them open', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    refuseNames((body) => body.on_conflict === 'fail');
    render(HistoryTab, { props: { params: { run: kept[0].run, step: kept[0].step } } });
    const dialog = await screen.findByRole('dialog', { name: kept[0].step });
    await user.click(await within(dialog).findByRole('button', { name: 'Put back as a draft' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Use a free name' }));
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
    expect(dialog).toBeVisible();
  });

  it('does not carry a conflict over to the details of another prompt', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    refuseNames(() => true);
    const view = render(HistoryTab);
    await user.click(await screen.findByRole('checkbox', { name: `Select ${kept[1].step} from ${kept[1].run}` }));
    await user.click(screen.getByRole('button', { name: 'Put back as a draft' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('A waiting file already has this name.');
    await view.rerender({ params: { run: kept[0].run, step: kept[0].step } });
    const dialog = await screen.findByRole('dialog', { name: kept[0].step });
    await within(dialog).findByText('Original prompt');
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('keeps conflicts in place and retries with a server-chosen free name', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      const url = new URL(String(input));
      if (url.pathname.endsWith('/api/history') && (!init?.method || init.method === 'GET')) return json(list());
      if (url.pathname.endsWith('/api/history/enqueue') && JSON.parse(String(init?.body)).on_conflict === 'fail') {
        return json({ error: '1a-budget.md is already in the inbox', code: 'name_taken', retryable: false, fields: { 'items[0].name': 'taken' } }, 409);
      }
      return json({ items: [{ run: kept[0].run, step: kept[0].step, name: '1b-budget.md', source: '', renamed: true, edited: false }], failed: null });
    });
    render(HistoryTab);
    await screen.findByText(kept[0].step);
    await user.click(screen.getByRole('checkbox', { name: `Select ${kept[0].step} from ${kept[0].run}` }));
    await user.click(screen.getByRole('button', { name: 'Put back as a draft' }));
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('already in the inbox');
    await user.click(within(alert).getByRole('button', { name: 'Use a free name' }));
    await waitFor(() => expect(fetch).toHaveBeenLastCalledWith(expect.stringContaining('/api/history/enqueue'), expect.objectContaining({ body: expect.stringContaining('"on_conflict":"rename"') })));
  });

  it('reports a partial Put back and retries only the failed item', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    let posts = 0;
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      const url = new URL(String(input));
      if (url.pathname.endsWith('/api/history') && (!init?.method || init.method === 'GET')) return json(list());
      posts += 1;
      if (posts === 1) return json({
        items: [{ run: kept[0].run, step: kept[0].step, name: kept[0].step, source: '', renamed: false, edited: false }],
        failed: { index: 1, run: kept[1].run, step: kept[1].step, code: 'name_taken', error: `${kept[1].step} is already in the inbox`, fields: {} }
      });
      return json({ items: [{ run: kept[1].run, step: kept[1].step, name: '1b-follow-up.md', source: '', renamed: true, edited: false }], failed: null });
    });
    render(HistoryTab);
    await screen.findByText(kept[0].step);
    await user.click(screen.getByRole('checkbox', { name: `Select ${kept[0].step} from ${kept[0].run}` }));
    await user.click(screen.getByRole('checkbox', { name: `Select ${kept[1].step} from ${kept[1].run}` }));
    await user.click(screen.getByRole('button', { name: 'Put back as a draft' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('1 of 2 put back');
    await user.click(screen.getByRole('button', { name: 'Use a free name' }));
    await waitFor(() => {
      const body = JSON.parse(String(vi.mocked(fetch).mock.calls.at(-1)?.[1]?.body));
      expect(body.items).toEqual([{ run: kept[1].run, step: kept[1].step }]);
    });
  });

  it('retries the refused prompt and every prompt after it across later conflicts', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    const third = { ...kept[1], step: '3a-verify.md', title: 'Verify the result' };
    const chosen = [kept[0], kept[1], third];
    let posts = 0;
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      const url = new URL(String(input));
      if (url.pathname.endsWith('/api/history') && (!init?.method || init.method === 'GET')) return json(list(chosen, ''));
      posts += 1;
      const request = JSON.parse(String(init?.body)) as { items: Array<{ run: string; step: string; name?: string }> };
      if (posts === 1) return json({
        items: [{ run: chosen[0].run, step: chosen[0].step, name: chosen[0].step, source: '', renamed: false, edited: false }],
        failed: { index: 1, run: chosen[1].run, step: chosen[1].step, code: 'name_taken', error: `${chosen[1].step} is already waiting.`, fields: {} }
      });
      if (posts === 2) {
        expect(request.items.map(({ step }) => step)).toEqual([chosen[1].step, chosen[2].step]);
        return json({
          items: [{ run: chosen[1].run, step: chosen[1].step, name: '2b-follow-up.md', source: '', renamed: true, edited: false }],
          failed: { index: 1, run: chosen[2].run, step: chosen[2].step, code: 'name_taken', error: `${chosen[2].step} is already waiting.`, fields: {} }
        });
      }
      expect(request.items.map(({ step }) => step)).toEqual([chosen[2].step]);
      return json({ items: [{ run: chosen[2].run, step: chosen[2].step, name: '3b-verify.md', source: '', renamed: true, edited: false }], failed: null });
    });
    render(HistoryTab);
    for (const item of chosen) {
      await user.click(await screen.findByRole('checkbox', { name: `Select ${item.step} from ${item.run}` }));
    }

    await user.click(screen.getByRole('button', { name: 'Put back as a draft' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('1 of 3 put back');
    await user.click(screen.getByRole('button', { name: 'Use a free name' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('1 of 2 put back');
    await user.click(screen.getByRole('button', { name: 'Use a free name' }));

    await waitFor(() => expect(posts).toBe(3));
  });

  it('explains a retained route whose copy was removed and does not schedule it', async () => {
    const onschedule = vi.fn();
    vi.mocked(fetch).mockImplementation(async (input) => new URL(String(input)).pathname.endsWith('/api/history')
      ? json(list([], ''))
      : json({ error: 'The prompts of run old-run were removed 3 days after it ended (history.keep_days).', code: 'prompt_removed', retryable: false }, 410));
    render(HistoryTab, { props: { params: { run: 'old-run', step: '1a-old.md' }, onschedule } });
    const dialog = await screen.findByRole('dialog', { name: '1a-old.md' });
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('removed 3 days after it ended');
    expect(within(dialog).getByRole('button', { name: 'Run again' })).toBeDisabled();
    expect(within(dialog).getByRole('button', { name: 'Put back as a draft' })).toBeDisabled();
    expect(onschedule).not.toHaveBeenCalled();
  });
});
