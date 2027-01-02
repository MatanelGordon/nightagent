import { render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { get } from 'svelte/store';
import { dismiss, notices } from '../../lib/notices';
import ProjectsSettings from './ProjectsSettings.svelte';
import { json, project, refused } from './project-test-data';

const shop = project('shop', 'Shop site', '/srv/shop', 'ok');
const docs = project('docs', 'Docs', '/srv/docs', 'missing');
const savedIn = '/mnt/nightagent/results/.projects/projects.json';

function answers(...bodies: Array<Response | Promise<Response>>) {
  const fetcher = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) => bodies.shift() ?? json({ items: [] }));
  vi.stubGlobal('fetch', fetcher);
  return fetcher;
}

describe('the Projects section of Settings', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    for (const notice of get(notices)) dismiss(notice.id);
  });

  it('lists each project with its ID, its path and the state of its folder', async () => {
    const fetcher = answers(json({ items: [shop, docs] }));
    render(ProjectsSettings, { workdir: '/home/night/work' });
    const table = await screen.findByRole('table', { name: 'Projects' });
    expect(within(table).getAllByRole('columnheader').map((cell) => cell.textContent)).toEqual(['Project', 'State', 'Actions']);
    const row = within(table).getByRole('row', { name: /Shop site/ });
    // The ID and the path stand under the name, in the cell of the project.
    const cell = within(row).getAllByRole('cell')[0];
    expect(within(cell).getByText('Shop site')).toBeInTheDocument();
    expect(within(cell).getByText('shop')).toHaveClass('font-mono');
    expect(within(cell).getByText('/srv/shop')).toHaveClass('font-mono', 'break-all');
    expect(within(row).getByText('OK')).toBeInTheDocument();
    // The state of the project is not what the State column shows.
    expect(within(row).queryByText('active')).not.toBeInTheDocument();
    // The count line and the Saved in line of the earlier page are gone; Settings has the headings.
    expect(screen.queryByText('2 projects')).not.toBeInTheDocument();
    expect(screen.queryByText(/Saved in/)).not.toBeInTheDocument();
    expect(screen.queryByText(savedIn)).not.toBeInTheDocument();
    expect(screen.queryByRole('heading')).not.toBeInTheDocument();
    expect(screen.getByText('project: shop')).toHaveClass('font-mono');
    expect(screen.getByText(/A prompt works in a project when its front matter names the ID/)).toBeInTheDocument();
    expect(screen.queryByText(/POST \/api\/projects/)).not.toBeInTheDocument();
    expect(String(fetcher.mock.calls[0][0])).toMatch(/\/api\/projects$/);
    expect(fetcher).toHaveBeenCalledTimes(1);
  });

  it('links the name of a project to its page', async () => {
    answers(json({ items: [shop, project('a b', 'Spaced', '/srv/a')] }));
    render(ProjectsSettings);
    expect(await screen.findByRole('link', { name: 'Shop site' })).toHaveAttribute('href', '#project/shop');
    expect(screen.getByRole('link', { name: 'Spaced' })).toHaveAttribute('href', '#project/a%20b');
  });

  it('says No projects yet for an empty list', async () => {
    answers(json({ items: [] }));
    render(ProjectsSettings, { workdir: '/home/night/work' });
    expect(await screen.findByRole('heading', { name: 'No projects yet' })).toBeInTheDocument();
    expect(screen.getByRole('status')).toHaveTextContent('Prompts work in the harness folder, /home/night/work, or in the folder they name. That goes on as before. Make a project to pick a folder by name and to give it a description and defaults.');
    expect(screen.getByText('/home/night/work')).toHaveClass('font-mono', 'break-all');
    expect(screen.getByText('project: shop')).toHaveClass('font-mono');
    expect(screen.getByText(/A prompt works in a project when its front matter names the ID/)).toBeInTheDocument();
    expect(screen.queryByRole('table')).not.toBeInTheDocument();
  });

  it('names no harness folder in the empty list when none is set', async () => {
    answers(json({ items: [] }));
    render(ProjectsSettings, { workdir: '' });
    await screen.findByRole('heading', { name: 'No projects yet' });
    expect(screen.getByRole('status')).toHaveTextContent('Prompts work in the harness folder or in the folder they name. That goes on as before.');
  });

  it('names no harness folder in the empty list when the setting is not a full path', async () => {
    // The default setting is ".": it is joined to the configuration folder only when a step runs.
    for (const workdir of ['.', 'work']) {
      answers(json({ items: [] }));
      const view = render(ProjectsSettings, { workdir });
      await screen.findByRole('heading', { name: 'No projects yet' });
      expect(screen.getByRole('status')).toHaveTextContent('Prompts work in the harness folder or in the folder they name. That goes on as before.');
      view.unmount();
    }
  });

  it('marks a missing folder', async () => {
    answers(json({ items: [shop, docs] }));
    render(ProjectsSettings, { workdir: '/home/night/work' });
    const row = within(await screen.findByRole('table', { name: 'Projects' })).getByRole('row', { name: /Docs/ });
    // The word says it, not the colour of the dot alone.
    expect(within(row).getByText('Folder missing')).toBeInTheDocument();
    expect(within(row).queryByText('OK')).not.toBeInTheDocument();
  });

  it('says in words when a folder cannot be opened or was not checked', async () => {
    answers(json({ items: [project('a', 'Alpha', '/srv/a', 'unreadable'), project('b', 'Beta', '/srv/b', 'unchecked'), project('c', 'Gamma', '/srv/c', 'replaced')] }));
    render(ProjectsSettings, { workdir: '/home/night/work' });
    const table = await screen.findByRole('table', { name: 'Projects' });
    expect(within(within(table).getByRole('row', { name: /Alpha/ })).getByText('Cannot be opened')).toBeInTheDocument();
    expect(within(within(table).getByRole('row', { name: /Beta/ })).getByText('Not checked')).toBeInTheDocument();
    // A word that a later release adds is shown as it is written.
    expect(within(within(table).getByRole('row', { name: /Gamma/ })).getByText('replaced')).toBeInTheDocument();
  });

  it('shows the error and loads again with Try again', async () => {
    const fetcher = answers(
      json({ error: 'NightAgent cannot read the projects in projects.json. Correct or move the file, then restart NightAgent. See the service log.', code: 'projects_unavailable', retryable: false }, 503),
      json({ items: [shop] })
    );
    render(ProjectsSettings, { workdir: '/home/night/work' });
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('NightAgent cannot read the projects in projects.json. Correct or move the file, then restart NightAgent. See the service log.');
    await userEvent.setup().click(within(alert).getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('table', { name: 'Projects' })).toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(fetcher).toHaveBeenCalledTimes(2);
  });

  it('shows no New project button while it loads or after a load error', async () => {
    answers(new Promise<Response>(() => undefined));
    const view = render(ProjectsSettings, { workdir: '' });
    expect(screen.getByRole('heading', { name: 'Loading projects…' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'New project' })).not.toBeInTheDocument();
    view.unmount();
    answers(refused(503, 'projects_unavailable', 'NightAgent cannot read the projects.'));
    render(ProjectsSettings, { workdir: '' });
    await screen.findByRole('alert');
    expect(screen.queryByRole('button', { name: 'New project' })).not.toBeInTheDocument();
  });

  it('puts New project inside the empty state, and above the list when there are projects', async () => {
    answers(json({ items: [] }));
    const view = render(ProjectsSettings, { workdir: '' });
    const button = await screen.findByRole('button', { name: 'New project' });
    expect(screen.getByRole('status').contains(button)).toBe(true);
    view.unmount();
    answers(json({ items: [shop] }));
    render(ProjectsSettings, { workdir: '' });
    const above = await screen.findByRole('button', { name: 'New project' });
    const table = screen.getByRole('table', { name: 'Projects' });
    expect(above.compareDocumentPosition(table) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
  });

  async function makeOne(user: ReturnType<typeof userEvent.setup>) {
    await user.click(await screen.findByRole('button', { name: 'New project' }));
    await user.type(screen.getByRole('textbox', { name: 'Folder' }), '/srv/shop');
    await user.type(screen.getByRole('textbox', { name: 'Name' }), 'Shop site');
    await user.click(screen.getByRole('button', { name: 'Create project' }));
  }

  it('makes a project, reads the list again and says so', async () => {
    const fetcher = answers(json({ items: [] }), json({ ...shop, warnings: ['The folder is not a git repository.'] }, 201), json({ items: [shop] }));
    render(ProjectsSettings, { workdir: '' });
    await makeOne(userEvent.setup());
    const table = await screen.findByRole('table', { name: 'Projects' });
    expect(within(table).getByText('Shop site')).toBeInTheDocument();
    expect(screen.queryByRole('dialog', { name: 'New project' })).not.toBeInTheDocument();
    expect(fetcher.mock.calls.map((call) => call[1]?.method ?? 'GET')).toEqual(['GET', 'POST', 'GET']);
    expect(get(notices).map((notice) => notice.text)).toEqual(['Shop site was added. The folder is not a git repository.']);
    // The button that opened the sheet went with the empty state, so the focus goes to the one above the list.
    await waitFor(() => expect(screen.getByRole('button', { name: 'New project' })).toHaveFocus());
  });

  it('shows the new project from the answer when the list cannot be read again', async () => {
    answers(json({ items: [docs] }), json(shop, 201), refused(503, 'no_answer', 'NightAgent did not answer.'));
    render(ProjectsSettings, { workdir: '' });
    await makeOne(userEvent.setup());
    const table = await screen.findByRole('table', { name: 'Projects' });
    await within(table).findByText('Shop site');
    expect(within(table).getByText('Docs')).toBeInTheDocument();
    expect(get(notices).map((notice) => notice.text)).toEqual(['Shop site was added.']);
  });

  it('gives each row a Remove button named after the project', async () => {
    answers(json({ items: [shop, docs] }));
    render(ProjectsSettings, { workdir: '' });
    const table = await screen.findByRole('table', { name: 'Projects' });
    expect(within(table).getByRole('button', { name: 'Remove Shop site' })).toHaveTextContent('Remove');
    expect(within(table).getByRole('button', { name: 'Remove Docs' })).toBeInTheDocument();
  });

  it('removes a project only after the dialog, with the tag it read, and shows the list of the answer', async () => {
    const fetcher = answers(json({ items: [shop, docs] }), json(shop, 200, { ETag: '"5"' }), json({ items: [docs] }));
    render(ProjectsSettings, { workdir: '' });
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'Remove Shop site' }));
    expect(fetcher).toHaveBeenCalledTimes(2);
    await waitFor(() => expect(screen.getByRole('button', { name: 'Remove' })).toBeEnabled());
    await user.click(screen.getByRole('button', { name: 'Remove' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument());
    expect(new Headers(fetcher.mock.calls[2][1]?.headers).get('If-Match')).toBe('"5"');
    const table = screen.getByRole('table', { name: 'Projects' });
    expect(within(table).queryByText('Shop site')).not.toBeInTheDocument();
    expect(within(table).getByText('Docs')).toBeInTheDocument();
    expect(fetcher).toHaveBeenCalledTimes(3);
    expect(get(notices).map((notice) => notice.text)).toEqual(['Shop site was removed. Its folder is still there.']);
    // The row of the focus is gone, so the focus goes to New project.
    expect(screen.getByRole('button', { name: 'New project' })).toHaveFocus();
  });

  it('reads the list again and says so when the project was changed elsewhere', async () => {
    const changed = project('shop', 'Shop renamed', '/srv/shop');
    const fetcher = answers(json({ items: [shop] }), json(shop, 200, { ETag: '"5"' }), refused(412, 'revision_changed', 'The project changed.'), json({ items: [changed] }));
    render(ProjectsSettings, { workdir: '' });
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'Remove Shop site' }));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Remove' })).toBeEnabled());
    await user.click(screen.getByRole('button', { name: 'Remove' }));
    expect(await screen.findByRole('button', { name: 'Remove Shop renamed' })).toBeInTheDocument();
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
    expect(fetcher).toHaveBeenCalledTimes(4);
    expect(get(notices).map((notice) => notice.text)).toEqual(['Shop site was changed somewhere else, so it was not removed. The list is up to date now.']);
    // What the user asked for did not happen, so the note stays until it is closed.
    expect(get(notices)[0].tone).toBe('warning');
  });

  it('says what became of the removal when the list cannot be read after it, and Read again keeps an open sheet', async () => {
    const fetcher = answers(
      json({ items: [shop] }), json(shop, 200, { ETag: '"5"' }), refused(412, 'revision_changed', 'Changed.'),
      refused(503, 'no_answer', 'NightAgent did not answer.'), json({ items: [shop, docs] })
    );
    render(ProjectsSettings, { workdir: '' });
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'Remove Shop site' }));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Remove' })).toBeEnabled());
    await user.click(screen.getByRole('button', { name: 'Remove' }));
    await waitFor(() => expect(get(notices)).toHaveLength(1));
    const [notice] = get(notices);
    expect(notice.tone).toBe('error');
    expect(notice.text).toBe('Shop site was changed somewhere else, so it was not removed. The list could not be read again.');
    await user.click(screen.getByRole('button', { name: 'New project' }));
    await user.type(screen.getByRole('textbox', { name: 'Name' }), 'Half typed');
    notice.action?.run?.();
    expect(await screen.findByRole('button', { name: 'Remove Docs' })).toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: 'Name' })).toHaveValue('Half typed');
    expect(get(notices)).toEqual([]);
    expect(fetcher).toHaveBeenCalledTimes(5);
  });

  // The project was not removed and the list could not be read, which a note says.
  async function failedRemoval(user: ReturnType<typeof userEvent.setup>) {
    await user.click(await screen.findByRole('button', { name: 'Remove Shop site' }));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Remove' })).toBeEnabled());
    await user.click(screen.getByRole('button', { name: 'Remove' }));
    await waitFor(() => expect(get(notices).map((notice) => notice.tone)).toEqual(['error']));
  }
  const tagged = () => json(shop, 200, { ETag: '"5"' });
  const failed = [refused(412, 'revision_changed', 'Changed.'), refused(503, 'no_answer', 'NightAgent did not answer.')];

  it('takes back the note of a failed removal when the next one works', async () => {
    answers(json({ items: [shop, docs] }), tagged(), ...failed.map((answer) => answer.clone()), tagged(), json({ items: [docs] }));
    render(ProjectsSettings, { workdir: '' });
    const user = userEvent.setup();
    await failedRemoval(user);
    await user.click(screen.getByRole('button', { name: 'Remove Shop site' }));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Remove' })).toBeEnabled());
    await user.click(screen.getByRole('button', { name: 'Remove' }));
    await waitFor(() => expect(get(notices).map((notice) => notice.text)).toEqual(['Shop site was removed. Its folder is still there.']));
  });

  it('drops a slow list that a newer one has overtaken', async () => {
    let finish: (response: Response) => void = () => undefined;
    const slow = new Promise<Response>((resolve) => { finish = resolve; });
    answers(json({ items: [shop, docs] }), tagged(), ...failed.map((answer) => answer.clone()), slow, tagged(), json({ items: [docs] }));
    render(ProjectsSettings, { workdir: '' });
    const user = userEvent.setup();
    await failedRemoval(user);
    get(notices)[0].action?.run?.();
    await user.click(screen.getByRole('button', { name: 'Remove Shop site' }));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Remove' })).toBeEnabled());
    await user.click(screen.getByRole('button', { name: 'Remove' }));
    await waitFor(() => expect(screen.queryByText('Shop site')).not.toBeInTheDocument());
    finish(json({ items: [shop, docs] }));
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(screen.queryByText('Shop site')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Remove Docs' })).toBeInTheDocument();
  });

  it('closes the sheet with the project of the answer when the list does not come', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const never = (_input: RequestInfo | URL, init?: RequestInit) => new Promise<Response>((_resolve, reject) => { init?.signal?.addEventListener('abort', () => reject(init.signal?.reason)); });
      const ready = [json({ items: [docs] }), json(shop, 201)];
      vi.stubGlobal('fetch', vi.fn((input: RequestInfo | URL, init?: RequestInit) => { const next = ready.shift(); return next ? Promise.resolve(next) : never(input, init); }));
      render(ProjectsSettings, { workdir: '' });
      await makeOne(userEvent.setup({ advanceTimers: vi.advanceTimersByTime }));
      expect(screen.getByRole('button', { name: 'Creating…' })).toBeInTheDocument();
      await vi.advanceTimersByTimeAsync(15_000);
      expect(await screen.findByRole('button', { name: 'Remove Shop site' })).toBeInTheDocument();
      expect(screen.queryByRole('dialog', { name: 'New project' })).not.toBeInTheDocument();
    } finally { vi.useRealTimers(); }
  });

  it('opens the sheet beside the empty state, not inside what a screen reader reads out', async () => {
    answers(json({ items: [] }));
    render(ProjectsSettings, { workdir: '' });
    await userEvent.setup().click(await screen.findByRole('button', { name: 'New project' }));
    expect((await screen.findByRole('dialog', { name: 'New project' })).closest('[role="status"]')).toBeNull();
  });

  it('says it was removed already when the project is gone', async () => {
    answers(json({ items: [shop, docs] }), refused(404, 'not_found', 'No such project.'), json({ items: [docs] }));
    render(ProjectsSettings, { workdir: '' });
    await userEvent.setup().click(await screen.findByRole('button', { name: 'Remove Shop site' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument());
    await waitFor(() => expect(screen.queryByText('Shop site')).not.toBeInTheDocument());
    expect(get(notices).map((notice) => notice.text)).toEqual(['Shop site was already removed.']);
  });

  it('changes nothing when an answer comes after the section was left', async () => {
    let finish: (response: Response) => void = () => undefined;
    const fetcher = answers(new Promise<Response>((resolve) => { finish = resolve; }));
    const view = render(ProjectsSettings, { workdir: '' });
    view.unmount();
    finish(json({ items: [shop] }));
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(screen.queryByRole('table')).not.toBeInTheDocument();
    expect(get(notices)).toEqual([]);
    expect(fetcher).toHaveBeenCalledTimes(1);
  });
});
