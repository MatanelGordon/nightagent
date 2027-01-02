import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import SettingsPage from '../SettingsPage.svelte';
import { browseView, data, foldersView, names } from './folder-test-data';
import type { FolderKey, FolderReport, FoldersView } from './types';

type Call = { method: string; path: string; body: Record<string, unknown> };
const answer = (value: unknown, status = 200) => new Response(JSON.stringify(value), { status, headers: { 'Content-Type': 'application/json' } });

// A small service: settings are saved for real, folders answer from the draft.
function service(options: { environment?: Record<string, string>; snapshot?: string; byName?: boolean; extra?: Partial<Record<FolderKey, Partial<FolderReport>>>; view?: (view: FoldersView) => FoldersView } = {}) {
  const calls: Call[] = [];
  const values = { folders: { ...names, snapshot: options.snapshot ?? 'move', run_id_format: '2006-01-02_1504', schedule_by_name: options.byName ?? true } as Record<string, unknown>, files: { max_mb: 64, max_count: 1000 }, history: { keep_days: 7 } as Record<string, unknown>, budget: { max_retries: 3 } };
  const state = { extra: options.extra ?? {}, refuse: '', check: undefined as undefined | (() => Promise<Response> | Response | undefined), dirs: undefined as undefined | ((path: string) => Response) };
  const view = (draft: Partial<Record<FolderKey, string>> = {}) => (options.view ?? ((same) => same))(foldersView(draft, state.extra));
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input)), path = url.pathname.replace(/^.*\/api\//, ''), method = init?.method ?? 'GET';
    const body = init?.body ? JSON.parse(String(init.body)) : {};
    calls.push({ method, path, body });
    if (path === 'settings' && method === 'PUT') {
      if (state.refuse) return answer({ error: state.refuse }, 400);
      Object.assign(values.folders, body.folders); Object.assign(values.history, body.history);
      return answer({ values, environment: options.environment ?? {}, harness_presets: [], restart_required: true });
    }
    if (path === 'settings') return answer({ values, environment: options.environment ?? {}, harness_presets: [] });
    if (path === 'folders') return answer(view());
    if (path === 'folders/check') return (await state.check?.()) ?? answer(view(body.folders));
    if (path === 'history/storage') return answer({ path: `${data}/history`, keep_days: 7, runs: 12, prompts: 42, bytes: 1_363_149 });
    if (path === 'fs/dirs' && method === 'POST') return answer({ path: body.path }, 201);
    if (path === 'fs/dirs') return state.dirs?.(url.searchParams.get('path') ?? '') ?? answer(browseView(url.searchParams.get('path') || data, ['inbox', 'team']));
    return answer({ error: 'not here' }, 404);
  }));
  return { calls, state };
}

async function openFolders() {
  render(SettingsPage);
  await fireEvent.click(await screen.findByRole('tab', { name: 'Folders & history' }));
  await waitFor(() => expect(row('share')).not.toBeNull());
}
const row = (key: string) => document.querySelector<HTMLElement>(`[data-key="folders.${key}"]`)!;
const plan = () => screen.findByRole('region', { name: 'What Save does' });
const save = () => within(screen.getByRole('region', { name: 'Unsaved changes' })).getByRole('button', { name: 'Save' });

// Without a hashchange event, which would arrive later and go back to the first section.
beforeEach(() => {
  window.history.replaceState(null, '', '#settings');
  Element.prototype.scrollIntoView = vi.fn();
});
afterEach(() => { vi.unstubAllGlobals(); });

