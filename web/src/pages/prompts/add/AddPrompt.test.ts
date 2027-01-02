import { get } from 'svelte/store';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { dismiss, notices } from '../../../lib/notices';
import type { When } from '../../../lib/queue';
import { parseHash } from '../../../lib/router';
import { runAgainHash } from '../../run/presentation';
import AddPrompt from './AddPrompt.svelte';
import { api, confirmTiming, empty, history, historyThree, inboxNamedSource, json, lab, nextNight, noDays, props, sent, share } from './test-fixtures';

const button = (name: string) => screen.getByRole('button', { name });
const whenItStarts = () => screen.getByRole('status', { name: 'When it starts' });
const whatItWaitsFor = () => screen.getByRole('status', { name: 'What it waits for' });
const noSwitch = () => expect(screen.queryByRole('switch')).toBeNull();
const atTheOpening = 'Starts Fri 25 Dec 22:30 UTC, when working hours begin.';
// refuse answers every check and every add as a service does that has no working hours.
function refuse() {
  const normal = api();
  vi.mocked(fetch).mockImplementation(async (input, init) => (
    new URL(String(input)).pathname.endsWith('/api/queue') && init?.method === 'POST'
      ? json({ error: 'No weekday is chosen for the working hours. Choose a weekday and try again.', code: 'no_run' }, 409) : normal(input, init)
  ));
}

