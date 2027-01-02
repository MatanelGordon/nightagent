import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Project } from './api';
import EditProject from './EditProject.svelte';
import { visit } from '../../lib/ui/test-history';
import { json, project, refused } from './project-test-data';

function answers(...bodies: Array<Response | Promise<Response>>) {
  const fetcher = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) => bodies.shift() ?? json({}));
  vi.stubGlobal('fetch', fetcher);
  return fetcher;
}
const sent = (fetcher: ReturnType<typeof answers>, call = 0) => JSON.parse(String(fetcher.mock.calls[call][1]?.body));
const tagOf = (fetcher: ReturnType<typeof answers>, call = 0) => new Headers(fetcher.mock.calls[call][1]?.headers).get('If-Match');

const stored = (): Project => ({ ...project('web-shop', 'Web shop', '/srv/work/shop'), description: 'The shop.' });
const saved = (changes: Partial<Project> = {}, warnings: string[] = []) => json({ ...stored(), ...changes, warnings }, 200, { ETag: '"t2"' });

async function open(given: Project = stored(), focus?: 'path') {
  const user = userEvent.setup();
  const onsaved = vi.fn();
  const onclose = vi.fn();
  const { unmount } = render(EditProject, { project: given, tag: '"t1"', focus, onsaved, onclose });
  await screen.findByRole('dialog', { name: 'Edit project' });
  return { user, onsaved, onclose, unmount };
}
const box = (name: string) => screen.getByRole('textbox', { name });
const save = () => screen.getByRole('button', { name: /^Save|Saving/ });
async function retype(user: ReturnType<typeof userEvent.setup>, name: string, text: string) {
  await user.clear(box(name));
  if (text) await user.type(box(name), text);
}

