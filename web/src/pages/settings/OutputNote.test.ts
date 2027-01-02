import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { goBack, visit } from '../../lib/ui/test-history';
import OutputNote from './OutputNote.svelte';
import { bytesOf, fillIn } from './output-note';

const text = 'Put new files in {output_dir}. Keep {output_dir} tidy.';
const base = { text, default_text: text, is_default: true, path: '/srv/output.txt', editable: true, problem: '', output_dir: '/srv/out' };
type Call = { method: string; body?: unknown; match: string | null };

// service plays /api/output-note with one file and one tag. fail is the refusal of the next PUT or DELETE.
function service(start: Partial<typeof base> = {}) {
  let note = { ...base, ...start };
  let tag = 1;
  const calls: Call[] = [];
  const state = { fail: null as null | { status: number; code: string; message: string }, reads: 0, slow: null as null | Promise<void> };
  const answer = () => Response.json(note, { headers: { ETag: `"${tag}"` } });
  vi.stubGlobal('fetch', vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
    const method = init?.method ?? 'GET';
    const match = new Headers(init?.headers).get('If-Match');
    calls.push({ method, body: init?.body ? JSON.parse(String(init.body)) : undefined, match });
    if (method === 'GET') { state.reads += 1; const wait = state.slow; state.slow = null; const body = answer(); await wait; return body; }
    if (state.fail) { const { status, code, message } = state.fail; state.fail = null; return Response.json({ code, message }, { status }); }
    if (match !== `"${tag}"`) return Response.json({ code: 'revision_changed', message: 'The note changed.' }, { status: 412 });
    const body = init?.body ? JSON.parse(String(init.body)) as { text: string } : { text: note.default_text };
    note = { ...note, text: method === 'DELETE' ? note.default_text : body.text, is_default: method === 'DELETE' || body.text === note.default_text };
    tag += 1;
    return answer();
  }));
  return { calls, state, elsewhere: (next: string, more: Partial<typeof base> = {}) => { note = { ...note, text: next, is_default: false, ...more }; tag += 1; } };
}
const mount = (props: Record<string, unknown> = {}) => render(OutputNote, { folder: '/srv/out', savedFolder: '/srv/out', revision: 'a', ...props });
const edit = () => screen.findByRole('button', { name: 'Edit the note' });
const box = () => screen.getByRole('textbox', { name: 'Output note' }) as HTMLTextAreaElement;
const typeText = (value: string) => fireEvent.input(box(), { target: { value } });
const open = async () => { await userEvent.setup().click(await edit()); await screen.findByRole('textbox', { name: 'Output note' }); };
const save = () => screen.getByRole('button', { name: 'Save' });

afterEach(() => { vi.unstubAllGlobals(); window.location.hash = ''; });

describe('OutputNote words and preview', () => {
  it('says that no note is sent while the folder is empty, and shows the text as it is', async () => {
    service();
    mount({ folder: '', savedFolder: '' });
    expect(await screen.findByText('No output folder is set, so no note is sent. Only a prompt that names its own output_dir gets it.')).toBeVisible();
    expect(screen.getByTestId('note-preview')).toHaveTextContent(text);
    expect(screen.getByText('The folder takes the place of {output_dir}.')).toBeVisible();
  });

  it('shows the saved folder in the text, in every place', async () => {
    service();
    mount();
    expect(await screen.findByText('A prompt without a project and without a working folder of its own starts with this note:')).toBeVisible();
    expect(screen.getByTestId('note-preview').textContent).toBe('Put new files in /srv/out. Keep /srv/out tidy.');
    expect(screen.getByText('The built-in text')).toBeVisible();
    expect(screen.getByText('/srv/output.txt')).toBeVisible();
  });

  it('follows the folder of the form and says it is used after saving', async () => {
    service();
    mount({ folder: '/new/out' });
    expect(await screen.findByText(/^After you save, a prompt without a project/)).toBeVisible();
    expect(screen.getByTestId('note-preview').textContent).toBe('Put new files in /new/out. Keep /new/out tidy.');
  });

  it('says so when an emptied folder is not saved yet', async () => {
    service();
    mount({ folder: '' });
    expect(await screen.findByText('The output folder is empty, so after you save no note is sent. Only a prompt that names its own output_dir gets it.')).toBeVisible();
  });

  it('puts a folder with replace patterns in as it is', async () => {
    service({ output_dir: '/a/$&/$1/b' });
    mount({ folder: '/a/$&/$1/b', savedFolder: '/a/$&/$1/b' });
    await edit();
    expect(screen.getByTestId('note-preview').textContent).toBe('Put new files in /a/$&/$1/b. Keep /a/$&/$1/b tidy.');
    expect(fillIn('{output_dir}', '$&')).toBe('$&');
  });

  it('counts bytes, not characters', () => {
    expect(bytesOf('é')).toBe(2);
    expect(bytesOf('€')).toBe(3);
  });

  it('says which text is used when it is the own one', async () => {
    service({ text: 'Mine {output_dir}', is_default: false });
    mount();
    expect(await screen.findByText('Your own text')).toBeVisible();
  });
});