describe('Settings › Folders & history', () => {
  it('shows every folder with its full path, its job and its state', async () => {
    service();
    await openFolders();
    expect(row('share')).toHaveTextContent(`${data} · 3 entries · 118 GB free`);
    expect(row('inbox')).toHaveTextContent(`${data}/inbox · 3 entries`);
    expect(row('inbox')).toHaveTextContent('Drop prompt files here.');
    expect(row('responses')).toHaveTextContent('The report pages of the steps.');
    for (const key of ['share', 'inbox', 'scheduled', 'context', 'results', 'responses', 'logs', 'archive']) expect(row(key)).toHaveTextContent('Ready');
    expect(row('projects')).toHaveTextContent(`${data}/projects`);
    expect(row('projects')).toHaveTextContent('Not made yet');
    expect(row('projects')).toHaveTextContent('Where NightAgent makes the folders of new projects.');
    expect(row('projects')).toHaveTextContent('A project keeps its full path');
    expect(row('projects')).not.toHaveTextContent('No effect');
    expect(within(row('projects')).queryByRole('button', { name: /^Create/ })).toBeNull();
    expect(await screen.findByText('Now: 42 prompts from 12 runs, 1.3 MB.')).toBeInTheDocument();
    expect(screen.queryByRole('tab', { name: 'History' })).toBeNull();
    expect(screen.queryByRole('region', { name: 'What Save does' })).toBeNull();
    expect(document.querySelectorAll('[data-key]')).toHaveLength(14);
  });

  it('checks a new name, says what Save does and saves only that key', async () => {
    const { calls } = service();
    await openFolders();
    await fireEvent.click(within(row('inbox')).getByRole('button', { name: 'Change Inbox' }));
    const input = within(row('inbox')).getByLabelText('Folder name');
    expect(input).toHaveFocus();
    await fireEvent.input(input, { target: { value: 'todo' } });
    const region = await plan();
    expect(region).toHaveTextContent(`${data}/todo`);
    expect(region).toHaveTextContent('Save creates the new folder.');
    expect(region).toHaveTextContent('3 entries stay in the old folder. NightAgent does not move them.');
    expect(region).toHaveTextContent('sudo systemctl restart nightagent');
    expect(calls.filter((call) => call.path === 'folders/check').at(-1)?.body).toEqual({ folders: { inbox: 'todo' } });
    await fireEvent.click(save());
    await screen.findByText('Settings saved.');
    expect(calls.find((call) => call.method === 'PUT')?.body).toEqual({ folders: { inbox: 'todo' } });
  });

  it('undoes one change', async () => {
    service();
    await openFolders();
    await fireEvent.click(within(row('logs')).getByRole('button', { name: /^Change/ }));
    await fireEvent.input(within(row('logs')).getByLabelText('Folder name'), { target: { value: 'other' } });
    await waitFor(() => expect(row('logs')).toHaveTextContent(`${data}/other`));
    expect(await plan()).toHaveTextContent(`${data}/other`);
    await fireEvent.click(within(row('logs')).getByRole('button', { name: 'Undo this change' }));
    expect(screen.queryByRole('region', { name: 'Unsaved changes' })).toBeNull();
    expect(screen.queryByRole('region', { name: 'What Save does' })).toBeNull();
    expect(within(row('logs')).getByLabelText('Folder name')).toHaveValue('logs');
    await waitFor(() => expect(row('logs')).toHaveTextContent(`${data}/logs`));
  });

  it('saves only a draft that was checked, and goes on checking behind another section', async () => {
    const { state } = service();
    await openFolders();
    let release = () => undefined as void;
    state.check = () => new Promise((resolve) => { release = () => resolve(undefined as unknown as Response); });
    await fireEvent.click(within(row('inbox')).getByRole('button', { name: 'Change Inbox' }));
    await fireEvent.input(within(row('inbox')).getByLabelText('Folder name'), { target: { value: 'todo' } });
    expect(save()).toBeDisabled();
    await fireEvent.click(screen.getByRole('tab', { name: 'Budget & retries' }));
    expect(save()).toBeDisabled();
    await fireEvent.click(screen.getByRole('button', { name: 'What Save does' }));
    expect(screen.queryByRole('region', { name: 'What Save does' })).toBeNull();
    await waitFor(() => { release(); expect(save()).toBeEnabled(); });
    await waitFor(() => expect(screen.getByRole('heading', { name: 'What Save does' })).toHaveFocus());
    await fireEvent.click(screen.getByRole('tab', { name: 'Budget & retries' }));
    await fireEvent.click(save());
    await screen.findByText('Settings saved.');
    await fireEvent.input(document.querySelector('[data-key="budget.max_retries"]')!, { target: { value: '4' } });
    expect(save()).toBeEnabled();
    expect(screen.queryByRole('button', { name: 'What Save does' })).toBeNull();
  });

  it('keeps Save off when a check fails, and tries again', async () => {
    const { state } = service();
    await openFolders();
    await fireEvent.click(within(row('inbox')).getByRole('button', { name: 'Change Inbox' }));
    await fireEvent.input(within(row('inbox')).getByLabelText('Folder name'), { target: { value: 'todo' } });
    await plan();
    state.check = () => answer({ error: 'The service is busy.' }, 503);
    await fireEvent.input(within(row('inbox')).getByLabelText('Folder name'), { target: { value: 'later' } });
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('The folders could not be checked. The service is busy.');
    expect(save()).toBeDisabled();
    expect(screen.queryByRole('region', { name: 'What Save does' })).toBeNull();
    state.check = undefined;
    await fireEvent.click(within(alert).getByRole('button', { name: 'Try again' }));
    await waitFor(async () => expect(await plan()).toHaveTextContent(`${data}/later`));
    expect(save()).toBeEnabled();
    expect(screen.queryByRole('alert')).toBeNull();
    // The same draft again: its earlier check no longer counts.
    state.check = () => answer({ error: 'The service is busy.' }, 503);
    await fireEvent.click(within(row('inbox')).getByRole('button', { name: /^Create / }));
    await screen.findByRole('alert');
    expect(save()).toBeDisabled();
  });

  it('keeps what is typed for the Data folder, and follows the kind of path that was typed', async () => {
    service();
    await openFolders();
    await fireEvent.click(within(row('share')).getByRole('button', { name: 'Change Data folder' }));
    const share = within(row('share')).getByLabelText('Full path');
    await fireEvent.input(share, { target: { value: 'other' } });
    await waitFor(() => expect(row('share')).toHaveTextContent('/opt/nightagent/config/other'));
    expect(share).toHaveValue('other');
    await fireEvent.click(within(row('share')).getByRole('button', { name: 'Undo this change' }));
    expect(share).toHaveValue(data);
    await fireEvent.click(within(row('inbox')).getByRole('button', { name: 'Change Inbox' }));
    await fireEvent.click(within(row('inbox')).getByRole('button', { name: 'Somewhere else' }));
    const path = within(row('inbox')).getByLabelText('Full path');
    await fireEvent.input(path, { target: { value: 'todo' } });
    await fireEvent.change(path);
    expect(within(row('inbox')).getByLabelText('Folder name')).toHaveValue('todo');
  });

  it('does not promise that history follows when the Results folder moves too', async () => {
    service();
    await openFolders();
    for (const [key, name, value] of [['results', 'Results', 'out'], ['archive', 'History folder', 'past']]) {
      await fireEvent.click(within(row(key)).getByRole('button', { name: `Change ${name}` }));
      await fireEvent.input(within(row(key)).getByLabelText('Folder name'), { target: { value } });
    }
    await waitFor(async () => expect(await plan()).toHaveTextContent(`${data}/past`));
    expect(await plan()).toHaveTextContent('Runs, the queue and the list of past prompts stay in the old Results folder and no longer show here.');
    expect(await plan()).not.toHaveTextContent('copies the past prompts');
  });

  it('does not promise it either while an earlier move of the Results folder waits for the restart', async () => {
    service({ extra: { results: { in_use: `${data}/earlier` } } });
    await openFolders();
    await fireEvent.click(within(row('archive')).getByRole('button', { name: 'Change History folder' }));
    await fireEvent.input(within(row('archive')).getByLabelText('Folder name'), { target: { value: 'past' } });
    expect(await plan()).toHaveTextContent('3 entries stay in the old folder. NightAgent does not move them.');
    expect(await plan()).not.toHaveTextContent('copies the past prompts');
  });

  it('turns Save off while a changed folder has an error, also from another section', async () => {
    const { state } = service();
    await openFolders();
    state.extra = { inbox: { state: 'not_folder', can_create: false, issues: [{ level: 'error', text: '/mnt/file is a file, or is below one. Choose a folder.' }] } };
    await fireEvent.click(within(row('inbox')).getByRole('button', { name: 'Change Inbox' }));
    await fireEvent.click(within(row('inbox')).getByRole('button', { name: 'Somewhere else' }));
    await fireEvent.input(within(row('inbox')).getByLabelText('Full path'), { target: { value: '/mnt/file' } });
    await waitFor(() => expect(row('inbox')).toHaveTextContent('Not a folder'));
    expect(row('inbox')).toHaveTextContent('is a file, or is below one');
    expect(await plan()).toHaveTextContent('Save is off until this is solved: Inbox.');
    expect(save()).toBeDisabled();
    await fireEvent.click(screen.getByRole('tab', { name: 'Budget & retries' }));
    expect(save()).toBeDisabled();
    await fireEvent.click(screen.getByRole('button', { name: 'What Save does' }));
    expect(screen.getByRole('tab', { name: 'Folders & history' })).toHaveAttribute('aria-selected', 'true');
    await fireEvent.click(await screen.findByRole('button', { name: 'Discard' }));
    expect(screen.queryByRole('region', { name: 'Unsaved changes' })).toBeNull();
  });

  it('an existing problem of another folder does not stop a save', async () => {
    service({ extra: { responses: { state: 'missing', issues: [{ level: 'error', text: 'It is gone.' }] } } });
    await openFolders();
    expect(row('responses')).toHaveTextContent('It is gone.');
    await fireEvent.input(screen.getByLabelText('How long'), { target: { value: '30' } });
    expect(save()).toBeEnabled();
    expect(screen.queryByRole('button', { name: 'What Save does' })).toBeNull();
  });

  it('opens the folder that a refused save names and focuses its field', async () => {
    const { state } = service();
    await openFolders();
    state.refuse = 'folders.results: /x may not be used.';
    await fireEvent.input(screen.getByLabelText('How long'), { target: { value: '30' } });
    await fireEvent.click(save());
    await waitFor(() => expect(within(row('results')).getByLabelText('Folder name')).toHaveFocus());
    expect(within(row('results')).getByRole('alert')).toHaveTextContent(/^\/x may not be used\.$/);
  });

  it('browses, makes a folder and stores it by its name inside the Data folder', async () => {
    const { calls } = service();
    await openFolders();
    await fireEvent.click(within(row('inbox')).getByRole('button', { name: 'Change Inbox' }));
    await fireEvent.click(within(row('inbox')).getByRole('button', { name: 'Browse' }));
    const picker = await screen.findByRole('dialog', { name: 'Choose the Inbox folder' });
    await fireEvent.click(await within(picker).findByRole('button', { name: 'Data folder' }));
    await within(picker).findByText(data, { selector: '[aria-current]' });
    await fireEvent.click(within(picker).getByRole('button', { name: 'team' }));
    await waitFor(() => expect(within(picker).getByText('team', { selector: '[aria-current]' })).toBeInTheDocument());
    await fireEvent.click(within(picker).getByRole('button', { name: 'New folder' }));
    const name = within(picker).getByLabelText('Name of the new folder');
    await fireEvent.input(name, { target: { value: '.hidden' } });
    await fireEvent.click(within(picker).getByRole('button', { name: 'Create' }));
    expect(within(picker).getByRole('alert')).toHaveTextContent('does not begin with a dot');
    await fireEvent.input(name, { target: { value: 'mine' } });
    await fireEvent.click(within(picker).getByRole('button', { name: 'Create' }));
    await waitFor(() => expect(calls.some((call) => call.method === 'POST' && call.body.path === `${data}/team/mine`)).toBe(true));
    await waitFor(() => expect(within(picker).getByText('mine', { selector: '[aria-current]' })).toBeInTheDocument());
    await fireEvent.click(within(picker).getByRole('button', { name: 'Use this folder' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(within(row('inbox')).getByLabelText('Folder name')).toHaveValue('team/mine');
  });

  it('falls back to the Data folder when the picker may not show the path, and closes with Escape', async () => {
    const { state } = service();
    await openFolders();
    state.dirs = (path) => path ? answer({ error: 'The picker cannot open this folder. Type its path instead.' }, 403) : answer(browseView(data, []));
    await fireEvent.click(within(row('share')).getByRole('button', { name: 'Change Data folder' }));
    await fireEvent.click(within(row('share')).getByRole('button', { name: 'Browse' }));
    const picker = await screen.findByRole('dialog', { name: 'Choose the Data folder' });
    expect(await within(picker).findByText('No folders in here.')).toBeInTheDocument();
    await fireEvent.keyDown(document.activeElement!, { key: 'Escape' });
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('creates a missing folder at once', async () => {
    const { calls, state } = service({ extra: { responses: { state: 'missing', can_create: true } } });
    await openFolders();
    state.extra = {};
    await fireEvent.click(within(row('responses')).getByRole('button', { name: `Create ${data}/responses` }));
    await waitFor(() => expect(row('responses')).toHaveTextContent('Ready'));
    expect(calls.find((call) => call.path === 'fs/dirs')?.body).toEqual({ path: `${data}/responses` });
  });

  it('in a container explains the volume and keeps the Data folder fixed', async () => {
    service({ view: (view) => ({ ...view, restart: 'docker compose restart nightagent', container: { runtime: 'Docker', volumes: [{ path: data, name: 'nightagent_share' }] } }) });
    await openFolders();
    expect(screen.getByText('NightAgent runs in Docker.')).toBeInTheDocument();
    expect(screen.getByText('nightagent_share')).toBeInTheDocument();
    expect(within(row('share')).queryByRole('button', { name: /^Change/ })).toBeNull();
    expect(row('share')).toHaveTextContent('Change it in docker-compose.yml, not here.');
    await fireEvent.click(within(row('inbox')).getByRole('button', { name: 'Change Inbox' }));
    expect(within(row('inbox')).getByRole('button', { name: 'Somewhere else' })).toBeDisabled();
    expect(row('inbox')).toHaveTextContent('This container has one volume');
  });

  it('in a container lets a Data folder that would be lost move to a volume', async () => {
    service({
      extra: { share: { state: 'off_volume', issues: [{ level: 'error', text: 'It is not on a volume.' }] } },
      view: (view) => ({ ...view, container: { runtime: 'Docker', volumes: [{ path: '/data', name: 'data' }] } })
    });
    await openFolders();
    expect(row('share')).toHaveTextContent('Outside the volume');
    expect(row('share')).not.toHaveTextContent('Change it in docker-compose.yml');
    expect(within(row('share')).getByRole('button', { name: 'Change Data folder' })).toBeInTheDocument();
    expect(screen.getByText(/^To keep the Data folder on the host, add a volume/)).toBeInTheDocument();
  });

  it('locks what the environment sets', async () => {
    service({ environment: { 'folders.results': 'NIGHTAGENT_FOLDERS_RESULTS', 'history.keep_days': 'NIGHTAGENT_HISTORY_KEEP_DAYS' }, extra: { results: { environment: 'NIGHTAGENT_FOLDERS_RESULTS' } } });
    await openFolders();
    expect(within(row('results')).queryByRole('button', { name: /^Change/ })).toBeNull();
    expect(row('results')).toHaveTextContent('Set by NIGHTAGENT_FOLDERS_RESULTS.');
    expect(screen.getByLabelText('How long')).toHaveAttribute('readonly');
  });

  it('explains a new Data folder and that the others follow it', async () => {
    service();
    await openFolders();
    await fireEvent.click(within(row('share')).getByRole('button', { name: 'Change Data folder' }));
    const input = within(row('share')).getByLabelText('Full path');
    expect(input).toHaveValue(data);
    await fireEvent.input(input, { target: { value: '/mnt/new' } });
    const region = await plan();
    expect(region).toHaveTextContent('Inbox, Schedules, Shared context, Results, Reports, NightAgent’s logs, History folder are then in the new Data folder. Save creates the 7 that are missing.');
    expect(region).toHaveTextContent('stop NightAgent, copy the folder, then start it again');
    await fireEvent.input(input, { target: { value: data } });
    expect(screen.queryByRole('region', { name: 'Unsaved changes' })).toBeNull();
  });

  it('sends a new projects folder as folders.projects and saves only that key', async () => {
    const { calls } = service();
    await openFolders();
    await fireEvent.click(within(row('projects')).getByRole('button', { name: 'Change Projects folder' }));
    await fireEvent.input(within(row('projects')).getByLabelText('Folder name'), { target: { value: 'work' } });
    expect(await plan()).toHaveTextContent(`${data}/work`);
    expect(calls.filter((call) => call.path === 'folders/check').at(-1)?.body).toEqual({ folders: { projects: 'work' } });
    await fireEvent.click(save());
    await screen.findByText('Settings saved.');
    expect(calls.find((call) => call.method === 'PUT')?.body).toEqual({ folders: { projects: 'work' } });
  });

  it.each([['copy', 'copy'], ['keep', 'keep'], ['move', 'keep']])('keeps a stored %s when the inbox choice goes back and forth', async (stored, wanted) => {
    const { calls } = service({ snapshot: stored });
    await openFolders();
    const stay = screen.getByRole('radio', { name: /^Leave it in the inbox/ }), move = screen.getByRole('radio', { name: /^Move it to History/ });
    expect(stored === 'move' ? move : stay).toBeChecked();
    if (stored !== 'move') {
      await fireEvent.click(move);
      expect(save()).toBeInTheDocument();
      await fireEvent.click(stay);
      expect(screen.queryByRole('region', { name: 'Unsaved changes' })).toBeNull();
      return;
    }
    await fireEvent.click(stay);
    await fireEvent.click(save());
    await screen.findByText('Settings saved.');
    expect(calls.find((call) => call.method === 'PUT')?.body).toEqual({ folders: { snapshot: wanted } });
  });

  it('says when the inbox choice has no effect, and turns the shared context off', async () => {
    service({ byName: false });
    await openFolders();
    expect(screen.getByText(/^The inbox does not use this now/)).toBeInTheDocument();
    await fireEvent.click(within(row('context')).getByRole('button', { name: 'Change Shared context' }));
    await fireEvent.click(within(row('context')).getByRole('button', { name: 'Not used' }));
    await waitFor(() => expect(row('context')).toHaveTextContent('No folder'));
    expect(await plan()).toHaveTextContent('to No folder');
  });
});
