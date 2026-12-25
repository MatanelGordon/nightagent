import { get } from 'svelte/store';
import { render, screen, waitFor } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { dismiss, notices } from '../../../lib/notices';
import { noNextRun, type NextRun } from '../../../lib/runs/nightly';
import AddPrompt from './AddPrompt.svelte';
import { api, empty, history, historyThree, json, lab, nextNight, noDays, props, sent, share, waiting } from './test-fixtures';

const radio = (name: 'Run now' | 'Add to the next scheduled run' | 'Keep it as a draft') => screen.getByRole('radio', { name });
const button = (name: string) => screen.getByRole('button', { name });
const markdown = (name: string) => new File(['# Plan'], name, { type: 'text/markdown' });
const nextFile = { source: 'inbox', name: 'next.md' };
const fault: NextRun = { ...noDays, nightly: { ok: false, code: 'fault' } };

// answer replaces the service's answers for one method and address.
function answer(method: string, path: string, reply: (init?: RequestInit) => Response) {
  const normal = api();
  vi.mocked(fetch).mockImplementation(async (input, init) => (
    new URL(String(input)).pathname === path && (init?.method ?? 'GET') === method ? reply(init) : normal(input, init)
  ));
}

beforeEach(() => {
  location.hash = '#prompts/add';
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });
  vi.stubGlobal('fetch', api());
});

afterEach(() => {
  for (const notice of get(notices)) dismiss(notice.id);
  vi.unstubAllGlobals();
});

describe('Add a prompt before a file is chosen', () => {
  it('asks for the file in words that fit both lists', async () => {
    const user = userEvent.setup();
    render(AddPrompt, { props: props({ sources: [share, lab] }) });
    await user.click(radio('Add to the next scheduled run'));
    await user.click(button('From a share or bucket'));

    expect(screen.getByText('Choose a file first.')).toBeVisible();
    expect(screen.queryByText(/drop a Markdown file first/)).toBeNull();
  });
});

