import { render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { get } from 'svelte/store';
import { dismiss, notices } from '../../lib/notices';
import NoticeHost from '../../lib/notices/NoticeHost.svelte';
import SourcesSettings from './SourcesSettings.svelte';
import { goBack, visit } from '../../lib/ui/test-history';
import { depot, json, kinds, lab, MASK, service, share, team } from './source-test-data';

let server: ReturnType<typeof service>;
const user = userEvent.setup();

beforeEach(() => {
  get(notices).forEach((notice) => dismiss(notice.id));
  server = service([share, team, lab]);
  vi.stubGlobal('fetch', server.fetcher);
  render(NoticeHost);
});
afterEach(() => {
  get(notices).forEach((notice) => dismiss(notice.id));
  vi.unstubAllGlobals();
  window.location.hash = '';
});

const box = (name: string) => screen.getByRole('textbox', { name });
const press = (name: string) => user.click(screen.getByRole('button', { name }));

async function add(kind = 'Shared folder') {
  render(SourcesSettings);
  await user.click(await screen.findByRole('button', { name: 'Add source' }));
  await user.click(screen.getByRole('button', { name: new RegExp(`^${kind}`) }));
}
async function edit(name: string) {
  render(SourcesSettings);
  await user.click(await screen.findByRole('button', { name: `Edit ${name}` }));
  return screen.getByRole('dialog', { name: `Edit ${name}` });
}
async function type(name: string, text: string) {
  await user.clear(box(name));
  if (text) await user.type(box(name), text);
}

describe('the source sheet', () => {
  it('saves the inbox by its name and time limit alone', async () => {
    const sheet = await edit('Inbox');
    expect(within(sheet).queryByRole('textbox', { name: 'Folder' })).toBeNull();
    expect(within(sheet).queryByRole('switch')).toBeNull();
    expect(within(sheet).getByText(/NightAgent’s own inbox/)).toHaveTextContent('Its folder is set in Settings › Folders & history. By name is set in Settings › Working hours.');
    await type('Name', 'Home');
    await press('Save');
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(server.bodies('PUT', 'sources/default')).toEqual([expect.objectContaining({ name: 'Home', fields: {} })]);
    expect(screen.getByText('Home was saved. It applies now, without a restart.')).toBeVisible();
  });

  it('puts a refusal of the service at its field and points the field to it', async () => {
    await edit('Team');
    await user.click(screen.getByText('More options'));
    await type('Inbox', '../out');
    await user.click(screen.getByText('More options'));
    server.state.once['POST sources/test'] = [() => json({ error: 'sources.team.inbox must be a relative folder without .. segments', code: 'invalid_request' }, 400)];
    await press('Test connection');
    await waitFor(() => expect(box('Inbox')).toHaveAttribute('aria-invalid', 'true'));
    expect(box('Inbox')).toHaveAccessibleDescription(/Inbox must be a relative folder without \.\. segments/);
    expect(box('Inbox')).toHaveFocus();
  });

  it('checks the time limit and a used ID before it asks the service', async () => {
    await edit('Team');
    await type('Time limit', '10m');
    await press('Test connection');
    expect(box('Time limit')).toHaveAccessibleDescription(/Use a time from 5s to 5m\./);
    expect(server.bodies('POST', 'sources/test')).toHaveLength(0);
    await type('Time limit', '1m30s');
    await press('Test connection');
    await waitFor(() => expect(server.bodies('POST', 'sources/test')).toHaveLength(1));
  });

  it('fills in the ID from the name until one is typed, and refuses a used one', async () => {
    await add();
    await user.type(box('Name'), 'Team');
    expect(box('ID')).toHaveValue('team');
    await user.type(box('Folder'), '/mnt/new');
    await press('Test connection');
    expect(box('ID')).toHaveAccessibleDescription(/A source with this ID already exists\./);
    await type('ID', 'team-two');
    await user.type(box('Name'), ' again');
    expect(box('ID')).toHaveValue('team-two');
  });

  it('ignores the result of a test when the connection was edited meanwhile', async () => {
    await edit('Team');
    await type('Folder', '/mnt/one');
    let answer!: (response: Response) => void;
    server.state.once['POST sources/test'] = [() => new Promise((resolve) => { answer = resolve; })];
    await press('Test connection');
    await user.type(box('Folder'), '-more');
    answer(json({ ok: true, test_id: 'old', checks: [], warnings: [] }));
    expect(await screen.findByText(/changed during the test/)).toBeVisible();
    expect(screen.queryByText('It works')).toBeNull();
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
  });

  it('replaces, clears and keeps a saved key', async () => {
    await edit('Lab');
    await press('Replace Secret access key');
    expect(screen.getByLabelText('Secret access key')).toHaveFocus();
    await press('Test connection');
    expect(screen.getByLabelText('Secret access key')).toHaveAccessibleDescription(/Type the new value, or keep the old one\./);
    await press('Keep the old one');
    expect(screen.getByText('No changes')).toBeVisible();
    await press('Clear Secret access key');
    expect(screen.getByText('Cleared when you save')).toBeVisible();
    await press('Test connection');
    await waitFor(() => expect(server.bodies('POST', 'sources/test').at(-1)?.fields.secret_access_key).toBe(''));
    await press('Undo clearing Secret access key');
    expect(screen.getByText(MASK)).toBeVisible();
  });

  it('asks for the masked keys at their fields when the place they go to changed', async () => {
    await edit('Lab');
    await type('Endpoint', 'https://new.example.com');
    server.state.once['POST sources/test'] = [() => json({ error: 'Enter the credentials again.', code: 'credentials_required' }, 409)];
    await press('Test connection');
    const replace = await screen.findByRole('button', { name: 'Replace Secret access key' });
    await waitFor(() => expect(replace).toHaveFocus());
    expect(replace).toHaveAccessibleDescription(/Enter it again/);
  });

  it('restores how taken files are handled when read only is switched off again', async () => {
    server.state.items = [share, { ...team, schedule_by_name: true }];
    await edit('Team');
    await user.click(screen.getByRole('switch', { name: 'Read only' }));
    expect(screen.getByRole('radio', { name: /Keep it there/ })).toBeChecked();
    await user.click(screen.getByRole('switch', { name: 'Read only' }));
    expect(screen.getByRole('radio', { name: /Remove it from the source/ })).toBeChecked();
    expect(screen.getByText('No changes')).toBeVisible();
  });

  it('sends future numeric fields as numbers when testing and saving', async () => {
    const weightedKinds = structuredClone(kinds);
    weightedKinds[0].fields.push({ key: 'weight', label: 'Weight', help: 'How strongly to use this source.', type: 'decimal', default: 0.25 });
    server = service([share, { ...team, fields: { ...team.fields, weight: 0.25 } }, lab], weightedKinds);
    vi.stubGlobal('fetch', server.fetcher);
    const sheet = await edit('Team');
    const weight = within(sheet).getByRole('spinbutton', { name: 'Weight' });
    await user.clear(weight);
    await user.type(weight, '0.5');
    await press('Test connection');
    await waitFor(() => expect(server.bodies('POST', 'sources/test').at(-1)?.fields.weight).toBe(0.5));
    await press('Save');
    await waitFor(() => expect(server.bodies('PUT', 'sources/team').at(-1)?.fields.weight).toBe(0.5));
  });
});

describe('an SFTP source', () => {
  const fill = async () => {
    await add('SFTP');
    await user.type(box('Name'), 'Depot');
    await user.type(box('Host'), 'sftp.example.org');
    await user.type(box('User'), 'night');
    await user.type(box('Folder'), '/prompts');
  };

  it('draws its fields for a private key, the answers folder under more options, and no masked key', async () => {
    render(SourcesSettings);
    await user.click(await screen.findByRole('button', { name: 'Add source' }));
    await press('SFTP A folder on a server you reach over SSH, with a private key or a password.');
    const sheet = screen.getByRole('dialog');
    for (const name of ['Host', 'User', 'Folder', 'Host key', 'Private key file', 'Private key variable']) expect(box(name)).toBeVisible();
    expect(within(sheet).getByLabelText('Port')).toHaveValue(22);
    expect(screen.getByText('More options').closest('details')).toContainElement(box('Answers folder'));
    expect(within(sheet).queryByRole('button', { name: /^(Replace|Clear) / })).toBeNull();
    expect(sheet.querySelector('input[type="password"]')).toBeNull();
  });

  it('needs the host key before it asks the service', async () => {
    await fill();
    await press('Test connection');
    expect(box('Host key')).toHaveAccessibleDescription(/Host key is needed\./);
    expect(server.bodies('POST', 'sources/test')).toHaveLength(0);
  });

  it('shows at the key file that one of the two keys is needed', async () => {
    await fill();
    await user.type(box('Host key'), 'ssh-ed25519 AAAAexample');
    server.state.once['POST sources/test'] = [() => json({ error: 'sources.depot.key_file or key_env must be set', code: 'invalid_request' }, 400)];
    await press('Test connection');
    await waitFor(() => expect(box('Private key file')).toHaveAttribute('aria-invalid', 'true'));
    expect(box('Private key file')).toHaveAccessibleDescription(/Private key file or key_env must be set\./);
  });
});

describe('an SFTP source that may write', () => {
  const fill = async () => {
    await add('SFTP');
    await user.type(box('Name'), 'Depot');
    await user.type(box('Host'), 'sftp.example.org');
    await user.type(box('User'), 'night');
    await user.type(box('Folder'), '/prompts');
    await user.type(box('Host key'), 'ssh-ed25519 AAAAexample');
  };
  const readOnly = () => screen.getByRole('switch', { name: 'Read only' });

  it('starts read only, with the switch free, and sends it so', async () => {
    await fill();
    expect(readOnly()).toBeChecked();
    expect(readOnly()).toBeEnabled();
    expect(screen.getByText(/NightAgent writes nothing to the server/)).toBeVisible();
    await press('Test connection');
    await waitFor(() => expect(server.bodies('POST', 'sources/test').at(-1)).toEqual(expect.objectContaining({ kind: 'sftp', read_only: true, snapshot: 'keep' })));
  });

  it('selects removing a taken file when read only is switched off, and sends the write settings', async () => {
    await fill();
    await user.click(screen.getByRole('switch', { name: 'Run by name' }));
    await user.click(readOnly());
    expect(readOnly()).not.toBeChecked();
    expect(screen.getByRole('radio', { name: /^Remove it from the source/ })).toBeChecked();
    expect(screen.getByText(/moves it into a \.nightagent folder on the server/)).toBeVisible();
    await user.click(screen.getByText('More options'));
    await user.type(box('Answers folder'), '/answers');
    expect(screen.getByRole('combobox', { name: 'Claiming prompts' })).toHaveValue('auto');
    await user.selectOptions(screen.getByRole('combobox', { name: 'Claiming prompts' }), 'atomic');
    const writes = screen.getByRole('spinbutton', { name: 'Write connections' });
    expect(writes).toHaveValue(2);
    expect(writes).toHaveAccessibleDescription(/from 1 to 4/);
    await user.clear(writes);
    await user.type(writes, '1');
    await press('Test connection');
    await waitFor(() => expect(server.bodies('POST', 'sources/test').at(-1)).toEqual(expect.objectContaining({
      kind: 'sftp', read_only: false, snapshot: 'move', fields: expect.objectContaining({ outputs: '/answers', claim_mode: 'atomic', write_connections: 1 })
    })));
  });

  it('puts the answers folder of a read-only source at its field, before it asks the service', async () => {
    await fill();
    await user.click(screen.getByText('More options'));
    await user.type(box('Answers folder'), '/answers');
    await press('Test connection');
    expect(box('Answers folder')).toHaveAttribute('aria-invalid', 'true');
    expect(box('Answers folder')).toHaveAccessibleDescription(/Leave it empty while the source is read only\./);
    expect(server.bodies('POST', 'sources/test')).toHaveLength(0);
    await user.click(readOnly());
    expect(box('Answers folder')).not.toHaveAttribute('aria-invalid', 'true');
    await press('Test connection');
    await waitFor(() => expect(server.bodies('POST', 'sources/test')).toHaveLength(1));
  });

  it('goes back to keep when read only is switched on, and to what it was when it is switched off again', async () => {
    await fill();
    await user.click(screen.getByRole('switch', { name: 'Run by name' }));
    await user.click(readOnly());
    await user.click(screen.getByRole('radio', { name: /^Keep it there/ }));
    await user.click(readOnly());
    expect(screen.getByRole('switch', { name: 'Run by name' })).toBeChecked();
    expect(screen.getByRole('radio', { name: /^Keep it there/ })).toBeDisabled();
    await user.click(readOnly());
    expect(screen.getByRole('radio', { name: /^Keep it there/ })).toBeChecked();
  });

  it('shows a refusal of the answers folder at its field', async () => {
    await fill();
    await user.click(readOnly());
    await user.click(screen.getByText('More options'));
    await user.type(box('Answers folder'), '/prompts/answers');
    server.state.once['POST sources/test'] = [() => json({ error: 'sources.depot.outputs must be separate from sources.depot.path', code: 'invalid_request' }, 400)];
    await press('Test connection');
    expect(await screen.findByText(/Answers folder must be separate from sources\.depot\.path\./)).toBeVisible();
    expect(screen.queryByText(/The test could not run/)).toBeNull();
  });

  it('lets a saved read-only source be made writable, with the folder to remove from selected', async () => {
    server.state.items = [share, { ...depot, fields: { ...depot.fields, auth: 'key', key_file: '/home/night/key', password: '' }, schedule_by_name: true }];
    const sheet = await edit('Depot');
    expect(within(sheet).getByRole('switch', { name: 'Read only' })).toBeChecked();
    await user.click(within(sheet).getByRole('switch', { name: 'Read only' }));
    expect(screen.getByRole('radio', { name: /^Remove it from the source/ })).toBeChecked();
    await user.click(screen.getByText('More options'));
    await user.type(box('Answers folder'), '/answers');
    await press('Test connection');
    await waitFor(() => expect(server.bodies('POST', 'sources/test').at(-1)).toEqual(expect.objectContaining({ read_only: false, snapshot: 'move' })));
  });

  it('shows the choice when read only is switched off, also while run by name is off', async () => {
    server.state.items = [share, { ...depot, fields: { ...depot.fields, auth: 'key', key_file: '/home/night/key', password: '' } }];
    const sheet = await edit('Depot');
    expect(within(sheet).getByRole('switch', { name: 'Run by name' })).not.toBeChecked();
    expect(screen.queryByRole('radio', { name: /^Remove it from the source/ })).toBeNull();
    await user.click(within(sheet).getByRole('switch', { name: 'Read only' }));
    expect(screen.getByRole('radio', { name: /^Remove it from the source/ })).toBeChecked();
    await user.click(screen.getByRole('radio', { name: /^Keep it there/ }));
    expect(screen.getByRole('radio', { name: /^Keep it there/ })).toBeChecked();
    await press('Test connection');
    await waitFor(() => expect(server.bodies('POST', 'sources/test').at(-1)).toEqual(expect.objectContaining({ read_only: false, snapshot: 'keep' })));
    await user.click(within(sheet).getByRole('switch', { name: 'Read only' }));
    expect(screen.queryByRole('radio', { name: /^Keep it there/ })).toBeNull();
  });

  const signedIn = { ...depot, fields: { ...depot.fields, auth: 'key', key_file: '/home/night/key', password: '' } };

  it('leaves the choice that the environment sets when read only is switched off', async () => {
    server.state.items = [share, { ...signedIn, environment: { snapshot: 'NIGHTAGENT_SOURCE_DEPOT_SNAPSHOT' } }];
    const sheet = await edit('Depot');
    await user.click(within(sheet).getByRole('switch', { name: 'Read only' }));
    expect(screen.getByRole('radio', { name: /^Keep it there/ })).toBeChecked();
    expect(screen.getByRole('radio', { name: /^Keep it there/ })).toBeDisabled();
  });

  it('still shows the choice after a reload in which the source became writable elsewhere', async () => {
    server.state.items = [share, signedIn];
    const sheet = await edit('Depot');
    await user.click(within(sheet).getByRole('switch', { name: 'Read only' }));
    await press('Test connection');
    await screen.findByText('It works');
    server.state.etag = 'two';
    server.state.items = [share, { ...signedIn, name: 'Other depot', read_only: false }];
    await press('Save');
    await press('Reload and keep my changes');
    expect(await screen.findByText(/Your changes are kept on top/)).toBeVisible();
    expect(screen.getByRole('radio', { name: /^Remove it from the source/ })).toBeChecked();
  });
});

describe('what happens to a file taken by name', () => {
  const removed = () => screen.getByRole('radio', { name: /^Remove it from the source/ });
  const kept = () => screen.getByRole('radio', { name: /^Keep it there/ });
  const inherited = () => screen.queryByRole('radio', { name: /^As set in Settings › Folders & history/ });
  const show = async (snapshot: string, folders = 'move') => {
    server.state.items = [{ ...share, snapshot: folders }, { ...team, schedule_by_name: true, snapshot }];
    await edit('Team');
  };

  it('says that a copied file stays and runs again', async () => {
    await show('copy');
    expect(kept()).toBeChecked();
    expect(removed()).not.toBeChecked();
    expect(inherited()).toBeNull();
    await user.click(removed());
    await press('Save');
    await waitFor(() => expect(server.bodies('PUT', 'sources/team')).toEqual([expect.objectContaining({ snapshot: 'move' })]));
  });

  it.each([
    ['move', /removed there and runs once/], ['keep', /stays there and runs again each time the working hours open/], ['copy', /stays there and runs again each time the working hours open/]
  ])('follows Settings › Folders & history without a value of its own: %s', async (folders, now) => {
    await show('', folders);
    expect(inherited()).toBeChecked();
    expect(inherited()!.closest('label')).toHaveTextContent(now);
    expect(removed()).not.toBeChecked();
    expect(kept()).not.toBeChecked();
    await user.click(kept());
    expect(screen.getByText('Unsaved changes')).toBeVisible();
    await user.click(inherited()!);
    expect(screen.getByText('No changes')).toBeVisible();
  });
});

describe('while a save is under way', () => {
  const hold = (route: string) => {
    let release: (response: Response) => void = () => undefined;
    server.state.once[route] = [() => new Promise<Response>((resolve) => { release = resolve; })];
    return (body: unknown, status = 200) => release(json(body, status));
  };

  it('keeps the sheet and its fields as they are, and then shows the result', async () => {
    await edit('Team');
    await type('Name', 'Crew');
    const answer = hold('PUT sources/team');
    await press('Save');
    expect(box('Name')).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Remove this source…' })).toBeDisabled();
    await user.keyboard('{Escape}');
    await press('Close source editor');
    await press('Close');
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(screen.getByRole('dialog', { name: 'Edit Team' })).toBeVisible();
    answer({ etag: '"two"', item: { ...team, name: 'Crew' } });
    expect(await screen.findByText('Crew was saved. It applies now, without a restart.')).toBeVisible();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.getByRole('button', { name: 'Edit Crew' })).toBeVisible();
    server.state.etag = 'two';
    await user.click(screen.getByRole('switch', { name: 'Run files of Crew by name' }));
    expect(await screen.findByText(/Each start now also takes files of Crew/)).toBeVisible();
  });

  it('gives the fields back when the save was refused', async () => {
    await edit('Team');
    await type('Name', 'Crew');
    const answer = hold('PUT sources/team');
    await press('Save');
    answer({ error: 'The disk is full.' }, 500);
    expect(await screen.findByRole('alert')).toHaveTextContent('Not saved: The disk is full. What you typed is still here.');
    expect(box('Name')).toBeEnabled();
    expect(box('Name')).toHaveValue('Crew');
  });

  it('adds a source once, also while the list is read again', async () => {
    await add();
    await type('Name', 'Depot');
    await type('Folder', '/mnt/depot');
    await press('Test connection');
    await screen.findByText('It works');
    const answer = hold('GET sources');
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Add source' }));
    await waitFor(() => expect(server.bodies('POST', 'sources')).toHaveLength(1));
    expect(screen.getByRole('button', { name: 'Saving…' })).toBeDisabled();
    answer({ error: 'offline' }, 500);
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(screen.getByText('Depot was added.')).toBeVisible();
    await waitFor(() => expect(get(notices)[0]).toMatchObject({ tone: 'error', text: 'The sources could not be read. Try again.', detail: 'offline', action: { label: 'Read again' } }));
  });
});

