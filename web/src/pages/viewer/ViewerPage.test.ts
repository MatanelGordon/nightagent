import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import App from '../../App.svelte';
// App imports a page when its address is first opened. The pages of this file are imported here, so that compiling
// them is not part of a test's wait.
import '../step/StepPage.svelte';
import PagePage from './PagePage.svelte';
import ReportPage from './ReportPage.svelte';
import { lacksAnswer } from './embed';
import type { RunStep } from '../../lib/timeline/run-data';

const step: RunStep = {
  name: '1a-budget.md', chain: 'a', slug: 'budget', status: 'done', attempts: 1, failures: 0, waits: 0,
  started: '2026-12-21T22:39:04Z', finished: '2026-12-21T22:45:52Z', next: '0001-01-01T00:00:00Z',
  events: [], report: 'ready', report_at: '2026-12-21T22:46:39Z', page: false, options: {}
};
const run = {
  id: '2026-12-21_2239', started: '2026-12-21T22:39:02Z', finished: '2026-12-21T22:46:00Z',
  stop: '0001-01-01T00:00:00Z', cutoff: '0001-01-01T00:00:00Z', paused: false, steps: [step]
};
const status = {
  runs: [run], next: '2026-12-22T22:39:00Z', timezone: 'UTC', healthy: true,
  schedule: { start: '22:39', stop_after: '06:00' }
};
const withPage = { ...status, runs: [{ ...run, steps: [{ ...step, page: true }] }] };