describe('OutputNote reading', () => {
  it('has no button, and says why, when the note cannot be edited', async () => {
    service({ editable: false, problem: 'The file is a folder.' });
    mount();
    expect(await screen.findByText('The file is a folder.')).toBeVisible();
    expect(screen.getByText('/srv/output.txt')).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Edit the note' })).toBeNull();
  });

  it('shows a failed read as a notice with Try again', async () => {
    const fetcher = vi.fn().mockResolvedValueOnce(Response.json({ code: 'no_answer', message: 'The disk does not answer.' }, { status: 503 }));
    vi.stubGlobal('fetch', fetcher);
    mount();
    expect(await screen.findByRole('alert')).toHaveTextContent('The disk does not answer');
    service();
    await userEvent.setup().click(screen.getByRole('button', { name: 'Try again' }));
    expect(await edit()).toBeVisible();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('reads the note again when the revision changes, and drops an older answer', async () => {
    const api = service();
    let release = () => {};
    api.state.slow = new Promise<void>((done) => { release = done; });
    const view = mount();
    await waitFor(() => expect(api.state.reads).toBe(1));
    api.elsewhere('Newer {output_dir}');
    await view.rerender({ revision: 'b' });
    await screen.findByText('Your own text');
    release();
    await new Promise((done) => setTimeout(done, 10));
    expect(screen.getByTestId('note-preview').textContent).toBe('Newer /srv/out');
    expect(api.state.reads).toBe(2);
  });
});

describe('OutputNote editing', () => {
  it('saves with the tag, says so, and gives the focus back', async () => {
    const api = service();
    mount();
    await open();
    expect(save()).toBeDisabled();
    await typeText('Use {output_dir} please.');
    expect(screen.getByTestId('editor-preview').textContent).toBe('Use /srv/out please.');
    await userEvent.setup().click(save());
    expect(await screen.findByText('The note is saved. New sessions use it.')).toBeVisible();
    expect(api.calls.at(-1)).toEqual({ method: 'PUT', body: { text: 'Use {output_dir} please.' }, match: '"1"' });
    expect(screen.queryByRole('textbox', { name: 'Output note' })).toBeNull();
    expect(await edit()).toHaveFocus();
    expect(screen.getByText('Your own text')).toBeVisible();
  });

  it('counts bytes and turns off Save over the limit', async () => {
    service();
    mount();
    await open();
    await typeText('{output_dir}' + 'é'.repeat(2045));
    expect(screen.getByText('4,102 of 4,096 bytes')).toHaveClass('text-bad');
    expect(save()).toBeDisabled();
    expect(screen.getByRole('alert')).toHaveTextContent('over 4,096 bytes');
    await typeText('{output_dir}' + 'é'.repeat(2000));
    expect(screen.getByText('4,012 of 4,096 bytes')).not.toHaveClass('text-bad');
    expect(save()).toBeEnabled();
  });

  it('needs {output_dir}, and says so only after typing', async () => {
    service();
    mount();
    await open();
    expect(screen.queryByRole('alert')).toBeNull();
    await typeText('No folder here.');
    expect(screen.getByRole('alert')).toHaveTextContent('must contain {output_dir}');
    expect(save()).toBeDisabled();
  });

  it('shows the refusal of the service and keeps the text', async () => {
    const api = service();
    mount();
    await open();
    await typeText('Mine {output_dir}');
    api.state.fail = { status: 503, code: 'no_answer', message: 'The disk does not answer.' };
    await userEvent.setup().click(save());
    expect(await screen.findByText(/Not saved: The disk does not answer/)).toBeVisible();
    expect(box()).toHaveValue('Mine {output_dir}');
  });

  it('keeps the typed text in a conflict and lets the person keep it', async () => {
    const api = service();
    mount();
    await open();
    await typeText('Mine {output_dir}');
    api.elsewhere('Theirs {output_dir}');
    const user = userEvent.setup();
    await user.click(save());
    expect(await screen.findByText(/The note was changed elsewhere/)).toBeVisible();
    expect(box()).toHaveValue('Mine {output_dir}');
    await user.click(screen.getByRole('button', { name: 'Keep my text' }));
    expect(box()).toHaveFocus();
    await user.click(save());
    expect(await screen.findByText('The note is saved. New sessions use it.')).toBeVisible();
    expect(api.calls.at(-1)).toMatchObject({ method: 'PUT', match: '"2"', body: { text: 'Mine {output_dir}' } });
  });

  it('takes the saved version in a conflict', async () => {
    const api = service();
    mount();
    await open();
    await typeText('Mine {output_dir}');
    api.elsewhere('Theirs {output_dir}');
    const user = userEvent.setup();
    await user.click(save());
    await user.click(await screen.findByRole('button', { name: 'Use the saved version' }));
    expect(box()).toHaveValue('Theirs {output_dir}');
    expect(box()).toHaveFocus();
    expect(screen.queryByText(/The note was changed elsewhere/)).toBeNull();
    expect(save()).toBeDisabled();
  });
});

describe('OutputNote reset', () => {
  it('asks, deletes with the tag and says the built-in text is used again', async () => {
    const api = service({ text: 'Mine {output_dir}', is_default: false });
    mount();
    await open();
    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: 'Reset to default' }));
    const dialog = await screen.findByRole('alertdialog', { name: 'Reset the output note?' });
    expect(dialog).toHaveTextContent('Your text is deleted and the built-in text is used again.');
    await user.click(within(dialog).getByRole('button', { name: 'Reset to default' }));
    expect(await screen.findByText('The built-in text is used again.')).toBeVisible();
    expect(api.calls.at(-1)).toEqual({ method: 'DELETE', body: {}, match: '"1"' });
    expect(screen.queryByRole('textbox', { name: 'Output note' })).toBeNull();
    expect(screen.getByText('The built-in text')).toBeVisible();
  });

  it('is off while the built-in text is used', async () => {
    service();
    mount();
    await open();
    expect(screen.getByRole('button', { name: 'Reset to default' })).toBeDisabled();
  });
});

