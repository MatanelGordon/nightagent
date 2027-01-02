import { render, screen, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { get } from 'svelte/store';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { notices } from '../../lib/notices';
import { inPlaceTiming, type HistoryStep } from '../run/presentation';
import StepPage from './StepPage.svelte';
import { moreActions } from './test-actions';

const zero = '0001-01-01T00:00:00Z';
const step: HistoryStep = {
  name: '1a-work.md', chain: 'a', slug: 'work', status: 'done', attempts: 1, failures: 0, waits: 1,
  started: '2026-12-21T22:39:04Z', finished: '2026-12-21T22:45:52Z', next: zero, events: [], options: {}
};

async function showStep(more: Partial<HistoryStep> = {}, address = '', refuse?: Response) {
  const run = { id: '2026-12-21_2239', started: step.started, finished: step.finished, stop: zero, cutoff: zero, paused: false, steps: [{ ...step, ...more }] };
  window.location.hash = `#step/${run.id}/${step.name}${address}`;
  const fetcher = vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => refuse && init?.method === 'POST' ? refuse.clone()
    : Response.json({ runs: [run], next: '', timezone: 'UTC', healthy: true }));
  render(StepPage, { fetcher, poll: false, connect: () => (async function* () {})() });
  return within((await screen.findByRole('heading', { name: step.name })).closest('header')!);
}

afterEach(() => { window.location.hash = ''; });

