import { readFileSync } from 'node:fs';
import { render, screen, waitFor } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import ReportsList from './ReportsList.svelte';

const step = (name: string, report: string, finished: string) => ({
  name, chain: 'a', slug: name, status: 'done', attempts: 1, failures: 0, waits: 0, started: finished, finished,
  next: '0001-01-01T00:00:00Z', events: [], report, page: false, options: {}
});
const run = (id: string, steps: ReturnType<typeof step>[]) => ({
  id, started: steps[0].started, finished: steps[0].finished, stop: '0001-01-01T00:00:00Z', cutoff: '0001-01-01T00:00:00Z', paused: false, steps
});
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });

const older = run('2026-12-20_2200', [step('old review.md', 'ready', '2026-12-20T22:10:00Z'), step('no-report.md', '', '2026-12-20T22:20:00Z')]);
const newer = run('2026-12-21_2239', [step('review.md', 'ready', '2026-12-21T22:45:00Z')]);

describe('ReportsList', () => {
  it('lists the steps whose report is ready, newest first', async () => {
    const fetcher = vi.fn(async () => json({ items: [older, newer], next_cursor: null }));
    render(ReportsList, { fetcher });
    const links = await screen.findAllByRole('link');
    expect(links.map((link) => link.textContent)).toEqual([expect.stringContaining('review.md'), expect.stringContaining('old review.md')]);
    expect(links[0].textContent).toContain('2026-12-21_2239');
    expect(screen.queryByText('no-report.md')).toBeNull();
  });

  it.each([
    ['while it loads', () => new Promise<Response>(() => undefined)],
    ['after an error', async () => json({ error: 'down' }, 500)],
    ['with no reports', async () => json({ items: [], next_cursor: null })],
    ['with reports', async () => json({ items: [newer], next_cursor: null })]
  ])('has the heading of the page %s', async (_, fetcher) => {
    render(ReportsList, { fetcher: vi.fn(fetcher) });
    await new Promise((done) => setTimeout(done));
    expect(screen.getByRole('heading', { level: 1, name: 'Reports' })).toBeTruthy();
  });

  it('links each entry to the real report page', async () => {
    render(ReportsList, { fetcher: vi.fn(async () => json({ items: [older, newer], next_cursor: null })) });
    const links = await screen.findAllByRole('link');
    expect(links.map((link) => link.getAttribute('href'))).toEqual([
      '#run/2026-12-21_2239/review.md/report',
      '#run/2026-12-20_2200/old%20review.md/report'
    ]);
  });

  it('says so when there are no reports', async () => {
    render(ReportsList, { fetcher: vi.fn(async () => json({ items: [run('r', [step('a.md', '', '2026-12-21T22:45:00Z')])], next_cursor: null })) });
    expect(await screen.findByText('No reports yet')).toBeTruthy();
  });

  it('shows an error and loads again on Try again', async () => {
    const fetcher = vi.fn()
      .mockResolvedValueOnce(json({ error: 'down' }, 500))
      .mockResolvedValue(json({ items: [newer], next_cursor: null }));
    render(ReportsList, { fetcher });
    const retry = await screen.findByRole('button', { name: 'Try again' });
    await userEvent.click(retry);
    expect(await screen.findByRole('link', { name: /review\.md/ })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
  });

  it('loads the next page with Show more and keeps the order', async () => {
    const fetcher = vi.fn(async (input: RequestInfo | URL) => String(input).includes('cursor=c2')
      ? json({ items: [older], next_cursor: null })
      : json({ items: [newer], next_cursor: 'c2' }));
    render(ReportsList, { fetcher });
    await screen.findByRole('link', { name: /review\.md/ });
    await userEvent.click(screen.getByRole('button', { name: 'Show more' }));
    await waitFor(() => expect(screen.getAllByRole('link')).toHaveLength(2));
    expect(screen.queryByRole('button', { name: 'Show more' })).toBeNull();
    expect(screen.getAllByRole('link')[1].getAttribute('href')).toContain('old%20review.md');
  });

  it('styles the ground of a row itself: Tailwind does not scan this folder, so a class no other page uses has no rule', async () => {
    render(ReportsList, { fetcher: vi.fn(async () => json({ items: [newer], next_cursor: null })) });
    const link = await screen.findByRole('link', { name: /review\.md/ });
    expect(link.className).not.toMatch(/(?:hover|focus-visible):bg-/);
    expect(link.classList).toContain('entry');
    expect(readFileSync('src/moon/pages/ReportsList.svelte', 'utf8')).toMatch(/\.entry:hover, \.entry:focus-visible \{ background: var\(--color-ink-800\); \}/);
  });

  it('keeps a long name on one line inside the row', async () => {
    const long = run('2026-12-22_2200', [step(`${'very-long-prompt-name-'.repeat(8)}.md`, 'ready', '2026-12-22T22:00:00Z')]);
    const { container } = render(ReportsList, { fetcher: vi.fn(async () => json({ items: [long], next_cursor: null })) });
    await screen.findAllByRole('link');
    expect(container.querySelector('a span.truncate')).toBeTruthy();
  });
});
