import { get } from 'svelte/store';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { dismiss, notices } from '../../../lib/notices';
import type { NextRun } from '../../../lib/runs/hours';
import AddPrompt from './AddPrompt.svelte';
import { api, confirmTiming, empty, history, historyThree, json, lab, nextNight, noDays, props, sent, share, waiting } from './test-fixtures';

const button = (name: string) => screen.getByRole('button', { name });
const whenItStarts = () => screen.getByRole('status', { name: 'When it starts' });
const atTheOpening = 'Starts Fri 25 Dec 22:30 UTC, when working hours begin.';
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
    await user.click(button('Drafts'));

    expect(screen.getAllByText('Choose a prompt first.').length).toBeGreaterThan(0);
    expect(screen.queryByText(/drop a Markdown file first/)).toBeNull();
  });

  it('says what a written prompt still lacks beside the disabled button', async () => {
    const user = userEvent.setup();
    render(AddPrompt, { props: props({ queue: empty }) });
    const write = async (label: string, value: string) => fireEvent.input(screen.getByLabelText(label), { target: { value } });

    await write('Prompt text', '# Review the release');
    expect(button('Add to queue')).toBeDisabled();
    expect(whenItStarts()).toHaveTextContent('Give the prompt a name.');
    expect(screen.queryByText('Choose a prompt first.')).toBeNull();

    await write('Prompt text', '');
    await write('Name', 'Release');
    expect(button('Add to queue')).toBeDisabled();
    expect(whenItStarts()).toHaveTextContent('Write the prompt text.');

    await write('Prompt text', '# Review the release');
    await write('Name', 'a/b');
    expect(button('Add to queue')).toBeDisabled();
    expect(whenItStarts()).toHaveTextContent('Enter a name without slashes or a leading dot.');

    // Another source has nothing written: it asks for a prompt again.
    await user.click(button('Upload'));
    expect(whenItStarts()).toHaveTextContent('Choose a prompt first.');
  });

  it('says what a written prompt lacks in What it waits for too, at once', async () => {
    render(AddPrompt, { props: props() });
    const waitsFor = () => screen.getByRole('status', { name: 'What it waits for' });
    expect(waitsFor()).toHaveTextContent('Choose a prompt first.');

    await fireEvent.input(screen.getByLabelText('Prompt text'), { target: { value: '# Review the release' } });
    expect(waitsFor()).toHaveTextContent('Give the prompt a name.');
    expect(screen.queryByText('Choose a prompt first.')).toBeNull();

    await fireEvent.input(screen.getByLabelText('Prompt text'), { target: { value: '' } });
    expect(waitsFor()).toHaveTextContent('Choose a prompt first.');
  });

  it('asks for a prompt again when a dropped file is refused, not for a name that Upload has no field for', async () => {
    render(AddPrompt, { props: props({ queue: empty }) });
    await fireEvent.input(screen.getByLabelText('Prompt text'), { target: { value: '# Review the release' } });
    expect(whenItStarts()).toHaveTextContent('Give the prompt a name.');

    const picker = document.querySelector('[aria-labelledby="add-file"]')!;
    await fireEvent.drop(picker, { dataTransfer: { files: [new File(['notes'], 'notes.txt', { type: 'text/plain' })] } });

    expect(await screen.findByText(/notes\.txt is not a \.md file/)).toBeInTheDocument();
    expect(screen.queryByLabelText('Name')).toBeNull();
    expect(whenItStarts()).toHaveTextContent('Choose a prompt first.');
    expect(screen.queryByText('Give the prompt a name.')).toBeNull();
  });

  it('says beside the disabled button why a name that is taken is refused', async () => {
    answer('POST', '/api/queue', () => json({ code: 'name_taken', error: 'A prompt with this name already exists.' }, 409));
    render(AddPrompt, { props: props({ queue: empty }) });
    await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'plan' } });
    await fireEvent.input(screen.getByLabelText('Prompt text'), { target: { value: '# Plan' } });

    await waitFor(() => expect(whenItStarts()).toHaveTextContent('That name is already in the queue. Choose another name.'));
    expect(button('Add to queue')).toBeDisabled();
  });
});

