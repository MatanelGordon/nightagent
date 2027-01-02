import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { get } from 'svelte/store';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { instant } from '../../../lib/format';
import { dismiss, notices } from '../../../lib/notices';
import { posts as sent } from '../../../lib/uilog/test-posts';
import { share, team } from '../../settings/source-test-data';
import ChainTab from './ChainTab.svelte';
import { chainOf, closed, entry as entryOf, finished, noDays, now, open, run, schedule, step, working } from './test-data';

const entry = entryOf(2, { name: 'follow-up.md', title: 'Check the result', added: '2026-12-22T20:01:00Z', from: 'source', file: 'follow-up.md', when: { code: 'hours', at: closed.at } });
const queue = chainOf([entry]);
const empty = chainOf([]);

function json(body: unknown, etag = `"${queue.revision}"`) {
  return new Response(JSON.stringify(body), { headers: { 'Content-Type': 'application/json', ETag: etag } });
}
const refused = (error: string, code = '') => new Response(JSON.stringify({ error, code }), { status: 409, headers: { 'Content-Type': 'application/json' } });
const posts = () => sent().map(([url]) => String(url).replace(/^.*\/api\//, ''));

// The graph and its list for a phone both name a prompt; a browser shows only one of them.
const details = () => screen.getAllByRole('button', { name: 'Details 2a follow-up.md' })[0];
const flow = () => screen.getByRole('list', { name: 'Queue as a vertical flow' });
const told = () => within(flow()).getAllByRole('listitem').map((item) => item.getAttribute('aria-label')).filter(Boolean);

describe('ChainTab', () => {
  beforeEach(() => {
    location.hash = '#prompts';
    // These tests read the Flow and its list for a phone, also with a few steps: they store that choice.
    localStorage.setItem('nightagent.flow.view.queue', 'flow');
    vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).endsWith(`/api/queue/${entry.id}`) && (!init?.method || init.method === 'GET')) {
        return json({ ...entry, content: '# Follow up', utf8: true, too_large: false, options: {} });
      }
      return json({ ...entry, name: 'renamed.md' }, '"cccccccccccccccc"');
    }));
  });
  afterEach(() => {
    localStorage.removeItem('nightagent.flow.view.queue');
    for (const notice of get(notices)) dismiss(notice.id);
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });
  // Only the date stands still, at 00:20 of the owner's night: clicks and waits go on as usual.
  const atNight = () => vi.useFakeTimers({ toFake: ['Date'], now });

  it('says that an empty chain is empty, when working hours open, and how to add a prompt', async () => {
    const onadd = vi.fn();
    render(ChainTab, { props: { queue: empty, next: closed, onadd } });

    expect(screen.getByRole('heading', { name: 'The queue is empty' })).toBeVisible();
    expect(screen.getByText('Add a prompt. In working hours it starts by itself.')).toBeVisible();
    expect(screen.getByText('Queued prompts start Sun 27 Dec 00:00 UTC.')).toBeVisible();
    expect(screen.getByRole('link', { name: 'Open settings' })).toHaveAttribute('href', '#settings/schedule');
    await userEvent.setup().click(screen.getByRole('button', { name: 'Add a prompt' }));
    expect(onadd).toHaveBeenCalledOnce();
  });

  it('says that the queue is being read, and what to do when it cannot be read', async () => {
    const onrefresh = vi.fn(async () => undefined);
    const view = render(ChainTab, { props: { queue: null, loading: true, onrefresh } });
    expect(screen.getByText('Loading the queue…')).toBeVisible();

    await view.rerender({ loading: false, error: 'NightAgent did not answer.' });
    expect(screen.getByRole('alert')).toHaveTextContent('NightAgent did not answer.');
    await userEvent.setup().click(screen.getByRole('button', { name: 'Try again' }));
    expect(onrefresh).toHaveBeenCalledOnce();

    // Once the chain was read, a reading that fails leaves it on screen and says so beside it.
    await view.rerender({ queue, error: 'NightAgent did not answer.' });
    expect(screen.queryByRole('alert')).toBeNull();
    expect(get(notices).find(({ key }) => key === 'load:queue')).toMatchObject({ text: 'The queue could not be updated. Try again or check the Activity page.' });
    await view.rerender({ error: '' });
    expect(get(notices).find(({ key }) => key === 'load:queue')).toBeUndefined();
  });

  it('says why no working hours come', () => {
    render(ChainTab, { props: { queue, next: noDays } });
    expect(screen.getByText('No weekday is chosen for the working hours.')).toBeVisible();
  });

  it('tells in one flow what is done, what runs, what is next and what comes at its own time', () => {
    atNight();
    const second = entryOf(3, { after: [entry.id], when: { code: 'after', after: ['2a follow-up.md'], at: closed.at } });
    render(ChainTab, { props: {
      queue: chainOf([entry, second]), next: closed, runs: [working, finished],
      schedules: [schedule('day', '2026-12-27T06:00:00Z'), schedule('off', null, { enabled: false })]
    } });

    expect(told()).toEqual([
      '1a-old.md, Done Fri 25 Dec 00:40 UTC',
      '1a-plan.md, Done 00:12 UTC', '2a-build.md, Running since 00:14 UTC', '3a-tests.md, After 2a-build.md',
      '2a follow-up.md, Sun 27 Dec 00:00 UTC', '3a prompt-3.md, After 2a follow-up.md',
      'Every day, Sun 27 Dec 06:00 UTC'
    ]);
    expect(within(flow()).getAllByRole('heading').map((heading) => heading.textContent)).toEqual([
      'Finished· 2026-12-25_0000 · 1 of 1 step finished', 'Running· 2026-12-26_0000 · 1 of 3 steps finished', 'Ahead· 2 prompts', 'Schedules· 1 prompt'
    ]);
    expect(within(flow()).getByRole('link', { name: '2a-build.md' })).toHaveAttribute('href', '#step/2026-12-26_0000/2a-build.md');
    expect(within(flow()).getByRole('link', { name: 'Every day' })).toHaveAttribute('href', '#schedules/day');
  });

  it('opens as a List with three steps or fewer and as a Flow with more, until the person chooses', () => {
    localStorage.removeItem('nightagent.flow.view.queue');
    const few = render(ChainTab, { props: { queue, next: closed } });
    expect(screen.getByRole('list', { name: 'Queue as a list' })).toBeInTheDocument();
    expect(screen.queryByLabelText('Queue flow canvas')).not.toBeInTheDocument();
    few.unmount();

    const many = render(ChainTab, { props: { queue: chainOf([entry, entryOf(3), entryOf(4), entryOf(5)]), next: closed } });
    expect(screen.getByLabelText('Queue flow canvas')).toBeInTheDocument();
    expect(screen.queryByRole('list', { name: 'Queue as a list' })).not.toBeInTheDocument();
    many.unmount();

    localStorage.setItem('nightagent.flow.view.queue', 'flow');
    render(ChainTab, { props: { queue, next: closed } });
    expect(screen.getByLabelText('Queue flow canvas')).toBeInTheDocument();
  });

  it('gives the panel the room of its content from the tab width on, and none below', () => {
    render(ChainTab, { props: { queue, next: closed } });
    const panel = flow().closest('.panel')!;
    const classes = panel.className.split(/\s+/);
    expect(classes).toContain('tab:min-h-[280px]');
    // Below the tab width no height is forced: the cards stand one under the other.
    expect(classes.filter((name) => /^min-h-|^h-/.test(name))).toEqual([]);
  });

  it('keeps the buttons of the prompt sheet in sight on a phone, as a bar that a message box must stay above', async () => {
    const height = vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockReturnValue(121);
    const user = userEvent.setup();
    render(ChainTab, { props: { queue, next: closed } });
    await user.click(details());
    const dialog = await screen.findByRole('dialog', { name: '2a follow-up.md' });
    const row = within(dialog).getByRole('button', { name: 'Save changes' }).parentElement!;
    expect(row).toHaveAttribute('data-notice-floor');
    expect(row).toContainElement(within(dialog).getByRole('link', { name: 'Download original' }));
    expect(row).toContainElement(within(dialog).getByRole('button', { name: 'Remove from the queue' }));
    const classes = row.className.split(/\s+/);
    for (const name of ['max-tab:fixed', 'max-tab:inset-x-0', 'max-tab:bottom-0', 'max-tab:border-t', 'max-tab:bg-ink-900', 'max-tab:z-10']) expect(classes).toContain(name);
    expect(classes.some((name) => name.startsWith('max-tab:pb-[') && name.includes('env(safe-area-inset-bottom)'))).toBe(true);
    // From the tab width on it is a row of the sheet, as before.
    expect(classes.filter((name) => /^(sticky|fixed|inset-|bottom-|z-)/.test(name))).toEqual([]);
    // What has the focus or is typed stops above the bar.
    expect(dialog).toHaveClass('max-tab:scroll-pb-[var(--bar)]');
    expect(dialog.style.getPropertyValue('--bar')).toBe('121px');
    expect(row.previousElementSibling).toHaveStyle({ height: '121px' });
    height.mockRestore();
  });

  it('counts every step it draws up to three, keeps the first view while the queue grows, and keeps a stored List', async () => {
    localStorage.removeItem('nightagent.flow.view.queue');
    const four = chainOf([entry, entryOf(3), entryOf(4), entryOf(5)]);
    const list = () => screen.queryByRole('list', { name: 'Queue as a list' });
    const canvas = () => screen.queryByLabelText('Queue flow canvas');

    const three = render(ChainTab, { props: { queue: chainOf([entry, entryOf(3), entryOf(4)]), next: closed } });
    expect(list()).toBeInTheDocument();
    expect(canvas()).not.toBeInTheDocument();
    three.unmount();

    // One queued prompt and the three steps of the run at work are four steps.
    const withRun = render(ChainTab, { props: { queue, next: open, runs: [working] } });
    expect(canvas()).toBeInTheDocument();
    expect(list()).not.toBeInTheDocument();
    withRun.unmount();

    const grown = render(ChainTab, { props: { queue, next: closed } });
    await grown.rerender({ queue: four });
    expect(within(list()!).getAllByRole('button', { name: /^Details / })).toHaveLength(4);
    expect(canvas()).not.toBeInTheDocument();
    grown.unmount();

    localStorage.setItem('nightagent.flow.view.queue', 'list');
    render(ChainTab, { props: { queue: four, next: closed } });
    expect(list()).toBeInTheDocument();
    expect(canvas()).not.toBeInTheDocument();
  });

  it('shows the answer preview and report state when a step finishes', async () => {
    const active = run('test-run', [step('work.md', 'running')]);
    vi.mocked(fetch).mockImplementation(async () => new Response('First line of the answer\nSecond line'));
    const view = render(ChainTab, { props: { queue: empty, next: open, runs: [active] } });
    const done = { ...active, steps: [{ ...active.steps[0], status: 'done', report: 'queued' }] };
    await view.rerender({ runs: [done] });
    expect(await within(flow()).findByText('First line of the answer')).toBeVisible();
    expect(within(flow()).getByText('Writing report…')).toBeVisible();
    expect(get(notices)).toContainEqual(expect.objectContaining({ text: 'work.md finished', link: { label: 'View answer', href: '#step/test-run/work.md' } }));
    await view.rerender({ runs: [{ ...done, steps: [{ ...done.steps[0], report_next: '2026-12-27T00:00:00Z' }] }] });
    expect(within(flow()).getByText('Report failed · retrying')).toBeVisible();
    await view.rerender({ runs: [{ ...done, steps: [{ ...done.steps[0], report: 'ready' }] }] });
    expect(within(flow()).getByText('Report ready')).toBeVisible();
  });

  it('notifies about a step that starts and finishes between reads', async () => {
    const view = render(ChainTab, { props: { queue: empty, next: open, runs: [] } });
    const fast = run('fast-run', [step('fast.md', 'done', { finished: new Date().toISOString() })], { finished: new Date().toISOString() });
    await view.rerender({ runs: [fast] });
    expect(get(notices)).toContainEqual(expect.objectContaining({ text: 'fast.md finished' }));
  });

  it('says that a failed step failed', async () => {
    const active = run('failed-run', [step('broken.md', 'running')]);
    const view = render(ChainTab, { props: { queue: empty, next: open, runs: [active] } });
    await view.rerender({ runs: [{ ...active, steps: [{ ...active.steps[0], status: 'failed' }] }] });
    expect(get(notices)).toContainEqual(expect.objectContaining({ tone: 'error', text: 'broken.md failed', link: { label: 'View step', href: '#step/failed-run/broken.md' } }));
    expect(get(notices)).not.toContainEqual(expect.objectContaining({ text: 'broken.md finished' }));
  });

  it('shows the run at work with how far it is, and pauses and resumes it', async () => {
    atNight();
    const user = userEvent.setup();
    const onrefresh = vi.fn(async () => undefined);
    const view = render(ChainTab, { props: { queue: empty, next: closed, runs: [working, finished], onrefresh } });
    const status = view.container.querySelector<HTMLElement>('[data-chain-status]')!;

    expect(within(status).getByRole('link', { name: working.id })).toHaveAttribute('href', `#run/${working.id}`);
    // On a phone the link is a target of 44 px.
    expect(within(status).getByRole('link', { name: working.id })).toHaveClass('max-tab:min-h-11');
    expect(status).toHaveTextContent('1 of 3 steps finished');
    expect(status).toHaveTextContent('Since 00:00');
    await user.click(within(status).getByRole('button', { name: 'Pause' }));
    await waitFor(() => expect(onrefresh).toHaveBeenCalledOnce());
    expect(posts()).toEqual([`runs/${working.id}/pause`]);

    await view.rerender({ runs: [{ ...working, paused: true }, finished] });
    expect(status).toHaveTextContent('Paused');
    await user.click(within(status).getByRole('button', { name: 'Resume' }));
    await waitFor(() => expect(posts()).toEqual([`runs/${working.id}/pause`, `runs/${working.id}/resume`]));
  });

  it('says at a paused run that nothing starts until Resume, also after its working hours', async () => {
    atNight();
    const view = render(ChainTab, { props: { queue, next: open, runs: [{ ...working, paused: true }] } });
    const status = view.container.querySelector<HTMLElement>('[data-chain-status]')!;
    expect(within(status).getByText('Paused. Nothing starts until you resume it.')).toBeVisible();
    expect(within(status).getByRole('button', { name: 'Resume' })).toBeEnabled();

    // The hours of the run are over: Resume sends on what has not started.
    await view.rerender({ next: closed, runs: [{ ...working, paused: true, stop: '2026-12-26T00:10:00Z' }] });
    expect(within(status).getByText('Paused. Nothing starts until you resume it. The working hours of this run are over, so its steps that have not started then go on in the queue.')).toBeVisible();
    // A recurring run keeps its own rule, and a run that works says nothing of it.
    await view.rerender({ runs: [{ ...working, paused: true, stop: '2026-12-26T00:10:00Z', origin: { kind: 'schedule', schedule_id: 'weekly', name: 'Weekly', scheduled_for: '2026-12-26T00:00:00Z', summary: 'Every week' } }] });
    expect(within(status).getByText('Paused. Nothing starts until you resume it.')).toBeVisible();
    await view.rerender({ runs: [working] });
    expect(status).not.toHaveTextContent('Nothing starts');
  });

  it('says how many runs wait behind the one at work', () => {
    const behind = run('2026-12-26_0016', [step('1a-later.md', 'queued')]);
    const view = render(ChainTab, { props: { queue: empty, next: closed, runs: [behind, working] } });
    expect(view.container.querySelector('[data-chain-status]')).toHaveTextContent('1 more run waits behind it');
  });

  it('stops a run only after asking, the last unfinished step first', async () => {
    const user = userEvent.setup();
    const view = render(ChainTab, { props: { queue: empty, next: closed, runs: [working] } });
    const status = view.container.querySelector<HTMLElement>('[data-chain-status]')!;

    await user.click(within(status).getByRole('button', { name: 'Stop' }));
    const question = screen.getByRole('alertdialog', { name: 'Stop the run' });
    expect(question).toHaveTextContent(`Stop every step of ${working.id} that has not finished?`);
    await user.click(within(question).getByRole('button', { name: 'Keep running' }));
    expect(screen.queryByRole('alertdialog', { name: 'Stop the run' })).toBeNull();
    expect(posts()).toEqual([]);

    await user.click(within(status).getByRole('button', { name: 'Stop' }));
    await user.click(screen.getByRole('button', { name: 'Stop the run' }));
    await waitFor(() => expect(posts()).toEqual([`runs/${working.id}/3a-tests.md/cancel`, `runs/${working.id}/2a-build.md/cancel`]));
    await waitFor(() => expect(screen.queryByRole('alertdialog', { name: 'Stop the run' })).toBeNull());
  });

  it('says inside the question why a run was not stopped', async () => {
    vi.mocked(fetch).mockImplementation(async () => Response.json({ error: 'This address may not stop a run.' }, { status: 403 }));
    const user = userEvent.setup();
    render(ChainTab, { props: { queue: empty, next: closed, runs: [working] } });
    await user.click(screen.getByRole('button', { name: 'Stop' }));
    const question = screen.getByRole('alertdialog', { name: 'Stop the run' });
    await user.click(within(question).getByRole('button', { name: 'Stop the run' }));

    expect(await within(question).findByRole('alert')).toHaveTextContent('The run could not be stopped. Try again or check the Activity page. This address may not stop a run.');
    expect(get(notices)).toEqual([]);
    await user.click(within(question).getByRole('button', { name: 'Keep running' }));
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('says what went wrong when a run cannot be paused, and keeps saying it', async () => {
    vi.mocked(fetch).mockResolvedValue(refused('The run already finished.'));
    const view = render(ChainTab, { props: { queue: empty, next: closed, runs: [working] } });
    await userEvent.setup().click(screen.getByRole('button', { name: 'Pause' }));

    await waitFor(() => expect(get(notices).find(({ key }) => key === `pause-run:${working.id}`)).toMatchObject({
      tone: 'error', text: 'The run could not be paused or resumed. Try again or check the Activity page.', detail: 'The run already finished.'
    }));
    await view.rerender({ runs: [structuredClone(working)] });
    expect(get(notices).some(({ key }) => key === `pause-run:${working.id}`)).toBe(true);
  });

  it('says what Run now on the page would start, only where the page offers it', async () => {
    const byName = { ...queue, by_name: { source: '', waiting: 4, runs: 4 } };
    const view = render(ChainTab, { props: { queue: byName, next: closed, runNow: true } });
    const status = view.container.querySelector<HTMLElement>('[data-chain-status]')!;
    expect(status).toHaveTextContent('Queued prompts start Sun 27 Dec 00:00 UTC. Run now starts every prompt of the queue and 4 prompts that run by their names. Open settings');

    await view.rerender({ queue: { ...empty, by_name: byName.by_name } });
    expect(status).toHaveTextContent('Run now starts 4 prompts that run by their names.');
    await view.rerender({ runNow: false });
    expect(status).not.toHaveTextContent('Run now');
    // The button itself is on the page, at the right of the tabs.
    expect(screen.queryByRole('button', { name: 'Run now' })).toBeNull();
  });

  it('links the run that finished last while nothing is at work', () => {
    render(ChainTab, { props: { queue: empty, runs: [finished], next: closed } });
    const status = document.querySelector<HTMLElement>('[data-chain-status]')!;
    expect(within(status).getByRole('link', { name: finished.id })).toHaveAttribute('href', `#run/${finished.id}`);
    expect(status).toHaveTextContent(`Last run ${finished.id} finished Fri 25 Dec 00:40 UTC.`);
  });

  it('lists the steps that need attention, with what can be done about each', async () => {
    const user = userEvent.setup();
    const retrying = run('2026-12-26_0000', [
      step('1a-plan.md', 'failed', { finished: '2026-12-26T00:12:00Z', report: 'ready', events: [{ at: '2026-12-26T00:12:00Z', status: 'failed', note: 'exit 1' }] }),
      step('1b-notes.md', 'retrying', { next: new Date(Date.now() + 60_000).toISOString() }),
      step('1c-fine.md', 'done', { finished: '2026-12-26T00:10:00Z' })
    ]);
    vi.mocked(fetch).mockResolvedValue(refused('another run is active'));
    const view = render(ChainTab, { props: { queue: empty, next: closed, runs: [retrying] } });
    const attention = screen.getByRole('region', { name: /Needs attention/ });

    expect(within(attention).getAllByRole('listitem')).toHaveLength(2);
    const [failed, waiting] = within(attention).getAllByRole('listitem');
    expect(failed).toHaveTextContent('exit 1');
    expect(within(failed).getByRole('link', { name: 'Output log' })).toHaveAttribute('href', '#step/2026-12-26_0000/1a-plan.md');
    expect(within(failed).getByRole('link', { name: 'Report' })).toHaveAttribute('href', '#run/2026-12-26_0000/1a-plan.md/report');
    expect(within(failed).getByText('Runs now, in this run')).toBeVisible();
    expect(waiting).toHaveTextContent(/retries in/);
    expect(within(waiting).queryByRole('button', { name: 'Retry' })).toBeNull();

    // The whole Queue, its Flow node and its List card included, offers the retry of the failed step once.
    expect(screen.getAllByRole('button', { name: 'Retry' })).toHaveLength(1);
    await user.click(within(failed).getByRole('button', { name: 'Retry' }));
    await waitFor(() => expect(get(notices).find(({ key }) => key?.startsWith('retry-step:'))).toMatchObject({
      text: 'The step could not be retried. Try again or check the Activity page.', detail: 'another run is active'
    }));
    expect(posts()).toEqual(['runs/2026-12-26_0000/1a-plan.md/retry']);
    // Fresh data from a poll does not take the reason away.
    await view.rerender({ runs: [structuredClone(retrying)] });
    expect(get(notices).some(({ key }) => key?.startsWith('retry-step:'))).toBe(true);
  });

  it('asks for no attention when nothing needs it', () => {
    render(ChainTab, { props: { queue, next: closed, runs: [working, finished] } });
    expect(screen.queryByRole('region', { name: /Needs attention/ })).toBeNull();
  });

  it('shows a step that went on in the queue in its run and in the queue, without asking for attention', () => {
    const ended = run('2026-12-25_2300', [
      step('1a-plan.md', 'done', { started: '2026-12-25T23:00:05Z', finished: '2026-12-25T23:50:00Z' }),
      step('2a-build.md', 'moved', { attempts: 0, finished: '2026-12-25T23:59:00Z' })
    ], { started: '2026-12-25T23:00:00Z', finished: '2026-12-25T23:59:00Z' });
    atNight();
    const back = entryOf(2, { name: '2a-build.md', label: '2a', from: 'run', went_on: { run: ended.id, step: '2a-build.md' }, when: { code: 'hours', at: closed.at } });
    render(ChainTab, { props: { queue: chainOf([back]), next: closed, runs: [ended] } });

    expect(screen.queryByRole('region', { name: /Needs attention/ })).toBeNull();
    expect(told()).toEqual(['1a-plan.md, Done Fri 25 Dec 23:50 UTC', '2a-build.md, Went on in the queue', '2a 2a-build.md, Sun 27 Dec 00:00 UTC']);
  });

  it('says which sources a start takes by name only when working hours come, with the number only where it is known', async () => {
    const sources = [{ ...share, schedule_by_name: true }, { ...team, schedule_by_name: true }];
    const counted = { ...queue, by_name: { source: '', waiting: 5, runs: 2 } };
    const view = render(ChainTab, { props: { queue: counted, sources, next: closed } });
    const note = (label: string, count = '') => `When working hours open, and with each prompt that starts, NightAgent also takes the files in ${label} by their names${count}.`;
    expect(screen.getByText(note('Inbox', ' (2 so far)'))).toBeVisible();
    expect(screen.getByText(note('Team'))).toBeVisible();

    await view.rerender({ queue });
    expect(screen.getByText(note('Inbox'))).toBeVisible();
    await view.rerender({ queue: counted, next: noDays });
    expect(screen.queryByText(/NightAgent also takes the files/)).toBeNull();
  });

  it.each([
    ['at the opening', { code: 'hours', at: closed.at } as const, closed, 'Sun 27 Dec 00:00 UTC', ''],
    ['next', { code: 'next' } as const, closed, 'Next', ''],
    ['when nothing starts it', { code: 'none' } as const, noDays, 'Nothing starts it', 'No weekday is chosen for the working hours.']
  ])('says in the details of a prompt when it starts: %s', async (_name, when, next, text, reason) => {
    vi.mocked(fetch).mockResolvedValue(json({ ...entry, when, content: '#', utf8: true, options: {} }));
    render(ChainTab, { props: { queue: chainOf([{ ...entry, when }]), next } });
    await userEvent.setup().click(details());
    const dialog = await screen.findByRole('dialog', { name: '2a follow-up.md' });
    expect(within(dialog).getByText(text)).toBeVisible();
    if (reason) expect(within(dialog).getByText(reason)).toBeVisible();
  });

  it('stops saying when a prompt starts once it has left the queue', async () => {
    const user = userEvent.setup();
    render(ChainTab, { props: { queue, next: closed } });
    await user.click(details());
    const dialog = await screen.findByRole('dialog', { name: '2a follow-up.md' });
    expect(within(dialog).getByText('Sun 27 Dec 00:00 UTC')).toBeVisible();

    vi.mocked(fetch).mockImplementation(async (_input, init) => new Response(JSON.stringify(init?.method === 'PUT'
      ? { error: 'The queue changed.', code: 'queue_changed' } : { error: 'Gone.', code: 'not_found' }), {
      status: init?.method === 'PUT' ? 412 : 404, headers: { 'Content-Type': 'application/json' }
    }));
    await user.click(within(dialog).getByRole('button', { name: 'Save changes' }));
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('may have started or been removed');
    expect(within(dialog).queryByText('Sun 27 Dec 00:00 UTC')).toBeNull();
  });

  it('says at a prompt that the step it waits for failed, and retries that step or runs the prompt anyway', async () => {
    const user = userEvent.setup();
    const link = { run: working.id, step: '2a-build.md' };
    const other = { run: working.id, step: '1a-plan.md' };
    const blocked = { ...entry, after_steps: [link, other], when: { code: 'blocked' as const, issue: '2a-build failed', step: link, retry: true } };
    const calls: [string, string, unknown][] = [];
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      const method = init?.method ?? 'GET';
      // The log of what the page showed is sent a moment later, so that of an earlier test can come in here.
      if (method !== 'GET' && !String(input).endsWith('/logs/ui')) calls.push([method, String(input).replace(/^.*\/api\//, ''), init?.body ? JSON.parse(String(init.body)) : undefined]);
      return json({ ...blocked, content: '# Follow up', utf8: true, too_large: false, options: {} });
    });
    const onrefresh = vi.fn(async () => undefined);
    render(ChainTab, { props: { queue: chainOf([blocked]), next: open, onrefresh } });

    expect(within(flow()).getByText('2a-build failed')).toBeVisible();
    await user.click(details());
    const note = await screen.findByRole('group', { name: 'The step it waits for' });
    expect(note).toHaveTextContent('2a-build failed, and this prompt waits for it.');
    expect(within(note).getByRole('link', { name: working.id })).toHaveAttribute('href', `#run/${working.id}`);

    await user.click(within(note).getByRole('button', { name: 'Retry 2a-build' }));
    await waitFor(() => expect(calls).toEqual([['POST', `runs/${working.id}/2a-build.md/retry`, {}]]));
    await waitFor(() => expect(onrefresh).toHaveBeenCalledTimes(1));

    // Run anyway drops only the link that will not be met.
    await user.click(within(note).getByRole('button', { name: 'Run anyway' }));
    await waitFor(() => expect(calls[1]).toEqual(['PUT', `queue/${entry.id}`, { after_steps: [other] }]));
    await waitFor(() => expect(onrefresh).toHaveBeenCalledTimes(2));
  });

  it('offers only Run anyway where the step cannot be retried, and says why a retry did not work', async () => {
    const user = userEvent.setup();
    const link = { run: '2026-12-20_0000', step: 'old.md' };
    const gone = { ...entry, after_steps: [link], when: { code: 'blocked' as const, issue: 'old is no longer in the history', step: link } };
    vi.mocked(fetch).mockImplementation(async (_input, init) => init?.method === 'PUT' ? refused('The queue changed. Look at it and try again.', 'queue_changed')
      : json({ ...gone, content: '# Follow up', utf8: true, too_large: false, options: {} }));
    render(ChainTab, { props: { queue: chainOf([gone]), next: open } });

    await user.click(details());
    const note = await screen.findByRole('group', { name: 'The step it waits for' });
    expect(within(note).queryByRole('button', { name: /^Retry/ })).toBeNull();
    await user.click(within(note).getByRole('button', { name: 'Run anyway' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('The queue changed while you were choosing.');
  });

  it('closes the prompt once Run anyway has started it', async () => {
    const user = userEvent.setup();
    const link = { run: working.id, step: '2a-build.md' };
    const blocked = { ...entry, after_steps: [link], when: { code: 'blocked' as const, issue: '2a-build failed', step: link, retry: true } };
    vi.mocked(fetch).mockImplementation(async () => json({ ...blocked, content: '# Follow up', utf8: true, too_large: false, options: {} }));
    // The chain that is read afterwards no longer has it: it runs.
    render(ChainTab, { props: { queue: chainOf([blocked]), next: open, onrefresh: vi.fn(async () => empty) } });

    await user.click(details());
    await user.click(within(await screen.findByRole('group', { name: 'The step it waits for' })).getByRole('button', { name: 'Run anyway' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(screen.queryByRole('alert')).toBeNull();
  });

  const earlier = entryOf(1, { last: false });
  const later = { ...entry, after: [earlier.id], requires_success: false };
  const toggle = () => within(flow()).getByRole('switch', { name: 'Last run must succeed' });

  it('toggle sends PUT with If-Match, reads the queue again and shows the stored value', async () => {
    const user = userEvent.setup();
    const stored = { ...chainOf([earlier, { ...later, requires_success: true }]), revision: 'bbbbbbbbbbbbbbbb' };
    vi.mocked(fetch).mockImplementation(async () => json({ ...later, requires_success: true }, '"bbbbbbbbbbbbbbbb"'));
    const onrefresh = vi.fn(async () => stored);
    const view = render(ChainTab, { props: { queue: chainOf([earlier, later]), next: open, onrefresh } });

    expect(within(flow()).getAllByRole('switch')).toHaveLength(1);
    expect(toggle()).toHaveAttribute('aria-checked', 'false');
    await user.click(toggle());
    await waitFor(() => expect(onrefresh).toHaveBeenCalledOnce());
    const [address, init] = vi.mocked(fetch).mock.calls.find(([, sent]) => sent?.method === 'PUT')!;
    expect([new URL(String(address), location.href).pathname, init?.body]).toEqual([`/api/queue/${later.id}`, '{"requires_success":true}']);
    expect(new Headers(init?.headers).get('If-Match')).toBe('"aaaaaaaaaaaaaaaa"');
    expect(get(notices)).toEqual([]);

    // The switch and the arrow both read the queue: they turn when the stored value comes back.
    await view.rerender({ queue: stored });
    expect(toggle()).toHaveAttribute('aria-checked', 'true');
    expect(within(flow()).getByText('✓ must succeed')).toBeVisible();
  });

  it('412 keeps the stored state, says that the queue changed and reads it again', async () => {
    const user = userEvent.setup();
    vi.mocked(fetch).mockImplementation(async () => new Response(JSON.stringify({ error: 'The queue changed.', code: 'queue_changed' }), { status: 412, headers: { 'Content-Type': 'application/json' } }));
    const server = { ...chainOf([earlier, later]), revision: 'bbbbbbbbbbbbbbbb' };
    const onrefresh = vi.fn(async () => server);
    const view = render(ChainTab, { props: { queue: chainOf([earlier, later]), next: open, onrefresh } });

    await user.click(toggle());
    // Its own sentence: nothing that was typed is kept here, the switch went back to the stored value.
    await waitFor(() => expect(get(notices).map((notice) => notice.text)).toEqual(['The queue changed meanwhile. The switch shows what is stored; try again.']));
    await waitFor(() => expect(onrefresh).toHaveBeenCalledOnce());
    await view.rerender({ queue: server });
    // Not what was asked for: what the server has.
    expect(toggle()).toHaveAttribute('aria-checked', 'false');
  });

  it('says why a prompt is held above the two ways on', async () => {
    const user = userEvent.setup();
    const link = { run: working.id, step: '2a-build.md' };
    const held = { ...entry, after_steps: [link], requires_success: true, when: { code: 'blocked' as const, issue: '2a-build failed', reason: 'parent_failed', step: link, retry: true } };
    vi.mocked(fetch).mockImplementation(async () => json({ ...held, content: '# Follow up', utf8: true, too_large: false, options: {} }));
    render(ChainTab, { props: { queue: chainOf([held]), next: open } });

    await user.click(details());
    const group = await screen.findByRole('group', { name: 'The step it waits for' });
    expect(within(group).getByText('Skipped: the previous step failed')).toBeVisible();
    expect(within(group).getByRole('button', { name: 'Run anyway' })).toBeEnabled();
  });

  it('removes a prompt from the queue only after asking', async () => {
    const user = userEvent.setup();
    const onrefresh = vi.fn(async () => empty);
    render(ChainTab, { props: { queue, next: closed, onrefresh } });
    await user.click(details());
    const dialog = await screen.findByRole('dialog', { name: '2a follow-up.md' });
    await user.click(within(dialog).getByRole('button', { name: 'Remove from the queue' }));
    const question = within(dialog).getByRole('alertdialog', { name: 'Remove follow-up.md?' });
    await user.click(within(question).getByRole('button', { name: 'Remove prompt' }));

    await waitFor(() => expect(onrefresh).toHaveBeenCalledOnce());
    const removed = vi.mocked(fetch).mock.calls.find(([, init]) => init?.method === 'DELETE');
    expect(String(removed?.[0])).toMatch(new RegExp(`/api/queue/${entry.id}$`));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: '2a follow-up.md' })).toBeNull());
  });

  it('says inside the question why a prompt was not removed, and removes it at the next answer', async () => {
    const user = userEvent.setup();
    const onrefresh = vi.fn(async () => queue);
    let deletes = 0;
    const read = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input, init) => init?.method !== 'DELETE' ? read(input, init)
      : ++deletes === 1 ? refused('The queue changed. Look at it and try again.', 'queue_changed') : json({ ok: true }));
    render(ChainTab, { props: { queue, next: closed, onrefresh } });
    await user.click(details());
    const dialog = await screen.findByRole('dialog', { name: '2a follow-up.md' });
    await user.click(within(dialog).getByRole('button', { name: 'Remove from the queue' }));
    const question = within(dialog).getByRole('alertdialog', { name: 'Remove follow-up.md?' });
    await user.click(within(question).getByRole('button', { name: 'Remove prompt' }));

    expect(await within(question).findByRole('alert')).toHaveTextContent('The queue changed while you were choosing.');
    expect(screen.getAllByRole('alert')).toHaveLength(1);
    await waitFor(() => expect(within(question).getByRole('button', { name: 'Remove prompt' })).toBeEnabled());
    await user.click(within(question).getByRole('button', { name: 'Remove prompt' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: '2a follow-up.md' })).toBeNull());
    expect(deletes).toBe(2);
  });

  it('gives the size of a prompt of one byte', async () => {
    vi.mocked(fetch).mockResolvedValue(json({ ...entry, bytes: 1, content: '#', utf8: true, options: {} }));
    render(ChainTab, { props: { queue } });
    await userEvent.setup().click(details());
    expect(await screen.findByText('1 B')).toBeVisible();
  });

  it('uses the shared instant format for the time a prompt was added', async () => {
    render(ChainTab, { props: { queue } });
    await userEvent.setup().click(details());

    expect(await screen.findByText(instant(entry.added))).toBeVisible();
  });

  it('saves with the ETag of the prompt even after the queue on screen changed', async () => {
    const user = userEvent.setup();
    const view = render(ChainTab, { props: { queue } });
    await user.click(details());
    const dialog = await screen.findByRole('dialog', { name: '2a follow-up.md' });
    await user.clear(within(dialog).getByLabelText('File name'));
    await user.type(within(dialog).getByLabelText('File name'), 'renamed.md');
    await view.rerender({ queue: { ...queue, revision: 'bbbbbbbbbbbbbbbb' } });
    await user.click(within(dialog).getByRole('button', { name: 'Save changes' }));

    await waitFor(() => expect(fetch).toHaveBeenCalledWith(expect.stringContaining(`/api/queue/${entry.id}`), expect.objectContaining({ method: 'PUT' })));
    const put = vi.mocked(fetch).mock.calls.find(([url, init]) => String(url).endsWith(`/api/queue/${entry.id}`) && init?.method === 'PUT');
    expect(new Headers(put?.[1]?.headers).get('If-Match')).toBe('"aaaaaaaaaaaaaaaa"');
  });

  it('keeps the text when another prompt of the queue changed and retries with the new ETag', async () => {
    const user = userEvent.setup();
    let writes = 0;
    let reads = 0;
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).endsWith(`/api/queue/${entry.id}`) && (!init?.method || init.method === 'GET')) {
        reads += 1;
        return reads === 1
          ? json({ ...entry, content: '# Follow up', utf8: true, too_large: false, options: {} })
          : json({ ...entry, content: '# Follow up', utf8: true, too_large: false, options: {} }, '"bbbbbbbbbbbbbbbb"');
      }
      if (init?.method === 'PUT' && ++writes === 1) {
        return new Response(JSON.stringify({ error: 'The queue changed.', code: 'queue_changed' }), {
          status: 412, headers: { 'Content-Type': 'application/json' }
        });
      }
      return json({ ...entry, name: 'renamed.md' }, '"cccccccccccccccc"');
    });
    const refreshed = { ...queue, revision: 'bbbbbbbbbbbbbbbb' };
    const onrefresh = async () => refreshed;
    render(ChainTab, { props: { queue, onrefresh } });
    await user.click(details());
    const dialog = await screen.findByRole('dialog', { name: '2a follow-up.md' });
    await user.clear(within(dialog).getByLabelText('File name'));
    await user.type(within(dialog).getByLabelText('File name'), 'renamed.md');
    await user.type(within(dialog).getByLabelText('Prompt text'), ' changed');

    await user.click(within(dialog).getByRole('button', { name: 'Save changes' }));
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('The queue changed while you were choosing');
    expect(within(dialog).getByLabelText('File name')).toHaveValue('renamed.md');
    expect(within(dialog).getByLabelText('Prompt text')).toHaveValue('# Follow up changed');
    await user.click(within(dialog).getByRole('button', { name: 'Save changes' }));
    await waitFor(() => expect(writes).toBe(2));

    const puts = vi.mocked(fetch).mock.calls.filter(([, init]) => init?.method === 'PUT');
    expect(new Headers(puts[0][1]?.headers).get('If-Match')).toBe('"aaaaaaaaaaaaaaaa"');
    expect(new Headers(puts[1][1]?.headers).get('If-Match')).toBe('"bbbbbbbbbbbbbbbb"');
    expect(JSON.parse(String(puts[1][1]?.body))).toEqual({ name: 'renamed.md', content: '# Follow up changed' });
  });

  it('uses the latest version after the same prompt changed', async () => {
    const user = userEvent.setup();
    let reads = 0;
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).endsWith(`/api/queue/${entry.id}`) && (!init?.method || init.method === 'GET')) {
        reads += 1;
        return reads === 1
          ? json({ ...entry, content: '# Follow up', utf8: true, too_large: false, options: {} })
          : json({ ...entry, name: 'other-tab.md', content: '# Other tab', utf8: true, too_large: false, options: {} }, '"bbbbbbbbbbbbbbbb"');
      }
      if (init?.method === 'PUT') {
        return new Response(JSON.stringify({ error: 'The queue changed.', code: 'queue_changed' }), {
          status: 412, headers: { 'Content-Type': 'application/json' }
        });
      }
      return json(queue);
    });
    const seen: string[] = [];
    Element.prototype.scrollIntoView = function () { seen.push(this.textContent ?? ''); };
    render(ChainTab, { props: { queue, onrefresh: async () => ({ ...queue, revision: 'bbbbbbbbbbbbbbbb' }) } });
    await user.click(details());
    const dialog = await screen.findByRole('dialog', { name: '2a follow-up.md' });
    await user.clear(within(dialog).getByLabelText('File name'));
    await user.type(within(dialog).getByLabelText('File name'), 'my-name.md');
    await user.click(within(dialog).getByRole('button', { name: 'Save changes' }));

    const conflict = await within(dialog).findByRole('region', { name: 'This prompt changed while you were editing' });
    // The bar with Save changes lies over the end of the sheet, so the question comes into sight by itself.
    expect(seen.at(-1)).toContain('This prompt changed while you were editing');
    Reflect.deleteProperty(Element.prototype, 'scrollIntoView');
    expect(conflict).toHaveTextContent('other-tab.md');
    expect(conflict).toHaveTextContent('# Other tab');
    expect(within(dialog).getByLabelText('File name')).toHaveValue('my-name.md');
    expect(within(dialog).getByLabelText('Prompt text')).toHaveValue('# Other tab');
    expect(within(dialog).getByRole('button', { name: 'Save changes' })).toBeDisabled();

    await user.click(within(conflict).getByRole('button', { name: 'Use latest version' }));
    expect(within(dialog).getByLabelText('File name')).toHaveValue('other-tab.md');
    expect(within(dialog).getByLabelText('Prompt text')).toHaveValue('# Other tab');
    await user.click(within(dialog).getByRole('button', { name: 'Close' }));
    expect(screen.queryByRole('alertdialog', { name: 'Discard unsaved changes?' })).not.toBeInTheDocument();
  });

  it('keeps edits made during conflict reread and replaces the latest version only after confirmation', async () => {
    const user = userEvent.setup();
    let writes = 0;
    let reads = 0;
    let releaseRead!: (response: Response) => void;
    let signalReadStarted!: () => void;
    const readStarted = new Promise<void>((resolve) => { signalReadStarted = resolve; });
    const readResponse = new Promise<Response>((resolve) => { releaseRead = resolve; });
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).endsWith(`/api/queue/${entry.id}`) && (!init?.method || init.method === 'GET')) {
        reads += 1;
        if (reads === 1) return json({ ...entry, content: '# Follow up', utf8: true, too_large: false, options: {} });
        signalReadStarted();
        return readResponse;
      }
      if (init?.method === 'PUT' && ++writes === 1) {
        return new Response(JSON.stringify({ error: 'The queue changed.', code: 'queue_changed' }), {
          status: 412, headers: { 'Content-Type': 'application/json' }
        });
      }
      return json({ ...entry, name: 'my-name-later.md' }, '"cccccccccccccccc"');
    });
    render(ChainTab, { props: { queue, onrefresh: async () => ({ ...queue, revision: 'bbbbbbbbbbbbbbbb' }) } });
    await user.click(details());
    const dialog = await screen.findByRole('dialog', { name: '2a follow-up.md' });
    const nameInput = within(dialog).getByLabelText('File name');
    const promptInput = within(dialog).getByLabelText('Prompt text');
    await user.clear(nameInput);
    await user.type(nameInput, 'my-name.md');
    await user.type(promptInput, ' changed');
    await user.click(within(dialog).getByRole('button', { name: 'Save changes' }));
    await readStarted;
    await user.type(nameInput, '-later');
    await user.type(promptInput, ' later');
    releaseRead(json({ ...entry, name: 'other-tab.md', content: '# Other tab', utf8: true, too_large: false, options: {} }, '"bbbbbbbbbbbbbbbb"'));

    const conflict = await within(dialog).findByRole('region', { name: 'This prompt changed while you were editing' });
    expect(nameInput).toHaveValue('my-name.md-later');
    expect(promptInput).toHaveValue('# Follow up changed later');
    await user.click(within(conflict).getByRole('button', { name: 'Keep mine' }));
    await user.click(within(dialog).getByRole('button', { name: 'Save changes' }));
    await waitFor(() => expect(writes).toBe(2));

    const puts = vi.mocked(fetch).mock.calls.filter(([, init]) => init?.method === 'PUT');
    expect(new Headers(puts[1][1]?.headers).get('If-Match')).toBe('"bbbbbbbbbbbbbbbb"');
    expect(JSON.parse(String(puts[1][1]?.body))).toEqual({ name: 'my-name.md-later', content: '# Follow up changed later' });
  });

  it('keeps the text readable when the prompt is gone or has started', async () => {
    const user = userEvent.setup();
    let reads = 0;
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).endsWith(`/api/queue/${entry.id}`) && (!init?.method || init.method === 'GET')) {
        reads += 1;
        if (reads === 1) return json({ ...entry, content: '# Follow up', utf8: true, too_large: false, options: {} });
        return new Response(JSON.stringify({ error: 'This prompt is not in the queue.', code: 'not_found' }), {
          status: 404, headers: { 'Content-Type': 'application/json' }
        });
      }
      if (init?.method === 'PUT') {
        return new Response(JSON.stringify({ error: 'The queue changed.', code: 'queue_changed' }), {
          status: 412, headers: { 'Content-Type': 'application/json' }
        });
      }
      return json(queue);
    });
    render(ChainTab, { props: { queue, onrefresh: async () => ({ ...queue, entries: [], chains: [] }) } });
    await user.click(details());
    const dialog = await screen.findByRole('dialog', { name: '2a follow-up.md' });
    await user.type(within(dialog).getByLabelText('Prompt text'), ' changed');
    await user.click(within(dialog).getByRole('button', { name: 'Save changes' }));

    expect(await within(dialog).findByRole('alert')).toHaveTextContent('may have started or been removed');
    expect(within(dialog).getByLabelText('Prompt text')).toHaveValue('# Follow up changed');
    expect(within(dialog).getByRole('button', { name: 'Save changes' })).toBeDisabled();
  });

  it('keeps edits typed during a save dirty after the request succeeds', async () => {
    const user = userEvent.setup();
    let releasePut!: (response: Response) => void;
    let signalPutStarted!: () => void;
    const putStarted = new Promise<void>((resolve) => { signalPutStarted = resolve; });
    const putResponse = new Promise<Response>((resolve) => { releasePut = resolve; });
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).endsWith(`/api/queue/${entry.id}`) && (!init?.method || init.method === 'GET')) {
        return json({ ...entry, content: '# Follow up', utf8: true, too_large: false, options: {} });
      }
      if (init?.method === 'PUT') {
        signalPutStarted();
        return putResponse;
      }
      return json(queue);
    });
    render(ChainTab, { props: { queue } });
    await user.click(details());
    const dialog = await screen.findByRole('dialog', { name: '2a follow-up.md' });
    const text = within(dialog).getByLabelText('Prompt text');
    await user.type(text, ' submitted');
    await user.click(within(dialog).getByRole('button', { name: 'Save changes' }));
    await putStarted;
    await user.type(text, ' later');
    releasePut(json({ ...entry, content: '# Follow up submitted' }, '"bbbbbbbbbbbbbbbb"'));
    await waitFor(() => expect(within(dialog).getByRole('button', { name: 'Save changes' })).toBeEnabled());

    await user.click(within(dialog).getByRole('button', { name: 'Close' }));
    expect(screen.getByRole('alertdialog', { name: 'Discard unsaved changes?' })).toBeVisible();
    expect(text).toHaveValue('# Follow up submitted later');
  });

  it('asks before Close, Escape, or hash navigation discards edits', async () => {
    const user = userEvent.setup();
    render(ChainTab, { props: { queue } });
    await user.click(details());
    const dialog = await screen.findByRole('dialog', { name: '2a follow-up.md' });
    await user.type(within(dialog).getByLabelText('Prompt text'), ' changed');

    await user.click(within(dialog).getByRole('button', { name: 'Close' }));
    expect(screen.getByRole('alertdialog', { name: 'Discard unsaved changes?' })).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Keep editing' }));

    await fireEvent.keyDown(window, { key: 'Escape' });
    expect(screen.getByRole('alertdialog', { name: 'Discard unsaved changes?' })).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Keep editing' }));

    const away = document.createElement('a');
    away.href = '#runs';
    away.textContent = 'Runs';
    document.body.append(away);
    await user.click(away);
    expect(screen.getByRole('alertdialog', { name: 'Discard unsaved changes?' })).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Discard and leave' }));
    expect(location.hash).toBe('#runs');
    away.remove();
  });
});
