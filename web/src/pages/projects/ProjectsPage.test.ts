import { render, screen, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import ProjectsPage from './ProjectsPage.svelte';

const shop = { id: 'shop', name: 'Shop site', folder: '/srv/shop', created: '2026-12-28T02:00:00Z', state: 'ready' };
const docs = { id: 'docs', name: 'Docs', folder: '/srv/docs', created: '2026-12-29T02:00:00Z', state: 'missing' };
const savedIn = '/mnt/nightagent/results/.projects/projects.json';

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
}

function answers(...bodies: Response[]) {
  const fetcher = vi.fn(async (_input: RequestInfo | URL) => bodies.shift() ?? json({ etag: '"e"', saved_in: savedIn, items: [] }));
  vi.stubGlobal('fetch', fetcher);
  return fetcher;
}

describe('the Projects page', () => {
  afterEach(() => { vi.unstubAllGlobals(); });

  it('lists each project with its folder and state', async () => {
    const fetcher = answers(json({ etag: '"e"', saved_in: savedIn, items: [shop, docs] }));
    render(ProjectsPage, { title: 'Projects' });
    const table = await screen.findByRole('table', { name: 'Projects' });
    expect(within(table).getAllByRole('columnheader').map((cell) => cell.textContent)).toEqual(['Name', 'Folder', 'State']);
    const row = within(table).getByRole('row', { name: /Shop site/ });
    expect(within(row).getByText('shop')).toBeInTheDocument();
    expect(within(row).getByText('/srv/shop')).toBeInTheDocument();
    expect(within(row).getByText('Ready')).toBeInTheDocument();
    expect(screen.getByText('2 projects')).toBeInTheDocument();
    expect(screen.getByText(savedIn)).toBeInTheDocument();
    expect(screen.getByRole('heading', { level: 1, name: 'Projects' })).toBeInTheDocument();
    expect(String(fetcher.mock.calls[0][0])).toMatch(/\/api\/projects$/);
    expect(fetcher).toHaveBeenCalledTimes(1);
  });

  it('says No projects yet for an empty list', async () => {
    answers(json({ etag: '"e"', saved_in: savedIn, items: [] }));
    render(ProjectsPage, { title: 'Projects' });
    expect(await screen.findByRole('heading', { name: 'No projects yet' })).toBeInTheDocument();
    expect(screen.getByText('A project is a named folder. It does not yet change where a prompt runs. Add the first one with the API: POST /api/projects.')).toBeInTheDocument();
    expect(screen.queryByRole('table')).not.toBeInTheDocument();
  });

  it('marks a missing folder', async () => {
    answers(json({ etag: '"e"', saved_in: savedIn, items: [shop, docs] }));
    render(ProjectsPage, { title: 'Projects' });
    const row = within(await screen.findByRole('table', { name: 'Projects' })).getByRole('row', { name: /Docs/ });
    // The word says it, not the colour of the dot alone.
    expect(within(row).getByText('Missing')).toBeInTheDocument();
    expect(within(row).queryByText('Ready')).not.toBeInTheDocument();
  });

  it('shows the error and loads again with Try again', async () => {
    const fetcher = answers(
      json({ error: 'NightAgent cannot read the projects in projects.json.', code: 'projects_unreadable', retryable: false }, 500),
      json({ etag: '"e"', saved_in: savedIn, items: [shop] })
    );
    render(ProjectsPage, { title: 'Projects' });
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('NightAgent cannot read the projects in projects.json.');
    await userEvent.setup().click(within(alert).getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('table', { name: 'Projects' })).toBeInTheDocument();
    expect(screen.getByText('1 project')).toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(fetcher).toHaveBeenCalledTimes(2);
  });
});