describe('OutputNote leaving', () => {
  it('asks before closing typed text, and keeps it when told to', async () => {
    service();
    mount();
    await open();
    await typeText('Mine {output_dir}');
    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    const dialog = await screen.findByRole('alertdialog', { name: 'Discard what you typed?' });
    await user.click(within(dialog).getByRole('button', { name: 'Keep editing' }));
    expect(box()).toHaveValue('Mine {output_dir}');
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    await user.click(within(await screen.findByRole('alertdialog', { name: 'Discard what you typed?' })).getByRole('button', { name: 'Discard' }));
    expect(screen.queryByRole('textbox', { name: 'Output note' })).toBeNull();
    expect(await edit()).toBeVisible();
  });

  it('closes at once when nothing was typed', async () => {
    service();
    mount();
    await open();
    await userEvent.setup().click(screen.getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('textbox', { name: 'Output note' })).toBeNull();
  });

  it('asks on Escape and marks the page as unsaved for a reload', async () => {
    service();
    mount();
    await open();
    await typeText('Mine {output_dir}');
    const reload = new Event('beforeunload', { cancelable: true });
    window.dispatchEvent(reload);
    expect(reload.defaultPrevented).toBe(true);
    await userEvent.setup().keyboard('{Escape}');
    expect(await screen.findByRole('alertdialog', { name: 'Discard what you typed?' })).toBeVisible();
  });

  it('asks when a link is pressed, and then follows it', async () => {
    service();
    mount();
    const link = document.body.appendChild(Object.assign(document.createElement('a'), { href: '#runs', textContent: 'Runs' }));
    await open();
    await typeText('Mine {output_dir}');
    const user = userEvent.setup();
    await fireEvent.click(link);
    await user.click(within(await screen.findByRole('alertdialog', { name: 'Discard what you typed?' })).getByRole('button', { name: 'Keep editing' }));
    expect(window.location.hash).toBe('');
    expect(box()).toHaveValue('Mine {output_dir}');
    await fireEvent.click(link);
    await user.click(within(await screen.findByRole('alertdialog', { name: 'Discard what you typed?' })).getByRole('button', { name: 'Discard' }));
    await waitFor(() => expect(window.location.hash).toBe('#runs'));
    expect(screen.queryByRole('dialog')).toBeNull();
    link.remove();
  });

  it('asks when the browser goes back, and then goes on', async () => {
    service();
    await visit('#runs', '#settings/harness');
    mount();
    await open();
    await typeText('Mine {output_dir}');
    await goBack();
    const dialog = await screen.findByRole('alertdialog', { name: 'Discard what you typed?' });
    expect(window.location.hash).toBe('#settings/harness');
    await userEvent.setup().click(within(dialog).getByRole('button', { name: 'Discard' }));
    await waitFor(() => expect(window.location.hash).toBe('#runs'));
  });
});