describe('Add a prompt without a next run', () => {
  it.each([
    ['no weekday is selected', noDays, 'No weekday is selected in the schedule. Open schedule'],
    ['the status was never read', noNextRun, 'The next run could not be read. NightAgent tries again in a few seconds. Open schedule']
  ])('asks for a choice and never schedules when %s', async (_when, next, reason) => {
    const user = userEvent.setup();
    render(AddPrompt, { props: props({ queue: empty, next }) });
    await user.upload(await screen.findByLabelText('Choose a Markdown file'), markdown('plan.md'));

    expect(radio('Add to the next scheduled run')).toBeDisabled();
    expect(radio('Add to the next scheduled run')).toHaveAccessibleDescription(reason);
    expect(screen.getByRole('link', { name: 'Open schedule' })).toHaveAttribute('href', '#settings');
    expect(button('Choose when it runs')).toBeDisabled();
    expect(sent('POST', '/api/queue')).toEqual([]);

    await user.click(radio('Keep it as a draft'));
    expect(button('Keep as a draft')).toBeEnabled();
    await user.click(radio('Run now'));
    expect(button('Run now')).toBeEnabled();
  });

  it('withdraws Run now during a state fault and explains the restart', async () => {
    const view = render(AddPrompt, { props: props({ params: nextFile }) });
    await userEvent.setup().click(radio('Run now'));
    await view.rerender(props({ params: nextFile, next: fault }));
    expect(radio('Run now')).toBeDisabled();
    expect(radio('Run now')).toHaveAccessibleDescription(/Restart it/);
    expect(button('Choose when it runs')).toBeDisabled();
  });

  function refuseSchedule(step: string) {
    answer('POST', '/api/queue', (init) => step === 'save' && JSON.parse(String(init?.body)).dry_run
      ? json({}) : json({ error: 'raw refusal', code: 'no_run' }, 409));
  }

  it.each(['check', 'save'])('offers the other choices when the server refuses the %s with no_run', async (step) => {
    const user = userEvent.setup();
    refuseSchedule(step);
    render(AddPrompt, { props: props({ queue: empty }) });
    await user.upload(await screen.findByLabelText('Choose a Markdown file'), markdown('plan.md'));
    if (step === 'save') {
      await waitFor(() => expect(button('Schedule')).toBeEnabled());
      await user.click(button('Schedule'));
    }
    expect(await screen.findByRole('alert')).toHaveTextContent(/Nothing was scheduled.*Run now.*Keep it as a draft/);
    expect(radio('Add to the next scheduled run')).toBeDisabled();
    expect(button('Choose when it runs')).toBeDisabled();
    await user.click(radio('Keep it as a draft'));
    expect(button('Keep as a draft')).toBeEnabled();
  });

  it('explains the restart when a state fault stops the save after the last check', async () => {
    const user = userEvent.setup();
    const onrefresh = vi.fn(async () => fault).mockResolvedValueOnce(nextNight);
    refuseSchedule('save');
    render(AddPrompt, { props: props({ queue: empty, params: nextFile, onrefresh }) });
    await waitFor(() => expect(button('Schedule')).toBeEnabled());
    await user.click(button('Schedule'));
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent(/Nothing was scheduled.*Restart it/);
    expect(alert).not.toHaveTextContent(/Run now/);
    expect(radio('Run now')).toBeDisabled();
    expect(radio('Add to the next scheduled run')).toHaveAccessibleDescription(/Restart it/);
    expect(onrefresh).toHaveBeenCalledTimes(2);
  });

  it('keeps the submitted file while the schedule is being checked', async () => {
    const user = userEvent.setup();
    let release!: () => void;
    const pending = new Promise<void>((resolve) => { release = resolve; });
    render(AddPrompt, { props: props({ queue: empty, onrefresh: async () => { await pending; return nextNight; } }) });
    await user.upload(await screen.findByLabelText('Choose a Markdown file'), markdown('plan.md'));
    await waitFor(() => expect(button('Schedule')).toBeEnabled());
    await user.click(button('Schedule'));
    const other = screen.getByRole('option', { name: /next.md/ });
    await user.click(other);
    expect.soft(other).toBeDisabled();
    release();
    await waitFor(() => expect(sent('POST', '/api/queue').at(-1)).toMatchObject({ name: 'plan.md', dry_run: false }));
  });

  it.each([
    ['has a queued copy', [{ ...waiting.items[0], runs: false, queued: true }], /already queued/],
    ['is blocked', [{ ...waiting.items[0], runs: false, blocked: true }], /name fits.*skip/i],
    ['is missing', [], /Check Waiting/]
  ] as const)('cannot call a file a draft when it %s', async (_label, items, reason) => {
    answer('GET', '/api/queue/waiting', () => json({ ...waiting, items }));
    render(AddPrompt, { props: props({ params: nextFile }) });
    await waitFor(() => expect(radio('Keep it as a draft')).toHaveAccessibleDescription(reason));
    expect(radio('Keep it as a draft')).toBeDisabled();
  });

  it.each([
    ['does not report a draft if a copy was queued since the file was picked',
      json({ ...waiting, items: [{ ...waiting.items[0], queued: true }] }), /already queued/],
    ['does not claim a draft and offers Try again when the final listing fails', json({ error: 'raw error' }, 500), /Check Waiting/]
  ] as const)('%s', async (_label, result, reason) => {
    const user = userEvent.setup();
    const ondone = vi.fn();
    render(AddPrompt, { props: props({ params: nextFile, ondone }) });
    await waitFor(() => expect(radio('Keep it as a draft')).toBeEnabled());
    await user.click(radio('Keep it as a draft'));
    answer('GET', '/api/queue/waiting', () => result);
    await user.click(button('Keep as a draft'));
    await waitFor(() => expect(radio('Keep it as a draft')).toHaveAccessibleDescription(reason));
    expect(radio('Keep it as a draft')).toBeDisabled();
    expect(ondone).not.toHaveBeenCalled();
    expect(get(notices)).toEqual([]);
    if (!result.ok) {
      expect(screen.getByRole('alert')).toHaveTextContent('The Inbox could not be read.');
      expect(screen.getByRole('option', { name: /next.md/ })).toBeVisible();
      answer('GET', '/api/queue/waiting', () => json(waiting));
      await user.click(button('Try again'));
      await waitFor(() => expect(button('Keep as a draft')).toBeEnabled());
      expect(screen.queryByRole('alert')).toBeNull();
    }
  });

  it('waits for the listing before offering to keep a draft', async () => {
    let finish!: (value: Response) => void;
    vi.mocked(fetch).mockImplementation(() => new Promise((resolve) => { finish = resolve; }));
    render(AddPrompt, { props: props({ params: nextFile, next: noDays }) });
    expect(radio('Keep it as a draft')).toBeDisabled();
    finish(json(waiting));
    await waitFor(() => expect(radio('Keep it as a draft')).toBeEnabled());
  });

  it('takes the choice back when the next run disappears, and checks the prompt when there is one again', async () => {
    const user = userEvent.setup();
    const shown = { queue: empty, params: nextFile };
    const view = render(AddPrompt, { props: props(shown) });
    await user.click(radio('Keep it as a draft'));
    await user.click(radio('Add to the next scheduled run'));
    await waitFor(() => expect(button('Schedule')).toBeEnabled());

    await view.rerender(props({ ...shown, next: noDays }));
    expect(radio('Add to the next scheduled run')).not.toBeChecked();
    expect(button('Choose when it runs')).toBeDisabled();

    await view.rerender(props(shown));
    await waitFor(() => expect(button('Schedule')).toBeEnabled());
    expect(sent('POST', '/api/queue').every((body) => body.dry_run)).toBe(true);
  });

  it('keeps another choice when the next run disappears', async () => {
    const user = userEvent.setup();
    const view = render(AddPrompt, { props: props({ params: nextFile }) });
    await user.click(radio('Run now'));
    await view.rerender(props({ params: nextFile, next: noDays }));
    expect(radio('Run now')).toBeChecked();
    expect(button('Run now')).toBeEnabled();
  });

  it('reads the next run again right before the request and sends nothing when it is gone', async () => {
    const user = userEvent.setup();
    const ondone = vi.fn();
    const shown = { queue: empty, params: nextFile, ondone };
    const onrefresh = vi.fn(async () => { await view.rerender(props({ ...shown, next: noDays })); return noDays; });
    const view = render(AddPrompt, { props: props({ ...shown, onrefresh }) });
    await waitFor(() => expect(button('Schedule')).toBeEnabled());
    await user.click(button('Schedule'));

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Nothing was scheduled. No weekday is selected in the schedule. Choose when it runs.'
    );
    expect(onrefresh).toHaveBeenCalledOnce();
    expect(sent('POST', '/api/queue').every((body) => body.dry_run)).toBe(true);
    expect(ondone).not.toHaveBeenCalled();
    expect(button('Choose when it runs')).toBeDisabled();
  });
});

