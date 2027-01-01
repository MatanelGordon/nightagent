import { render, screen, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import ProjectsSettings from './ProjectsSettings.svelte';

// A project as GET /api/projects answers it: every stored field, and the folder as it is now.
function project(id: string, name: string, path: string, folder: string) {
  return {
    id, name, machine: '', path, description: '', context: '', decisions: 'normal',
    defaults: { model: '', timeout: '', max_retries: null, extra_args: [] }, one_at_a_time: true, managed: false,
    origin: { kind: 'folder' }, temporary: null, state: 'active', created: '2026-12-28T02:00:00Z', edited: '2026-12-28T02:00:00Z', status: { folder }
  };
}
const shop = project('shop', 'Shop site', '/srv/shop', 'ok');
const docs = project('docs', 'Docs', '/srv/docs', 'missing');
const savedIn = '/mnt/nightagent/results/.projects/projects.json';

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
}

function answers(...bodies: Response[]) {
  const fetcher = vi.fn(async (_input: RequestInfo | URL) => bodies.shift() ?? json({ etag: '"e"', saved_in: savedIn, items: [] }));
  vi.stubGlobal('fetch', fetcher);
  return fetcher;
}

describe('the Projects section of Settings', () => {
  afterEach(() => { vi.unstubAllGlobals(); });

  it('lists each project with its ID, its path and the state of its folder', async () => {
    const fetcher = answers(json({ etag: '"e"', saved_in: savedIn, items: [shop, docs] }));
    render(ProjectsSettings, { workdir: '/home/night/work' });
    const table = await screen.findByRole('table', { name: 'Projects' });
    expect(within(table).getAllByRole('columnheader').map((cell) => cell.textContent)).toEqual(['Project', 'State']);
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
    expect(screen.getByText('Add one with the API: POST /api/projects. A project does not yet change where a prompt runs.')).toBeInTheDocument();
    expect(String(fetcher.mock.calls[0][0])).toMatch(/\/api\/projects$/);
    expect(fetcher).toHaveBeenCalledTimes(1);
  });

  it('says No projects yet for an empty list', async () => {
    answers(json({ etag: '"e"', saved_in: savedIn, items: [] }));
    render(ProjectsSettings, { workdir: '/home/night/work' });
    expect(await screen.findByRole('heading', { name: 'No projects yet' })).toBeInTheDocument();
    expect(screen.getByRole('status')).toHaveTextContent('Prompts work in the harness folder, /home/night/work, or in the folder they name. That goes on as before. Make a project to pick a folder by name and to give it a description and defaults.');
    expect(screen.getByText('/home/night/work')).toHaveClass('font-mono', 'break-all');
    expect(screen.getByText('Add one with the API: POST /api/projects. A project does not yet change where a prompt runs.')).toBeInTheDocument();
    expect(screen.queryByRole('table')).not.toBeInTheDocument();
  });

  it('names no harness folder in the empty list when none is set', async () => {
    answers(json({ etag: '"e"', saved_in: savedIn, items: [] }));
    render(ProjectsSettings, { workdir: '' });
    await screen.findByRole('heading', { name: 'No projects yet' });
    expect(screen.getByRole('status')).toHaveTextContent('Prompts work in the harness folder or in the folder they name. That goes on as before.');
  });

  it('names no harness folder in the empty list when the setting is not a full path', async () => {
    // The default setting is ".": it is joined to the configuration folder only when a step runs.
    for (const workdir of ['.', 'work']) {
      answers(json({ etag: '"e"', saved_in: savedIn, items: [] }));
      const view = render(ProjectsSettings, { workdir });
      await screen.findByRole('heading', { name: 'No projects yet' });
      expect(screen.getByRole('status')).toHaveTextContent('Prompts work in the harness folder or in the folder they name. That goes on as before.');
      view.unmount();
    }
  });

  it('marks a missing folder', async () => {
    answers(json({ etag: '"e"', saved_in: savedIn, items: [shop, docs] }));
    render(ProjectsSettings, { workdir: '/home/night/work' });
    const row = within(await screen.findByRole('table', { name: 'Projects' })).getByRole('row', { name: /Docs/ });
    // The word says it, not the colour of the dot alone.
    expect(within(row).getByText('Folder missing')).toBeInTheDocument();
    expect(within(row).queryByText('OK')).not.toBeInTheDocument();
  });

  it('says in words when a folder cannot be opened or was not checked', async () => {
    answers(json({ etag: '"e"', saved_in: savedIn, items: [project('a', 'Alpha', '/srv/a', 'unreadable'), project('b', 'Beta', '/srv/b', 'unchecked'), project('c', 'Gamma', '/srv/c', 'replaced')] }));
    render(ProjectsSettings, { workdir: '/home/night/work' });
    const table = await screen.findByRole('table', { name: 'Projects' });
    expect(within(within(table).getByRole('row', { name: /Alpha/ })).getByText('Cannot be opened')).toBeInTheDocument();
    expect(within(within(table).getByRole('row', { name: /Beta/ })).getByText('Not checked')).toBeInTheDocument();
    // A word that a later release adds is shown as it is written.
    expect(within(within(table).getByRole('row', { name: /Gamma/ })).getByText('replaced')).toBeInTheDocument();
  });

  it('shows the error and loads again with Try again', async () => {
    const fetcher = answers(
      json({ error: 'NightAgent cannot read the projects in projects.json.', code: 'projects_unreadable', retryable: false }, 500),
      json({ etag: '"e"', saved_in: savedIn, items: [shop] })
    );
    render(ProjectsSettings, { workdir: '/home/night/work' });
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('NightAgent cannot read the projects in projects.json.');
    await userEvent.setup().click(within(alert).getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('table', { name: 'Projects' })).toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(fetcher).toHaveBeenCalledTimes(2);
  });
});
