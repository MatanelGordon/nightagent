import { render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { get } from 'svelte/store';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { dismiss, notices } from '../../lib/notices';
import type { Project } from './api';
import ProjectPage from './ProjectPage.svelte';
import { json, project, refused } from './project-test-data';

function answers(...bodies: Array<Response | Promise<Response>>) {
  const fetcher = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) => bodies.shift() ?? json({}));
  vi.stubGlobal('fetch', fetcher);
  return fetcher;
}
const read = (given: Project, tag = '"t1"') => json(given, 200, { ETag: tag });
const full = (): Project => ({
  ...project('web-shop', 'Web shop', '/srv/work/shop'), description: 'The shop.\nSecond line.', context: 'docs/agent', decisions: 'loose',
  defaults: { model: 'qwen', timeout: '45m', max_retries: 2, extra_args: ['--a', '--b'] }, one_at_a_time: false, status: { folder: 'ok', branch: 'main' }
});
const panel = (name: string) => screen.getByRole('region', { name });

describe('the page of one project', () => {
  beforeEach(() => { window.location.hash = '#project/web-shop'; });
  afterEach(() => { vi.unstubAllGlobals(); for (const item of get(notices)) dismiss(item.id); });

  it('shows every panel of the project', async () => {
    const fetcher = answers(read(full()));
    render(ProjectPage);
    expect(screen.getByText('Loading the project…')).toBeInTheDocument();
    expect(await screen.findByRole('heading', { level: 1, name: 'Web shop' })).toBeInTheDocument();
    expect(String(fetcher.mock.calls[0][0])).toMatch(/\/api\/projects\/web-shop$/);
    expect(screen.getByRole('link', { name: 'Projects' })).toHaveAttribute('href', '#settings/projects');
    expect(screen.getByText('OK')).toBeInTheDocument();
    expect(screen.getAllByText('/srv/work/shop')[0]).toHaveClass('font-mono');
    expect(screen.getByRole('button', { name: 'Edit' })).toBeInTheDocument();
    expect(panel('Description')).toHaveTextContent('The shop.');
    expect(panel('Description')).toHaveTextContent('Second line.');
    const folder = panel('Folder');
    expect(folder).toHaveTextContent('web-shop');
    expect(folder).toHaveTextContent('Existing folder');
    expect(folder).toHaveTextContent('On branch main');
    expect(folder).toHaveTextContent('Several prompts at once');
    expect(folder).toHaveTextContent('This is where the agent will work, not a fence. It can still reach everything that NightAgent’s account can.');
    expect(panel('Context folder')).toHaveTextContent('/srv/work/shop/docs/agent');
    const defaults = panel('Defaults for prompts here');
    for (const text of ['qwen', '45m', '2', '--a', '--b', 'Loose', 'Ask only about what cannot be undone.', 'It changes nothing in a run.']) expect(defaults).toHaveTextContent(text);
    expect(screen.getByText(/^A prompt works in this folder when its front matter names the project:/)).toHaveTextContent('project: web-shop. The context folder, the defaults and one at a time are kept and not used yet.');
    expect(screen.queryByRole('button', { name: /Remove/ })).not.toBeInTheDocument();
  });

  it('shows an empty project in the words of Settings, without a branch row', async () => {
    answers(read(project('web-shop', 'Web shop', '/srv/work/shop')));
    render(ProjectPage);
    await screen.findByRole('heading', { level: 1 });
    expect(panel('Description')).toHaveTextContent('None yet.');
    expect(panel('Folder')).toHaveTextContent('One prompt at a time');
    expect(panel('Folder')).not.toHaveTextContent('branch');
    expect(panel('Context folder')).toHaveTextContent('Only the shared context folder.');
    const defaults = panel('Defaults for prompts here');
    expect(defaults).toHaveTextContent(/Model\s*As in Settings/);
    expect(defaults).toHaveTextContent(/Time limit\s*As in Settings/);
    expect(defaults).toHaveTextContent(/Retries\s*As in Settings/);
    expect(defaults).toHaveTextContent(/Extra flags\s*None/);
    expect(defaults).toHaveTextContent('Normal');
  });

  it('names how a project was made and a context that NightAgent makes', async () => {
    answers(read({ ...project('web-shop', 'Web shop', '/srv/work/shop'), origin: { kind: 'clone' }, context: 'managed', managed: true }));
    render(ProjectPage);
    await screen.findByRole('heading', { level: 1 });
    expect(panel('Folder')).toHaveTextContent('Cloned from git, once');
    expect(panel('Context folder')).toHaveTextContent('One that NightAgent makes');
  });

  it('says that a folder is missing, and reads the project again on Look again', async () => {
    const fetcher = answers(read(project('web-shop', 'Web shop', '/srv/work/shop', 'missing')), read(project('web-shop', 'Web shop', '/srv/work/shop', 'ok')));
    const user = userEvent.setup();
    render(ProjectPage);
    expect(await screen.findByText('The folder is not there.')).toBeInTheDocument();
    expect(screen.getByText('Folder missing')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Look again' }));
    await waitFor(() => expect(screen.queryByText('The folder is not there.')).not.toBeInTheDocument());
    expect(fetcher).toHaveBeenCalledTimes(2);
  });

  it('keeps the page and says so when Look again fails', async () => {
    answers(read(project('web-shop', 'Web shop', '/srv/work/shop', 'missing')), refused(500, 'internal_error', 'It broke.'));
    const user = userEvent.setup();
    render(ProjectPage);
    await user.click(await screen.findByRole('button', { name: 'Look again' }));
    expect(await screen.findByText(/could not be read again: It broke/)).toBeInTheDocument();
    expect(screen.getByRole('heading', { level: 1, name: 'Web shop' })).toBeInTheDocument();
    expect(screen.getByText('The folder is not there.')).toBeInTheDocument();
  });

  it('opens the sheet with the focus on Folder from Change the folder', async () => {
    answers(read(project('web-shop', 'Web shop', '/srv/work/shop', 'missing')));
    const user = userEvent.setup();
    render(ProjectPage);
    await user.click(await screen.findByRole('button', { name: 'Change the folder' }));
    await screen.findByRole('dialog', { name: 'Edit project' });
    await waitFor(() => expect(screen.getByRole('textbox', { name: 'Folder' })).toHaveFocus());
  });

  it('does not offer another folder for a project that NightAgent made', async () => {
    answers(read({ ...full(), managed: true, status: { folder: 'missing' } }));
    render(ProjectPage);
    expect(await screen.findByText('The folder is not there.')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Change the folder' })).not.toBeInTheDocument();
  });

  it('keeps what was saved when a slow Look again answers after it', async () => {
    let late: (answer: Response) => void = () => undefined;
    const gone: Project = { ...full(), status: { folder: 'missing' } };
    const fetcher = answers(read(gone), new Promise<Response>((done) => { late = done; }), read({ ...gone, name: 'New name' }, '"t2"'));
    const user = userEvent.setup();
    render(ProjectPage);
    await user.click(await screen.findByRole('button', { name: 'Look again' }));
    await user.click(screen.getByRole('button', { name: 'Edit' }));
    await user.type(screen.getByRole('textbox', { name: 'Name' }), '!');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await screen.findByRole('heading', { level: 1, name: 'New name' });
    expect(screen.getByRole('button', { name: 'Looking…' })).toHaveAttribute('aria-disabled', 'true');
    late(read(gone));
    // The button has its words back only when the answer was handled.
    await screen.findByRole('button', { name: 'Look again' });
    expect(screen.getByRole('heading', { level: 1, name: 'New name' })).toBeInTheDocument();
    expect(fetcher).toHaveBeenCalledTimes(3);
  });

  it('says that the folder cannot be opened', async () => {
    answers(read(project('web-shop', 'Web shop', '/srv/work/shop', 'unreadable')));
    render(ProjectPage);
    expect(await screen.findByText('NightAgent cannot open the folder.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Look again' })).toBeInTheDocument();
  });

  it('says that no project has the ID, with a way back and no Try again', async () => {
    answers(refused(404, 'not_found', 'No such project.'));
    render(ProjectPage);
    expect(await screen.findByText('There is no project web-shop.')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Back to projects' })).toHaveAttribute('href', '#settings/projects');
    expect(screen.queryByRole('button', { name: 'Try again' })).not.toBeInTheDocument();
  });

  it('says the same of an address that no project can have', async () => {
    answers(refused(400, 'invalid_request', 'Invalid project ID.'));
    render(ProjectPage);
    expect(await screen.findByText('There is no project web-shop.')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Try again' })).not.toBeInTheDocument();
  });

  async function conflictThenClose(after: Response) {
    const fetcher = answers(read(full()), refused(412, 'revision_changed', 'Changed.'), after);
    const user = userEvent.setup();
    render(ProjectPage);
    await user.click(await screen.findByRole('button', { name: 'Edit' }));
    await user.type(screen.getByRole('textbox', { name: 'Name' }), '!');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await screen.findByText('This project was changed somewhere else.');
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    await user.click(await screen.findByRole('button', { name: 'Discard' }));
    return { fetcher, user };
  }
  it('reads the project again when the sheet closes after a conflict', async () => {
    await conflictThenClose(read({ ...full(), description: 'New text.' }, '"t2"'));
    await waitFor(() => expect(panel('Description')).toHaveTextContent('New text.'));
  });
  it('shows that the project is gone when the sheet closes after a conflict', async () => {
    await conflictThenClose(read({ ...full(), state: 'removed' }, '"t2"'));
    expect(await screen.findByText('This project was removed. Its folder was left as it is.')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Edit' })).not.toBeInTheDocument();
  });

  it('gives the focus to Edit when Look again finds the folder, and says so when it does not', async () => {
    const gone: Project = { ...full(), status: { folder: 'missing' } };
    answers(read(gone), read(gone), read(full()));
    const user = userEvent.setup();
    render(ProjectPage);
    await user.click(await screen.findByRole('button', { name: 'Look again' }));
    expect(await screen.findByText('NightAgent looked again just now.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Look again' })).toHaveFocus();
    await user.keyboard('{Enter}');
    await waitFor(() => expect(screen.getByRole('button', { name: 'Edit' })).toHaveFocus());
  });

  it('keeps the focus on Read again while the read keeps failing, and gives it to the way back when the project is gone', async () => {
    const gone: Project = { ...full(), status: { folder: 'missing' } };
    const down = () => refused(503, 'projects_unavailable', 'Not now.');
    const fetcher = answers(read(gone), down(), down(), read({ ...full(), state: 'removed' }));
    const user = userEvent.setup();
    render(ProjectPage);
    await user.click(await screen.findByRole('button', { name: 'Look again' }));
    await user.click(await screen.findByRole('button', { name: 'Read again' }));
    await waitFor(() => expect(fetcher).toHaveBeenCalledTimes(3));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Read again' })).toHaveFocus());
    await user.keyboard('{Enter}');
    await waitFor(() => expect(screen.getByRole('link', { name: 'Back to projects' })).toHaveFocus());
  });

  it('shows the newest project when the sheet was closed before its own Read again was answered', async () => {
    let release: (answer: Response) => void = () => undefined;
    const late = read({ ...full(), description: 'Older.' }, '"t2"');
    answers(read(full()), refused(412, 'revision_changed', 'Changed.'), new Promise<Response>((done) => { release = done; }), read({ ...full(), description: 'Newest.' }, '"t3"'));
    const user = userEvent.setup();
    render(ProjectPage);
    await user.click(await screen.findByRole('button', { name: 'Edit' }));
    await user.type(screen.getByRole('textbox', { name: 'Name' }), '!');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await user.click(await screen.findByRole('button', { name: 'Read again' }));
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    await user.click(await screen.findByRole('button', { name: 'Discard' }));
    await waitFor(() => expect(panel('Description')).toHaveTextContent('Newest.'));
    release(late);
    await waitFor(() => expect(late.bodyUsed).toBe(true));
    await new Promise((done) => setTimeout(done));
    expect(panel('Description')).toHaveTextContent('Newest.');
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('reads again after a load error', async () => {
    answers(refused(500, 'internal_error', 'It broke.'), read(full()));
    const user = userEvent.setup();
    render(ProjectPage);
    expect(await screen.findByText('It broke.')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Back to projects' })).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('heading', { level: 1, name: 'Web shop' })).toBeInTheDocument();
  });

  it('shows a removed project without Edit and without its folder', async () => {
    answers(read({ ...full(), state: 'removed', status: { folder: 'unchecked' } }));
    render(ProjectPage);
    expect(await screen.findByRole('heading', { level: 1, name: 'Web shop' })).toBeInTheDocument();
    expect(screen.getByText('This project was removed. Its folder was left as it is.')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Back to projects' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Edit' })).not.toBeInTheDocument();
    expect(screen.queryByText('Not checked')).not.toBeInTheDocument();
    expect(screen.queryByText('/srv/work/shop')).not.toBeInTheDocument();
  });

  it('shows another state as it is written, without Edit', async () => {
    answers(read({ ...full(), state: 'trashed' }));
    render(ProjectPage);
    expect(await screen.findByText('State: trashed')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Edit' })).not.toBeInTheDocument();
  });

  it('shows the answer after a save, says so, and uses the new tag for the next save', async () => {
    const fetcher = answers(read(full()), json({ ...full(), name: 'Shop', warnings: ['Inside another project.'] }, 200, { ETag: '"t2"' }), json({ ...full(), name: 'Store', warnings: [] }, 200, { ETag: '"t3"' }));
    const user = userEvent.setup();
    render(ProjectPage);
    await user.click(await screen.findByRole('button', { name: 'Edit' }));
    await user.clear(screen.getByRole('textbox', { name: 'Name' }));
    await user.type(screen.getByRole('textbox', { name: 'Name' }), 'Shop');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    expect(await screen.findByRole('heading', { level: 1, name: 'Shop' })).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Edit project' })).not.toBeInTheDocument());
    expect(get(notices).find((item) => item.key === 'success:projects')).toMatchObject({ tone: 'warning', text: 'Shop was saved. Inside another project.' });
    await waitFor(() => expect(screen.getByRole('button', { name: 'Edit' })).toHaveFocus());
    expect(new Headers(fetcher.mock.calls[1][1]?.headers).get('If-Match')).toBe('"t1"');
    await user.click(screen.getByRole('button', { name: 'Edit' }));
    await user.clear(screen.getByRole('textbox', { name: 'Name' }));
    await user.type(screen.getByRole('textbox', { name: 'Name' }), 'Store');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(fetcher).toHaveBeenCalledTimes(3));
    expect(new Headers(fetcher.mock.calls[2][1]?.headers).get('If-Match')).toBe('"t2"');
    expect(within(document.body).queryByText('Loading the project…')).not.toBeInTheDocument();
  });
});
