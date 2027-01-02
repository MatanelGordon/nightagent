import type { BrowseView, FolderKey, FolderReport, FoldersView } from './types';

export const names: Record<FolderKey, string> = {
  share: 'share', inbox: 'inbox', scheduled: 'scheduled', context: 'context', results: 'results', responses: 'responses', logs: 'logs', archive: 'history', projects: 'projects'
};
export const data = '/opt/nightagent/config/share';
const pathOf = (key: FolderKey, values: Record<string, string>) => {
  const share = values.share.startsWith('/') ? values.share : `/opt/nightagent/config/${values.share}`;
  if (key === 'share') return share;
  if (key === 'context' && !values.context) return '';
  return values[key].startsWith('/') ? values[key] : `${share}/${values[key]}`;
};

// The answer of the service for these folders. extra changes single reports.
export function foldersView(draft: Partial<Record<FolderKey, string>> = {}, extra: Partial<Record<FolderKey, Partial<FolderReport>>> = {}): FoldersView {
  const values = { ...names, ...draft };
  const keys = Object.keys(names) as FolderKey[];
  const folders = keys.map((key): FolderReport => {
    const path = pathOf(key, values);
    const moved = path !== pathOf(key, names);
    // Nobody makes the projects folder before the first managed project, so it is missing and is never created here.
    const unmade = key === 'projects';
    const missing = moved || unmade;
    return { key, value: values[key], path, state: !path ? 'off' : missing ? 'missing' : 'ready', entries: missing ? 0 : 3, free_bytes: 118 * 1024 ** 3, can_create: !!path && missing && !unmade, in_use: moved ? pathOf(key, names) : undefined, issues: [], ...extra[key] };
  });
  return {
    account: 'nightagent', restart: 'sudo systemctl restart nightagent', container: null, folders,
    changes: folders.filter((report) => report.path !== pathOf(report.key, names) && !(report.key === 'projects' && !(report.key in draft))).map((report) => ({
      key: report.key, from: pathOf(report.key, names), to: report.path, creates: report.can_create, stays: report.key === 'projects' ? 0 : 3, follows: !(report.key in draft)
    }))
  };
}

export function browseView(path: string, folders: string[], writable = true): BrowseView {
  return {
    path, place: path.startsWith(data) ? data : '/mnt', places: [{ name: 'Data folder', path: data }, { name: '/mnt', path: '/mnt' }], writable,
    folders: folders.map((name) => ({ name, path: `${path}/${name}`, writable: true }))
  };
}