afterEach(() => {
  window.location.hash = '';
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe('viewer focus', () => {
  it('adopts generated-document links with the actual prompt extension', async () => {
    const textStep = { ...step, name: '1a-budget.txt' };
    vi.stubGlobal('fetch', vi.fn(async () => Response.json({ ...status, runs: [{ ...run, steps: [textStep] }] })));
    vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined);
    window.location.hash = `#report/${run.id}/${textStep.name}`;
    render(App);
    const frame = await screen.findByTitle(`Report for ${textStep.name}`) as HTMLIFrameElement;
    const frameDocument = frame.contentDocument!;
    frameDocument.append(frameDocument.createElement('html'));
    const body = frameDocument.createElement('body');
    frameDocument.documentElement!.append(body);
    const link = frameDocument.createElement('a');
    link.href = `https://example.test/responses/${run.id}/1a-budget.html`;
    const answer = frameDocument.createElement('a');
    answer.href = `https://example.test/results/${run.id}/1a-budget.md`;
    const actions = frameDocument.createElement('div');
    actions.className = 'actions';
    actions.innerHTML = '<a href="#d">Step details</a><a href="#a">Answer</a><a href="#w">Working diff</a><a href="#r">Rerun this step</a>';
    body.append(link, answer, actions);

    await fireEvent.load(frame);

    expect(link.href).toContain(`#run/${run.id}/${textStep.name}/report`);
    expect(link.target).toBe('_top');
    expect(answer.href).toContain(`#step/${run.id}/${textStep.name}`);
    expect(actions.textContent).toBe('Working diff');
  });

  it('says that a report without an answer section is an old one and offers a new one', async () => {
    const fetched = vi.fn(async () => Response.json(status));
    vi.stubGlobal('fetch', fetched);
    vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined);
    window.location.hash = `#report/${run.id}/${step.name}`;
    render(App);
    const frame = await screen.findByTitle(`Report for ${step.name}`) as HTMLIFrameElement;
    const frameDocument = frame.contentDocument!;
    frameDocument.append(frameDocument.createElement('html'));
    const body = frameDocument.createElement('body');
    frameDocument.documentElement!.append(body);

    // An empty document says nothing.
    expect(lacksAnswer(frame)).toBe(false);
    await fireEvent.load(frame);
    expect(screen.queryByText(/made before answers were included/)).toBeNull();

    // Neither does a document that is no report, such as an error text.
    body.innerHTML = '<pre>404 page not found</pre>';
    expect(lacksAnswer(frame)).toBe(false);
    await fireEvent.load(frame);
    expect(screen.queryByText(/made before answers were included/)).toBeNull();
    expect(screen.getByRole('button', { name: 'Regenerate report' })).toBeVisible();

    body.innerHTML = '<h2 id="what-happened">Summary</h2><p>Done.</p>';
    expect(lacksAnswer(frame)).toBe(true);
    await fireEvent.load(frame);
    const line = await screen.findByText(/This report was made before answers were included\./);
    expect(line).toHaveAttribute('role', 'status');
    const generate = screen.getByRole('button', { name: 'Generate report' });
    expect(line.contains(generate)).toBe(true);
    // One button for the one request.
    expect(screen.queryByRole('button', { name: 'Regenerate report' })).toBeNull();
    await userEvent.click(generate);
    await waitFor(() => expect(fetched.mock.calls.some((call) => JSON.stringify(call).includes('report'))).toBe(true));

    body.innerHTML = '<h2 id="what-happened">Summary</h2><h2 id="answer">Answer</h2><p>Done.</p>';
    expect(lacksAnswer(frame)).toBe(false);
    await fireEvent.load(frame);
    await waitFor(() => expect(screen.queryByText(/made before answers were included/)).toBeNull());
    expect(screen.queryByRole('button', { name: 'Generate report' })).toBeNull();
  });

  it('stacks the header on a phone: the whole title, the run, then one row of links that scrolls', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => Response.json(status)));
    vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined);
    window.location.hash = `#report/${run.id}/${step.name}`;
    render(App);
    await screen.findByTitle(`Report for ${step.name}`);
    const title = screen.getByRole('heading', { level: 1, name: '1a-budget.md' });
    expect(title).not.toHaveClass('truncate');
    expect(title).toHaveClass('tab:truncate');
    expect(title.parentElement).toHaveClass('w-full', 'tab:w-auto');
    expect(title.nextElementSibling).toHaveTextContent(run.id);
    const links = document.querySelector('[data-viewer-links]')!;
    expect(links).toHaveClass('w-full', 'flex-wrap');
    expect(links).not.toHaveClass('overflow-x-auto');
    expect(title.compareDocumentPosition(links) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it('leads the old address of an answer to its step, and has no tabs for a report alone', async () => {
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => String(input).includes('/results/') ? new Response('The answer') : Response.json(status)));
    vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined);
    window.location.hash = `#raw/${run.id}/${step.name}`;
    render(App);
    await waitFor(() => expect(screen.getByRole('tabpanel', { name: 'Answer' })).toHaveTextContent('The answer'));
    expect(window.location.hash).toBe(`#step/${run.id}/${step.name}`);

    window.location.hash = `#report/${run.id}/${step.name}`;
    await screen.findByRole('link', { name: 'Step details' });
    expect(screen.queryByRole('navigation', { name: 'Views of this step' })).toBeNull();
  });

  it.each([
    ['report', 'page', 'Page'],
    ['page', 'report', 'Report']
  ])('keeps focus on the equivalent view tab from %s to %s', async (from, to, label) => {
    vi.stubGlobal('fetch', vi.fn(async () => Response.json(withPage)));
    vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined);
    window.location.hash = `#${from}/${run.id}/${step.name}`;
    render(App);
    const user = userEvent.setup();

    const tab = await screen.findByRole('link', { name: label });
    tab.focus();
    await user.keyboard('{Enter}');
    await waitFor(() => expect(window.location.hash).toBe(to === 'report' ? `#run/${run.id}/${step.name}/report` : `#${to}/${run.id}/${step.name}`));
    expect(await screen.findByRole('link', { name: label, current: 'page' })).toHaveFocus();
  });

  it.each([
    ['restores the new tab', false],
    ['keeps focus moved elsewhere', true]
  ])('when a poll joins the view load, %s', async (_label, moveFocus) => {
    const replies: Array<(response: Response) => void> = [];
    let controlResponses = false;
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(false);
    vi.stubGlobal('fetch', vi.fn(() => controlResponses
      ? new Promise<Response>((resolve) => replies.push(resolve))
      : Promise.resolve(Response.json(withPage))));
    vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined);
    window.location.hash = `#report/${run.id}/${step.name}`;
    render(App);
    const user = userEvent.setup();
    const page = await screen.findByRole('link', { name: 'Page' });

    controlResponses = true;
    page.focus();
    await user.keyboard('{Enter}');
    await waitFor(() => expect(replies).toHaveLength(1));
    document.dispatchEvent(new Event('visibilitychange'));
    expect(replies).toHaveLength(1);

    const other = screen.getByRole('link', { name: 'NightAgent' });
    if (moveFocus) other.focus();
    replies[0](Response.json(withPage));

    const current = await screen.findByRole('link', { name: 'Page', current: 'page' });
    await waitFor(() => expect(moveFocus ? other : current).toHaveFocus());
  });

  it('reloads the page frame when a fast rerun has a newer terminal result', async () => {
    const first: RunStep = { ...step, page: true };
    let current: RunStep = first;
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(false);
    vi.stubGlobal('fetch', vi.fn(async () => Response.json({ ...status, runs: [{ ...run, steps: [current] }] })));
    vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined);
    window.location.hash = `#page/${run.id}/${step.name}`;
    render(App);
    const firstFrame = await screen.findByTitle(`Page for ${step.name}`);
    await new Promise((resolve) => window.setTimeout(resolve, 0));

    current = {
      ...first,
      attempts: 2,
      finished: '2026-12-21T22:55:52Z',
      output: { state: 'cut', at: '2026-12-21T22:55:53Z', limit_mb: 200 }
    };
    document.dispatchEvent(new Event('visibilitychange'));

    await waitFor(() => expect(screen.getByTitle(`Page for ${step.name}`)).not.toBe(firstFrame));
  });

  it.each(['before', 'after'])('keeps the Page tab focused and usable %s the Next refresh finishes', async (when) => {
    const second = { ...step, page: true, name: '2a-check.md', slug: 'check' };
    const third = { ...step, name: '3a-review.md', slug: 'review' };
    const reportHash = `#run/${run.id}/${second.name}/report`;
    const pageHash = `#page/${run.id}/${second.name}`;
    let finish!: () => void;
    const pending = new Promise<void>((resolve) => { finish = resolve; });
    const refresh = vi.fn(() => pending);
    let refreshed = false;
    vi.stubGlobal('fetch', async () => {
      const refreshing = location.hash === reportHash;
      if (refreshing) { await refresh(); refreshed = true; }
      const current = refreshing ? { ...second, slug: 'updated check' } : second;
      return Response.json({ ...status, runs: [{ ...run, steps: [{ ...step, page: true }, current, third] }] });
    });
    vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined);
    window.history.replaceState(null, '', `#report/${run.id}/${step.name}`);
    render(App);
    const user = userEvent.setup();
    const next = await screen.findByRole('link', { name: 'Next' });
    const pageTab = screen.getByRole('link', { name: 'Page' });

    next.focus();
    await user.keyboard('{Enter}');
    await waitFor(() => expect(refresh).toHaveBeenCalled());
    expect(next).toHaveFocus();
    pageTab.focus();
    expect(pageTab).toHaveFocus();
    expect(pageTab).toHaveAttribute('href', pageHash);
    expect(screen.getByTitle(`Report for ${second.name}`)).toHaveAttribute('src', expect.stringContaining('/2a-check.html'));

    if (when === 'after') {
      finish();
      // The heading already names the step, so wait for the refresh itself and let its data land.
      await waitFor(() => expect(refreshed).toBe(true));
      await new Promise((resolve) => setTimeout(resolve));
      await screen.findByRole('heading', { name: second.name });
      expect(pageTab).toHaveFocus();
    }
    await user.keyboard('{Enter}');
    expect(await screen.findByRole('link', { name: 'Page', current: 'page' })).toHaveFocus();
    expect(location.hash).toBe(pageHash);
    if (when === 'before') finish();
  });
});

describe('viewer while it loads', () => {
  it.each([['report', ReportPage, 'Loading report…'], ['page', PagePage, 'Loading page…']] as const)('waits for a %s in the shared loading state', (kind, page, text) => {
    window.location.hash = `#${kind}/${run.id}/${step.name}`;
    render(page, { fetcher: () => new Promise<Response>(() => undefined), poll: false });
    const waiting = screen.getByRole('status');
    expect(waiting).toHaveAttribute('aria-busy', 'true');
    expect(within(waiting).getByRole('heading', { level: 2, name: text })).toBeVisible();
  });
});
