import { vi } from 'vitest';
import type { Source, SourceList } from '../../lib/sources';
import type { SourcePool } from '../../lib/sources/types';

// Sources as the service lists them, and a service to edit them against, for the tests of Settings › Sources.

export const MASK = '••••••••';

// The fields, types and defaults of source_folder.go, source_s3.go and source_sftp.go.
export const kinds: SourceList['kinds'] = [
  { name: 'folder', label: 'Shared folder', fields: [
    { key: 'path', label: 'Folder', help: 'The shared folder, as this machine sees it.', type: 'path', default: '', required: true },
    { key: 'inbox', label: 'Inbox', help: 'The folder below it where prompts wait.', type: 'path', default: 'inbox' },
    { key: 'outputs', label: 'Outputs', help: 'The folder below it that gets the answers.', type: 'path', default: 'outputs' }
  ] },
  { name: 's3', label: 'S3-compatible storage', fields: [
    { key: 'endpoint', label: 'Endpoint', help: 'Leave it empty for AWS.', type: 'url', default: '' },
    { key: 'region', label: 'Region', help: 'The region of the bucket.', type: 'text', default: 'us-east-1', required: true },
    { key: 'bucket', label: 'Bucket', help: 'The name of the bucket, without a path.', type: 'text', default: '', required: true },
    { key: 'addressing', label: 'Addressing', help: 'How requests name the bucket.', type: 'choice', choices: ['auto', 'path', 'virtual'], default: 'auto' },
    { key: 'prefix', label: 'Prefix', help: 'The path in the bucket that belongs to this source.', type: 'text', default: '' },
    { key: 'inbox', label: 'Inbox', help: 'The path below the prefix where the prompts are.', type: 'text', default: 'inbox/' },
    { key: 'outputs', label: 'Outputs', help: 'The path below the prefix for copies of the answers.', type: 'text', default: 'outputs/' },
    { key: 'access_key_id', label: 'Access key ID', help: 'The ID of the access key.', type: 'text', default: '' },
    { key: 'secret_access_key', label: 'Secret access key', help: 'The secret that belongs to the access key ID.', type: 'text', default: '', secret: true },
    { key: 'session_token', label: 'Session token', help: 'The token that came with a temporary key.', type: 'text', default: '', secret: true },
    { key: 'ca_file', label: 'CA file', help: 'The full path of a PEM file.', type: 'path', default: '' },
    { key: 'refresh_interval', label: 'Refresh interval', help: 'How long the list of waiting prompts is kept.', type: 'duration', default: '1m' }
  ] },
  // Only the password of sftp is a secret: the private key stays in a file or a variable outside the configuration.
  { name: 'sftp', label: 'SFTP', fields: [
    { key: 'host', label: 'Host', help: 'The name or address of the SFTP server.', type: 'text', default: '', required: true },
    { key: 'port', label: 'Port', help: '', type: 'number', default: 22 },
    { key: 'user', label: 'User', help: '', type: 'text', default: '', required: true },
    { key: 'path', label: 'Folder', help: 'The folder on the server that holds the prompts. Absolute.', type: 'text', default: '', required: true },
    { key: 'host_key', label: 'Host key', help: 'The server’s public key as one line, such as ssh-ed25519 AAAA…. NightAgent connects only to a server that shows this key.', type: 'text', default: '', required: true },
    { key: 'auth', label: 'Sign in with', help: 'A private key or a password.', type: 'choice', choices: ['key', 'password'], default: 'key' },
    { key: 'key_file', label: 'Private key file', help: 'A file on this machine. NightAgent reads it when it connects and never stores its content.', type: 'path', default: '' },
    { key: 'key_env', label: 'Private key variable', help: 'The name of an environment variable that holds the key.', type: 'text', default: '' },
    { key: 'password', label: 'Password', help: 'The password of the user on the server.', type: 'text', default: '', secret: true },
    { key: 'outputs', label: 'Answers folder', help: 'A full path on the server for copies of the answers, such as /answers. It must be separate from the prompts folder. Leave it empty to copy nothing.', type: 'text', default: '' },
    { key: 'claim_mode', label: 'Claiming prompts', help: 'How a start takes a prompt so that no other NightAgent runs it too. Use atomic to refuse a server that has no atomic rename.', type: 'choice', choices: ['auto', 'atomic'], default: 'auto' },
    { key: 'read_connections', label: 'Read connections', help: 'How many connections read prompts at once.', type: 'number', default: 3 },
    { key: 'write_connections', label: 'Write connections', help: 'How many connections to the server write at the same time, from 1 to 4. None is used while the source is read only.', type: 'number', default: 2 },
    { key: 'refresh_interval', label: 'Refresh interval', help: 'How long the list of waiting prompts is kept.', type: 'duration', default: '1m' }
  ] }
];

