import { render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { get } from 'svelte/store';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { dismiss, notices } from '../../lib/notices';
import { badge, projectBadge, type Project } from './api';
import ProjectPage from './ProjectPage.svelte';
import ProjectsSettings from './ProjectsSettings.svelte';
import RemoveProject from './RemoveProject.svelte';
import { json, project, refused } from './project-test-data';

const made = (state: string, folder = 'missing'): Project => ({
  ...project('shop', 'Shop site', '/home/night/projects/shop/work', folder), managed: true, origin: { kind: 'empty' }, state
});
const failed = made('failed');
const tagged = (body: unknown, tag = '"3"') => json(body, 200, { ETag: tag });

function answers(...bodies: Array<Response | Promise<Response>>) {
  const fetcher = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) => bodies.shift() ?? json({ items: [] }));
  vi.stubGlobal('fetch', fetcher);
  return fetcher;
}
const calls = (fetcher: ReturnType<typeof answers>) => fetcher.mock.calls.map((call) => `${call[1]?.method ?? 'GET'} ${new URL(String(call[0]), 'http://x').pathname}`);
const texts = () => get(notices).map((notice) => notice.text);

afterEach(() => { vi.unstubAllGlobals(); for (const item of get(notices)) dismiss(item.id); });

describe('the badge of a project', () => {
  it('says that a project is being made or was not made, and otherwise shows the folder', () => {
    expect(projectBadge(made('creating'))).toEqual({ tone: 'bg-faint', label: 'Being made' });
    expect(projectBadge(made('failed'))).toEqual({ tone: 'bg-bad', label: 'Not made' });
    expect(projectBadge(made('active', 'ok'))).toEqual({ tone: 'bg-ok', label: 'OK' });
    expect(badge('replaced')).toEqual({ tone: 'bg-bad', label: 'Not the same folder' });
  });
});

describe('Try again in the list', () => {
  const ready = () => answers(json({ items: [failed, project('docs', 'Docs', '/srv/docs')], managed_root: '/home/night/projects' }));

  it('shows the state and puts Try again before Remove on a failed project only', async () => {
    ready();
    render(ProjectsSettings, { workdir: '' });
    const table = await screen.findByRole('table', { name: 'Projects' });
    const row = within(table).getByRole('row', { name: /Shop site/ });
    expect(within(row).getByText('Not made')).toBeInTheDocument();
    const buttons = within(row).getAllByRole('button').map((button) => button.getAttribute('aria-label'));
    expect(buttons).toEqual(['Try again to make Shop site', 'Remove Shop site']);
    expect(within(within(table).getByRole('row', { name: /Docs/ })).queryByRole('button', { name: /Try again/ })).not.toBeInTheDocument();
  });

  it('shows a project that is being made as Being made', async () => {
    answers(json({ items: [made('creating')] }));
    render(ProjectsSettings, { workdir: '' });
    expect(await screen.findByText('Being made')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /Try again/ })).not.toBeInTheDocument();
  });

  it('reads the project for its tag, posts retry, reads the list again and says so', async () => {
    const fetcher = answers(json({ items: [failed] }), tagged(failed, '"9"'), json(made('active', 'ok')), json({ items: [made('active', 'ok')] }));
    render(ProjectsSettings, { workdir: '' });
    await userEvent.setup().click(await screen.findByRole('button', { name: 'Try again to make Shop site' }));
    await waitFor(() => expect(texts()).toEqual(['Shop site was made.']));
    expect(calls(fetcher)).toEqual(['GET /api/projects', 'GET /api/projects/shop', 'POST /api/projects/shop/retry', 'GET /api/projects']);
    expect(new Headers(fetcher.mock.calls[2][1]?.headers).get('If-Match')).toBe('"9"');
    expect(fetcher.mock.calls[2][1]?.body).toBe('{}');
    expect(await screen.findByText('OK')).toBeInTheDocument();
  });

  it('sends one retry while it works', async () => {
    let finish: (response: Response) => void = () => undefined;
    const fetcher = answers(json({ items: [failed] }), tagged(failed), new Promise<Response>((resolve) => { finish = resolve; }));
    render(ProjectsSettings, { workdir: '' });
    const user = userEvent.setup();
    const button = await screen.findByRole('button', { name: 'Try again to make Shop site' });
    await user.click(button);
    await waitFor(() => expect(calls(fetcher)).toContain('POST /api/projects/shop/retry'));
    await user.click(button);
    expect(calls(fetcher).filter((call) => call.startsWith('POST'))).toHaveLength(1);
    finish(json(made('active', 'ok')));
    await waitFor(() => expect(texts()).toEqual(['Shop site was made.']));
  });

  it('says why it was not made and reads the list again', async () => {
    const fetcher = answers(json({ items: [failed] }), tagged(failed), refused(503, 'create_failed', 'The projects folder does not answer.'), json({ items: [failed] }));
    render(ProjectsSettings, { workdir: '' });
    await userEvent.setup().click(await screen.findByRole('button', { name: 'Try again to make Shop site' }));
    await waitFor(() => expect(texts()).toEqual(['Shop site was not made: The projects folder does not answer.']));
    expect(get(notices)[0].tone).toBe('error');
    expect(calls(fetcher).at(-1)).toBe('GET /api/projects');
    expect(screen.getByRole('button', { name: 'Try again to make Shop site' })).toBeEnabled();
  });

  it('says so when the project changed meanwhile (412)', async () => {
    answers(json({ items: [failed] }), tagged(failed), refused(412, 'precondition_failed', 'The project was changed somewhere else.'), json({ items: [made('active', 'ok')] }));
    render(ProjectsSettings, { workdir: '' });
    await userEvent.setup().click(await screen.findByRole('button', { name: 'Try again to make Shop site' }));
    await waitFor(() => expect(texts()).toEqual(['Shop site was not made: The project was changed somewhere else.']));
    expect(await screen.findByText('OK')).toBeInTheDocument();
  });

  it('says so when the project cannot be read for its tag', async () => {
    const fetcher = answers(json({ items: [failed] }), refused(404, 'not_found', 'There is no project shop.'), json({ items: [] }));
    render(ProjectsSettings, { workdir: '' });
    await userEvent.setup().click(await screen.findByRole('button', { name: 'Try again to make Shop site' }));
    await waitFor(() => expect(texts()).toEqual(['Shop site was not made: There is no project shop.']));
    expect(calls(fetcher)).not.toContain('POST /api/projects/shop/retry');
  });
});