describe('OutputNote after another answer', () => {
  it('shows the typed folder until the note was read for it', async () => {
    const api = service();
    const { rerender } = mount();
    await edit();
    let go = () => {};
    api.state.slow = new Promise((done) => { go = done; });
    await rerender({ folder: '/next', savedFolder: '/next', revision: 'b' });
    expect(screen.getByTestId('note-preview').textContent).toBe('Put new files in /next. Keep /next tidy.');
    go();
    await waitFor(() => expect(screen.getByTestId('note-preview')).toHaveTextContent('/srv/out'));
  });

  it('takes the newer of two reads, also when the older one answers first', async () => {
    const api = service();
    const waits = [() => {}, () => {}];
    api.state.slow = new Promise((done) => { waits[0] = done; });
    const { rerender } = mount();
    await waitFor(() => expect(api.state.reads).toBe(1));
    api.elsewhere('Newer {output_dir}');
    api.state.slow = new Promise((done) => { waits[1] = done; });
    await rerender({ revision: 'b' });
    waits[0]();
    await waitFor(() => expect(screen.getByTestId('note-preview')).toHaveTextContent('Keep /srv/out tidy.'));
    waits[1]();
    await waitFor(() => expect(screen.getByTestId('note-preview').textContent).toBe('Newer /srv/out'));
  });

  it('drops a read that was sent before a save', async () => {
    const api = service();
    const { rerender } = mount();
    await open();
    await typeText('Mine {output_dir}');
    let go = () => {};
    api.state.slow = new Promise((done) => { go = done; });
    await rerender({ revision: 'b' });
    await userEvent.setup().click(save());
    await screen.findByText('The note is saved. New sessions use it.');
    go();
    await new Promise((done) => setTimeout(done, 20));
    expect(screen.getByTestId('note-preview').textContent).toBe('Mine /srv/out');
  });

  it('does not say that a note is used while no folder is set, and clears the line with the next settings', async () => {
    service();
    const { rerender } = mount({ folder: '', savedFolder: '' });
    await open();
    await typeText('Mine {output_dir}');
    await userEvent.setup().click(save());
    expect(await screen.findByText('The note is saved. A prompt with an output folder gets it.')).toBeVisible();
    await rerender({ revision: 'b' });
    await waitFor(() => expect(screen.queryByText(/The note is saved/)).toBeNull());
  });

  it('gives the reason and no choice when the changed file is no note any more', async () => {
    const api = service();
    mount();
    await open();
    await typeText('Mine {output_dir}');
    api.elsewhere(text, { editable: false, problem: 'The note file is a symbolic link.' });
    await userEvent.setup().click(save());
    expect(await screen.findByText(/cannot be edited here now\. The note file is a symbolic link\. What you typed is still here\./)).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Keep my text' })).toBeNull();
    expect(box()).toHaveValue('Mine {output_dir}');
  });

  it('shows the newer note after a conflict that was left without a choice', async () => {
    const api = service();
    mount();
    await open();
    await typeText('Mine {output_dir}');
    api.elsewhere('Theirs {output_dir}');
    const user = userEvent.setup();
    await user.click(save());
    await screen.findByText(/The note was changed elsewhere/);
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    await user.click(within(await screen.findByRole('alertdialog', { name: 'Discard what you typed?' })).getByRole('button', { name: 'Discard' }));
    expect(screen.getByTestId('note-preview').textContent).toBe('Theirs /srv/out');
    await open();
    await typeText('Next {output_dir}');
    await user.click(save());
    expect(await screen.findByText('The note is saved. New sessions use it.')).toBeVisible();
  });

  it('takes the choices away when a second conflict finds a file that cannot be edited', async () => {
    const api = service();
    mount();
    await open();
    await typeText('Mine {output_dir}');
    api.elsewhere('Theirs {output_dir}');
    const user = userEvent.setup();
    await user.click(save());
    await screen.findByRole('button', { name: 'Keep my text' });
    api.elsewhere(text, { editable: false, problem: 'It is a link.' });
    await user.click(save());
    expect(await screen.findByText(/cannot be edited here now/)).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Keep my text' })).toBeNull();
  });

  it('waits with the editor while the settings are saved', async () => {
    service();
    const { rerender } = mount({ busy: true });
    expect(await edit()).toBeDisabled();
    await rerender({ busy: false });
    expect(await edit()).toBeEnabled();
  });

  it('brings the notice of a conflict into sight', async () => {
    const api = service();
    mount();
    await open();
    await typeText('Mine {output_dir}');
    api.elsewhere('Theirs {output_dir}');
    const body = box().closest<HTMLElement>('.overflow-y-auto')!;
    body.scrollTop = 200;
    await userEvent.setup().click(save());
    await screen.findByText(/The note was changed elsewhere/);
    await waitFor(() => expect(body.scrollTop).toBe(0));
  });
});

