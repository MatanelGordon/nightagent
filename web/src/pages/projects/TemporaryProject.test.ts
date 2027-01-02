import { render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { get } from 'svelte/store';
import { dismiss, notices } from '../../lib/notices';
import type { Project } from './api';
import { draftOf, merge, problems, putBody } from './edit-form';
import EditProject from './EditProject.svelte';
import NewProject from './NewProject.svelte';
import ProjectPage from './ProjectPage.svelte';
import ProjectsSettings from './ProjectsSettings.svelte';
import { json, project, refused } from './project-test-data';

// Settings answer at /api/settings, everything else in the order given.
function serve(settings: Response | Error, ...bodies: Array<Response | Promise<Response>>) {
  const fetcher = vi.fn(async (input: RequestInfo | URL, _init?: RequestInit) => {
    if (String(input).endsWith('/api/settings')) { if (settings instanceof Error) throw settings; return settings.clone(); }
    return bodies.shift() ?? json({ items: [] });
  });
  vi.stubGlobal('fetch', fetcher);
  return fetcher;
}
const configured = (days: number, warn: number) => json({ values: { projects: { temporary_days: days, warn_days: warn } } });
const posts = (fetcher: ReturnType<typeof serve>, method = 'POST') => fetcher.mock.calls.filter((call) => call[1]?.method === method).map((call) => JSON.parse(String(call[1]?.body)));
const root = '/home/night/projects';
const help = (warn: string) => `You get a warning ${warn} before the end. After the end the folder moves to the trash, from where it can come back.`;

async function newSheet() {
  const user = userEvent.setup();
  const onadded = vi.fn();
  render(NewProject, { onadded, onclose: vi.fn(), onfailed: vi.fn(), managedRoot: root });
  await screen.findByRole('dialog', { name: 'New project' });
  return { user, onadded };
}
const toggle = () => screen.getByRole('switch', { name: 'Temporary project' });
const days = () => screen.getByRole('textbox', { name: 'Days without activity' });
async function fill(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole('radio', { name: /A new empty folder/ }));
  await user.type(screen.getByRole('textbox', { name: 'Name' }), 'Scratch');
}