// What POST /api/sources/host-key answers, and the pool of an SFTP source in status.pool, as the service writes them.
export const HOST_KEY = 'ssh-ed25519 AAAAexampleHostKey';
export const FINGERPRINT = 'SHA256:exampleFingerprintOnly';
export const hostKeyAnswer = (host = 'sftp.example.com', port = 22) => ({ host, port, type: 'ssh-ed25519', fingerprint: FINGERPRINT, host_key: HOST_KEY });
export const pool: SourcePool = {
  state: 'limited',
  read: {
    size: 3, in_use: 1, idle: 1, reconnecting: 0, waiting: 0, limited_to: 2,
    last_error: 'the server allows no further connection or session', last_error_at: '2027-01-01T03:00:00Z', retry_at: '2027-01-01T03:05:00Z'
  },
  write: { size: 2, in_use: 0, idle: 0, reconnecting: 0, waiting: 0 },
  health: { size: 1, in_use: 0, idle: 1, reconnecting: 0, waiting: 0 }
};

const healthy: Source['status'] = { health: 'ok', last_read_at: '2026-12-24T11:59:50Z', last_read_ms: 2, publishing: 0, copies_waiting: 0, waiting: 2 };

// The service sends the inbox without fields: its folder is set in Settings › Folders & history.
export const share: Source = {
  id: 'default', kind: 'folder', name: 'Inbox', enabled: true, priority: 50, schedule_by_name: false, snapshot: 'move',
  read_only: false, timeout: '30s', builtin: true, fields: {}, environment: {}, status: healthy
};
export const team: Source = {
  id: 'team', kind: 'folder', name: 'Team', enabled: true, priority: 70, schedule_by_name: false, snapshot: 'move',
  read_only: false, timeout: '30s', builtin: false, fields: { path: '/mnt/team', inbox: 'inbox', outputs: 'outputs' },
  environment: {}, status: healthy
};
export const lab: Source = {
  id: 'lab', kind: 's3', name: 'Lab', enabled: true, priority: 60, schedule_by_name: false, snapshot: 'move',
  read_only: false, timeout: '30s', builtin: false,
  // A saved duration comes back as Go writes it: 1m is 1m0s.
  fields: {
    endpoint: 'https://store.example.com', region: 'us-east-1', bucket: 'release', addressing: 'auto', prefix: '', inbox: 'inbox/', outputs: 'outputs/',
    access_key_id: 'key-1', secret_access_key: MASK, session_token: '', ca_file: '', refresh_interval: '1m0s'
  }, environment: {},
  status: { ...healthy, health: 'down', last_error: 'connection refused', last_error_at: '2026-12-24T11:58:00Z' }
};

// A saved SFTP source that signs in with a password: the service shows the mask only.
export const depot: Source = {
  id: 'depot', kind: 'sftp', name: 'Depot', enabled: true, priority: 40, schedule_by_name: false, snapshot: 'keep',
  read_only: true, timeout: '30s', builtin: false,
  fields: {
    host: 'sftp.example.com', port: 22, user: 'night', path: '/prompts', host_key: HOST_KEY, auth: 'password', key_file: '', key_env: '',
    password: MASK, outputs: '', claim_mode: 'auto', read_connections: 3, write_connections: 2, refresh_interval: '1m0s'
  }, environment: {}, status: { ...healthy, pool }
};

