import { requestJSON } from '../../lib/api';

// The states are those of GET /api/folders that a folder of a project can have.
export type ProjectState = 'ready' | 'read_only' | 'missing' | 'not_folder' | 'denied' | 'no_answer';

export type Project = { id: string; name: string; folder: string; created: string; state: ProjectState };
export type ProjectList = { etag: string; saved_in: string; items: Project[] };

export function listProjects(): Promise<ProjectList> {
  return requestJSON<ProjectList>('projects');
}

// The same dots and words as the folders of the Settings page (settings/folders/folder-utils.ts).
const states: Record<ProjectState, [tone: string, label: string]> = {
  ready: ['bg-ok', 'Ready'], missing: ['bg-warn', 'Missing'], read_only: ['bg-bad', 'Read-only'], not_folder: ['bg-bad', 'Not a folder'],
  denied: ['bg-bad', 'No access'], no_answer: ['bg-bad', 'No answer']
};

// A state that a later release adds is shown as it is written.
export function badge(state: string): { tone: string; label: string } {
  const [tone, label] = states[state as ProjectState] ?? ['bg-faint', state];
  return { tone, label };
}
