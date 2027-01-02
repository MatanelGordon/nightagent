import { READ_TIMEOUT, requestJSON, requestResponse, type ResponseOptions } from '../../lib/api';

// What NightAgent found when it looked at the folder of a project for this answer.
export type FolderStatus = 'ok' | 'missing' | 'unreadable' | 'unchecked' | 'replaced';

// What uses a project, as the service knows it. The four lists are always there; `unknown` says why there can be more.
export type InUse = {
  runs: Array<{ run: string; step: string; stopping?: boolean }>; queue: Array<{ id: string; name: string }>;
  schedules: Array<{ id: string; name: string; enabled: boolean }>; unknown: string[];
};

// A project as the API stores it. `state` is the state of the project, not of its folder.
export type Project = {
  id: string; name: string; machine: string; path: string; description: string; context: string; decisions: string;
  defaults: { model: string; timeout: string; max_retries: number | null; extra_args: string[] };
  one_at_a_time: boolean; managed: boolean; origin: { kind: string; url?: string; at?: string };
  temporary: { days: number } | null; state: string; created: string; edited: string; status: { folder: FolderStatus; branch?: string; in_use?: InUse };
};
export type ProjectList = { items: Project[]; machines: unknown[]; managed_root: string; disk: unknown; issue: unknown };

// What the service refused, with the sentences it gives for single properties.
export class ProjectError extends Error {
  constructor(message: string, readonly status: number, readonly code: string, readonly fields: Record<string, string>, readonly inUse: InUse | null = null) {
    super(message);
    this.name = 'ProjectError';
  }
}

export type NewProject = { name: string; id: string; from: { kind: 'folder'; path: string } | { kind: 'empty' }; description?: string };
export type CreatedProject = Project & { warnings?: string[] };

function inUseOf(found: Partial<InUse> | undefined): InUse | null {
  if (!found) return null;
  return { runs: found.runs ?? [], queue: found.queue ?? [], schedules: found.schedules ?? [], unknown: found.unknown ?? [] };
}

async function refusal(response: Response): Promise<ProjectError> {
  let body: { error?: string; code?: string; fields?: Record<string, unknown>; in_use?: Partial<InUse> } = {};
  try { body = await response.json(); } catch { /* The message then is the status line. */ }
  const fields = Object.fromEntries(Object.entries(body.fields ?? {}).filter((entry): entry is [string, string] => typeof entry[1] === 'string'));
  const message = body.error || `${response.status} ${response.statusText}`.trim();
  return new ProjectError(message, response.status, body.code ?? '', fields, body.code === 'project_in_use' ? inUseOf(body.in_use) : null);
}

async function send<T>(path: string, init: ResponseOptions = {}): Promise<{ body: T; response: Response }> {
  const headers = new Headers(init.headers);
  if (init.body !== undefined) headers.set('Content-Type', 'application/json');
  const response = await requestResponse(path, { ...init, headers, signal: init.signal ?? undefined });
  if (!response.ok) throw await refusal(response);
  return { body: await response.json() as T, response };
}

export function createProject(project: NewProject): Promise<CreatedProject> {
  return send<CreatedProject>('projects', { method: 'POST', body: JSON.stringify(project) }).then((answer) => answer.body);
}

// The tag says which version of the project a later removal is meant for.
export async function readProject(id: string): Promise<{ project: Project; tag: string }> {
  const { body, response } = await send<Project>(`projects/${encodeURIComponent(id)}`, { timeout: READ_TIMEOUT });
  return { project: body, tag: response.headers.get('ETag') ?? '' };
}

// PUT replaces everything that can be edited, so a change names every property.
export type ProjectChange = {
  name: string; path: string; description: string; context: string; decisions: string;
  defaults: { model: string; timeout: string; max_retries?: number; extra_args: string[] };
  one_at_a_time: boolean; temporary?: { days: number };
};
export type SavedProject = { project: Project; tag: string; warnings: string[] };

export async function updateProject(id: string, tag: string, change: ProjectChange): Promise<SavedProject> {
  const { body, response } = await send<CreatedProject>(`projects/${encodeURIComponent(id)}`, { method: 'PUT', headers: { 'If-Match': tag }, body: JSON.stringify(change) });
  const { warnings = [], ...project } = body;
  return { project: project as Project, tag: response.headers.get('ETag') ?? '', warnings };
}

// Makes a project that failed once. The answer is the project as it is now.
export function retryProject(id: string, tag: string): Promise<Project> {
  return send<Project>(`projects/${encodeURIComponent(id)}/retry`, { method: 'POST', headers: { 'If-Match': tag }, body: '{}' }).then((answer) => answer.body);
}

export function removeProject(id: string, tag: string): Promise<ProjectList> {
  return send<ProjectList>(`projects/${encodeURIComponent(id)}`, { method: 'DELETE', headers: { 'If-Match': tag }, body: '{}' }).then((answer) => answer.body);
}

export function listProjects(): Promise<ProjectList> {
  return requestJSON<ProjectList>('projects', { timeout: READ_TIMEOUT });
}

// The dots are those of the folders of the Settings page (settings/folders/folder-utils.ts).
const states: Record<FolderStatus, [tone: string, label: string]> = {
  ok: ['bg-ok', 'OK'], missing: ['bg-warn', 'Folder missing'], unreadable: ['bg-bad', 'Cannot be opened'], unchecked: ['bg-faint', 'Not checked'],
  replaced: ['bg-bad', 'Not the same folder']
};

// A state that a later release adds is shown as it is written.
export function badge(state: string): { tone: string; label: string } {
  const [tone, label] = states[state as FolderStatus] ?? ['bg-faint', state];
  return { tone, label };
}

// A project that is being made or was not made has no folder to look at, so its state is what the row shows.
export function projectBadge(project: Pick<Project, 'state' | 'status'>): { tone: string; label: string } {
  if (project.state === 'creating') return { tone: 'bg-faint', label: 'Being made' };
  if (project.state === 'failed') return { tone: 'bg-bad', label: 'Not made' };
  return badge(project.status.folder);
}

// The tag of a failed project is read just before, so Try again is meant for the project as it is now.
export async function makeAgain(id: string): Promise<Project> {
  const { tag } = await readProject(id);
  return retryProject(id, tag);
}