describe('Add a prompt while nothing would start it', () => {
  function refuseAdd(step: string) {
    answer('POST', '/api/queue', (init) => step === 'save' && JSON.parse(String(init?.body)).dry_run
      ? json({ entry: { ...waiting.items[0], when: { code: 'hours', at: nextNight.at } } }) : json({ error: 'raw refusal', code: 'no_run' }, 409));
  }

  it('says that nothing starts it and why, and still runs it now or keeps it as a draft', async () => {
    const user = userEvent.setup();
    refuseAdd('check');
    render(AddPrompt, { props: props({ queue: empty, next: noDays, onrefresh: vi.fn(async () => noDays) }) });
    await user.click(screen.getByRole('button', { name: 'Upload' }));
    await user.upload(await screen.findByLabelText('Choose a Markdown file'), markdown('plan.md'));

    await waitFor(() => expect(whenItStarts()).toHaveTextContent('Nothing starts it. No weekday is chosen for the working hours.'));
    expect(screen.getByRole('link', { name: 'Open settings' })).toHaveAttribute('href', '#settings/schedule');
    expect(whenItStarts()).not.toHaveTextContent('raw refusal');
    expect(button('Add to queue')).toBeDisabled();
    expect(screen.getByRole('radio', { name: 'Run now' })).toBeEnabled();
    expect(screen.getByRole('radio', { name: 'Save draft' })).toBeEnabled();
    expect(sent('POST', '/api/queue').every((body) => body.dry_run)).toBe(true);
  });

  it('withdraws Run now during a state fault and explains the restart', async () => {
    refuseAdd('check');
    const view = render(AddPrompt, { props: props({ queue: empty, params: nextFile, onrefresh: vi.fn(async () => fault) }) });
    await view.rerender(props({ queue: empty, params: nextFile, next: fault, onrefresh: vi.fn(async () => fault) }));

    await waitFor(() => expect(whenItStarts()).toHaveTextContent(/Nothing starts it\. NightAgent could not save its state\. Restart it/));
    expect(screen.queryByRole('radio', { name: 'Run now' })).toBeNull();
    expect(screen.queryByRole('link', { name: 'Open settings' })).toBeNull();
    expect(button('Add to queue')).toBeDisabled();
  });

  it('says what else can be done when the service refuses the add itself', async () => {
    const user = userEvent.setup();
    const ondone = vi.fn();
    const onrefresh = vi.fn(async () => noDays);
    refuseAdd('save');
    render(AddPrompt, { props: props({ queue: empty, params: nextFile, ondone, onrefresh }) });
    await waitFor(() => expect(button('Add to queue')).toBeEnabled());
    await user.click(button('Add to queue'));

    expect(await screen.findByRole('alert')).toHaveTextContent('Nothing was added. Choose Run now, Save draft, or a weekday in Settings.');
    expect(whenItStarts()).toHaveTextContent('Nothing starts it.');
    expect(button('Add to queue')).toBeDisabled();
    expect(onrefresh).toHaveBeenCalledOnce();
    expect(ondone).not.toHaveBeenCalled();
    await confirmTiming(user, 'Save draft');
    await waitFor(() => expect(ondone).toHaveBeenCalledWith('waiting', ''));
  });

  it('explains the restart when a state fault stops the add after the last check', async () => {
    const user = userEvent.setup();
    refuseAdd('save');
    const shown = { queue: empty, params: nextFile };
    const onrefresh = vi.fn(async () => { await view.rerender(props({ ...shown, next: fault, onrefresh })); return fault; });
    const view = render(AddPrompt, { props: props({ ...shown, onrefresh }) });
    await waitFor(() => expect(button('Add to queue')).toBeEnabled());
    await user.click(button('Add to queue'));

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent(/Nothing was added.*Restart it/);
    expect(alert).not.toHaveTextContent(/Run now/);
    expect(screen.queryByRole('radio', { name: 'Run now' })).toBeNull();
  });

  it('keeps the submitted file while the prompt is being added', async () => {
    const user = userEvent.setup();
    let release!: () => void;
    const pending = new Promise<void>((resolve) => { release = resolve; });
    const normal = api();
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      if (init?.method === 'POST' && JSON.parse(String(init.body)).dry_run === false) await pending;
      return normal(input, init);
    });
    render(AddPrompt, { props: props({ queue: empty }) });
    await user.click(screen.getByRole('button', { name: 'Upload' }));
    await user.upload(await screen.findByLabelText('Choose a Markdown file'), markdown('plan.md'));
    await waitFor(() => expect(button('Add to queue')).toBeEnabled());
    await user.click(button('Add to queue'));
    expect(button('Working…')).toBeDisabled();
    const other = button('Drafts');
    await user.click(other);
    expect.soft(other).toBeDisabled();
    release();
    await waitFor(() => expect(sent('POST', '/api/queue').at(-1)).toMatchObject({ name: 'plan.md', dry_run: false }));
  });

  it.each([
    ['has a copy in the queue', [{ ...waiting.items[0], runs: false, queued: true }], /already in the queue/],
    ['is blocked', [{ ...waiting.items[0], runs: false, blocked: true }], /name fits.*skip/i],
    ['is missing', [], /Check Drafts/]
  ] as const)('cannot call a file a draft when it %s', async (_label, items, reason) => {
    answer('GET', '/api/queue/waiting', () => json({ ...waiting, items }));
    render(AddPrompt, { props: props({ params: nextFile }) });
    await waitFor(() => expect(screen.getByRole('radio', { name: 'Save draft' })).toHaveAccessibleDescription(reason));
    expect(screen.getByRole('radio', { name: 'Save draft' })).toBeDisabled();
  });

  it.each([
    ['does not report a draft if a copy was added to the queue since the file was picked',
      json({ ...waiting, items: [{ ...waiting.items[0], queued: true }] }), /already in the queue/],
    ['does not claim a draft and offers Try again when the final listing fails', json({ error: 'raw error' }, 500), /Check Drafts/]
  ] as const)('%s', async (_label, result, reason) => {
    const user = userEvent.setup();
    const ondone = vi.fn();
    render(AddPrompt, { props: props({ params: nextFile, ondone }) });
    await waitFor(() => expect(screen.getByRole('radio', { name: 'Save draft' })).toBeEnabled());
    answer('GET', '/api/queue/waiting', () => result);
    await confirmTiming(user, 'Save draft');
    await waitFor(() => expect(screen.getByRole('radio', { name: 'Save draft' })).toHaveAccessibleDescription(reason));
    expect(screen.getByRole('radio', { name: 'Save draft' })).toBeDisabled();
    expect(ondone).not.toHaveBeenCalled();
    expect(get(notices)).toEqual([]);
    if (!result.ok) {
      expect(screen.getByRole('alert')).toHaveTextContent('Drafts could not be read.');
      expect(screen.getByRole('group', { name: 'Chosen prompt' })).toHaveTextContent('next.md');
      answer('GET', '/api/queue/waiting', () => json(waiting));
      await user.click(button('Try again'));
      await waitFor(() => expect(screen.getByRole('radio', { name: 'Save draft' })).toBeEnabled());
      expect(screen.queryByRole('alert')).toBeNull();
    }
  });

  it('waits for the listing before offering to keep a draft', async () => {
    // The picker of the project asks for its list too, so every question waits.
    const finish: Array<(value: Response) => void> = [];
    vi.mocked(fetch).mockImplementation(() => new Promise((resolve) => { finish.push(resolve); }));
    render(AddPrompt, { props: props({ params: nextFile, next: noDays }) });
    expect(screen.getByRole('radio', { name: 'Save draft' })).toBeDisabled();
    finish.forEach((answer) => answer(json(waiting)));
    await waitFor(() => expect(screen.getByRole('radio', { name: 'Save draft' })).toBeEnabled());
  });

  it('asks the service again when the working hours change, and says what it answers', async () => {
    const shown = { queue: empty, params: nextFile };
    const view = render(AddPrompt, { props: props(shown) });
    await waitFor(() => expect(whenItStarts()).toHaveTextContent(atTheOpening));
    const asked = sent('POST', '/api/queue').length;

    // A reading that changes nothing asks nothing.
    await view.rerender(props({ ...shown, next: { ...nextNight } }));
    expect(sent('POST', '/api/queue')).toHaveLength(asked);

    vi.stubGlobal('fetch', api({ code: 'next' }));
    await view.rerender(props({ ...shown, next: { ...nextNight, hours: { open: true } } }));
    await waitFor(() => expect(whenItStarts()).toHaveTextContent('Starts right away.'));
    expect(screen.queryByRole('radio', { name: 'Run now' })).toBeNull();
    expect(sent('POST', '/api/queue').every((body) => body.dry_run)).toBe(true);
  });
});