describe('StepPage', () => {
  it('opens a done step on safe Markdown with a Raw switch', async () => {
    window.location.hash = '#step/r/1a-work.md';
    const source = '# Answer title\n\n**Done** ![remote](https://example.com/image.png) <script>alert(1)</script>';
    const run = { id: 'r', started: step.started, finished: step.finished, steps: [step] };
    render(StepPage, { fetcher: async (input: RequestInfo | URL) => String(input).includes('/results/') ? new Response(source) : Response.json({ runs: [run] }), poll: false, connect: () => (async function* () {})() });
    expect(await screen.findByRole('heading', { name: 'Answer title' })).toBeVisible();
    const answer = screen.getByRole('tabpanel', { name: 'Answer' });
    expect(answer.querySelector('img, script')).toBeNull();
    await userEvent.setup().click(within(answer).getByRole('switch', { name: 'Raw' }));
    expect(answer.querySelector('pre')).toHaveTextContent('# Answer title');
  });

  it('links the harness of a step to its settings, and shows a dash for a step without one', async () => {
    await showStep({ harness: 'claude' });
    expect(screen.getByRole('link', { name: 'Claude Code' })).toHaveAttribute('href', '#settings/harness');
  });

  it('names a harness of the user by its id', async () => {
    await showStep({ harness: 'my-agent' });
    expect(screen.getByRole('link', { name: 'my-agent' })).toHaveAttribute('href', '#settings/harness');
  });

  it('gives the links of the step details a touch area of 44 px below the tab width, without changing their look', async () => {
    await showStep({ harness: 'claude' });
    const details = within(screen.getByRole('complementary', { name: 'Step details' }));
    const links = [details.getByRole('link', { name: '2026-12-21_2239' }), details.getByRole('link', { name: 'Claude Code' })];
    for (const link of links) {
      const classes = link.className.split(/\s+/);
      for (const name of ['max-tab:relative', 'max-tab:after:absolute', 'max-tab:after:-inset-y-[15px]', 'max-tab:after:min-w-11', 'max-tab:after:w-full']) expect(classes).toContain(name);
      // Only below the tab width: the look and the height of the row stay.
      expect(classes.filter((name) => /^(relative|after:|p[xytbl]?-|min-h-)/.test(name))).toEqual([]);
    }
    expect(links[0].className.split(/\s+/).filter((name) => name.startsWith('max-tab:'))).toEqual(links[1].className.split(/\s+/).filter((name) => name.startsWith('max-tab:')));
  });

  it('shows a dash for a step without a harness', async () => {
    await showStep();
    const details = within(screen.getByRole('complementary', { name: 'Step details' }));
    expect(details.getByText('Harness').nextElementSibling).toHaveTextContent('—');
    expect(details.queryByRole('link', { name: /claude|agent/i })).toBeNull();
  });

  it('opens the tab its address names, and gives a chosen tab its address', async () => {
    await showStep({}, '/log');
    expect(screen.getByRole('tab', { name: 'Output log' })).toHaveAttribute('aria-selected', 'true');
    await userEvent.setup().click(screen.getByRole('tab', { name: 'Report' }));
    expect(screen.getByRole('tab', { name: 'Report' })).toHaveAttribute('aria-selected', 'true');
    await vi.waitFor(() => expect(window.location.hash).toBe('#step/2026-12-21_2239/1a-work.md/report'));
    window.location.hash = '#step/2026-12-21_2239/1a-work.md/answer';
    await vi.waitFor(() => expect(screen.getByRole('tab', { name: 'Answer' })).toHaveAttribute('aria-selected', 'true'));
  });

  it.each([
    ['/answer', 'Retry', '#step/2026-12-21_2239/1a-work.md/log'],
    ['/rerun/report', 'Rerun chain from here', '#step/2026-12-21_2239/1a-work.md/rerun/log']
  ])('corrects the address "%s" to the output log in place after %s', async (address, action, expected) => {
    const header = await showStep({}, address);
    const entries = window.history.length;
    const user = userEvent.setup();
    await user.click(header.getByRole('button', { name: action }));
    const question = screen.queryByRole('alertdialog');
    if (question) await user.click(within(question).getByRole('button', { name: 'Rerun chain' }));
    await vi.waitFor(() => expect(window.location.hash).toBe(expected));
    expect(screen.getByRole('tab', { name: 'Output log' })).toHaveAttribute('aria-selected', 'true');
    expect(window.history.length).toBe(entries);
  });

  it('opens a done step on its answer when the address names no tab, and keeps the rerun address with a tab', async () => {
    await showStep({}, '/rerun');
    expect(screen.getByRole('tab', { name: 'Answer' })).toHaveAttribute('aria-selected', 'true');
    await userEvent.setup().click(screen.getByRole('tab', { name: 'Output log' }));
    await vi.waitFor(() => expect(window.location.hash).toBe('#step/2026-12-21_2239/1a-work.md/rerun/log'));
  });

  it('reads a missing answer once, and again when asked', async () => {
    const run = { id: 'r', started: step.started, finished: step.finished, steps: [step] };
    window.location.hash = '#step/r/1a-work.md';
    let reads = 0;
    const fetcher = async (input: RequestInfo | URL) => {
      if (!String(input).includes('/results/')) return Response.json({ runs: [run] });
      reads++;
      return new Response('This answer does not exist.', { status: 404 });
    };
    const props = { fetcher, poll: false, connect: () => (async function* () {})() };
    const view = render(StepPage, props);
    expect(await screen.findByText('This answer does not exist.')).toBeVisible();
    await view.rerender({ ...props, fetcher: (input: RequestInfo | URL) => fetcher(input) });
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(reads).toBe(1);
    await userEvent.setup().click(screen.getByRole('button', { name: 'Try again' }));
    expect(reads).toBe(2);
  });

  it('says once that a run is gone, with the way back to Runs and nothing to try again', async () => {
    const other = { id: 'other', started: step.started, finished: step.finished, steps: [step] };
    window.location.hash = '#step/gone/1a-work.md';
    const fetcher = async (input: RequestInfo | URL) => String(input).includes('runs/gone')
      ? Response.json({ error: 'run not found', code: 'not_found' }, { status: 404 })
      : Response.json({ runs: [other] });
    render(StepPage, { fetcher, poll: false, connect: () => (async function* () {})() });
    expect(await screen.findByText('This run does not exist or was deleted.')).toBeVisible();
    expect(screen.getByRole('link', { name: 'Back to Runs' })).toHaveAttribute('href', '#runs');
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
    expect(screen.queryByText('run not found')).toBeNull();
    expect(get(notices)).toHaveLength(0);
  });

  it('never breaks a run name inside itself', async () => {
    const header = await showStep({ rerun_of: { run: '2026-12-20_2239', step: '1a-work.md' } });

    expect(header.getByRole('link', { name: '2026-12-21_2239' })).toHaveClass('whitespace-nowrap');
    expect(header.getByText('2026-12-20_2239')).toHaveClass('whitespace-nowrap');
    expect(header.getByRole('link', { name: '2026-12-20_2239/1a-work.md' })).toHaveAttribute('href', '#step/2026-12-20_2239/1a-work.md');
  });

  it.each([
    ['', 'Retry', ['Rerun chain from here', 'Run again', 'Open in Activity']],
    ['/rerun', 'Rerun chain from here', ['Retry', 'Run again', 'Open in Activity']]
  ])('shows one action at the address "%s" and keeps the others under More actions', async (address, shown, hidden) => {
    const header = await showStep({ report: 'ready' }, address);
    const actions = within(header.getByRole('heading').parentElement!.querySelector<HTMLElement>('[data-run-actions]')!);

    expect(actions.getAllByRole('button').map((button) => button.getAttribute('aria-label') ?? button.textContent?.trim())).toEqual([shown, 'More actions']);
    expect(actions.getByRole('button', { name: shown })).toHaveClass('btn');
    expect(actions.getByRole('button', { name: shown })).toHaveAccessibleDescription('Runs now, in this run');
    expect(actions.getByRole('button', { name: shown })).toHaveAttribute('title', 'Runs now, in this run');
    expect(header.queryByText('Runs now, in this run')).toBeNull();
    expect(actions.queryByRole('link')).toBeNull();

    const entries = (await moreActions()).getAllByRole('menuitem');
    expect(actions.getByRole('menu')).toBeVisible();
    expect(entries.map((entry) => entry.textContent?.trim())).toEqual(hidden);
    expect(entries.map((entry) => entry.querySelector('use')?.getAttribute('href'))).toEqual(['#i-retry', '#i-play', '#i-logs']);
    expect(entries.at(-2)).toHaveAttribute('href', '#prompts/add/history/2026-12-21_2239/1a-work.md');
    expect(entries.at(-1)).toHaveAttribute('href', '#activity/step/2026-12-21_2239/1a-work.md');
    await userEvent.setup().keyboard('{Escape}');
    await userEvent.setup().click(screen.getByRole('tab', { name: 'Report' }));
    expect(screen.getByRole('button', { name: 'Regenerate report' })).toBeEnabled();
  });

  it('names a wait for the usage limit in the timeline as the rest of the app does', async () => {
    await showStep({ status: 'waiting_for_budget', finished: zero, events: [
      { at: '2026-12-21T22:39:04Z', status: 'running', note: '' },
      { at: '2026-12-21T22:41:00Z', status: 'waiting_for_budget', note: '' }
    ] as HistoryStep['events'] });

    const timeline = within(screen.getByRole('list', { name: 'Step timeline' }));
    expect(timeline.getByText('Usage-limit wait')).toBeVisible();
    expect(timeline.getByText('Running')).toBeVisible();
    expect(timeline.queryByText(/budget/i)).toBeNull();
  });

  it('keeps Cancel and Open in Activity of a running step outside a menu', async () => {
    const header = await showStep({ status: 'running', finished: zero });

    expect(header.getByRole('button', { name: 'Cancel' })).toBeEnabled();
    expect(header.getByRole('link', { name: 'Open in Activity' })).toHaveAttribute('href', '#activity/step/2026-12-21_2239/1a-work.md');
    expect(header.queryByRole('button', { name: 'More actions' })).toBeNull();
  });

  it('says in the Rerun question that a step that cannot run again keeps its result', async () => {
    const user = userEvent.setup();
    const header = await showStep({}, '/rerun');
    await user.click(header.getByRole('button', { name: 'Rerun chain from here' }));
    const question = screen.getByRole('alertdialog', { name: 'Rerun chain' });

    expect(question).toHaveTextContent('Their results are replaced. A following step that cannot run again, because another step it waits for was canceled, was skipped or failed, keeps its result.');
    expect(question).toHaveTextContent(inPlaceTiming);
    expect(question).not.toHaveTextContent('Existing results');
  });

  it('says inside the question why the chain was not rerun', async () => {
    const user = userEvent.setup();
    const header = await showStep({}, '/rerun', Response.json({ error: 'The run is at work.', code: 'busy' }, { status: 409 }));
    await user.click(header.getByRole('button', { name: 'Rerun chain from here' }));
    const question = screen.getByRole('alertdialog', { name: 'Rerun chain' });
    await user.click(within(question).getByRole('button', { name: 'Rerun chain' }));

    expect(await within(question).findByRole('alert')).toHaveTextContent('The step could not be rerun. Try again or check the Activity page. The run is at work.');
    expect(get(notices)).toEqual([]);
    await user.click(within(question).getByRole('button', { name: 'Go back' }));
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('says that a step went on in the queue, and offers nothing that would run it a second time', async () => {
    const header = await showStep({ status: 'moved', attempts: 0, started: zero, finished: '2026-12-21T22:45:52Z' });

    expect(header.getByRole('status')).toHaveTextContent('Went on in the queue');
    expect(header.getByRole('link', { name: 'See it in the queue' })).toHaveAttribute('href', '#prompts');
    for (const name of ['Retry', 'Rerun chain from here', 'Cancel']) expect(header.queryByRole('button', { name })).toBeNull();
    expect(header.getByRole('link', { name: 'Open in Activity' })).toBeVisible();
    expect(header.queryByRole('button', { name: 'More actions' })).toBeNull();
  });

  it('says which step a queued step waits for in its project, with the reason on hover', async () => {
    const behind = { run: '2026-12-21_2239', step: '1a-work.md', label: '1a', project: 'Web shop' };
    const header = await showStep({ name: step.name, status: 'queued', waits_for: 'project', behind, attempts: 0 });
    const words = header.getByText('Waits for 1a in Web shop');
    expect(words.closest('[role="status"]')).toHaveAttribute('title', expect.stringContaining('One prompt at a time works there (Settings, Projects).'));
  });

  it.each([[1, '1 day'], [2, '2 days']])('counts %i in words that fit', async (count, days) => {
    const header = await showStep({ waits: count, output: { state: 'removed', at: '', keep_days: count } });

    expect(screen.getByRole('complementary', { name: 'Step details' })).toHaveTextContent(`Usage-limit waits${count}`);
    expect(header.getByText(`Removed after ${days}.`)).toBeVisible();
  });
});

describe('step page while it loads', () => {
  it('waits in the shared loading state, not in a bare line of text', () => {
    window.location.hash = `#step/2026-12-21_2239/${step.name}`;
    render(StepPage, { fetcher: () => new Promise<Response>(() => undefined), poll: false, connect: () => (async function* () {})() });
    const waiting = screen.getByRole('status');
    expect(waiting).toHaveAttribute('aria-busy', 'true');
    expect(within(waiting).getByRole('heading', { level: 2, name: 'Loading step…' })).toBeVisible();
  });
});

describe('StepPage line about new files', () => {
  const line = 'New files: 3 in /tmp/k7m2x4q5w3hn6tbd. The system may clean this folder.';
  async function showAnswer(more: Partial<HistoryStep>, answer: () => Response) {
    window.location.hash = '#step/r/1a-work.md';
    const run = { id: 'r', started: step.started, finished: step.finished, steps: [{ ...step, ...more }] };
    render(StepPage, { fetcher: async (input: RequestInfo | URL) => String(input).includes('/results/') ? answer() : Response.json({ runs: [run] }), poll: false, connect: () => (async function* () {})() });
    return screen.findByRole('tabpanel', { name: 'Answer' });
  }

  it('shows the line under the tabs and above the answer, as it is', async () => {
    const panel = await showAnswer({ output_line: line }, () => new Response('The answer.'));
    expect(await within(panel).findByText('The answer.')).toBeVisible();
    const text = within(panel).getByText(line);
    expect(text).toBeVisible();
    expect(text.compareDocumentPosition(within(panel).getByText('The answer.')) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(text.className).toContain('text-xs');
    expect(text.className).toContain('text-muted');
    expect(text.className).toContain('[overflow-wrap:anywhere]');
  });

  it('shows it as text and never as HTML', async () => {
    const html = 'New files: 1 in /tmp/<b>x</b><img src=x onerror=alert(1)>';
    const panel = await showAnswer({ output_line: html }, () => new Response('Done.'));
    expect(await within(panel).findByText(html)).toBeVisible();
    expect(panel.querySelector('b, img')).toBeNull();
  });

  it('shows it when there is no answer', async () => {
    const panel = await showAnswer({ output_line: line }, () => new Response('', { status: 200 }));
    expect(await within(panel).findByText('No final answer was stored.')).toBeVisible();
    expect(within(panel).getByText(line)).toBeVisible();
  });

  it('shows it when the answer cannot be loaded', async () => {
    const panel = await showAnswer({ output_line: line }, () => new Response('Broken', { status: 500 }));
    expect(await within(panel).findByRole('alert')).toHaveTextContent('Broken');
    expect(within(panel).getByText(line)).toBeVisible();
  });

  it('shows nothing without it', async () => {
    const panel = await showAnswer({}, () => new Response('The answer.'));
    await within(panel).findByText('The answer.');
    expect(panel.querySelector('[data-testid="output-line"]')).toBeNull();
    expect(panel).not.toHaveTextContent('New files');
  });
});