describe('Add a prompt says what happened', () => {
  it('names the run that takes one scheduled prompt', async () => {
    const user = userEvent.setup();
    const ondone = vi.fn();
    render(AddPrompt, { props: props({ queue: empty, ondone }) });
    await user.upload(await screen.findByLabelText('Choose a Markdown file'), markdown('plan.md'));
    await waitFor(() => expect(button('Schedule')).toBeEnabled());
    await user.click(button('Schedule'));

    await waitFor(() => expect(ondone).toHaveBeenCalledWith('queue'));
    expect(get(notices)).toMatchObject([{ tone: 'success', text: 'plan.md: Will run Fri 25 Dec 22:30.' }]);
  });

  it('counts several scheduled prompts', async () => {
    const user = userEvent.setup();
    render(AddPrompt, { props: props({ params: { run: historyThree[0].run, steps: historyThree.map((item) => item.step).join(',') } }) });
    await waitFor(() => expect(button('Schedule')).toBeEnabled());
    await user.click(button('Schedule'));
    await waitFor(() => expect(get(notices)).toMatchObject([{ tone: 'success', text: '3 prompts: Will run Fri 25 Dec 22:30.' }]));
  });

  it('leaves a waiting file where it is as a draft, and says so', async () => {
    const user = userEvent.setup();
    const ondone = vi.fn();
    render(AddPrompt, { props: props({ params: { source: 'lab', name: 'next.md' }, sources: [share, lab], ondone }) });
    await user.click(radio('Keep it as a draft'));
    await user.click(button('Keep as a draft'));

    await waitFor(() => expect(ondone).toHaveBeenCalledWith('waiting', 'lab'));
    expect(get(notices)).toMatchObject([{
      tone: 'success', text: 'next.md is a draft. Nothing runs it until you choose when.',
      link: { href: '#prompts/waiting/lab', label: 'Open Lab share' }
    }]);
    expect(vi.mocked(fetch).mock.calls.every(([, init]) => init?.method !== 'PUT')).toBe(true);
  });

  it('puts kept prompts back as drafts and says so', async () => {
    const user = userEvent.setup();
    const ondone = vi.fn();
    answer('POST', '/api/history/enqueue', () => json({
      items: [{ run: history[0].run, step: history[0].step, name: 'budget.md', source: '', renamed: true, edited: false }], failed: null
    }));
    render(AddPrompt, { props: props({ params: { run: history[0].run, steps: history[0].step }, next: noDays, ondone }) });
    expect(radio('Keep it as a draft')).toHaveAccessibleDescription(
      'Nothing runs it until you choose when. It goes back to where it came from.'
    );
    await user.click(radio('Keep it as a draft'));
    await user.click(button('Keep as a draft'));

    await waitFor(() => expect(ondone).toHaveBeenCalledWith('waiting', ''));
    expect(sent('POST', '/api/history/enqueue')).toEqual([
      { items: [{ run: history[0].run, step: history[0].step }], on_conflict: 'fail', draft: true }
    ]);
    expect(get(notices)).toMatchObject([{ text: 'budget.md is a draft. Nothing runs it until you choose when.' }]);
  });
});