describe('the sheet that edits a project', () => {
  afterEach(() => { vi.unstubAllGlobals(); });

  it('shows the stored project under its name, with the help of each field', async () => {
    await open();
    expect(screen.getByRole('heading', { name: 'Edit Web shop' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Close edit project' })).toBeInTheDocument();
    expect(box('Folder')).toHaveValue('/srv/work/shop');
    expect(box('Folder')).toHaveClass('font-mono');
    expect(screen.getByText('The full path. It must exist.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Choose…' })).toBeInTheDocument();
    expect(box('Name')).toHaveValue('Web shop');
    expect(screen.getByText('web-shop')).toBeInTheDocument();
    expect(screen.getByText('It cannot change.')).toBeInTheDocument();
    expect(box('Description, optional')).toHaveValue('The shop.');
    expect(screen.getByText('It is not added to prompts.')).toBeInTheDocument();
    expect(box('Time limit')).toHaveAttribute('placeholder', 'As in Settings');
    expect(screen.getByText('For example 45m or 1h30m.')).toBeInTheDocument();
    expect(box('Retries')).toHaveAttribute('inputmode', 'numeric');
    expect(box('Extra flags')).toHaveClass('font-mono');
    expect(screen.getByText('One per line. Added after those of Settings and before those of a prompt.')).toBeInTheDocument();
    expect(screen.getByText("A prompt's own model, time limit and retries win. Empty uses Settings.")).toBeInTheDocument();
    expect(screen.getByText('Reference files for prompts in this project. The shared context folder stays beside it.')).toBeInTheDocument();
    expect(screen.getByRole('switch', { name: 'One prompt at a time in this folder' })).toBeChecked();
    // Every field counts by now.
    expect(screen.queryByText('Kept and not used yet.')).toBeNull();
    expect(screen.getByText('A second prompt waits until the first one has ended, also in a folder inside or around this one.')).toBeInTheDocument();
    expect(save()).toBeDisabled();
  });

  it('says what the three kinds of decisions mean, and that they change nothing in a run', async () => {
    await open();
    expect(screen.getByText('When you are asked about a prompt')).toBeInTheDocument();
    for (const text of ['Ask about everything that is not certain.', 'Ask about what changes the result.', 'Ask only about what cannot be undone.']) expect(screen.getByText(text)).toBeInTheDocument();
    expect(screen.getByText(/For the questions step that comes later\. It changes nothing in a run\./)).toBeInTheDocument();
    expect(screen.getByRole('radio', { name: /Normal/ })).toBeChecked();
    expect(screen.getAllByRole('radio', { name: /Strict|Normal|Loose/ })[0]).toHaveAttribute('name', 'project-decisions');
  });

  it('puts the focus on Folder when it is asked to', async () => {
    await open(stored(), 'path');
    await waitFor(() => expect(box('Folder')).toHaveFocus());
  });

  it('offers a context folder that the project has, and the managed one only for a managed project', async () => {
    const { user } = await open();
    expect(screen.getByRole('radio', { name: /^None/ })).toBeChecked();
    expect(screen.queryByRole('radio', { name: /One that NightAgent makes/ })).not.toBeInTheDocument();
    expect(screen.queryByRole('textbox', { name: 'Context folder path' })).not.toBeInTheDocument();
    await user.click(screen.getByRole('radio', { name: /A folder you choose/ }));
    expect(box('Context folder path')).toHaveAttribute('placeholder', 'docs/agent');
  });

  it('sends every property, with only the changed one different and nothing null', async () => {
    const fetcher = answers(saved({ name: 'Shop' }));
    const { user, onsaved } = await open();
    await retype(user, 'Name', ' Shop ');
    expect(save()).toBeEnabled();
    await user.click(save());
    await waitFor(() => expect(onsaved).toHaveBeenCalled());
    expect(String(fetcher.mock.calls[0][0])).toMatch(/\/api\/projects\/web-shop$/);
    expect(fetcher.mock.calls[0][1]?.method).toBe('PUT');
    expect(tagOf(fetcher)).toBe('"t1"');
    expect(sent(fetcher)).toEqual({
      name: 'Shop', path: '/srv/work/shop', description: 'The shop.', context: '', decisions: 'normal',
      defaults: { model: '', timeout: '', extra_args: [] }, one_at_a_time: true
    });
    expect(onsaved).toHaveBeenCalledWith({ project: expect.objectContaining({ name: 'Shop' }), tag: '"t2"', warnings: [] });
  });

  it('sends what was typed into the other fields', async () => {
    const fetcher = answers(saved());
    const { user } = await open();
    await user.click(screen.getByRole('radio', { name: /Strict/ }));
    await user.click(screen.getByRole('radio', { name: /A folder you choose/ }));
    await user.type(box('Context folder path'), ' docs/agent ');
    await user.type(box('Model'), ' qwen ');
    await user.type(box('Time limit'), '1h30m');
    await user.type(box('Retries'), '3');
    await user.type(box('Extra flags'), ' --a \n--b');
    await user.click(screen.getByRole('switch', { name: 'One prompt at a time in this folder' }));
    await user.click(save());
    await waitFor(() => expect(fetcher).toHaveBeenCalled());
    expect(sent(fetcher)).toEqual({
      name: 'Web shop', path: '/srv/work/shop', description: 'The shop.', context: 'docs/agent', decisions: 'strict',
      defaults: { model: 'qwen', timeout: '1h30m', max_retries: 3, extra_args: [' --a ', '--b'] }, one_at_a_time: false
    });
  });

  it('sends an argument that was not touched exactly as it is stored', async () => {
    const fetcher = answers(saved());
    const given = { ...stored(), defaults: { model: ' m ', timeout: '', max_retries: 0, extra_args: ['--prompt=a\nb', ' x '] } };
    const { user } = await open(given);
    await retype(user, 'Name', 'Shop');
    await user.click(save());
    await waitFor(() => expect(fetcher).toHaveBeenCalled());
    expect(sent(fetcher).defaults).toEqual({ model: ' m ', timeout: '', max_retries: 0, extra_args: ['--prompt=a\nb', ' x '] });
  });

  it('says that a change of the flags splits a stored one that has a line break, and only then', async () => {
    const odd = { ...stored(), defaults: { ...stored().defaults, extra_args: ['--note', 'one\ntwo'] } };
    const { unmount } = await open(odd);
    expect(screen.getByText(/A stored flag here is empty or has a line break/)).toBeInTheDocument();
    unmount();
    await open({ ...odd, defaults: { ...odd.defaults, extra_args: ['--note', 'one'] } });
    expect(screen.getByText('One per line. Added after those of Settings and before those of a prompt.')).toBeInTheDocument();
  });

  it('asks when the person leaves the page with something typed', async () => {
    const { user } = await open();
    await user.type(box('Name'), '!');
    const link = document.createElement('a');
    link.href = '#runs';
    document.body.append(link);
    await user.click(link);
    link.remove();
    expect(screen.getByRole('alertdialog', { name: 'Discard what you typed?' })).toBeInTheDocument();
    expect(window.location.hash).not.toBe('#runs');
  });

  it('asks before the browser goes back, too', async () => {
    const { user } = await open();
    await user.type(box('Name'), '!');
    await visit('#runs');
    expect(await screen.findByRole('alertdialog', { name: 'Discard what you typed?' })).toBeInTheDocument();
  });

  it('keeps the temporary setting of a managed project and does not let the folder change', async () => {
    // The first answer is the settings, read for the help of the days.
    const fetcher = answers(json({}), saved());
    const given = { ...stored(), managed: true, context: 'managed', temporary: { days: 7 }, origin: { kind: 'empty' } };
    const { user } = await open(given);
    expect(screen.queryByRole('textbox', { name: 'Folder' })).not.toBeInTheDocument();
    expect(screen.getByText('/srv/work/shop')).toBeInTheDocument();
    expect(screen.getByRole('radio', { name: /One that NightAgent makes/ })).toBeChecked();
    await retype(user, 'Name', 'Shop');
    await user.click(save());
    await waitFor(() => expect(fetcher).toHaveBeenCalled());
    expect(sent(fetcher, 1)).toMatchObject({ context: 'managed', temporary: { days: 7 }, path: '/srv/work/shop' });
  });

  it.each([
    ['Name', '', 'Give it a name.'],
    ['Folder', 'srv/x', 'Use a full path that starts with /.'],
    ['Retries', '3x', 'A whole number.']
  ])('does not send a wrong %s', async (field, text, message) => {
    const fetcher = answers();
    const { user } = await open();
    await retype(user, field, text);
    await user.click(save());
    expect(await screen.findByText(message)).toBeInTheDocument();
    expect(fetcher).not.toHaveBeenCalled();
    expect(box(field)).toHaveAttribute('aria-invalid', 'true');
    expect(box(field)).toHaveFocus();
    await user.type(box(field), '/');
    expect(screen.queryByText(message)).not.toBeInTheDocument();
  });

  it('does not send a context folder without a name', async () => {
    const fetcher = answers();
    const { user } = await open({ ...stored(), context: 'docs/agent' });
    await user.clear(box('Context folder path'));
    await user.click(save());
    expect(await screen.findByText('Name a folder in the project, or a full path.')).toBeInTheDocument();
    expect(fetcher).not.toHaveBeenCalled();
    expect(box('Context folder path')).toHaveFocus();
  });

  it('does not save a folder that is still to be named as none', async () => {
    const fetcher = answers();
    const { user } = await open();
    await user.click(screen.getByRole('radio', { name: /^A folder you choose/ }));
    await user.click(save());
    expect(await screen.findByText('Name a folder in the project, or a full path.')).toBeInTheDocument();
    expect(box('Context folder path')).toHaveFocus();
    expect(fetcher).not.toHaveBeenCalled();
  });

  it('empties the retries to go back to Settings', async () => {
    const fetcher = answers(saved());
    const given = { ...stored(), defaults: { model: '', timeout: '', max_retries: 2, extra_args: [] } };
    const { user } = await open(given);
    await user.clear(box('Retries'));
    await user.click(save());
    await waitFor(() => expect(fetcher).toHaveBeenCalled());
    expect(sent(fetcher).defaults).toEqual({ model: '', timeout: '', extra_args: [] });
  });

  it('shows what the service says under the field, also for the time limit', async () => {
    answers(refused(422, 'invalid_project', 'Invalid project.', { 'defaults.timeout': 'Use a time above zero such as 1h.', description: 'Too long.' }));
    const { user } = await open();
    await user.type(box('Time limit'), 'soon');
    await user.click(save());
    expect(await screen.findByText('Use a time above zero such as 1h.')).toBeInTheDocument();
    expect(screen.getByText('Too long.')).toBeInTheDocument();
    expect(box('Description, optional')).toHaveFocus();
    expect(box('Time limit')).toHaveAttribute('aria-invalid', 'true');
    expect(save()).toBeEnabled();
  });

  it('says that another project has the folder', async () => {
    answers(refused(409, 'folder_taken', 'Taken.', { path: 'Taken.' }));
    const { user } = await open();
    await retype(user, 'Folder', '/srv/other');
    await user.click(save());
    expect(await screen.findByText('Another project already has this folder.')).toBeInTheDocument();
    expect(box('Folder')).toHaveFocus();
  });

  it('says under the folder that a run uses the project', async () => {
    const sentence = 'A run that is not finished uses this project, so its folder cannot change.';
    answers(refused(409, 'project_in_use', sentence, { path: sentence }));
    const { user } = await open();
    await retype(user, 'Folder', '/srv/other');
    await user.click(save());
    expect(await screen.findByText(sentence)).toBeInTheDocument();
    expect(box('Folder')).toHaveFocus();
    expect(box('Folder')).toHaveAttribute('aria-invalid', 'true');
  });

  it('shows a refusal without a field of the sheet as an alert at the top', async () => {
    answers(refused(422, 'invalid_project', 'A temporary project is deleted after 1 to 365 days', { other: 'x' }));
    const { user } = await open();
    await retype(user, 'Name', 'Shop');
    await user.click(save());
    expect(await screen.findByText('Not saved: A temporary project is deleted after 1 to 365 days.')).toBeInTheDocument();
    expect(box('Name')).toHaveValue('Shop');
  });

  it('does not say "Not saved" when no answer came, and has the page read again on closing', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => { throw new TypeError('Failed to fetch'); }));
    const { user, onclose } = await open();
    await user.type(box('Name'), '!');
    await user.click(save());
    expect(await screen.findByText(/^NightAgent did not answer, so the change may or may not be saved: /)).toBeInTheDocument();
    expect(screen.queryByText(/Not saved/)).not.toBeInTheDocument();
    expect(box('Name')).toHaveValue('Web shop!');
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    await user.click(await screen.findByRole('button', { name: 'Discard' }));
    expect(onclose).toHaveBeenCalledWith(true);
  });

  it('sends one request only while it saves, and lets nothing close the sheet', async () => {
    let release: (response: Response) => void = () => undefined;
    const fetcher = answers(new Promise<Response>((resolve) => { release = resolve; }));
    const { user, onclose } = await open();
    await retype(user, 'Name', 'Shop');
    await user.click(save());
    await waitFor(() => expect(screen.getByRole('button', { name: 'Saving…' })).toBeDisabled());
    await user.click(screen.getByRole('button', { name: 'Close edit project' }));
    await user.keyboard('{Escape}');
    expect(onclose).not.toHaveBeenCalled();
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
    release(saved());
    await waitFor(() => expect(fetcher).toHaveBeenCalledTimes(1));
  });

  it('saves with Enter in an input, but not while a word is being composed', async () => {
    const fetcher = answers(saved());
    const { user } = await open();
    await retype(user, 'Name', 'Shop');
    await fireEvent.keyDown(box('Name'), { key: 'Enter', isComposing: true });
    expect(fetcher).not.toHaveBeenCalled();
    await user.type(box('Name'), '{Enter}');
    await waitFor(() => expect(fetcher).toHaveBeenCalledTimes(1));
  });

  it('closes at once when nothing was typed, and asks before it throws away what was', async () => {
    const { user, onclose } = await open();
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(onclose).toHaveBeenCalledTimes(1);
  });

  it('asks "Discard what you typed?" when something was typed', async () => {
    const { user, onclose } = await open();
    await retype(user, 'Name', 'Shop');
    await user.click(screen.getByRole('button', { name: 'Close edit project' }));
    expect(await screen.findByRole('alertdialog', { name: 'Discard what you typed?' })).toBeInTheDocument();
    expect(screen.getByText('Your changes have not been saved.')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Keep editing' }));
    expect(onclose).not.toHaveBeenCalled();
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    await user.click(await screen.findByRole('button', { name: 'Discard' }));
    expect(onclose).toHaveBeenCalledTimes(1);
  });

  describe('when the project was changed somewhere else', () => {
    const elsewhere = () => ({ ...stored(), description: 'New text.', defaults: { model: 'qwen', timeout: '', max_retries: null, extra_args: [] } });
    async function conflict(now: Project = elsewhere()) {
      const fetcher = answers(refused(412, 'revision_changed', 'The project was changed.'), json(now, 200, { ETag: '"t2"' }), saved());
      const opened = await open();
      await retype(opened.user, 'Name', 'Shop');
      await opened.user.click(save());
      await screen.findByText('This project was changed somewhere else.');
      return { ...opened, fetcher };
    }

    it('keeps what was typed, locks Save and offers to read again', async () => {
      await conflict();
      expect(screen.getByText('Read it again. What you typed stays here.')).toBeInTheDocument();
      expect(screen.getByRole('alert')).toHaveTextContent('This project was changed somewhere else.');
      expect(box('Name')).toHaveValue('Shop');
      expect(save()).toBeDisabled();
      expect(screen.getByRole('button', { name: 'Read again' })).toHaveFocus();
    });

    it('takes the fields that were not touched, keeps the typed ones and saves with the new tag', async () => {
      const { user, fetcher } = await conflict();
      await user.click(screen.getByRole('button', { name: 'Read again' }));
      const status = await screen.findByRole('status');
      expect(status).toHaveTextContent('Read again. Changed somewhere else: Description, Model. What you typed is kept.');
      expect(status).not.toHaveTextContent('You both changed');
      expect(box('Name')).toHaveValue('Shop');
      expect(box('Description, optional')).toHaveValue('New text.');
      expect(box('Model')).toHaveValue('qwen');
      expect(screen.queryByText('This project was changed somewhere else.')).not.toBeInTheDocument();
      expect(String(fetcher.mock.calls[1][0])).toMatch(/\/api\/projects\/web-shop$/);
      await user.click(save());
      await waitFor(() => expect(fetcher).toHaveBeenCalledTimes(3));
      expect(tagOf(fetcher, 2)).toBe('"t2"');
      expect(sent(fetcher, 2)).toMatchObject({ name: 'Shop', description: 'New text.', defaults: { model: 'qwen' } });
    });

    it('says when a field was changed on both sides to different values', async () => {
      const { user } = await conflict({ ...elsewhere(), name: 'Store' });
      await user.click(screen.getByRole('button', { name: 'Read again' }));
      expect(await screen.findByRole('status')).toHaveTextContent('Changed somewhere else: Name, Description, Model. What you typed is kept. You both changed Name: Save replaces that with yours.');
      expect(box('Name')).toHaveValue('Shop');
    });

    it('does not call it both when both typed the same', async () => {
      const { user } = await conflict({ ...elsewhere(), name: 'Shop' });
      await user.click(screen.getByRole('button', { name: 'Read again' }));
      expect(await screen.findByRole('status')).not.toHaveTextContent('You both changed');
    });

    it('can have nothing left to save after the merge', async () => {
      const { user } = await conflict({ ...elsewhere(), name: 'Shop' });
      await user.click(screen.getByRole('button', { name: 'Read again' }));
      await screen.findByRole('status');
      expect(save()).toBeDisabled();
    });

    it('keeps the conflict and the typed text when reading again fails', async () => {
      const fetcher = answers(refused(412, 'revision_changed', 'The project was changed.'), refused(500, 'internal_error', 'It broke.'));
      const { user } = await open();
      await retype(user, 'Name', 'Shop');
      await user.click(save());
      await user.click(await screen.findByRole('button', { name: 'Read again' }));
      expect(await screen.findByText(/The project could not be read again: It broke\./)).toBeInTheDocument();
      expect(screen.getByText('This project was changed somewhere else.')).toBeInTheDocument();
      expect(box('Name')).toHaveValue('Shop');
      expect(save()).toBeDisabled();
      expect(fetcher).toHaveBeenCalledTimes(2);
    });

    it('says so when the project was removed meanwhile, on Read again', async () => {
      answers(refused(412, 'revision_changed', 'Changed.'), json({ ...stored(), state: 'removed' }, 200, { ETag: '"t3"' }));
      const { user } = await open();
      await retype(user, 'Name', 'Shop');
      await user.click(save());
      await user.click(await screen.findByRole('button', { name: 'Read again' }));
      expect(await screen.findByText('This project was removed somewhere else, so nothing can be saved. What you typed is still here to copy.')).toBeInTheDocument();
      expect(save()).toBeDisabled();
      expect(box('Name')).toBeEnabled();
      expect(box('Name')).toHaveValue('Shop');
    });

    it('says so when the save finds the project removed', async () => {
      answers(refused(404, 'not_found', 'No such project.'));
      const { user } = await open();
      await retype(user, 'Name', 'Shop');
      await user.click(save());
      expect(await screen.findByText('This project was removed somewhere else, so nothing can be saved. What you typed is still here to copy.')).toBeInTheDocument();
      expect(save()).toBeDisabled();
    });

    it('keeps saying which fields Save replaces, until the field is put back', async () => {
      const { user } = await conflict({ ...elsewhere(), name: 'Theirs' });
      await user.click(screen.getByRole('button', { name: 'Read again' }));
      const warning = 'You both changed Name: Save replaces that with yours.';
      expect(await screen.findByRole('status')).toHaveTextContent(warning);
      await user.type(box('Description, optional'), '!');
      expect(screen.getByRole('status')).toHaveTextContent(warning);
      await retype(user, 'Name', 'Theirs');
      expect(screen.getByRole('status')).not.toHaveTextContent('You both changed');
    });

    it('takes a second conflict in a row, and still names what the first one left', async () => {
      const again = { ...elsewhere(), name: 'Theirs', decisions: 'strict' };
      const fetcher = answers(refused(412, 'revision_changed', 'Changed.'), json({ ...elsewhere(), name: 'Theirs' }, 200, { ETag: '"t2"' }),
        refused(412, 'revision_changed', 'Changed.'), json(again, 200, { ETag: '"t3"' }), saved());
      const { user } = await open();
      await retype(user, 'Name', 'Mine');
      await user.click(save());
      await user.click(await screen.findByRole('button', { name: 'Read again' }));
      await waitFor(() => expect(save()).toBeEnabled());
      await user.click(save());
      await user.click(await screen.findByRole('button', { name: 'Read again' }));
      await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('Changed somewhere else: Decisions.'));
      expect(screen.getByRole('status')).toHaveTextContent('You both changed Name');
      await user.click(save());
      await waitFor(() => expect(fetcher).toHaveBeenCalledTimes(5));
      expect(tagOf(fetcher, 4)).toBe('"t3"');
      expect(sent(fetcher, 4)).toMatchObject({ name: 'Mine', description: 'New text.', decisions: 'strict' });
    });

    it('names a field once when both sides change it again', async () => {
      const theirs = (name: string, tag: string) => json({ ...stored(), name }, 200, { ETag: tag });
      answers(refused(412, 'revision_changed', 'Changed.'), theirs('Theirs', '"t2"'), refused(412, 'revision_changed', 'Changed.'), theirs('Theirs 2', '"t3"'), refused(404, 'not_found', 'Gone.'));
      const { user } = await open();
      await retype(user, 'Name', 'Mine');
      for (const round of [1, 2]) {
        await user.click(save());
        await user.click(await screen.findByRole('button', { name: 'Read again' }));
        await waitFor(() => expect(save(), `round ${round}`).toBeEnabled());
      }
      expect(screen.getByRole('status')).toHaveTextContent('You both changed Name: Save replaces that with yours.');
      await user.click(save());
      await screen.findByText(/^This project was removed somewhere else/);
      expect(screen.queryByText(/You both changed/)).not.toBeInTheDocument();
    });

    it('leaves the focus in the field that the person went on to while it was read', async () => {
      let release: (response: Response) => void = () => undefined;
      answers(refused(412, 'revision_changed', 'Changed.'), new Promise<Response>((resolve) => { release = resolve; }));
      const { user } = await open();
      await retype(user, 'Name', 'Shop');
      await user.click(save());
      await user.click(await screen.findByRole('button', { name: 'Read again' }));
      await user.type(box('Model'), 'qw');
      release(json(elsewhere(), 200, { ETag: '"t2"' }));
      await screen.findByText(/^Read again\. Changed/);
      expect(box('Model')).toHaveFocus();
      expect(box('Model')).toHaveValue('qw');
    });

    it('keeps the focus on Read again when it fails, and gives it to the sheet when it works', async () => {
      answers(refused(412, 'revision_changed', 'Changed.'), refused(503, 'no_answer', 'No answer.'), json(elsewhere(), 200, { ETag: '"t2"' }));
      const { user } = await open();
      await retype(user, 'Name', 'Shop');
      await user.click(save());
      await user.click(await screen.findByRole('button', { name: 'Read again' }));
      await screen.findByText(/could not be read again/);
      expect(screen.getByRole('button', { name: 'Read again' })).toHaveFocus();
      await user.keyboard('{Enter}');
      await waitFor(() => expect(screen.getByRole('dialog', { name: 'Edit project' })).toHaveFocus());
    });

    it('tells the page on closing that the project changed elsewhere', async () => {
      const { user, onclose } = await conflict();
      await user.click(screen.getByRole('button', { name: 'Cancel' }));
      await user.click(await screen.findByRole('button', { name: 'Discard' }));
      expect(onclose).toHaveBeenCalledWith(true);
    });
  });
});