// A saved SFTP source that may write: it takes prompts by moving them, copies answers to /answers, and uses its write connections.
export const writer: Source = {
  id: 'writer', kind: 'sftp', name: 'Writer', enabled: true, priority: 30, schedule_by_name: true, snapshot: 'move',
  read_only: false, timeout: '30s', builtin: false,
  fields: {
    host: 'sftp.example.com', port: 22, user: 'night', path: '/prompts', host_key: HOST_KEY, auth: 'key', key_file: '/home/night/key', key_env: '',
    password: '', outputs: '/answers', claim_mode: 'atomic', read_connections: 3, write_connections: 1, refresh_interval: '1m0s'
  }, environment: {},
  status: {
    ...healthy,
    pool: {
      state: 'ok',
      read: { size: 3, in_use: 0, idle: 1, reconnecting: 0, waiting: 0 },
      write: { size: 1, in_use: 1, idle: 0, reconnecting: 0, waiting: 2, last_error: 'the connection was lost', last_error_at: '2027-01-01T03:00:00Z' },
      health: { size: 1, in_use: 0, idle: 1, reconnecting: 0, waiting: 0 }
    }
  }
};

export function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
}

type Answer = () => Response | Promise<Response>;

// service answers like the real one. A test changes its items, or queues answers for "METHOD path" in once.
export function service(items: Source[], sourceKinds = kinds) {
  const state = { etag: 'one', items, kinds: sourceKinds, queue: { revision: 'q1', entries: [] as { id: string; name: string; source?: string }[] }, once: {} as Record<string, Answer[]> };
  const changed = (item?: Source) => {
    state.etag += '+';
    return json({ etag: `"${state.etag}"`, ...(item ? { item } : {}) });
  };
  const fetcher = vi.fn(async (input: RequestInfo | URL, init: RequestInit = {}) => {
    const method = init.method ?? 'GET';
    const path = new URL(String(input)).pathname.replace(/^.*\/api\//, '');
    const planned = state.once[`${method} ${path}`]?.shift();
    if (planned) return planned();
    const body = init.body ? JSON.parse(String(init.body)) : {};
    if (path === 'queue') return json(state.queue);
    if (path === 'sources/host-key') return json(hostKeyAnswer(body.host, body.port));
    if (path === 'sources/test') return json({ ok: true, test_id: 'passed', checks: [{ name: 'reach', ok: true, latency_ms: 4 }], warnings: [] });
    if (path === 'sources' && method === 'GET') return json({ etag: `"${state.etag}"`, saved_in: '/config/nightagent.yaml', kinds: state.kinds, items: state.items });
    if (new Headers(init.headers).get('If-Match') !== `"${state.etag}"`) return json({ error: 'The sources changed elsewhere.', code: 'revision_changed' }, 412);
    if (path === 'sources/reorder') return changed();
    const id = path === 'sources' ? body.id : path.slice('sources/'.length);
    const old = state.items.find((item) => item.id === id);
    if (method === 'DELETE') {
      state.items = state.items.filter((item) => item.id !== id);
      return changed();
    }
    const { test_id: _test, ...draft } = body;
    const item = { ...(old ?? { ...team, priority: 1 }), ...draft } as Source;
    state.items = old ? state.items.map((entry) => entry.id === id ? item : entry) : [...state.items, item];
    return changed(item);
  });
  const bodies = (method: string, path: string) => fetcher.mock.calls
    .filter(([url, init]) => (init?.method ?? 'GET') === method && new URL(String(url)).pathname.endsWith(`/api/${path}`))
    .map(([, init]) => init?.body ? JSON.parse(String(init.body)) : undefined);
  return { state, fetcher, bodies };
}