describe('An edited kept prompt', () => {
  const edited = { params: { run: history[0].run, steps: history[0].step }, initialHistoryContent: history[0].content };
  const item = { run: history[0].run, step: history[0].step };
  const items = () => sent('POST', '/api/history/enqueue').map((body) => body.items);

  it.each([
    ['with the text that was changed', ' twice', { content: '# Check the budget twice' }],
    ['as the exact copy when nothing was changed', '', {}]
  ])('goes back as a draft %s', async (_name, more, content) => {
    const user = userEvent.setup();
    const ondone = vi.fn();
    answer('POST', '/api/history/enqueue', () => json({ items: [{ ...item, name: 'budget.md', source: '', renamed: true, edited: true }], failed: null }));
    render(AddPrompt, { props: props({ ...edited, ondone }) });
    if (more) await user.type(await screen.findByLabelText('Prompt text'), more);
    await user.click(radio('Keep it as a draft'));
    await user.click(button('Keep as a draft'));
    await waitFor(() => expect(ondone).toHaveBeenCalledWith('waiting', ''));
    expect(items()).toEqual([[{ ...item, ...content }]]);
  });

  it.each([
    ['the source is gone', ['source_gone'], [{ source: '' }]],
    ['the name is taken', ['name_taken'], [{ name: 'other.md' }]],
    ['the Inbox also needs another name', ['source_gone', 'name_taken'], [{ source: '' }, { source: '', name: 'other.md' }]]
  ] as const)('keeps the changed text and destination when %s', async (_name, codes, retries) => {
    const user = userEvent.setup();
    answer('POST', '/api/history/enqueue', () => {
      const code = codes[items().length - 1];
      return code ? json({ error: 'Refused.', code }, 409)
        : json({ items: [{ ...item, name: 'other.md', source: '', renamed: false, edited: true }], failed: null });
    });
    render(AddPrompt, { props: props(edited) });
    await user.type(await screen.findByLabelText('Prompt text'), ' twice');
    await user.click(radio('Keep it as a draft'));
    await user.click(button('Keep as a draft'));
    for (const code of codes) {
      if (code === 'source_gone') {
        await user.click(await screen.findByRole('button', { name: 'Put it in the inbox instead' }));
      } else {
        const name = await screen.findByLabelText('Use another name');
        await user.clear(name);
        await user.type(name, 'other.md');
        await user.click(button('Keep as a draft'));
      }
    }
    const content = '# Check the budget twice';
    expect(items()).toEqual([{}, ...retries].map((more) => [{ ...item, content, ...more }]));
  });
});

