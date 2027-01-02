// A project as GET /api/projects answers it: every stored field, and the folder as it is now.
import type { FolderStatus, Project } from './api';

export function project(id: string, name: string, path: string, folder: FolderStatus | string = 'ok'): Project {
  return {
    id, name, machine: '', path, description: '', context: '', decisions: 'normal',
    defaults: { model: '', timeout: '', max_retries: null, extra_args: [] }, one_at_a_time: true, managed: false,
    origin: { kind: 'folder' }, temporary: null, state: 'active', created: '2026-12-28T02:00:00Z', edited: '2026-12-28T02:00:00Z', status: { folder: folder as FolderStatus }
  };
}

export function json(body: unknown, status = 200, headers: Record<string, string> = {}) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json', ...headers } });
}

export function refused(status: number, code: string, error: string, fields: Record<string, string> = {}) {
  return json({ error, code, retryable: false, fields }, status);
}