describe('the note that a project was not made', () => {
  it('goes when a later try worked, in the list', async () => {
    answers(json({ items: [failed] }), tagged(failed), refused(503, 'create_failed', 'The disk is full.'), json({ items: [failed] }), tagged(failed), json(made('active', 'ok')), json({ items: [made('active', 'ok')] }));
    render(ProjectsSettings, { workdir: '' });
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'Try again to make Shop site' }));
    await waitFor(() => expect(texts()).toEqual(['Shop site was not made: The disk is full.']));
    await user.click(await screen.findByRole('button', { name: 'Try again to make Shop site' }));
    await waitFor(() => expect(texts()).toEqual(['Shop site was made.']));
  });

  it('goes when a later try worked, on the page', async () => {
    window.location.hash = '#project/shop';
    answers(tagged(failed), tagged(failed), refused(503, 'create_failed', 'The disk is full.'), tagged(failed), tagged(failed), json(made('active', 'ok')), tagged(made('active', 'ok')));
    render(ProjectPage);
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(texts()).toEqual(['Shop site was not made: The disk is full.']));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Try again' })).toHaveAttribute('aria-disabled', 'false'));
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(texts()).toEqual(['Shop site was made.']));
  });

  it('is kept for each project, so the failure of a second one does not replace it', async () => {
    const other = { ...failed, id: 'docs', name: 'Docs site' };
    answers(json({ items: [failed, other] }), tagged(failed), refused(503, 'create_failed', 'The disk is full.'), json({ items: [failed, other] }), tagged(other), refused(503, 'create_failed', 'No room.'), json({ items: [failed, other] }));
    render(ProjectsSettings, { workdir: '' });
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'Try again to make Shop site' }));
    await waitFor(() => expect(texts()).toHaveLength(1));
    await user.click(await screen.findByRole('button', { name: 'Try again to make Docs site' }));
    await waitFor(() => expect(texts()).toEqual(expect.arrayContaining(['Shop site was not made: The disk is full.', 'Docs site was not made: No room.'])));
  });

  it('goes when the project is removed', async () => {
    answers(json({ items: [failed] }), tagged(failed), refused(503, 'create_failed', 'The disk is full.'), json({ items: [failed] }), tagged(failed), json({ items: [] }));
    render(ProjectsSettings, { workdir: '' });
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'Try again to make Shop site' }));
    await waitFor(() => expect(texts()).toEqual(['Shop site was not made: The disk is full.']));
    await user.click(await screen.findByRole('button', { name: 'Remove Shop site' }));
    await user.click(await screen.findByRole('button', { name: 'Remove' }));
    await waitFor(() => expect(texts()).toEqual(['Shop site was removed.']));
  });
});