describe('the Back button of the browser', () => {
  it('asks before it drops what was typed, and then goes on', async () => {
    await visit('#activity', '#runs', '#settings/sources');
    const page = vi.fn();
    window.addEventListener('hashchange', page);
    await edit('Team');
    await type('Name', 'Crew');
    await goBack();
    expect(await screen.findByRole('alertdialog', { name: 'Discard what you typed?' })).toBeVisible();
    expect(window.location.hash).toBe('#settings/sources');
    await press('Keep editing');
    expect(box('Name')).toHaveValue('Crew');
    await goBack();
    await user.click(await screen.findByRole('button', { name: 'Discard' }));
    await waitFor(() => expect(window.location.hash).toBe('#runs'));
    await waitFor(() => expect(page).toHaveBeenCalledOnce());
    window.removeEventListener('hashchange', page);
    expect(screen.queryByRole('dialog')).toBeNull();
    await goBack();
    expect(window.location.hash).toBe('#activity');
  });

  it('leaves without a question when nothing was typed', async () => {
    await visit('#runs', '#settings/sources');
    await edit('Team');
    await goBack();
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(window.location.hash).toBe('#runs');
  });
});

describe('the steps of adding', () => {
  it('asks for the kind first, and Back keeps what both kinds have', async () => {
    await add('S3-compatible storage');
    expect(box('Name')).toHaveFocus();
    await user.type(box('Name'), 'Depot');
    await user.type(box('Bucket'), 'release');
    await press('Back to the kinds');
    expect(screen.queryByRole('textbox')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Test connection' })).toBeNull();
    await press('S3-compatible storage AWS S3, MinIO, R2 and other stores that speak S3.');
    expect(box('Bucket')).toHaveValue('release');
    await press('Back to the kinds');
    await press('Shared folder A folder on this machine, such as a mounted network share.');
    expect(box('Name')).toHaveValue('Depot');
    expect(box('Folder')).toHaveValue('');
  });

  it('closes without a question when only the kind was chosen', async () => {
    await add();
    await press('Cancel');
    expect(screen.queryByRole('dialog')).toBeNull();
  });
});

describe('more options', () => {
  const more = () => screen.getByText('More options').closest('details')!;

  it('are folded away while they have their usual values, and open for a problem', async () => {
    await edit('Team');
    expect(more()).not.toHaveAttribute('open');
    expect(more()).toContainElement(box('Inbox'));
    expect(more()).toContainElement(box('Time limit'));
    expect(more()).not.toContainElement(box('Folder'));
    await type('Time limit', '1s');
    await press('Test connection');
    await waitFor(() => expect(box('Time limit')).toHaveFocus());
    expect(more()).toHaveAttribute('open');
  });

  it('are folded away for a saved S3 source with the usual values', async () => {
    await edit('Lab');
    expect(box('Refresh interval')).toHaveValue('1m0s');
    expect(more()).not.toHaveAttribute('open');
  });

  it('are open when a duration is really another one', async () => {
    server.state.items = [share, { ...lab, fields: { ...lab.fields, refresh_interval: '1m30s' } }];
    await edit('Lab');
    expect(more()).toHaveAttribute('open');
  });

  it('are open when one has another value', async () => {
    server.state.items = [share, { ...team, fields: { ...team.fields, outputs: 'answers' } }];
    await edit('Team');
    expect(more()).toHaveAttribute('open');
  });
});

describe('a change elsewhere', () => {
  it('keeps what was typed, takes over the rest, and then saves', async () => {
    await edit('Team');
    await type('Name', 'My team');
    server.state.etag = 'two';
    server.state.items = [share, { ...team, name: 'Other name', schedule_by_name: true, fields: { ...team.fields, inbox: 'new-inbox' } }, lab];
    await press('Save');
    await press('Reload and keep my changes');
    await waitFor(() => expect(box('Inbox')).toHaveValue('new-inbox'));
    expect(box('Name')).toHaveValue('My team');
    expect(screen.getByRole('dialog')).toHaveFocus();
    expect(screen.getByText(/Team is now Other name at \/mnt\/team\/new-inbox, on\. Different: Name, By name, Inbox\. Your changes are kept on top/)).toBeVisible();
    await press('Save');
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(server.bodies('PUT', 'sources/team').at(-1)).toMatchObject({ name: 'My team', schedule_by_name: true, fields: { inbox: 'new-inbox' } });
  });

  it('never saves what was typed to another kind of source under the same ID', async () => {
    await edit('Team');
    await type('Name', 'My team');
    server.state.etag = 'two';
    server.state.items = [share, { ...lab, id: 'team', name: 'Vault' }];
    await press('Save');
    await press('Reload and keep my changes');
    expect(await screen.findByText(/Team is now Vault at s3:\/\/release\/inbox.*It is another kind of source now/)).toBeVisible();
    expect(box('Name')).toHaveValue('My team');
    await press('Save');
    expect(server.state.items[1]).toMatchObject({ name: 'Vault', kind: 's3' });
    await press('Close');
    await press('Discard');
    expect(await screen.findByRole('button', { name: 'Edit Vault' })).toBeVisible();
  });

  it('never saves over a change that only the list has read', async () => {
    await edit('Team');
    await type('Name', 'My team');
    await press('Remove this source…');
    const dialog = await screen.findByRole('alertdialog');
    await waitFor(() => expect(within(dialog).getByRole('button', { name: 'Remove source' })).toBeEnabled());
    server.state.etag = 'two';
    await user.click(within(dialog).getByRole('button', { name: 'Remove source' }));
    await within(dialog).findByRole('alert');
    await user.click(within(dialog).getByRole('button', { name: 'Keep the source' }));
    await press('Save');
    expect(await screen.findByRole('button', { name: 'Reload and keep my changes' })).toBeVisible();
  });

  it('lets a new source be added after a reload', async () => {
    await add();
    await user.type(box('Name'), 'Extra');
    await user.type(box('Folder'), '/mnt/extra');
    await press('Test connection');
    await screen.findByText('It works');
    server.state.etag = 'two';
    const sheet = screen.getByRole('dialog');
    await user.click(within(sheet).getByRole('button', { name: 'Add source' }));
    await press('Reload and keep my changes');
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Reload and keep my changes' })).toBeNull());
    expect(screen.queryByText(/removed elsewhere/)).toBeNull();
    await user.click(within(sheet).getByRole('button', { name: 'Add source' }));
    expect(await screen.findByText('Extra was added.')).toBeVisible();
    expect(screen.getByRole('link', { name: 'See its files' })).toHaveAttribute('href', '#prompts/waiting/extra');
    // The service gave every source a new priority; a later change must not send an old one back.
    await waitFor(() => expect(server.bodies('GET', 'sources').length).toBeGreaterThanOrEqual(3));
  });
});

describe('the focus', () => {
  it('stays in the question about unsaved changes, and Escape keeps the sheet', async () => {
    const sheet = await edit('Team');
    await type('Name', 'New');
    await user.keyboard('{Escape}');
    const dialog = screen.getByRole('alertdialog', { name: 'Discard what you typed?' });
    expect(within(dialog).getByRole('button', { name: 'Keep editing' })).toHaveFocus();
    await user.tab({ shift: true });
    expect(within(dialog).getByRole('button', { name: 'Discard' })).toHaveFocus();
    expect(within(dialog).getByRole('button', { name: 'Discard' })).toHaveClass('btn-danger');
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(sheet).toBeVisible();
    await waitFor(() => expect(box('Name')).toHaveFocus());
  });
});