describe('a new temporary project', () => {
  afterEach(() => { vi.unstubAllGlobals(); });

  it('has no switch for an existing folder, and a switch that is off for a new empty one', async () => {
    const { user } = await newSheet();
    expect(screen.queryByRole('switch', { name: 'Temporary project' })).toBeNull();
    await user.click(screen.getByRole('radio', { name: /A new empty folder/ }));
    expect(toggle()).toHaveAttribute('aria-checked', 'false');
    expect(screen.getByText('NightAgent warns you when nobody has used it for some days.')).toBeInTheDocument();
    expect(screen.queryByRole('textbox', { name: 'Days without activity' })).toBeNull();
  });

  it('starts the days with the settings of the service and sends them', async () => {
    const fetcher = serve(configured(10, 1), json(project('scratch', 'Scratch', `${root}/scratch/work`), 201));
    const { user, onadded } = await newSheet();
    await fill(user);
    await user.click(toggle());
    await waitFor(() => expect(days()).toHaveValue('10'));
    expect(days()).toHaveAttribute('inputmode', 'numeric');
    expect(screen.getByText(help('1 day'))).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Create project' }));
    await waitFor(() => expect(onadded).toHaveBeenCalled());
    expect(posts(fetcher)[0]).toEqual({ name: 'Scratch', id: 'scratch', from: { kind: 'empty' }, temporary: { days: 10 } });
  });

  it('sends the days that were typed', async () => {
    const fetcher = serve(configured(10, 3), json(project('scratch', 'Scratch', `${root}/scratch/work`), 201));
    const { user } = await newSheet();
    await fill(user);
    await user.click(toggle());
    await waitFor(() => expect(days()).toHaveValue('10'));
    expect(screen.getByText(help('3 days'))).toBeInTheDocument();
    await user.clear(days()); await user.type(days(), '30');
    await user.click(screen.getByRole('button', { name: 'Create project' }));
    await waitFor(() => expect(posts(fetcher)).toHaveLength(1));
    expect(posts(fetcher)[0].temporary).toEqual({ days: 30 });
  });

  it.each([
    ['a failed read', new Error('offline')],
    ['an answer without the values', json({})],
    ['values that are not whole days', json({ values: { projects: { temporary_days: 0, warn_days: 1.5 } } })]
  ])('falls back to 7 and 2 after %s, without an error', async (_name, settings) => {
    const fetcher = serve(settings, json(project('scratch', 'Scratch', `${root}/scratch/work`), 201));
    const { user } = await newSheet();
    await fill(user);
    await user.click(toggle());
    await waitFor(() => expect(days()).toHaveValue('7'));
    expect(screen.getByText(help('2 days'))).toBeInTheDocument();
    expect(screen.queryByRole('alert')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Create project' }));
    await waitFor(() => expect(posts(fetcher)).toHaveLength(1));
    expect(posts(fetcher)[0].temporary).toEqual({ days: 7 });
  });

  it.each(['0', '366', '2.5', 'abc', ''])('refuses %j before sending and puts the focus there', async (text) => {
    const fetcher = serve(configured(7, 2));
    const { user } = await newSheet();
    await fill(user);
    await user.click(toggle());
    await waitFor(() => expect(days()).toHaveValue('7'));
    await user.clear(days()); if (text) await user.type(days(), text);
    await user.click(screen.getByRole('button', { name: 'Create project' }));
    expect(await screen.findByText('A whole number from 1 to 365.')).toBeInTheDocument();
    expect(days()).toHaveAttribute('aria-invalid', 'true');
    expect(days()).toHaveFocus();
    expect(posts(fetcher)).toHaveLength(0);
    await user.type(days(), '5');
    expect(screen.queryByText('A whole number from 1 to 365.')).toBeNull();
  });

  it('shows the refusal of the service under the field', async () => {
    serve(configured(7, 2), refused(400, 'invalid', 'Invalid.', { 'temporary.days': 'Use at most 365 days.' }));
    const { user } = await newSheet();
    await fill(user);
    await user.click(toggle());
    await waitFor(() => expect(days()).toHaveValue('7'));
    await user.click(screen.getByRole('button', { name: 'Create project' }));
    expect(await screen.findByText('Use at most 365 days.')).toBeInTheDocument();
    expect(days()).toHaveFocus();
  });

  it('sends nothing of it when the kind goes back to an existing folder', async () => {
    const fetcher = serve(configured(7, 2), json(project('scratch', 'Scratch', '/srv/x'), 201));
    const { user } = await newSheet();
    await fill(user);
    await user.click(toggle());
    await user.click(screen.getByRole('radio', { name: /An existing folder/ }));
    expect(screen.queryByRole('switch', { name: 'Temporary project' })).toBeNull();
    await user.type(screen.getByRole('textbox', { name: 'Folder' }), '/srv/x');
    await user.click(screen.getByRole('button', { name: 'Create project' }));
    await waitFor(() => expect(posts(fetcher)).toHaveLength(1));
    expect(posts(fetcher)[0]).not.toHaveProperty('temporary');
  });

  it('sends no temporary when the switch stays off', async () => {
    const fetcher = serve(configured(7, 2), json(project('scratch', 'Scratch', '/srv/x'), 201));
    const { user } = await newSheet();
    await fill(user);
    await user.click(screen.getByRole('button', { name: 'Create project' }));
    await waitFor(() => expect(posts(fetcher)).toHaveLength(1));
    expect(posts(fetcher)[0]).not.toHaveProperty('temporary');
  });

  it('counts the switch as typed: closing asks first', async () => {
    serve(configured(7, 2));
    const { user } = await newSheet();
    await user.click(screen.getByRole('radio', { name: /A new empty folder/ }));
    await user.click(screen.getByRole('radio', { name: /An existing folder/ }));
    await user.click(screen.getByRole('radio', { name: /A new empty folder/ }));
    await user.click(toggle());
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(await screen.findByText('Discard what you typed?')).toBeInTheDocument();
  });
});

const managed = (days: number | null = null, status: Partial<Project['status']> = {}): Project => {
  const base = project('scratch', 'Scratch', `${root}/scratch/work`);
  return { ...base, managed: true, origin: { kind: 'empty' }, temporary: days === null ? null : { days }, status: { ...base.status, ...status } };
};
async function editSheet(given: Project) {
  const user = userEvent.setup();
  render(EditProject, { project: given, tag: '"t1"', onsaved: vi.fn(), onclose: vi.fn() });
  await screen.findByRole('dialog', { name: 'Edit project' });
  return { user };
}
const save = () => screen.getByRole('button', { name: /^Save|Saving/ });

describe('editing a temporary project', () => {
  afterEach(() => { vi.unstubAllGlobals(); });

  it('has no switch for a project of an existing folder', async () => {
    serve(configured(7, 2));
    await editSheet(project('shop', 'Shop', '/srv/shop'));
    expect(screen.queryByRole('switch', { name: 'Temporary project' })).toBeNull();
  });

  it('turns it on with the suggestion and sends the days', async () => {
    const fetcher = serve(configured(9, 2), json({ ...managed(9), warnings: [] }, 200, { ETag: '"t2"' }));
    const { user } = await editSheet(managed());
    expect(toggle()).toHaveAttribute('aria-checked', 'false');
    expect(save()).toBeDisabled();
    await user.click(toggle());
    await waitFor(() => expect(days()).toHaveValue('9'));
    await user.click(save());
    await waitFor(() => expect(posts(fetcher, 'PUT')).toHaveLength(1));
    expect(posts(fetcher, 'PUT')[0].temporary).toEqual({ days: 9 });
  });

  it('changes the days of a temporary project', async () => {
    const fetcher = serve(configured(7, 1), json({ ...managed(12), warnings: [] }, 200, { ETag: '"t2"' }));
    const { user } = await editSheet(managed(5));
    expect(toggle()).toHaveAttribute('aria-checked', 'true');
    expect(days()).toHaveValue('5');
    await waitFor(() => expect(screen.getByText(help('1 day'))).toBeInTheDocument());
    await user.clear(days()); await user.type(days(), '12');
    await user.click(save());
    await waitFor(() => expect(posts(fetcher, 'PUT')).toHaveLength(1));
    expect(posts(fetcher, 'PUT')[0].temporary).toEqual({ days: 12 });
  });

  it('turns it off by leaving it out', async () => {
    const fetcher = serve(configured(7, 2), json({ ...managed(), warnings: [] }, 200, { ETag: '"t2"' }));
    const { user } = await editSheet(managed(5));
    await user.click(toggle());
    expect(screen.queryByRole('textbox', { name: 'Days without activity' })).toBeNull();
    await user.click(save());
    await waitFor(() => expect(posts(fetcher, 'PUT')).toHaveLength(1));
    expect(posts(fetcher, 'PUT')[0]).not.toHaveProperty('temporary');
  });

  it('refuses days that are not whole days from 1 to 365 before sending', async () => {
    const fetcher = serve(configured(7, 2));
    const { user } = await editSheet(managed(5));
    await user.clear(days()); await user.type(days(), '400');
    await user.click(save());
    expect(await screen.findByText('A whole number from 1 to 365.')).toBeInTheDocument();
    expect(days()).toHaveFocus();
    expect(posts(fetcher, 'PUT')).toHaveLength(0);
  });

  it('shows the refusal of the service under the field', async () => {
    serve(configured(7, 2), refused(400, 'invalid', 'Invalid.', { temporary: 'Only a project that NightAgent made can be temporary.' }));
    const { user } = await editSheet(managed());
    await user.click(toggle());
    await waitFor(() => expect(days()).toHaveValue('7'));
    await user.click(save());
    expect(await screen.findByText('Only a project that NightAgent made can be temporary.')).toBeInTheDocument();
  });
});

describe('the fields of the form', () => {
  const stored = managed(5);
  const base = draftOf(stored);

  it('merges the temporary key as one, with its days', () => {
    const theirs = { ...base, days: '9' };
    expect(merge(base, { ...base, name: 'Mine' }, theirs)).toMatchObject({ draft: { name: 'Mine', days: '9' }, theirs: ['temporary'], both: [] });
    expect(merge(base, { ...base, temporary: false }, theirs)).toMatchObject({ draft: { temporary: false, days: '5' }, both: ['temporary'] });
    expect(merge(base, { ...base, days: '9' }, theirs).both).toEqual([]);
  });

  it('sends back exactly what is stored when it was not touched', () => {
    expect(putBody(stored, base, { ...base, name: 'Mine' }).temporary).toEqual({ days: 5 });
    expect(putBody(managed(), draftOf(managed()), { ...base, name: 'Mine', temporary: false, days: '' })).not.toHaveProperty('temporary');
  });

  it('does not check days that were not changed', () => {
    expect(problems(base, { ...base, name: 'Mine' })).toEqual({});
    expect(problems(base, { ...base, days: '1.5' })).toEqual({ temporary: 'A whole number from 1 to 365.' });
    expect(problems(base, { ...base, temporary: false, days: '' })).toEqual({});
  });
});

const soon = new Date(Date.now() + 2 * 24 * 3600 * 1000 - 1000).toISOString();
const later = new Date(Date.now() + 5 * 24 * 3600 * 1000 - 1000).toISOString();

describe('the page of a temporary project', () => {
  afterEach(() => { vi.unstubAllGlobals(); for (const item of get(notices)) dismiss(item.id); });
  async function page(given: Project) {
    window.location.hash = '#project/scratch';
    serve(configured(7, 2), json(given, 200, { ETag: '"t1"' }));
    render(ProjectPage);
    await screen.findByRole('heading', { level: 1, name: 'Scratch' });
  }

  it('says the days left under the folder badge', async () => {
    await page(managed(7, { trash_at: later }));
    expect(screen.getByText('Temporary · 5 days left')).not.toHaveClass('text-warn');
  });

  it('says ending soon in words and in the warning colour when warned', async () => {
    await page(managed(7, { trash_at: soon, warned: true }));
    const line = screen.getByText('Temporary · 2 days left · ending soon');
    expect(line).toHaveClass('text-warn');
  });

  const ahead = 'This project was made at 2027-01-05 10:00 UTC, which is more than a day ahead, so its days are not counted. Correct the clock of this machine.';
  const failed = 'NightAgent could not read the whole folder of this project at 2027-01-02 10:00 UTC, so no new warning begins. It tries again once a day.';

  it('says days not counting and the sentence when the times are missing', async () => {
    await page(managed(7, { held: [ahead] }));
    expect(screen.getByText('Temporary · days not counting')).toBeInTheDocument();
    expect(screen.getByText(ahead)).toBeInTheDocument();
  });

  it('keeps the days and ending soon when warned and the measurement failed', async () => {
    await page(managed(7, { trash_at: soon, warned: true, held: [failed] }));
    expect(screen.getByText('Temporary · 2 days left · ending soon')).toHaveClass('text-warn');
    expect(screen.getByText(failed)).toBeInTheDocument();
    expect(screen.queryByText(/days not counting/)).toBeNull();
  });

  it('says nothing for a project that is not temporary', async () => {
    await page(managed());
    expect(screen.queryByText(/Temporary ·/)).toBeNull();
  });
});

describe('the list with temporary projects', () => {
  afterEach(() => { vi.unstubAllGlobals(); });
  const cells = (row: HTMLElement) => within(row).getAllByRole('cell').map((cell) => cell.textContent?.trim());

  it('has the column Temporary between State and Actions', async () => {
    serve(configured(7, 2), json({ items: [project('shop', 'Shop', '/srv/shop'), { ...managed(7, { trash_at: soon, warned: true }), id: 'scratch' }] }));
    render(ProjectsSettings);
    const table = await screen.findByRole('table', { name: 'Projects' });
    expect(within(table).getAllByRole('columnheader').map((cell) => cell.textContent)).toEqual(['Project', 'State', 'Temporary', 'Actions']);
    expect(cells(within(table).getByRole('row', { name: /Shop/ }))[2]).toBe('–');
    expect(cells(within(table).getByRole('row', { name: /Scratch/ }))[2]).toBe('2 days left · ending soon');
  });

  it('says Days not counting for a project without times', async () => {
    serve(configured(7, 2), json({ items: [managed(7, { held: ['This project was made at 2027-01-05 10:00 UTC, which is more than a day ahead, so its days are not counted. Correct the clock of this machine.'] })] }));
    render(ProjectsSettings);
    const table = await screen.findByRole('table', { name: 'Projects' });
    expect(cells(within(table).getByRole('row', { name: /Scratch/ }))[2]).toBe('Days not counting');
  });

  it('keeps the days and ending soon when warned and the measurement failed', async () => {
    serve(configured(7, 2), json({ items: [managed(7, { trash_at: soon, warned: true, held: ['NightAgent could not read the whole folder of this project at 2027-01-02 10:00 UTC, so no new warning begins. It tries again once a day.'] })] }));
    render(ProjectsSettings);
    const table = await screen.findByRole('table', { name: 'Projects' });
    expect(cells(within(table).getByRole('row', { name: /Scratch/ }))[2]).toBe('2 days left · ending soon');
  });

  it('leaves the column out when no project is temporary', async () => {
    serve(configured(7, 2), json({ items: [project('shop', 'Shop', '/srv/shop')] }));
    render(ProjectsSettings);
    const table = await screen.findByRole('table', { name: 'Projects' });
    expect(within(table).getAllByRole('columnheader').map((cell) => cell.textContent)).toEqual(['Project', 'State', 'Actions']);
  });
});