describe('a project that is being made', () => {
  beforeEach(() => { window.location.hash = '#project/shop'; });

  it('can be looked at again on its page', async () => {
    answers(tagged(made('creating')), tagged(made('active', 'ok')));
    render(ProjectPage);
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'Look again' }));
    expect(await screen.findByRole('button', { name: 'Edit' })).toBeInTheDocument();
    expect(screen.queryByText('NightAgent is making the folder.')).not.toBeInTheDocument();
  });
});

describe('creating a project that is not made', () => {
  it('closes the sheet, reads the list again and says that it was not made', async () => {
    const fetcher = answers(json({ items: [], managed_root: '/home/night/projects' }), refused(503, 'create_failed', 'The projects folder does not answer.'), json({ items: [failed] }));
    render(ProjectsSettings, { workdir: '' });
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'New project' }));
    await user.click(screen.getByRole('radio', { name: /A new empty folder/ }));
    await user.type(screen.getByRole('textbox', { name: 'Name' }), 'Shop site');
    await user.click(screen.getByRole('button', { name: 'Create project' }));
    await waitFor(() => expect(texts()).toEqual(['Shop site was not made: The projects folder does not answer.']));
    expect(get(notices)[0].tone).toBe('error');
    expect(screen.queryByRole('dialog', { name: 'New project' })).not.toBeInTheDocument();
    expect(JSON.parse(String(fetcher.mock.calls[1][1]?.body)).from).toEqual({ kind: 'empty' });
    expect(calls(fetcher)).toEqual(['GET /api/projects', 'POST /api/projects', 'GET /api/projects']);
    expect(await screen.findByText('Not made')).toBeInTheDocument();
  });

  it('offers no empty folder when the list says that NightAgent cannot make one', async () => {
    answers(json({ items: [], managed_root: '' }));
    render(ProjectsSettings, { workdir: '' });
    await userEvent.setup().click(await screen.findByRole('button', { name: 'New project' }));
    expect(screen.getByRole('radio', { name: /A new empty folder/ })).toBeDisabled();
  });
});