describe('AddPrompt', () => {
  beforeEach(() => {
    location.hash = '#prompts/add';
    vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });
    vi.stubGlobal('fetch', api());
  });

  afterEach(() => {
    for (const notice of get(notices)) dismiss(notice.id);
    vi.unstubAllGlobals();
  });

  it('writes a named prompt, preserves the text on a draft name clash, and runs it from Drafts', async () => {
    const user = userEvent.setup();
    const normal = api();
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      const path = new URL(String(input)).pathname;
      if (init?.method === 'PUT' && path.endsWith('/api/prompts/Release%20notes.md'))
        return json({ code: 'name_taken', error: 'A prompt with this name already exists.' }, 409);
      if (init?.method === 'PUT' && path.endsWith('/api/prompts/Release.md'))
        return json({ name: 'Release.md' });
      return normal(input, init);
    });
    render(AddPrompt, { props: props({ queue: empty }) });
    expect(within(screen.getByRole('group', { name: 'Prompt source' })).getByRole('button', { name: 'New prompt' })).toHaveAttribute('aria-pressed', 'true');
    await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Release notes' } });
    await fireEvent.input(screen.getByLabelText('Prompt text'), { target: { value: '# Review the release' } });
    // The editor names the file as it will be saved.
    expect(screen.getByTitle('Release notes.md')).toBeVisible();
    await confirmTiming(user, 'Save draft');
    expect(await screen.findByRole('alert')).toHaveTextContent('A prompt with this name already exists.');
    expect(screen.getByLabelText('Prompt text')).toHaveValue('# Review the release');
    await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Release' } });
    await confirmTiming(user, 'Run now');
    await waitFor(() => expect(location.hash).toBe('#run/2026-12-24_1015'));
    expect(sent('PUT', '/api/prompts/Release.md')).toEqual([{ content: '# Review the release', original: '', draft: true }]);
    expect(sent('POST', '/api/runs')).toEqual([{ file: 'Release.md', source: '' }]);
  });

  it('shows every kept prompt instead of file picking controls on Run again', async () => {
    const user = userEvent.setup();
    render(AddPrompt, { props: props({ params: { run: history[0].run, steps: history.map((item) => item.step).join(',') } }) });

    expect(await screen.findByRole('heading', { name: 'Run again' })).toBeVisible();
    expect(screen.queryByText('Drop one, or pick a waiting file')).not.toBeInTheDocument();
    expect(screen.queryByLabelText('Choose a Markdown file')).not.toBeInTheDocument();
    const first = await screen.findByRole('listitem', { name: history[0].step });
    expect(await within(first).findByText('Check the budget')).toBeVisible();
    expect(first).toHaveTextContent('1.5 KB');
    expect(first).toHaveTextContent('2 files');
    const second = screen.getByRole('listitem', { name: history[1].step });
    expect(await within(second).findByText('Check the result')).toBeVisible();
    expect(second).toHaveTextContent('No files');
    // They keep the links between them, so nothing else can be picked.
    noSwitch();
    for (const row of screen.getAllByRole('button', { name: /^Run after / })) expect(row).toBeDisabled();
    await waitFor(() => expect(button('Add to queue')).toBeEnabled());
    expect(whatItWaitsFor()).toHaveTextContent('They keep the links between them and wait for nothing else.');
    expect(whenItStarts()).toHaveTextContent(atTheOpening);
    expect(screen.getByRole('radio', { name: 'Save draft' })).toBeEnabled();

    await user.click(within(first).getByRole('button', { name: 'View text' }));
    expect(within(first).getByText('# Check the budget')).toBeVisible();
    expect(within(first).getByRole('link', { name: 'Download original' })).toHaveAttribute('href', expect.stringContaining('/raw'));

    await confirmTiming(user, 'Run now');
    await waitFor(() => expect(sent('POST', '/api/runs')).toEqual([{ history_steps: { run: history[0].run, steps: history.map((item) => item.step) } }]));
  });

  it('renames each conflicting kept prompt without putting back successful prompts again', async () => {
    const user = userEvent.setup();
    const normal = api();
    const ondone = vi.fn();
    let attempts = 0;
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      const url = new URL(String(input));
      if (url.pathname.endsWith('/api/history/enqueue')) {
        attempts += 1;
        if (attempts === 1) return json({
          items: [{ run: history[0].run, step: history[0].step, name: history[0].step, source: '', renamed: false, edited: false }],
          failed: { run: history[1].run, step: history[1].step, index: 1, code: 'name_taken', error: `${history[1].step} is already waiting.`, fields: { name: history[1].step } }
        });
        return json({
          items: [{ run: history[1].run, step: history[1].step, name: '2a-retry.md', source: '', renamed: true, edited: false }],
          failed: null
        });
      }
      return normal(input, init);
    });
    render(AddPrompt, { props: props({
      params: { run: history[0].run, steps: history.map((item) => item.step).join(',') }, ondone
    }) });

    await confirmTiming(user, 'Save draft');
    expect(await screen.findByRole('alert')).toHaveTextContent(`1 of 2 put back. ${history[1].step} is already waiting.`);
    const rename = screen.getByLabelText('Use another name');
    expect(rename).toHaveValue(history[1].step);
    await user.clear(rename);
    await user.type(rename, '2a-retry.md');
    await confirmTiming(user, 'Save draft');

    await waitFor(() => expect(ondone).toHaveBeenCalledWith('waiting', ''));
    const requests = vi.mocked(fetch).mock.calls.filter(([url]) => new URL(String(url)).pathname.endsWith('/api/history/enqueue'));
    expect(JSON.parse(String(requests[0][1]?.body))).toEqual({
      items: history.map((item) => ({ run: item.run, step: item.step })), on_conflict: 'fail', draft: true
    });
    expect(JSON.parse(String(requests[1][1]?.body))).toEqual({
      items: [{ run: history[1].run, step: history[1].step, name: '2a-retry.md' }], on_conflict: 'fail', draft: true
    });
  });

  it('keeps every prompt after a refused Save draft item through later conflicts', async () => {
    const user = userEvent.setup();
    const normal = api();
    const ondone = vi.fn();
    let attempts = 0;
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      const url = new URL(String(input));
      const found = historyThree.find((item) => url.pathname.endsWith(`/api/history/${item.run}/${item.step}`));
      if (found) return json(found);
      if (url.pathname.endsWith('/api/history/enqueue')) {
        attempts += 1;
        const request = JSON.parse(String(init?.body)) as { items: Array<{ step: string }> };
        if (attempts === 1) return json({
          items: [{ run: historyThree[0].run, step: historyThree[0].step, name: historyThree[0].step, source: '', renamed: false, edited: false }],
          failed: { run: historyThree[1].run, step: historyThree[1].step, index: 1, code: 'name_taken', error: `${historyThree[1].step} is already waiting.`, fields: {} }
        });
        if (attempts === 2) {
          expect(request.items.map(({ step }) => step)).toEqual([historyThree[1].step, historyThree[2].step]);
          return json({
            items: [{ run: historyThree[1].run, step: historyThree[1].step, name: '2b-follow-up.md', source: '', renamed: true, edited: false }],
            failed: { run: historyThree[2].run, step: historyThree[2].step, index: 1, code: 'name_taken', error: `${historyThree[2].step} is already waiting.`, fields: {} }
          });
        }
        expect(request.items.map(({ step }) => step)).toEqual([historyThree[2].step]);
        return json({ items: [{ run: historyThree[2].run, step: historyThree[2].step, name: '3b-verify.md', source: '', renamed: true, edited: false }], failed: null });
      }
      return normal(input, init);
    });
    render(AddPrompt, { props: props({
      params: { run: historyThree[0].run, steps: historyThree.map((item) => item.step).join(',') }, ondone
    }) });

    await confirmTiming(user, 'Save draft');
    expect(await screen.findByRole('alert')).toHaveTextContent('1 of 3 put back');
    await confirmTiming(user, 'Save draft');
    expect(await screen.findByRole('alert')).toHaveTextContent('1 of 2 put back');
    await confirmTiming(user, 'Save draft');

    await waitFor(() => expect(ondone).toHaveBeenCalledWith('waiting', ''));
    expect(attempts).toBe(3);
  });

  it('opens Run again with its prompts fixed: no file to choose and no place to choose from', async () => {
    const normal = api();
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      const found = historyThree.find((item) => new URL(String(input)).pathname.endsWith(`/api/history/${item.run}/${item.step}`));
      return found ? json(found) : normal(input, init);
    });
    // What Run again writes for names with a comma (#prompts/add/history-list/…) and for the others (#prompts/add/history/…).
    for (const steps of [[historyThree[0].step, 'fix,tests.md'], historyThree.map((item) => item.step)]) {
      const params = parseHash(runAgainHash({ id: historyThree[0].run }, steps.map((name) => ({ name })))).params;
      const view = render(AddPrompt, { props: props({ params }) });
      expect(screen.getByRole('heading', { name: 'Run again' })).toBeVisible();
      for (const step of steps) expect(await screen.findByText(step)).toBeVisible();
      expect(document.querySelector('input[type="file"]')).toBeNull();
      expect(screen.queryByRole('group', { name: 'Prompt source' })).toBeNull();
      expect(screen.queryByRole('group', { name: 'Chosen prompt' })).toBeNull();
      expect(screen.queryByLabelText('Name')).toBeNull();
      expect(screen.queryByLabelText('Prompt text')).toBeNull();
      view.unmount();
    }
  });

  it('adds all selected kept prompts together after the check', async () => {
    const user = userEvent.setup();
    const normal = api();
    const ondone = vi.fn();
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      const url = new URL(String(input));
      const found = historyThree.find((item) => url.pathname.endsWith(`/api/history/${item.run}/${item.step}`));
      return found ? json(found) : normal(input, init);
    });
    render(AddPrompt, { props: props({
      params: { run: historyThree[0].run, steps: historyThree.map((item) => item.step).join(',') }, ondone
    }) });

    await waitFor(() => expect(button('Add to queue')).toBeEnabled());
    await user.click(button('Add to queue'));

    await waitFor(() => expect(ondone).toHaveBeenCalledWith('chain'));
    const posts = sent('POST', '/api/queue');
    expect(posts.length).toBeGreaterThanOrEqual(2);
    for (const body of posts) expect(body.history_steps).toEqual({ run: historyThree[0].run, steps: historyThree.map((item) => item.step) });
  });

  it('says in one sentence when the prompt starts, with what else can be done beside it', async () => {
    const user = userEvent.setup();
    render(AddPrompt, { props: props({ queue: empty }) });

    expect(await screen.findByRole('heading', { name: 'Add a prompt' })).toBeVisible();
    expect(screen.getByRole('radiogroup', { name: 'When it runs' })).toBeVisible();
    expect(screen.queryByText(/next scheduled run/i)).toBeNull();
    // Before a file is chosen there is nothing to say and nothing to do.
    expect(whenItStarts()).toHaveTextContent('Choose a prompt first.');
    expect(screen.queryByRole('radio', { name: 'Run now' })).toBeNull();
    expect(screen.getByRole('radio', { name: 'Save draft' })).toBeDisabled();
    expect(button('Add to queue')).toBeDisabled();
    noSwitch();
    expect(whatItWaitsFor()).toHaveTextContent('Waits for nothing.');

    await user.click(button('Drafts'));
    await user.click(await screen.findByRole('option', { name: /next\.md/ }));
    await waitFor(() => expect(button('Add to queue')).toBeEnabled());
    expect(whenItStarts()).toHaveTextContent(atTheOpening);
    expect(screen.getByRole('radio', { name: 'Run now' })).toHaveAccessibleDescription('Starts now, as a run of its own.');
    expect(screen.getByRole('radio', { name: 'Save draft' })).toHaveAccessibleDescription('Nothing runs it until you choose when.');
    expect(screen.getByRole('radio', { name: 'When working hours open' })).toBeChecked();
  });

  it.each([
    ['right away', { code: 'next' }, 'Starts right away.'],
    ['after the run at work', { code: 'next', behind: '2026-12-24_1000' }, 'Starts after run 2026-12-24_1000.'],
    ['after the prompts it waits for', { code: 'after', after: ['1a first.md'] }, 'Starts after 1a first.md.']
  ] satisfies [string, When, string][])('offers no Run now where it would change nothing: the prompt starts %s', async (_name, when: When, sentence) => {
    vi.stubGlobal('fetch', api(when));
    render(AddPrompt, { props: props({ queue: empty, params: { source: 'inbox', name: 'next.md' } }) });

    await waitFor(() => expect(whenItStarts()).toHaveTextContent(sentence));
    expect(button(when.code === 'next' && !when.behind ? 'Run now' : 'Add to queue')).toBeEnabled();
    expect(screen.queryByRole('radio', { name: 'Run now' })).toBeNull();
    await waitFor(() => expect(screen.getByRole('radio', { name: 'Save draft' })).toBeEnabled());
  });

  it('names the queue choice after the hours only when their opening is what starts the prompt', async () => {
    vi.stubGlobal('fetch', api({ code: 'after', after: ['1a first.md'], at: '2026-12-25T22:30:00Z' }));
    render(AddPrompt, { props: props({ queue: empty, params: { source: 'inbox', name: 'next.md' } }) });

    await waitFor(() => expect(button('Add to queue')).toBeEnabled());
    expect(screen.getByRole('radio', { name: 'Run now' })).toBeVisible();
    expect(screen.getByRole('radio', { name: 'Add to queue' })).toBeChecked();
    expect(screen.queryByRole('radio', { name: 'When working hours open' })).toBeNull();
  });

  it('asks in the order that decides: what the prompt waits for, then when it runs', async () => {
    render(AddPrompt, { props: props() });
    await screen.findByRole('heading', { name: 'What it waits for' });
    const steps = screen.getAllByRole('heading', { level: 3 }).map((heading) => heading.textContent);
    expect(steps.indexOf('What it waits for')).toBeGreaterThan(0);
    expect(steps.indexOf('What it waits for')).toBeLessThan(steps.indexOf('When it runs'));
  });

  it('needs no pick: a prompt waits for nothing unless a step is picked, and Run now is offered only while the hours are closed', async () => {
    const view = render(AddPrompt, { props: props({ params: { source: 'inbox', name: 'next.md' } }) });

    await waitFor(() => expect(whatItWaitsFor()).toHaveTextContent('Waits for nothing.'));
    noSwitch();
    expect(screen.queryByText(/at least one|Choose first/)).toBeNull();
    expect(whenItStarts()).toHaveTextContent(atTheOpening);
    expect(button('Add to queue')).toBeEnabled();
    expect(screen.getByRole('radio', { name: 'Run now' })).toBeVisible();
    expect(sent('POST', '/api/queue').at(-1)).toMatchObject({ source: '', file: 'next.md', new_chain: true, dry_run: true });

    // The hours open: the service then says that it starts right away.
    vi.stubGlobal('fetch', api({ code: 'next' }));
    await view.rerender(props({ params: { source: 'inbox', name: 'next.md' }, next: { ...nextNight, hours: { open: true } } }));
    await waitFor(() => expect(screen.queryByRole('radio', { name: 'Run now' })).toBeNull());
    await waitFor(() => expect(whenItStarts()).toHaveTextContent('Starts right away.'));
  });

  it('adds device text directly without leaving a file in the Inbox', async () => {
    const user = userEvent.setup();
    const ondone = vi.fn();
    render(AddPrompt, { props: props({ queue: empty, ondone }) });

    await user.click(screen.getByRole('button', { name: 'Upload' }));
    await user.upload(await screen.findByLabelText('Choose a Markdown file'), new File(['# Direct\nDo the work.'], 'direct.md', { type: 'text/markdown' }));
    expect(screen.getByText('direct.md')).toBeVisible();
    expect(screen.getByText('21 B · Direct')).toBeVisible();
    await waitFor(() => expect(button('Add to queue')).toBeEnabled());
    await user.click(button('Add to queue'));

    await waitFor(() => expect(ondone).toHaveBeenCalledWith('chain'));
    expect(sent('POST', '/api/queue')).toEqual([
      { name: 'direct.md', content: '# Direct\nDo the work.', new_chain: true, require_run: true, dry_run: true },
      { name: 'direct.md', content: '# Direct\nDo the work.', new_chain: true, require_run: true, dry_run: false }
    ]);
    expect(vi.mocked(fetch).mock.calls.some(([url, init]) => new URL(String(url)).pathname.endsWith('/api/prompts/direct.md') && init?.method === 'PUT')).toBe(false);
  });

  it('runs a new device file now, outside working hours, as a run of its own', async () => {
    const user = userEvent.setup();
    render(AddPrompt, { props: props({ queue: empty }) });
    await user.click(screen.getByRole('button', { name: 'Upload' }));
    await user.upload(await screen.findByLabelText('Choose a Markdown file'), new File(['# Now'], 'now.md', { type: 'text/markdown' }));
    await confirmTiming(user, 'Run now');

    await waitFor(() => expect(location.hash).toBe('#run/2026-12-24_1015'));
    expect(sent('POST', '/api/runs')).toEqual([{ name: 'now.md', content: '# Now' }]);
    expect(sent('POST', '/api/queue').every((body) => body.dry_run)).toBe(true);
  });

  it('runs edited kept text now when nothing else would start it, and says that it waits for the run at work', async () => {
    const user = userEvent.setup();
    refuse();
    render(AddPrompt, { props: props({
      queue: empty, params: { run: history[0].run, steps: history[0].step }, initialHistoryContent: history[0].content,
      next: noDays, onrefresh: vi.fn(async () => noDays), activeRun: '2026-12-24_1000'
    }) });

    await waitFor(() => expect(whenItStarts()).toHaveTextContent('Nothing starts it. No weekday is chosen for the working hours.'));
    expect(within(whenItStarts()).getByRole('link', { name: 'Open settings' })).toHaveAttribute('href', '#settings/schedule');
    expect(button('Add to queue')).toBeDisabled();
    expect(screen.getByRole('radio', { name: 'Run now' })).toHaveAccessibleDescription('Starts as soon as run 2026-12-24_1000 finishes.');

    await user.type(await screen.findByLabelText('Prompt text'), '\nUse the latest figures.');
    await confirmTiming(user, 'Run now');
    await waitFor(() => expect(location.hash).toBe('#run/2026-12-24_1015'));
    expect(sent('POST', '/api/runs')).toEqual([{
      history: { run: history[0].run, step: history[0].step, content: '# Check the budget\nUse the latest figures.' }
    }]);
    expect(get(notices)[0]).toMatchObject({ tone: 'info', text: 'This run starts after 2026-12-24_1000 finishes.' });
  });

  it.each([
    ['a waiting file', { source: 'inbox', name: 'next.md' }],
    ['a rerun', { run: history[0].run, steps: history[0].step }]
  ])('simply adds %s, and cannot while nothing would start it', async (_what, params) => {
    const view = render(AddPrompt, { props: props({ queue: empty, params }) });
    await waitFor(() => expect(button('Add to queue')).toBeEnabled());

    // The working hours are gone: the page asks again, and the service refuses.
    refuse();
    await view.rerender(props({ queue: empty, params, next: noDays, onrefresh: vi.fn(async () => noDays) }));
    await waitFor(() => expect(whenItStarts()).toHaveTextContent('Nothing starts it.'));
    expect(button('Add to queue')).toBeDisabled();
    expect(sent('POST', '/api/queue').every((body) => body.dry_run)).toBe(true);
  });

  it('keeps a shared file where it is and resolves an inbox address after sources arrive', async () => {
    const user = userEvent.setup();
    const view = render(AddPrompt, { props: props({
      queue: empty, params: { source: 'inbox', name: 'next.md' }, sources: []
    }) });
    await waitFor(() => expect(screen.getByRole('radio', { name: 'Save draft' })).toBeEnabled());
    expect(screen.getByRole('radio', { name: 'Save draft' })).toHaveAccessibleDescription('Nothing runs it until you choose when.');

    await view.rerender(props({
      queue: empty, params: { source: 'inbox', name: 'next.md' }, sources: [share, inboxNamedSource]
    }));
    await waitFor(() => expect(button('Add to queue')).toBeEnabled());
    await user.click(button('Add to queue'));
    await waitFor(() => expect(sent('POST', '/api/queue').at(-1)).toMatchObject({ source: 'inbox', file: 'next.md', dry_run: false }));
  });

  it('reads an accepted device file once, derives its title, and never shows a refused file', async () => {
    const user = userEvent.setup();
    render(AddPrompt, { props: props({ queue: empty, sources: [share, lab] }) });
    const markdown = new File(['---\nmodel: fast\n---\n\n## Device title\nMore'], 'device.md', { type: 'text/markdown' });
    const text = vi.spyOn(markdown, 'text');
    await user.click(screen.getByRole('button', { name: 'Upload' }));
    await user.upload(await screen.findByLabelText('Choose a Markdown file'), markdown);
    expect(await screen.findByText('41 B · Device title')).toBeVisible();
    expect(text).toHaveBeenCalledOnce();

    await waitFor(() => expect(button('Add to queue')).toBeEnabled());

    const picker = screen.getByRole('heading', { name: 'The prompt' }).closest('section');
    if (!picker) throw new Error('The file picker was not found.');
    await fireEvent.drop(picker, { dataTransfer: { files: [new File(['pixels'], 'picture.png', { type: 'image/png' })] } });
    // The error is where the file was dropped, and it names the file.
    expect(await within(picker).findByRole('alert')).toHaveTextContent('picture.png is not a .md file. Choose a Markdown file.');
    expect(screen.getAllByRole('alert')).toHaveLength(1);
    expect(screen.queryByText('picture.png')).not.toBeInTheDocument();
    expect(within(picker).getByText('device.md')).toBeVisible();
    // The earlier file is still the choice, so it can still be added.
    expect(button('Add to queue')).toBeEnabled();
  });

  it('names a refused file that was dropped on the page inside the upload area', async () => {
    render(AddPrompt, { props: props({ queue: empty, sources: [share, lab], initialFile: new File(['pixels'], 'picture.png', { type: 'image/png' }) }) });
    const picker = screen.getByRole('heading', { name: 'The prompt' }).closest('section');
    if (!picker) throw new Error('The file picker was not found.');
    expect(await within(picker).findByRole('alert')).toHaveTextContent('picture.png is not a .md file. Choose a Markdown file.');
    expect(within(picker).getByText('Drop a Markdown file here')).toBeInTheDocument();
    expect(screen.getAllByRole('alert')).toHaveLength(1);
  });

  it('names a file that is not Markdown inside the drop zone', async () => {
    const user = userEvent.setup();
    render(AddPrompt, { props: props({ queue: empty, sources: [share, lab] }) });
    await user.click(screen.getByRole('button', { name: 'Upload' }));
    const zone = (await screen.findByText('Drop a Markdown file here')).parentElement;
    if (!zone) throw new Error('The drop zone was not found.');
    await fireEvent.drop(zone, { dataTransfer: { files: [new File(['MZ'], 'bad.exe')] } });
    expect(await within(zone).findByRole('alert')).toHaveTextContent('bad.exe is not a .md file');
    expect(screen.getAllByRole('alert')).toHaveLength(1);

    await user.upload(screen.getByLabelText('Choose a Markdown file'), new File(['# Good\n'], 'good.md', { type: 'text/markdown' }));
    expect(await screen.findByText('good.md')).toBeVisible();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('shows the answer destination as a note under the prompt, with no fourth step', async () => {
    render(AddPrompt, { props: props({ queue: empty, initialFile: new File(['# Review'], 'notes.md'), sources: [share] }) });
    const answer = await screen.findByRole('note', { name: 'Answer destination' });
    expect(answer).toHaveTextContent('Answer stays in NightAgent');
    expect(screen.queryByRole('heading', { name: 'Where the answer goes' })).toBeNull();
    expect(screen.getAllByRole('heading', { level: 3 })).toHaveLength(3);
  });

  it('waits for a picked step, and for nothing again once the pick is taken back', async () => {
    const user = userEvent.setup();
    render(AddPrompt, { props: props({ params: { source: 'inbox', name: 'next.md' } }) });
    await waitFor(() => expect(whatItWaitsFor()).toHaveTextContent('Waits for nothing.'));
    const tail = screen.getAllByRole('button', { name: /^Run after / }).at(-1)!;

    await user.click(tail);
    await waitFor(() => expect(whatItWaitsFor()).toHaveTextContent(/^Runs after .+ finishes, as the next step of its chain\.$/));
    expect(sent('POST', '/api/queue').at(-1)).not.toHaveProperty('new_chain');
    expect(sent('POST', '/api/queue').at(-1)?.after).toHaveLength(1);

    await user.click(tail);
    await waitFor(() => expect(whatItWaitsFor()).toHaveTextContent('Waits for nothing.'));
    expect(sent('POST', '/api/queue').at(-1)).toMatchObject({ new_chain: true, dry_run: true });
    expect(sent('POST', '/api/queue').at(-1)).not.toHaveProperty('after');
    expect(button('Add to queue')).toBeEnabled();
  });

  it('does not draw a flow canvas when a chosen prompt has nothing to wait for', async () => {
    render(AddPrompt, { props: props({ queue: empty, params: { source: 'inbox', name: 'next.md' } }) });
    expect(await screen.findByRole('status', { name: 'What it waits for' })).toHaveTextContent('Waits for nothing.');
    expect(screen.queryByLabelText(/waits for flow canvas/)).not.toBeInTheDocument();
  });

  it('says so when there is nothing to pick', async () => {
    render(AddPrompt, { props: props({ queue: empty }) });

    expect(await screen.findByText('Waits for nothing.')).toBeVisible();
    noSwitch();
  });

  it('keeps prompt corrections inline and puts other start failures in a keyed notice', async () => {
    const user = userEvent.setup();
    const normal = api();
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      if (new URL(String(input)).pathname.endsWith('/api/runs')) {
        return json({ error: '1a-budget.md cannot run: prompt text is empty.', code: 'invalid_prompt', retryable: false }, 409);
      }
      return normal(input, init);
    });
    const view = render(AddPrompt, { props: props({ params: { run: history[0].run, steps: history[0].step } }) });
    await confirmTiming(user, 'Run now');
    expect(await screen.findByRole('alert')).toHaveTextContent('1a-budget.md cannot run: prompt text is empty.');
    expect(get(notices)).toHaveLength(0);

    vi.mocked(fetch).mockImplementation(async (input, init) => {
      if (new URL(String(input)).pathname.endsWith('/api/runs')) {
        return json({ error: 'internal detail', code: 'start_failed', retryable: false }, 500);
      }
      return normal(input, init);
    });
    await view.rerender(props({ params: { run: history[0].run, steps: history[0].step } }));
    await confirmTiming(user, 'Run now');
    await waitFor(() => expect(get(notices)[0]).toMatchObject({
      tone: 'error', key: 'add-prompt', text: 'The run could not start. The Activity page has the details.'
    }));
  });

  it('puts a failure of the add itself in the add-prompt notice', async () => {
    const user = userEvent.setup();
    const normal = api();
    let failRequest = false;
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      const body = init?.body ? JSON.parse(String(init.body)) : {};
      if (failRequest && new URL(String(input)).pathname.endsWith('/api/queue') && body.dry_run === false) {
        return json({ error: 'internal detail', code: 'queue_failed' }, 500);
      }
      return normal(input, init);
    });
    render(AddPrompt, { props: props({ queue: empty, params: { source: 'inbox', name: 'next.md' } }) });
    await waitFor(() => expect(button('Add to queue')).toBeEnabled());

    failRequest = true;
    await user.click(button('Add to queue'));

    await waitFor(() => expect(get(notices)[0]).toMatchObject({
      tone: 'error', key: 'add-prompt', text: 'The prompt could not be added. Try again or check the Activity page.'
    }));
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  const write = async (name: string, text: string) => {
    await fireEvent.input(screen.getByLabelText('Name'), { target: { value: name } });
    await fireEvent.input(screen.getByLabelText('Prompt text'), { target: { value: text } });
  };

  it('keeps the written name and text while another source is looked at or a file is dropped', async () => {
    const user = userEvent.setup();
    render(AddPrompt, { props: props({ queue: empty }) });
    await write('Release', '# Review the release');
    for (const other of ['Upload', 'Drafts']) {
      await user.click(button(other));
      expect(button('Add to queue')).toBeDisabled();
      await user.click(button('New prompt'));
      expect(screen.getByLabelText('Name')).toHaveValue('Release');
      expect(screen.getByLabelText('Prompt text')).toHaveValue('# Review the release');
    }
    const picker = screen.getByRole('heading', { name: 'The prompt' }).closest('section')!;
    await fireEvent.drop(picker, { dataTransfer: { files: [new File(['# Dropped'], 'dropped.md')] } });
    expect(await screen.findByText('dropped.md')).toBeVisible();
    await waitFor(() => expect(sent('POST', '/api/queue').at(-1)).toMatchObject({ name: 'dropped.md', content: '# Dropped' }));
    await user.click(button('New prompt'));
    expect(screen.getByLabelText('Prompt text')).toHaveValue('# Review the release');
    await waitFor(() => expect(button('Add to queue')).toBeEnabled());
    await user.click(button('Add to queue'));
    await waitFor(() => expect(sent('PUT', '/api/prompts/Release.md')).toEqual([{ content: '# Review the release', original: '', draft: true }]));
  });

  it.each([
    ['Run again', { run: history[0].run, steps: history[0].step }],
    ['a draft', { source: 'inbox', name: 'next.md' }]
  ])('closes %s without a question until something is changed', async (_what, params) => {
    const user = userEvent.setup();
    const oncancel = vi.fn();
    render(AddPrompt, { props: props({ params, oncancel }) });
    await waitFor(() => expect(button('Add to queue')).toBeEnabled());
    // One way out, in the footer.
    expect(screen.queryByRole('button', { name: 'Close' })).toBeNull();
    await user.click(button('Cancel'));
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(oncancel).toHaveBeenCalledOnce();

    await user.click(screen.getAllByRole('button', { name: /^Run after / }).at(-1)!);
    await user.click(button('Cancel'));
    expect(screen.getByRole('alertdialog', { name: 'Discard unsaved prompt changes?' })).toBeVisible();
    expect(oncancel).toHaveBeenCalledOnce();
  });

  it('checks written text once after a rest, and keeps the button and the sentence meanwhile', async () => {
    render(AddPrompt, { props: props({ queue: empty }) });
    await write('Release', '# R');
    await waitFor(() => expect(whenItStarts()).toHaveTextContent(atTheOpening));
    const before = sent('POST', '/api/queue').length;
    expect(before).toBe(1);
    for (const text of ['# Re', '# Rev', '# Revi']) {
      await write('Release', text);
      expect(button('Add to queue')).toBeEnabled();
      expect(whenItStarts()).toHaveTextContent(atTheOpening);
    }
    expect(sent('POST', '/api/queue')).toHaveLength(before);
    await waitFor(() => expect(sent('POST', '/api/queue')).toHaveLength(before + 1));
    expect(sent('POST', '/api/queue').at(-1)).toMatchObject({ content: '# Revi', dry_run: true });
  });

  it('checks the newest text before a click right after typing adds it', async () => {
    const user = userEvent.setup();
    const ondone = vi.fn();
    render(AddPrompt, { props: props({ queue: empty, ondone }) });
    await write('Release', '# First');
    // Only the first answer says what the button does, so nothing can be pressed before it.
    expect(button('Add to queue')).toBeDisabled();
    await waitFor(() => expect(button('Add to queue')).toBeEnabled());
    await write('Release', '# Newest');
    await user.click(button('Add to queue'));
    await waitFor(() => expect(ondone).toHaveBeenCalledWith('chain'));
    expect(sent('POST', '/api/queue')[1]).toMatchObject({ name: 'Release.md', content: '# Newest', dry_run: true });
    expect(sent('PUT', '/api/prompts/Release.md')).toHaveLength(1);
  });

  it('asks before something else is added while written text is set aside', async () => {
    const user = userEvent.setup();
    const ondone = vi.fn();
    render(AddPrompt, { props: props({ queue: empty, ondone }) });
    await write('Release', '# Review the release');
    const picker = screen.getByRole('heading', { name: 'The prompt' }).closest('section')!;
    await fireEvent.drop(picker, { dataTransfer: { files: [new File(['# Dropped'], 'dropped.md')] } });
    await waitFor(() => expect(button('Add to queue')).toBeEnabled());
    await user.click(button('Add to queue'));
    const question = within(screen.getByRole('alertdialog', { name: 'Discard unsaved prompt changes?' }));
    await user.click(question.getByRole('button', { name: 'Keep editing' }));
    expect(ondone).not.toHaveBeenCalled();
    await user.click(button('New prompt'));
    expect(screen.getByLabelText('Prompt text')).toHaveValue('# Review the release');

    await fireEvent.drop(picker, { dataTransfer: { files: [new File(['# Dropped'], 'dropped.md')] } });
    await waitFor(() => expect(button('Add to queue')).toBeEnabled());
    await user.click(button('Add to queue'));
    await user.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Discard and leave' }));
    await waitFor(() => expect(ondone).toHaveBeenCalledWith('chain'));
    expect(sent('POST', '/api/queue').at(-1)).toMatchObject({ name: 'dropped.md', content: '# Dropped' });
  });

  it('writes nothing when the check of a click right after typing is refused', async () => {
    const user = userEvent.setup();
    refuse();
    render(AddPrompt, { props: props({ queue: empty, next: noDays, onrefresh: vi.fn(async () => noDays) }) });
    await write('Release', '# Newest');
    await user.click(button('Add to queue'));
    await waitFor(() => expect(whenItStarts()).toHaveTextContent('Nothing starts it.'));
    expect(sent('PUT', '/api/prompts/Release.md')).toEqual([]);
    expect(screen.getByLabelText('Prompt text')).toHaveValue('# Newest');
  });

  it('numbers only the steps that ask for something', async () => {
    const view = render(AddPrompt, { props: props({ queue: empty }) });
    const number = (name: string) => screen.getByRole('heading', { name }).previousElementSibling?.textContent;
    expect(number('What it waits for')).toBeUndefined();
    expect(number('When it runs')).toBe('2');
    await view.rerender(props());
    expect(number('What it waits for')).toBe('2');
    expect(number('When it runs')).toBe('3');
  });
});
