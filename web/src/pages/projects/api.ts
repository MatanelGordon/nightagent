import { requestJSON } from '../../lib/api';

// What NightAgent found when it looked at the folder of a project for this answer.
export type FolderStatus = 'ok' | 'missing' | 'unreadable' | 'unchecked';

// A project as the API stores it. `state` is the state of the project, not of its folder.
export type Project = {
  id: string; name: string; machine: string; path: string; description: string; context: string; decisions: string;
  defaults: { model: string; timeout: string; max_retries: number | null; extra_args: string[] };
  one_at_a_time: boolean; managed: boolean; origin: { kind: string; url?: string; at?: string };
  temporary: { days: number } | null; state: string; created: string; edited: string; status: { folder: FolderStatus };
};
export type ProjectList = { etag: string; saved_in: string; items: Project[]; machines: unknown[]; managed_root: string; disk: unknown; issue: unknown };

export function listProjects(): Promise<ProjectList> {
  return requestJSON<ProjectList>('projects');
}

// The dots are those of the folders of the Settings page (settings/folders/folder-utils.ts).
const states: Record<FolderStatus, [tone: string, label: string]> = {
  ok: ['bg-ok', 'OK'], missing: ['bg-warn', 'Folder missing'], unreadable: ['bg-bad', 'Cannot be opened'], unchecked: ['bg-faint', 'Not checked']
};

// A state that a later release adds is shown as it is written.
export function badge(state: string): { tone: string; label: string } {
  const [tone, label] = states[state as FolderStatus] ?? ['bg-faint', state];
  return { tone, label };
}