describe('OutputNote with a folder of its own', () => {
  const example = 'k7m2x4q5w3hn6tbd';
  const help = 'The last part is an example. Each prompt gets its own generated name.';

  it('shows the example name after the folder in the preview and says it is an example', async () => {
    service();
    mount({ perStep: true });
    expect(await screen.findByText(help)).toBeVisible();
    expect(screen.getByTestId('note-preview').textContent).toBe(`Put new files in /srv/out/${example}. Keep /srv/out/${example} tidy.`);
  });

  it('puts one slash between the folder and the name, also for a folder that ends with a slash', async () => {
    service({ output_dir: '/srv/out/' });
    mount({ perStep: true, folder: '/srv/out/', savedFolder: '/srv/out/' });
    await screen.findByText(help);
    expect(screen.getByTestId('note-preview').textContent).toContain(`/srv/out/${example}.`);
    expect(screen.getByTestId('note-preview').textContent).not.toContain('//');
  });

  it('shows the same in the preview of the editor', async () => {
    service();
    mount({ perStep: true });
    await open();
    expect(screen.getByTestId('editor-preview').textContent).toBe(`Put new files in /srv/out/${example}. Keep /srv/out/${example} tidy.`);
    expect(screen.getAllByText(help)).toHaveLength(2);
  });

  it('follows a folder that is not saved yet', async () => {
    service();
    mount({ perStep: true, folder: '/new/out' });
    await screen.findByText(help);
    expect(screen.getByTestId('note-preview').textContent).toBe(`Put new files in /new/out/${example}. Keep /new/out/${example} tidy.`);
  });

  it('changes nothing without a folder, and without the switch', async () => {
    service();
    const { unmount } = mount({ perStep: true, folder: '', savedFolder: '' });
    await screen.findByText('The folder takes the place of {output_dir}.');
    expect(screen.queryByText(help)).toBeNull();
    expect(screen.getByTestId('note-preview')).toHaveTextContent(text);
    unmount();
    mount({ perStep: false });
    await screen.findByText('A prompt without a project and without a working folder of its own starts with this note:');
    expect(screen.queryByText(help)).toBeNull();
    expect(screen.getByTestId('note-preview').textContent).toBe('Put new files in /srv/out. Keep /srv/out tidy.');
  });
});