describe('A device file kept as a draft', () => {
  it('is saved as a draft and shown under the name it got', async () => {
    const user = userEvent.setup();
    const ondone = vi.fn();
    answer('PUT', '/api/prompts/1a-plan.md', () => json({ name: 'plan.md' }));
    render(AddPrompt, { props: props({ ondone }) });
    await user.upload(await screen.findByLabelText('Choose a Markdown file'), markdown('1a-plan.md'));
    expect(radio('Keep it as a draft')).toHaveAccessibleDescription(
      'Nothing runs it until you choose when. It is kept in the Inbox.'
    );
    await user.click(radio('Keep it as a draft'));
    await user.click(button('Keep as a draft'));

    await waitFor(() => expect(ondone).toHaveBeenCalledWith('waiting', ''));
    expect(sent('PUT', '/api/prompts/1a-plan.md')).toEqual([{ content: '# Plan', original: '', draft: true }]);
    expect(get(notices)).toMatchObject([{
      tone: 'success', text: 'plan.md is a draft. Nothing runs it until you choose when.',
      link: { href: '#prompts/waiting', label: 'Open Waiting' }
    }]);
  });

  it('asks for another name when the name is taken, and keeps the field while it is typed', async () => {
    const user = userEvent.setup();
    const ondone = vi.fn();
    answer('PUT', '/api/prompts/1a-plan.md', () => json({ error: 'A waiting file named plan.md already exists. Choose another name.', code: 'name_taken' }, 409));
    render(AddPrompt, { props: props({ ondone }) });
    await user.upload(await screen.findByLabelText('Choose a Markdown file'), markdown('1a-plan.md'));
    await user.click(radio('Keep it as a draft'));
    await user.click(button('Keep as a draft'));
    expect(await screen.findByRole('alert')).toHaveTextContent('A waiting file named plan.md already exists. Choose another name.');
    expect(ondone).not.toHaveBeenCalled();

    answer('PUT', '/api/prompts/other.md', () => json({ name: 'other.md' }));
    await user.clear(screen.getByLabelText('Use another name'));
    await user.type(screen.getByLabelText('Use another name'), 'other.md');
    await user.click(button('Keep as a draft'));
    await waitFor(() => expect(ondone).toHaveBeenCalledWith('waiting', ''));
    expect(sent('PUT', '/api/prompts/other.md')).toEqual([{ content: '# Plan', original: '', draft: true }]);
  });

  it('keeps the field for another name while a scheduled prompt is checked at every key', async () => {
    const user = userEvent.setup();
    answer('POST', '/api/queue', (init) => {
      const { name } = JSON.parse(String(init?.body));
      if (name === 'plan.md') return json({ error: 'Taken.', code: 'name_taken' }, 409);
      return name.endsWith('.md') ? json({}) : json({ error: 'The name must end in .md.', code: 'invalid_name' }, 422);
    });
    render(AddPrompt, { props: props({ queue: empty }) });
    await user.upload(await screen.findByLabelText('Choose a Markdown file'), markdown('plan.md'));
    const field = await screen.findByLabelText('Use another name');
    await user.clear(field);
    await user.type(field, 'other.md');
    expect(field).toHaveValue('other.md');
    await waitFor(() => expect(button('Schedule')).toBeEnabled());
  });

  it('says what to do when it cannot be saved, without the text of the service', async () => {
    const user = userEvent.setup();
    answer('PUT', '/api/prompts/plan.md', () => json({ error: 'open /srv/inbox: denied' }, 500));
    render(AddPrompt, { props: props() });
    await user.upload(await screen.findByLabelText('Choose a Markdown file'), markdown('plan.md'));
    await user.click(radio('Keep it as a draft'));
    await user.click(button('Keep as a draft'));
    await waitFor(() => expect(get(notices)).toMatchObject([{
      tone: 'error', text: 'The draft could not be saved. Try again or check the Logs page.'
    }]));
  });
});

describe('A waiting file that a start takes by its name', () => {
  beforeEach(() => {
    answer('GET', '/api/queue/waiting', () => json({ ...waiting, by_name: true, items: waiting.items.map((item) => ({ ...item, runs: true })) }));
  });

  it.each([
    [nextNight, 'Files here run by their names, so the next run takes it anyway.'],
    [noDays, 'Files here run by their names. This one waits because no run is scheduled.']
  ])('cannot be kept as a draft', async (next, reason) => {
    render(AddPrompt, { props: props({ params: nextFile, next }) });
    await waitFor(() => expect(radio('Keep it as a draft')).toHaveAccessibleDescription(reason));
    expect(radio('Keep it as a draft')).toBeDisabled();
  });

  it('takes a draft choice back when such a file is picked', async () => {
    const user = userEvent.setup();
    render(AddPrompt, { props: props() });
    const option = await screen.findByRole('option', { name: /next\.md/ });
    await user.click(radio('Keep it as a draft'));
    expect(button('Keep as a draft')).toBeDisabled();
    await user.click(option);
    expect(radio('Keep it as a draft')).not.toBeChecked();
    expect(button('Choose when it runs')).toBeDisabled();
  });
});
