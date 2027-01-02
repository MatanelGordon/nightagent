import { render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import ByPrompt from './ByPrompt.svelte';
import { json, kept, list, stubHistory } from './fixtures';

describe('the list of By prompt', () => {
  beforeEach(() => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    vi.setSystemTime(new Date('2026-12-23T21:04:00Z'));
    location.hash = '#runs/prompts';
    stubHistory();
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  const box = (entry: { step: string; run: string }) => screen.getByRole('checkbox', { name: `Select ${entry.step} from ${entry.run}` });

  it('lists the prompts that ran, searches while typing, and appends the next page', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    render(ByPrompt, { params: { view: 'prompts' } });
    expect(await screen.findByRole('table', { name: 'Prompts that ran' })).toBeVisible();
    expect(screen.getAllByRole('columnheader').map((header) => header.textContent)).toEqual(['Select all', 'Prompt', 'Run', 'Status', 'Trigger', 'From', 'Retention']);
    expect(screen.getAllByRole('link', { name: kept[0].run })[0]).toHaveAttribute('href', `#run/${kept[0].run}`);
    expect(screen.getAllByText('Nightly audit').length).toBeGreaterThan(0);
    expect(screen.getAllByText('team').length).toBeGreaterThan(0);
    expect(screen.getAllByText('Deleted in 6 days').length).toBeGreaterThan(0);
    const teamRow = box(kept[1]).closest('tr')!;
    expect(teamRow.querySelector('.tab\\:hidden')?.textContent).toBe('Schedule · Nightly audit · team');
    // The Retention column is hidden on a phone: the line under it says when the copy is deleted.
    expect([...teamRow.querySelectorAll('.tab\\:hidden')].map((line) => line.textContent)).toContain('Deleted in 6 days');
    expect(within(box(kept[2]).closest('tr')!).getAllByText('Run now').length).toBeGreaterThan(0);

    expect(screen.queryByRole('button', { name: 'Search' })).toBeNull();
    await user.type(screen.getByRole('searchbox', { name: 'Search prompts' }), 'follow up');
    await vi.advanceTimersByTimeAsync(150);
    expect(fetch).toHaveBeenCalledWith(expect.stringMatching(/history\?.*q=follow\+up/), expect.anything());
    await user.click(screen.getByRole('button', { name: /^Failed/ }));
    await waitFor(() => expect(fetch).toHaveBeenCalledWith(expect.stringMatching(/status=failed/), expect.anything()));

    vi.mocked(fetch).mockResolvedValueOnce(json(list([{ ...kept[0], run: '2026-12-20_2300', step: '1c-old.md' }], '')));
    await user.click(screen.getByRole('button', { name: 'Show 50 more' }));
    expect(await screen.findByText('1c-old.md')).toBeVisible();
  });

  it('neither searches nor writes the address when the person leaves within the typing pause', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    render(ByPrompt, { params: { view: 'prompts' } });
    await user.type(await screen.findByRole('searchbox', { name: 'Search prompts' }), 'b');
    // A page whose code is still loading keeps this view mounted for a moment.
    history.replaceState(null, '', '#settings');
    await vi.advanceTimersByTimeAsync(400);
    expect(location.hash).toBe('#settings');
    expect(fetch).not.toHaveBeenCalledWith(expect.stringMatching(/q=b/), expect.anything());
  });

  it('drops the answer of an earlier search that arrives late', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    let releaseSlow!: (response: Response) => void;
    const slow = new Promise<Response>((resolve) => { releaseSlow = resolve; });
    vi.mocked(fetch).mockImplementation(async (input) => {
      const q = new URL(String(input)).searchParams.get('q');
      return q === 'b' ? slow : json(list(q === 'bu' ? [kept[1]] : kept, ''));
    });
    render(ByPrompt);
    const field = await screen.findByRole('searchbox', { name: 'Search prompts' });
    await user.type(field, 'b');
    await waitFor(() => expect(fetch).toHaveBeenCalledWith(expect.stringMatching(/q=b$/), expect.anything()));
    await user.type(field, 'u');
    await waitFor(() => expect(screen.queryByText(kept[0].step)).toBeNull());
    releaseSlow(json(list([kept[0]], '')));
    await vi.advanceTimersByTimeAsync(50);
    expect(screen.queryByText(kept[0].step)).toBeNull();
    expect(screen.getByText(kept[1].step)).toBeVisible();
  });

  it('writes the search and the filters into the address and reads them from it', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    const view = render(ByPrompt, { params: { view: 'prompts' } });
    const entries = history.length;
    await user.type(await screen.findByRole('searchbox', { name: 'Search prompts' }), 'follow up');
    await waitFor(() => expect(location.hash).toBe('#runs/prompts?q=follow%20up'));
    // Typing replaces the entry; a filter adds one.
    expect(history.length).toBe(entries);
    await user.click(screen.getByRole('button', { name: /^Failed/ }));
    expect(location.hash).toBe('#runs/prompts?q=follow%20up&status=failed');
    expect(history.length).toBe(entries + 1);
    view.unmount();

    vi.mocked(fetch).mockClear();
    render(ByPrompt, { params: { view: 'prompts', q: 'follow up', status: 'failed', source: 'team', in: kept[0].run } });
    await waitFor(() => expect(fetch).toHaveBeenCalledWith(expect.stringMatching(/history\?.*run=2026-12-22_2300&q=follow\+up&status=failed/), expect.anything()));
    expect(await screen.findByRole('searchbox', { name: 'Search prompts' })).toHaveValue('follow up');
    expect(screen.getByRole('button', { name: /^Failed/ })).toHaveAttribute('aria-pressed', 'true');
    expect(within(screen.getByRole('group', { name: 'Filter by where it came from' })).getByRole('button', { name: 'team' })).toHaveAttribute('aria-pressed', 'true');
    expect(await screen.findByText(kept[1].step)).toBeVisible();
    expect(screen.queryByText(kept[0].step)).toBeNull();
  });

  it('keeps the filters when a search finds nothing and offers to clear it', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    vi.mocked(fetch).mockImplementation(async (input) => json(list(new URL(String(input)).searchParams.get('q') ? [] : kept, '')));
    render(ByPrompt, { params: { view: 'prompts', q: 'nothing', status: 'done' } });
    expect(await screen.findByText('No matching prompts')).toBeVisible();
    expect(screen.getByRole('group', { name: 'Filter by status' })).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Clear search' }));
    expect(await screen.findByText(kept[0].step)).toBeVisible();
    expect(location.hash).toBe('#runs/prompts');
    expect(screen.getByRole('searchbox', { name: 'Search prompts' })).toHaveValue('');
    expect(screen.getByRole('button', { name: 'All' })).toHaveAttribute('aria-pressed', 'true');
  });

  it('selects the rows shown from the header and puts the actions where the filters were', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    render(ByPrompt);
    await screen.findByText(kept[0].step);
    const all = screen.getByRole<HTMLInputElement>('checkbox', { name: 'Select all' });
    await user.click(all);
    const bar = screen.getByRole('region', { name: 'Selected prompt actions' });
    expect(bar).toHaveTextContent('2 selected');
    expect(bar).not.toHaveClass('fixed');
    expect(bar.compareDocumentPosition(screen.getByRole('table')) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(screen.queryByRole('searchbox')).toBeNull();
    expect(screen.queryByRole('group', { name: 'Filter by status' })).toBeNull();
    expect(all).toBeChecked();
    // A prompt without its copy cannot be selected.
    expect(box(kept[2])).not.toBeChecked();

    await user.click(box(kept[1]));
    expect(bar).toHaveTextContent('1 selected');
    expect(all).not.toBeChecked();
    expect(all.indeterminate).toBe(true);
    await user.click(all);
    expect(bar).toHaveTextContent('2 selected');
    await user.click(all);
    expect(screen.queryByRole('region', { name: 'Selected prompt actions' })).toBeNull();
    expect(screen.getByRole('searchbox', { name: 'Search prompts' })).toBeVisible();
  });

  it('keeps a tick on its row while the list is read again and drops it when a filter hides the row', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    const view = render(ByPrompt);
    await screen.findByText(kept[0].step);
    await user.click(box(kept[0]));
    await view.rerender({ params: { view: 'prompts', status: 'done' } });
    await waitFor(() => expect(fetch).toHaveBeenCalledWith(expect.stringMatching(/status=done/), expect.anything()));
    await waitFor(() => expect(screen.getByRole('region', { name: 'By prompt' })).toHaveAttribute('aria-busy', 'false'));
    expect(box(kept[0])).toBeChecked();

    vi.mocked(fetch).mockResolvedValueOnce(json(list([kept[1]], '')));
    await view.rerender({ params: { view: 'prompts', status: 'failed' } });
    await waitFor(() => expect(screen.queryByText(kept[0].step)).toBeNull());
    expect(screen.queryByRole('region', { name: 'Selected prompt actions' })).toBeNull();
    await view.rerender({ params: { view: 'prompts' } });
    await screen.findByText(kept[0].step);
    expect(box(kept[0])).not.toBeChecked();
  });

  it('lists only one run from #runs/prompts?in=<run> and links back to every run', async () => {
    render(ByPrompt, { params: { view: 'prompts', in: kept[0].run, status: 'failed' } });
    await waitFor(() => expect(fetch).toHaveBeenCalledWith(expect.stringMatching(new RegExp(`history\\?.*run=${kept[0].run}`)), expect.anything()));
    expect(screen.getByRole('link', { name: 'Show every run' })).toHaveAttribute('href', '#runs/prompts?status=failed');
  });

  it('keeps the place of the filters while the actions show, so the table does not move', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    render(ByPrompt);
    await screen.findByText(kept[0].step);
    const filters = document.querySelector<HTMLElement>('[role="search"]')!.parentElement!;
    const bar = document.querySelector<HTMLElement>('[aria-label="Selected prompt actions"]')!;
    expect(bar.parentElement).toBe(filters.parentElement);
    expect([bar.inert, bar.className.includes('invisible'), filters.inert]).toEqual([true, true, false]);
    await user.click(box(kept[0]));
    expect(filters).toBeInTheDocument();
    expect([filters.inert, filters.className.includes('invisible'), bar.inert]).toEqual([true, true, false]);
    // The line about several runs lies over the gap and takes no room.
    await user.click(screen.getByRole('checkbox', { name: 'Select all' }));
    await user.click(box(kept[0]));
    await user.click(box(kept[0]));
    expect(screen.queryByText('Choose prompts from one run to run them again.')).toBeNull();
  });

  it('does not load more while a search is still loading', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    render(ByPrompt, { params: { view: 'prompts' } });
    await screen.findByText(kept[0].step);
    expect(screen.getByRole('button', { name: 'Show 50 more' })).toBeEnabled();
    let answer: (value: Response) => void = () => {};
    vi.mocked(fetch).mockImplementationOnce(() => new Promise<Response>((done) => { answer = done; }));
    await user.type(screen.getByRole('searchbox', { name: 'Search prompts' }), 'budget');
    await waitFor(() => expect(screen.getByRole('region', { name: 'By prompt' })).toHaveAttribute('aria-busy', 'true'));
    expect(screen.getByRole('button', { name: 'Show 50 more' })).toBeDisabled();
    answer(json(list([kept[0]])));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Show 50 more' })).toBeEnabled());
  });

  it('gives the link that shows every run a target a finger can hit', async () => {
    render(ByPrompt, { params: { view: 'prompts', in: kept[0].run } });
    const link = await screen.findByRole('link', { name: 'Show every run' });
    expect(link).toHaveClass('size-control-compact', 'max-tab:size-11');
  });

  it('takes an address that is set back by hand after typing', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    const view = render(ByPrompt, { params: { view: 'prompts' } });
    await user.type(await screen.findByRole('searchbox', { name: 'Search prompts' }), 'budget');
    await waitFor(() => expect(location.hash).toBe('#runs/prompts?q=budget'));
    await view.rerender({ params: { view: 'prompts' } });
    await waitFor(() => expect(screen.getByRole('searchbox', { name: 'Search prompts' })).toHaveValue(''));
  });
});
