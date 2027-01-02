import { render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { get } from 'svelte/store';
import { dismiss, notices } from '../../lib/notices';
import NoticeHost from '../../lib/notices/NoticeHost.svelte';
import SourcesSettings from './SourcesSettings.svelte';
import { depot, FINGERPRINT, HOST_KEY, json, kinds, lab, MASK, service, share, writer } from './source-test-data';

// The form of an SFTP source: the way to sign in, the host key, the pool sizes and the pool on the status.

let server: ReturnType<typeof service>;
const user = userEvent.setup();

beforeEach(() => {
  get(notices).forEach((notice) => dismiss(notice.id));
  server = service([share, lab, depot]);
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
const more = () => screen.getByText('More options').closest('details')!;
const tests = () => server.bodies('POST', 'sources/test');

async function add() {
  render(SourcesSettings);
  await user.click(await screen.findByRole('button', { name: 'Add source' }));
  await press('SFTP A folder on a server you reach over SSH, with a private key or a password.');
  await user.type(box('Name'), 'Store');
  await user.type(box('Host'), 'sftp.example.org');
  await user.type(box('User'), 'night');
  await user.type(box('Folder'), '/prompts');
  return screen.getByRole('dialog');
}
async function edit(name: string) {
  render(SourcesSettings);
  await user.click(await screen.findByRole('button', { name: `Edit ${name}` }));
  return screen.getByRole('dialog', { name: `Edit ${name}` });
}

describe('how an SFTP source signs in', () => {
  it('shows the key fields or the password, never both', async () => {
    const sheet = await add();
    expect(screen.getByRole('radio', { name: 'A private key' })).toBeChecked();
    expect(box('Private key file')).toBeVisible();
    expect(box('Private key variable')).toBeVisible();
    expect(within(sheet).queryByLabelText('Password')).toBeNull();
    await user.click(screen.getByRole('radio', { name: 'A password' }));
    expect(screen.queryByRole('textbox', { name: 'Private key file' })).toBeNull();
    expect(screen.queryByRole('textbox', { name: 'Private key variable' })).toBeNull();
    expect(within(sheet).getByLabelText('Password')).toHaveAttribute('type', 'password');
    expect(within(sheet).queryByRole('combobox', { name: 'Sign in with' })).toBeNull();
  });

  it('needs the password before it asks the service', async () => {
    const sheet = await add();
    await user.type(box('Host key'), HOST_KEY);
    await user.click(screen.getByRole('radio', { name: 'A password' }));
    await press('Test connection');
    expect(within(sheet).getByLabelText('Password')).toHaveAccessibleDescription(/Password is needed\./);
    expect(tests()).toHaveLength(0);
  });

  it('sends only the fields of the chosen way', async () => {
    const sheet = await add();
    await user.type(box('Host key'), HOST_KEY);
    await user.type(box('Private key file'), '/home/night/key');
    await user.click(screen.getByRole('radio', { name: 'A password' }));
    await user.type(within(sheet).getByLabelText('Password'), 'example-only');
    await press('Test connection');
    await waitFor(() => expect(tests()).toHaveLength(1));
    expect(tests()[0].fields).toEqual(expect.objectContaining({ auth: 'password', password: 'example-only', key_file: '', key_env: '', read_connections: 3, write_connections: 2 }));
    await user.click(screen.getByRole('radio', { name: 'A private key' }));
    expect(box('Private key file')).toHaveValue('/home/night/key');
    await press('Test connection');
    await waitFor(() => expect(tests()).toHaveLength(2));
    expect(tests()[1].fields).toEqual(expect.objectContaining({ auth: 'key', password: '', key_file: '/home/night/key' }));
  });

  it('shows a saved password as saved only, and keeps it when it is not touched', async () => {
    const sheet = await edit('Depot');
    expect(screen.getByRole('radio', { name: 'A password' })).toBeChecked();
    expect(within(sheet).getByRole('button', { name: 'Replace Password' })).toBeVisible();
    expect(sheet.querySelector('input[type="password"]')).toBeNull();
    await user.type(box('Name'), ' two');
    await press('Save');
    await waitFor(() => expect(server.bodies('PUT', 'sources/depot')).toHaveLength(1));
    expect(server.bodies('PUT', 'sources/depot')[0].fields.password).toBe(MASK);
  });

  it('clears a saved password when the source signs in with a key from now on', async () => {
    await edit('Depot');
    await user.click(screen.getByRole('radio', { name: 'A private key' }));
    await user.type(box('Private key file'), '/home/night/key');
    await press('Test connection');
    await waitFor(() => expect(tests()).toHaveLength(1));
    expect(tests()[0].fields).toEqual(expect.objectContaining({ auth: 'key', password: '', key_file: '/home/night/key' }));
  });

  it('draws every field as before when the service knows no password', async () => {
    server.state.kinds = kinds.map((kind) => kind.name === 'sftp' ? { ...kind, fields: kind.fields.filter((field) => !['auth', 'password'].includes(field.key)) } : kind);
    const sheet = await add();
    expect(screen.queryByRole('radio', { name: 'A password' })).toBeNull();
    expect(box('Private key file')).toBeVisible();
    expect(within(sheet).queryByLabelText('Password')).toBeNull();
  });
});

describe('the host key in the form', () => {
  it('is fetched only by its button and written only by Use this host key', async () => {
    await add();
    expect(server.bodies('POST', 'sources/host-key')).toHaveLength(0);
    await press('Fetch host key');
    await waitFor(() => expect(server.bodies('POST', 'sources/host-key')).toEqual([{ host: 'sftp.example.org', port: 22 }]));
    expect(await screen.findByText(FINGERPRINT)).toBeVisible();
    expect(box('Host key')).toHaveValue('');
    await press('Use this host key');
    expect(box('Host key')).toHaveValue(HOST_KEY);
    expect(screen.getByText('Test the connection to save')).toBeVisible();
    expect(within(screen.getByRole('dialog')).getByRole('button', { name: 'Add source' })).toBeDisabled();
  });

  it('forgets a fetched key when the host is typed anew', async () => {
    await add();
    await press('Fetch host key');
    await screen.findByRole('button', { name: 'Use this host key' });
    await user.type(box('Host'), 'x');
    expect(screen.queryByRole('button', { name: 'Use this host key' })).toBeNull();
    expect(box('Host key')).toHaveValue('');
    expect(server.bodies('POST', 'sources/host-key')).toHaveLength(1);
  });

  it('shows a refusal of the service as text', async () => {
    await add();
    server.state.once['POST sources/host-key'] = [() => json({ error: 'the server did not answer in time', code: 'timeout' }, 504)];
    await press('Fetch host key');
    expect(await screen.findByText('the server did not answer in time.')).toHaveClass('text-bad');
  });
});

describe('the connections of an SFTP source', () => {
  it('has the pool sizes and the refresh interval under more options, with what is allowed', async () => {
    const sheet = await add();
    const read = within(sheet).getByLabelText('Read connections');
    const write = within(sheet).getByLabelText('Write connections');
    expect(more()).not.toHaveAttribute('open');
    for (const input of [read, write, box('Refresh interval')]) expect(more()).toContainElement(input);
    expect(read).toHaveValue(3);
    expect(write).toHaveValue(2);
    expect(box('Refresh interval')).toHaveValue('1m');
    expect(read).toHaveAccessibleDescription(/From 1 to 8\./);
    expect(write).toHaveAccessibleDescription(/from 1 to 4\./);
    expect(box('Refresh interval')).toHaveAccessibleDescription(/From 10s to 1h\./);
  });

  it('checks the sizes and the interval before it asks the service', async () => {
    const sheet = await add();
    await user.type(box('Host key'), HOST_KEY);
    more().open = true;
    const read = within(sheet).getByLabelText('Read connections');
    const write = within(sheet).getByLabelText('Write connections');
    await user.clear(read); await user.type(read, '9');
    await user.clear(write); await user.type(write, '0');
    await user.clear(box('Refresh interval')); await user.type(box('Refresh interval'), '5s');
    await press('Test connection');
    expect(read).toHaveAccessibleDescription(/Use a whole number from 1 to 8\./);
    expect(write).toHaveAccessibleDescription(/Use a whole number from 1 to 4\./);
    expect(box('Refresh interval')).toHaveAccessibleDescription(/Use a time from 10s to 1h\./);
    expect(tests()).toHaveLength(0);
    await user.clear(read); await user.type(read, '8');
    await user.clear(write); await user.type(write, '1');
    await user.clear(box('Refresh interval')); await user.type(box('Refresh interval'), '1h');
    await press('Test connection');
    await waitFor(() => expect(tests()).toHaveLength(1));
    expect(tests()[0].fields).toEqual(expect.objectContaining({ read_connections: 8, write_connections: 1, refresh_interval: '1h' }));
  });

  it('leaves the refresh interval of an S3 source to the service', async () => {
    await edit('Lab');
    more().open = true;
    await user.clear(box('Refresh interval')); await user.type(box('Refresh interval'), '5s');
    await press('Test connection');
    await waitFor(() => expect(tests()).toHaveLength(1));
  });

  it('shows the pool on the status of an SFTP source and nothing for another kind', async () => {
    let sheet = await edit('Depot');
    const status = within(sheet).getByRole('region', { name: 'Source status' });
    expect(status).toHaveTextContent('Read 1 of 3 in use, 1 idle, limited to 2 · Write not used (read only) · Health OK, 1 idle');
    expect(within(status).getByText(/the server allows no further connection or session/)).toHaveClass('text-bad');
    await press('Close source editor');
    await user.click(await screen.findByRole('button', { name: 'Edit Lab' }));
    sheet = screen.getByRole('dialog', { name: 'Edit Lab' });
    expect(sheet.querySelector('[data-pool]')).toBeNull();
  });

  it('shows the write connections of a source that may write, with their last error', async () => {
    server.state.items = [share, writer];
    const sheet = await edit('Writer');
    const status = within(sheet).getByRole('region', { name: 'Source status' });
    expect(status).toHaveTextContent('Read 0 of 3 in use, 1 idle · Write 1 of 1 in use, 0 idle, 2 waiting · Health OK, 1 idle');
    expect(status).not.toHaveTextContent('Write not used');
    expect(within(status).getByText(/the connection was lost/)).toBeVisible();
    expect(screen.getByRole('switch', { name: 'Read only' })).not.toBeChecked();
    expect(box('Answers folder')).toHaveValue('/answers');
    expect(screen.getByRole('combobox', { name: 'Claiming prompts' })).toHaveValue('atomic');
  });
});