describe('the page of a project that is not made', () => {
  beforeEach(() => { window.location.hash = '#project/shop'; });

  it('says that the folder could not be made and offers Try again, not the notice of a missing folder', async () => {
    answers(tagged(failed));
    render(ProjectPage);
    expect(await screen.findByText('NightAgent could not make the folder.')).toBeInTheDocument();
    expect(screen.queryByText('The folder is not there.')).not.toBeInTheDocument();
    expect(screen.getByText('Not made')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Change the folder' })).not.toBeInTheDocument();
  });

  it('says that the folder is being made', async () => {
    answers(tagged(made('creating')));
    render(ProjectPage);
    expect(await screen.findByText('NightAgent is making the folder.')).toBeInTheDocument();
    expect(screen.getByText('Being made')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Try again' })).not.toBeInTheDocument();
  });

  it('tries again, shows the project as it is now and says so', async () => {
    const fetcher = answers(tagged(failed, '"1"'), tagged(failed, '"2"'), json(made('active', 'ok')), tagged(made('active', 'ok'), '"4"'));
    render(ProjectPage);
    await userEvent.setup().click(await screen.findByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(texts()).toEqual(['Shop site was made.']));
    expect(calls(fetcher)).toEqual(['GET /api/projects/shop', 'GET /api/projects/shop', 'POST /api/projects/shop/retry', 'GET /api/projects/shop']);
    expect(new Headers(fetcher.mock.calls[2][1]?.headers).get('If-Match')).toBe('"2"');
    await waitFor(() => expect(screen.queryByText('NightAgent could not make the folder.')).not.toBeInTheDocument());
    expect(await screen.findByRole('button', { name: 'Edit' })).toBeInTheDocument();
  });

  it('keeps Try again disabled until the project is read again', async () => {
    let finish: (response: Response) => void = () => undefined;
    const fetcher = answers(tagged(failed), tagged(failed), json(made('active', 'ok')), new Promise<Response>((resolve) => { finish = resolve; }));
    render(ProjectPage);
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(fetcher).toHaveBeenCalledTimes(4));
    expect(screen.getByRole('button', { name: /Trying/ })).toHaveAttribute('aria-disabled', 'true');
    finish(tagged(made('active', 'ok')));
    await waitFor(() => expect(screen.queryByText('NightAgent could not make the folder.')).not.toBeInTheDocument());
  });

  it('keeps the page and the button when the retry fails, and says why', async () => {
    answers(tagged(failed), tagged(failed), refused(503, 'create_failed', 'The projects folder does not answer.'), tagged(failed));
    render(ProjectPage);
    await userEvent.setup().click(await screen.findByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(texts()).toEqual(['Shop site was not made: The projects folder does not answer.']));
    expect(screen.getByRole('button', { name: 'Try again' })).toBeEnabled();
  });

  it('says so on a 412', async () => {
    answers(tagged(failed), tagged(failed), refused(412, 'precondition_failed', 'The project was changed somewhere else.'), tagged(made('active', 'ok')));
    render(ProjectPage);
    await userEvent.setup().click(await screen.findByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(texts()).toEqual(['Shop site was not made: The project was changed somewhere else.']));
  });

  it('says that the folder is not the one NightAgent made, with Look again and no Change the folder', async () => {
    answers(tagged(made('active', 'replaced')));
    render(ProjectPage);
    expect(await screen.findByText('This is not the folder that NightAgent made. Prompts here fail until the right folder is back.')).toBeInTheDocument();
    expect(screen.getByText('Not the same folder')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Look again' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Change the folder' })).not.toBeInTheDocument();
  });
});

describe('removing a project that NightAgent made', () => {
  it('says in the note that the folder is still there when a project that was not made has one', async () => {
    vi.stubGlobal('fetch', vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => init?.method === 'DELETE' ? json({ items: [] }) : tagged(made('failed', 'ok'))));
    const onremoved = vi.fn();
    render(RemoveProject, { project: failed, onclose: vi.fn(), onremoved, onstale: vi.fn() });
    await userEvent.setup().click(await screen.findByRole('button', { name: 'Remove' }));
    await waitFor(() => expect(onremoved).toHaveBeenCalledWith({ items: [] }, 'Shop site was removed. Its folder is still there.'));
  });

  const show = (given: Project) => {
    vi.stubGlobal('fetch', vi.fn(async () => tagged(given)));
    render(RemoveProject, { project: given, onclose: vi.fn(), onremoved: vi.fn(), onstale: vi.fn() });
  };

  it('says that nothing was made for a failed project', async () => {
    show(failed);
    const dialog = await screen.findByRole('alertdialog');
    expect(dialog).toHaveTextContent('NightAgent forgets the name, description and defaults. Nothing was made, so there is no folder to keep. Old runs keep the name.');
    expect(dialog).not.toHaveTextContent('stays');
  });

  it('says that the folder stays when a project that was not made has a folder on the disk', async () => {
    show(made('failed', 'ok'));
    const dialog = await screen.findByRole('alertdialog');
    expect(dialog).toHaveTextContent('/home/night/projects/shop/work stays in the projects folder, exactly as it is.');
    expect(dialog).not.toHaveTextContent('Nothing was made');
  });

  it('says that the folder stays in the projects folder for an active one', async () => {
    show(made('active', 'ok'));
    expect(await screen.findByRole('alertdialog')).toHaveTextContent('NightAgent forgets the name, description and defaults. /home/night/projects/shop/work stays in the projects folder, exactly as it is. Old runs keep the name.');
  });
});