describe('Add a prompt says what happened', () => {
  it('changes the footer without writing or starting anything until it is pressed', async () => {
    const user = userEvent.setup();
    const ondone = vi.fn();
    render(AddPrompt, { props: props({ queue: empty, ondone }) });
    await user.click(screen.getByRole('button', { name: 'Upload' }));
    await user.upload(await screen.findByLabelText('Choose a Markdown file'), markdown('plan.md'));
    await user.click(await screen.findByRole('radio', { name: 'Run now' }));
    expect(button('Run now')).toBeEnabled();
    await user.click(screen.getByRole('radio', { name: 'Save draft' }));
    expect(button('Save draft')).toBeEnabled();
    expect(ondone).not.toHaveBeenCalled();
    expect(sent('POST', '/api/runs')).toEqual([]);
    expect(sent('PUT', '/api/prompts/plan.md')).toEqual([]);
    expect(sent('POST', '/api/queue').every((body) => body.dry_run)).toBe(true);
    await user.click(screen.getByRole('radio', { name: 'When working hours open' }));
    expect(button('Add to queue')).toBeEnabled();
  });

  it('says when one added prompt starts, as the service answered', async () => {
    const user = userEvent.setup();
    const ondone = vi.fn();
    render(AddPrompt, { props: props({ queue: empty, ondone }) });
    await user.click(screen.getByRole('button', { name: 'Upload' }));
    await user.upload(await screen.findByLabelText('Choose a Markdown file'), markdown('plan.md'));
    await waitFor(() => expect(button('Add to queue')).toBeEnabled());
    await user.click(button('Add to queue'));

    await waitFor(() => expect(ondone).toHaveBeenCalledWith('chain'));
    expect(get(notices)).toMatchObject([{ tone: 'success', text: `plan.md was added. ${atTheOpening}` }]);
  });

  it('says the same when it starts right away', async () => {
    const user = userEvent.setup();
    vi.stubGlobal('fetch', api({ code: 'next' }));
    render(AddPrompt, { props: props({ queue: empty, params: nextFile }) });
    await waitFor(() => expect(button('Run now')).toBeEnabled());
    await user.click(button('Run now'));
    await waitFor(() => expect(get(notices)).toMatchObject([{ tone: 'success', text: 'next.md was added. Starts right away.' }]));
  });

  it('says the same when its run has begun before the answer', async () => {
    const user = userEvent.setup();
    const service = api({ code: 'next' });
    vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
      const adds = String(input).endsWith('/api/queue') && String(init?.body).includes('"dry_run":false');
      return adds ? json({ entry: { name: 'next.md' } }) : service(input, init);
    });
    render(AddPrompt, { props: props({ queue: empty, params: nextFile }) });
    await waitFor(() => expect(button('Run now')).toBeEnabled());
    await user.click(button('Run now'));
    await waitFor(() => expect(get(notices)).toMatchObject([{ tone: 'success', text: 'next.md was added. Starts right away.' }]));
  });

  it('counts several added prompts', async () => {
    const user = userEvent.setup();
    answer('POST', '/api/queue', () => json({ entries: historyThree.map((item) => ({ name: item.step, when: { code: 'hours', at: nextNight.at } })) }));
    render(AddPrompt, { props: props({ params: { run: historyThree[0].run, steps: historyThree.map((item) => item.step).join(',') } }) });
    await waitFor(() => expect(button('Add to queue')).toBeEnabled());
    await user.click(button('Add to queue'));
    await waitFor(() => expect(get(notices)).toMatchObject([{ tone: 'success', text: `3 prompts were added. ${atTheOpening}` }]));
  });

  it('leaves a waiting file where it is as a draft, and says so', async () => {
    const user = userEvent.setup();
    const ondone = vi.fn();
    render(AddPrompt, { props: props({ params: { source: 'lab', name: 'next.md' }, sources: [share, lab], ondone }) });
    await confirmTiming(user, 'Save draft');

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
    expect(screen.getByRole('radio', { name: 'Save draft' })).toHaveAccessibleDescription(
      'Nothing runs it until you choose when. It goes back to where it came from.'
    );
    await confirmTiming(user, 'Save draft');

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
    await confirmTiming(user, 'Save draft');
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
    await confirmTiming(user, 'Save draft');
    for (const code of codes) {
      if (code === 'source_gone') {
        await user.click(await screen.findByRole('button', { name: 'Save it in Drafts instead' }));
      } else {
        const name = await screen.findByLabelText('Use another name');
        await user.clear(name);
        await user.type(name, 'other.md');
        await confirmTiming(user, 'Save draft');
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
    await user.click(screen.getByRole('button', { name: 'Upload' }));
    await user.upload(await screen.findByLabelText('Choose a Markdown file'), markdown('1a-plan.md'));
    expect(screen.getByRole('radio', { name: 'Save draft' })).toHaveAccessibleDescription(
      'Nothing runs it until you choose when. It is kept in Drafts.'
    );
    await confirmTiming(user, 'Save draft');

    await waitFor(() => expect(ondone).toHaveBeenCalledWith('waiting', ''));
    expect(sent('PUT', '/api/prompts/1a-plan.md')).toEqual([{ content: '# Plan', original: '', draft: true }]);
    expect(get(notices)).toMatchObject([{
      tone: 'success', text: 'plan.md is a draft. Nothing runs it until you choose when.',
      link: { href: '#prompts/waiting', label: 'Open Drafts' }
    }]);
  });

  it('asks for another name when the name is taken, and keeps the field while it is typed', async () => {
    const user = userEvent.setup();
    const ondone = vi.fn();
    answer('PUT', '/api/prompts/1a-plan.md', () => json({ error: 'A waiting file named plan.md already exists. Choose another name.', code: 'name_taken' }, 409));
    render(AddPrompt, { props: props({ ondone }) });
    await user.click(screen.getByRole('button', { name: 'Upload' }));
    await user.upload(await screen.findByLabelText('Choose a Markdown file'), markdown('1a-plan.md'));
    await confirmTiming(user, 'Save draft');
    expect(await screen.findByRole('alert')).toHaveTextContent('A waiting file named plan.md already exists. Choose another name.');
    expect(ondone).not.toHaveBeenCalled();

    answer('PUT', '/api/prompts/other.md', () => json({ name: 'other.md' }));
    await user.clear(screen.getByLabelText('Use another name'));
    await user.type(screen.getByLabelText('Use another name'), 'other.md');
    await confirmTiming(user, 'Save draft');
    await waitFor(() => expect(ondone).toHaveBeenCalledWith('waiting', ''));
    expect(sent('PUT', '/api/prompts/other.md')).toEqual([{ content: '# Plan', original: '', draft: true }]);
  });

  it('keeps the field for another name while the prompt is checked at every key', async () => {
    const user = userEvent.setup();
    answer('POST', '/api/queue', (init) => {
      const { name } = JSON.parse(String(init?.body));
      if (name === 'plan.md') return json({ error: 'Taken.', code: 'name_taken' }, 409);
      return name.endsWith('.md') ? json({ entry: { name, when: { code: 'next' } } }) : json({ error: 'The name must end in .md.', code: 'invalid_name' }, 422);
    });
    render(AddPrompt, { props: props({ queue: empty }) });
    await user.click(screen.getByRole('button', { name: 'Upload' }));
    await user.upload(await screen.findByLabelText('Choose a Markdown file'), markdown('plan.md'));
    const field = await screen.findByLabelText('Use another name');
    await user.clear(field);
    await user.type(field, 'other.md');
    expect(field).toHaveValue('other.md');
    await waitFor(() => expect(button('Run now')).toBeEnabled());
  });

  it('says why a draft with a wrong option is refused', async () => {
    const user = userEvent.setup();
    const reason = 'Timeout must be a positive duration, such as 25m or 1h15m.';
    answer('PUT', '/api/prompts/plan.md', () => json({ error: reason, code: 'invalid_prompt', fields: { timeout: reason } }, 422));
    render(AddPrompt, { props: props() });
    await user.click(screen.getByRole('button', { name: 'Upload' }));
    await user.upload(await screen.findByLabelText('Choose a Markdown file'), markdown('plan.md'));
    await confirmTiming(user, 'Save draft');
    expect(await screen.findByText(reason)).toBeVisible();
    expect(screen.queryByText(/could not be saved/)).not.toBeInTheDocument();
  });

  it('says what to do when it cannot be saved, without the text of the service', async () => {
    const user = userEvent.setup();
    answer('PUT', '/api/prompts/plan.md', () => json({ error: 'open /srv/inbox: denied' }, 500));
    render(AddPrompt, { props: props() });
    await user.click(screen.getByRole('button', { name: 'Upload' }));
    await user.upload(await screen.findByLabelText('Choose a Markdown file'), markdown('plan.md'));
    await confirmTiming(user, 'Save draft');
    await waitFor(() => expect(get(notices)).toMatchObject([{
      tone: 'error', text: 'The draft could not be saved. Try again or check the Activity page.'
    }]));
  });
});

describe('A waiting file that a start takes by its name', () => {
  beforeEach(() => {
    answer('GET', '/api/queue/waiting', () => json({ ...waiting, by_name: true, items: waiting.items.map((item) => ({ ...item, runs: true })) }));
  });

  it('cannot be kept as a draft', async () => {
    render(AddPrompt, { props: props({ params: nextFile }) });
    await waitFor(() => expect(screen.getByRole('radio', { name: 'Save draft' })).toHaveAccessibleDescription('Prompts here run by their names, so a start takes it anyway.'));
    expect(screen.getByRole('radio', { name: 'Save draft' })).toBeDisabled();
  });
});
