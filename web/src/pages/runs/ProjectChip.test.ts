import { render, screen, waitFor, within } from '@testing-library/svelte';
import { afterEach, describe, expect, it, vi } from 'vitest';
import RunPage from '../run/RunPage.svelte';
import ProjectChip from './ProjectChip.svelte';
import RunsPage from './RunsPage.svelte';

const shop = { id: 'shop', name: 'Web shop', machine: '', path: '/work/shop' };
const blog = { id: 'blog', name: 'Blog', machine: '', path: '/work/blog' };
const step = (name: string, project?: unknown) => ({
  name, chain: 'a', slug: name, status: 'done', attempts: 1, failures: 0, waits: 0, started: '2026-12-21T22:39:04Z', finished: '2026-12-21T22:45:52Z',
  next: '0001-01-01T00:00:00Z', events: [], report: 'ready', page: false, options: {}, ...(project ? { project } : {})
});
const run = (id: string, steps: unknown[]) => ({ id, started: '2026-12-21T22:39:02Z', finished: '2026-12-21T22:46:00Z', stop: '0001-01-01T00:00:00Z', cutoff: '0001-01-01T00:00:00Z', paused: false, steps });
const two = run('r-two', [step('a.md', shop), step('b.md', blog), step('c.md', shop)]);
const single = run('r-one', [step('a.md', shop)]);
const none = run('r-none', [step('a.md')]);

function api(runs: unknown[]) {
  return vi.fn(async (input: RequestInfo | URL) => Response.json(String(input).includes('/api/status') ? { runs: [], timezone: 'UTC', healthy: true } : { items: runs, next_cursor: null }));
}

afterEach(() => {
  window.location.hash = '';
  vi.unstubAllGlobals();
});

describe('ProjectChip', () => {
  it('shows nothing for no projects', () => {
    const { container } = render(ProjectChip, { projects: [] });
    expect(container.querySelector('[data-project-chip]')).toBeNull();
  });

  it('says the project to a screen reader and keeps the path in the title', () => {
    render(ProjectChip, { projects: [shop] });
    expect(screen.getByText('Project')).toHaveClass('sr-only');
    const chip = screen.getByText('Web shop').closest('[data-project-chip]')!;
    expect(chip).toHaveTextContent('Project Web shop');
    expect(chip).toHaveAttribute('title', 'Web shop · /work/shop');
    expect(chip.querySelector('a, button')).toBeNull();
  });

  it('shows the ID of an unnamed project', () => {
    render(ProjectChip, { projects: [{ ...shop, name: '' }] });
    expect(screen.getByText('shop')).toBeVisible();
  });

  it('cuts a long name, never the count after it', () => {
    render(ProjectChip, { projects: [{ ...shop, name: 'A very long name of a project' }, blog] });
    const name = screen.getByText('A very long name of a project');
    expect(name).toHaveClass('truncate');
    expect(name.nextElementSibling).toHaveTextContent('+1');
    expect(name.nextElementSibling).toHaveClass('flex-none');
  });
});

describe('Runs with projects', () => {
  it('shows the chip of all steps of a run under its ID, and none where there is no project', async () => {
    window.location.hash = '#runs';
    const fetcher = api([two, single, none]);
    render(RunsPage, { fetcher, poll: false });
    const table = await screen.findByRole('table', { name: 'Runs' });
    const rows = within(table).getAllByRole('row').slice(1);
    const chip = (row: HTMLElement) => row.querySelector('[data-project-chip]');
    expect(chip(rows[0])).toHaveTextContent('Project Web shop +1');
    expect(chip(rows[0])).toHaveAttribute('title', 'Web shop, Blog');
    expect(chip(rows[1])).toHaveTextContent('Project Web shop');
    expect(chip(rows[2])).toBeNull();
    // The link covers the row, so its title is the one that a pointer shows.
    const hover = (row: HTMLElement) => within(row).getAllByRole('link')[0].getAttribute('title');
    expect(rows.map(hover)).toEqual(['a.md, b.md, c.md · Web shop, Blog', 'a.md · Web shop · /work/shop', 'a.md']);
    expect(fetcher.mock.calls.some(([url]) => String(url).includes('/api/projects'))).toBe(false);
  });
});

describe('Run page with projects', () => {
  const show = (wide: boolean) => {
    vi.stubGlobal('matchMedia', () => ({ matches: wide, addEventListener() {}, removeEventListener() {} }));
    window.location.hash = '#run/r-two';
    const fetcher = api([]);
    fetcher.mockImplementation(async (input: RequestInfo | URL) => Response.json(String(input).includes('/api/status') ? { runs: [two], timezone: 'UTC', healthy: true } : two));
    render(RunPage, { props: { fetcher, poll: false } });
    return fetcher;
  };

  it('puts the chip of each step under its name in the table', async () => {
    const fetcher = show(true);
    const table = await screen.findByRole('table');
    await waitFor(() => expect(within(table).getAllByRole('row')).toHaveLength(4));
    const rows = within(table).getAllByRole('row').slice(1);
    expect(rows[0].querySelector('[data-project-chip]')).toHaveTextContent('Project Web shop');
    expect(rows[1].querySelector('[data-project-chip]')).toHaveTextContent('Project Blog');
    expect(within(rows[1]).getByRole('link', { name: 'b.md' })).toHaveAttribute('title', 'Blog · /work/blog');
    expect(fetcher.mock.calls.some(([url]) => String(url).includes('/api/projects'))).toBe(false);
  });

  it('puts it in the cards on a narrow screen', async () => {
    show(false);
    const list = await screen.findByRole('list', { name: 'Steps' });
    const cards = within(list).getAllByRole('listitem');
    expect(cards[1].querySelector('[data-project-chip]')).toHaveTextContent('Project Blog');
    expect(within(cards[1]).getByRole('link', { name: 'b.md' })).toHaveAttribute('title', 'Blog · /work/blog');
  });
});
