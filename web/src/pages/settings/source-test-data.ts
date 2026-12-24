import { vi } from 'vitest';
import type { Source, SourceList } from '../../lib/sources';

// Sources as the service lists them, and a service to edit them against, for the tests of Settings › Sources.

export const MASK = '••••••••';

const kinds: SourceList['kinds'] = [
  { name: 'folder', label: 'Shared folder', fields: [
    { key: 'path', label: 'Folder', help: 'Root folder of the source', type: 'path', default: '', required: true },
    { key: 'inbox', label: 'Inbox', help: 'Prompt folder below the root', type: 'path', default: 'inbox' },
    { key: 'outputs', label: 'Outputs', help: 'Empty disables copies', type: 'path', default: 'outputs' }
  ] },
  { name: 's3', label: 'S3-compatible storage', fields: [
    { key: 'endpoint', label: 'Endpoint', help: 'Empty uses AWS', type: 'url', default: '' },
    { key: 'bucket', label: 'Bucket', help: '', type: 'text', default: '', required: true },
    { key: 'secret_access_key', label: 'Secret access key', help: '', type: 'text', default: '', secret: true }
  ] }
];

const healthy: Source['status'] = { health: 'ok', last_read_at: '2026-12-24T11:59:50Z', last_read_ms: 2, publishing: 0, copies_waiting: 0, waiting: 2 };

// The service sends the share without fields: its folder is set in Settings › Folders.
export const share: Source = {
  id: 'default', kind: 'folder', name: 'Share', enabled: true, priority: 50, schedule_by_name: false, snapshot: 'move',
  read_only: false, timeout: '30s', builtin: true, fields: {}, environment: {}, status: healthy
};
export const team: Source = {
  id: 'team', kind: 'folder', name: 'Team', enabled: true, priority: 70, schedule_by_name: false, snapshot: 'move',
  read_only: false, timeout: '30s', builtin: false, fields: { path: '/mnt/team', inbox: 'inbox', outputs: 'outputs' },
  environment: {}, status: healthy
};
export const lab: Source = {
  id: 'lab', kind: 's3', name: 'Lab', enabled: true, priority: 60, schedule_by_name: false, snapshot: 'move',
  read_only: false, timeout: '1m0s', builtin: false,
  fields: { endpoint: 'https://store.example.com', bucket: 'release', secret_access_key: MASK }, environment: {},
  status: { ...healthy, health: 'down', last_error: 'connection refused', last_error_at: '2026-12-24T11:58:00Z' }
};

export function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
}

type Answer = () => Response | Promise<Response>;

// service answers like the real one. A test changes its items, or queues answers for "METHOD path" in once.
export function service(items: Source[]) {
  const state = { etag: 'one', items, queue: { revision: 'q1', entries: [] as { id: string; name: string; source?: string }[] }, once: {} as Record<string, Answer[]> };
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
    if (path === 'sources/test') return json({ ok: true, test_id: 'passed', checks: [{ name: 'reach', ok: true, latency_ms: 4 }], warnings: [] });
    if (path === 'sources' && method === 'GET') return json({ etag: `"${state.etag}"`, saved_in: '/config/nightagent.yaml', kinds, items: state.items });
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
