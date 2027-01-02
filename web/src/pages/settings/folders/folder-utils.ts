import { bytes } from '../../../lib/format';
import type { FolderChange, FolderKey, FolderReport } from './types';

export type FolderText = { key: FolderKey; name: string; job: string; example: string; who: string; does: string; optional?: boolean };

// What each folder is for, in the order of the page.
export const folders: FolderText[] = [
  { key: 'inbox', name: 'Inbox', job: 'Drop prompt files here. They wait until you schedule them, or until a run picks them up.', example: 'fix-login.md', who: 'You and NightAgent write here.', does: 'What happens to a file that ran is set under “When a run starts”.' },
  { key: 'scheduled', name: 'Schedules', job: 'One folder for each prompt that repeats, with its timetable.', example: 'weekly-audit/prompt.md', who: 'You and NightAgent write here.', does: 'Files are read at every run and stay.' },
  { key: 'context', name: 'Shared context', job: 'Reference files that every prompt may read while it runs.', example: 'style-guide.md', who: 'You write here.', does: 'NightAgent only reads. Leave secrets out.', optional: true },
  { key: 'results', name: 'Results', job: 'The answer of every prompt, and the state of every run.', example: '2026-12-24_1700/fix-login.md', who: 'Only NightAgent writes here.', does: 'Files stay until you delete them.' },
  { key: 'responses', name: 'Reports', job: 'The report pages of the steps.', example: '2026-12-24_1700/fix-login.html', who: 'Only NightAgent writes here.', does: 'Files stay until you delete them.' },
  { key: 'projects', name: 'Projects folder', job: 'Where NightAgent makes the folders of new projects. A project keeps its full path, so move this folder only while it is empty.', example: 'web-shop/work', who: 'NightAgent and the prompts of those projects write here.', does: 'It is not made before the first project that NightAgent makes.' },
  { key: 'logs', name: 'NightAgent’s logs', job: 'What NightAgent itself did. The Activity page reads them.', example: 'nightagent-2026-12-24T170000Z.jsonl', who: 'Only NightAgent writes here.', does: 'Old files go as set under Settings › Logs.' }
];
export const historyFolder: FolderText = {
  key: 'archive', name: 'History folder', job: 'One folder for each run, with an exact copy of its prompts.', example: '2026-12-24_1700/fix-login.md',
  who: 'Only NightAgent writes here.', does: 'Copies go after the days set below.'
};
export const dataFolder: FolderText = {
  key: 'share', name: 'Data folder', job: 'Everything NightAgent keeps is in here: waiting prompts, answers, reports, history and logs.', example: '', who: '', does: ''
};
const texts = [dataFolder, ...folders, historyFolder];
export const folderKeys = texts.map((item) => item.key);
export function nameOf(key: FolderKey) { return texts.find((item) => item.key === key)?.name ?? key; }

const states: Record<FolderReport['state'], [tone: string, label: string]> = {
  ready: ['bg-ok', 'Ready'], missing: ['bg-warn', 'Missing'], read_only: ['bg-bad', 'Read-only'], not_folder: ['bg-bad', 'Not a folder'],
  denied: ['bg-bad', 'No access'], no_answer: ['bg-bad', 'No answer'], off_volume: ['bg-bad', 'Outside the volume'], off: ['bg-faint', 'Not used']
};
export function hasError(report: FolderReport) { return report.issues.some((issue) => issue.level === 'error'); }

export function badge(report: FolderReport): { tone: string; label: string } {
  const [tone, label] = states[report.state];
  if (report.key === 'projects' && report.state === 'missing' && !hasError(report)) return { tone: 'bg-faint', label: 'Not made yet' };
  if (report.state === 'ready' && hasError(report)) return { tone: 'bg-bad', label: 'Conflict' };
  if (report.state === 'ready' && report.issues.length) return { tone: 'bg-warn', label: 'Check' };
  return { tone: report.state === 'missing' && hasError(report) ? 'bg-bad' : tone, label };
}

export function entries(count: number, more = false) { return `${count}${more ? '+' : ''} ${count === 1 && !more ? 'entry' : 'entries'}`; }

// The free space matters once for the disk of the Data folder, and for a folder on another one.
export function facts(report: FolderReport): string {
  if (report.state !== 'ready' && report.state !== 'read_only') return '';
  return [
    entries(report.entries, report.more_entries),
    report.free_bytes !== undefined && (report.key === 'share' || report.other_disk) ? `${bytes(report.free_bytes)} free` : '',
    report.other_disk ? 'on another disk' : '',
    report.network ? `network share (${report.network})` : ''
  ].filter(Boolean).join(' · ');
}

export function isFullPath(value: string) { return value.startsWith('/'); }
export function lastName(path: string) { return path.split('/').filter(Boolean).pop() ?? ''; }

// A folder inside the Data folder is stored by its name, so that it follows when the Data folder moves.
export function storedValue(key: FolderKey, path: string, data: string) {
  const root = data.endsWith('/') ? data : `${data}/`;
  return key !== 'share' && path.startsWith(root) ? path.slice(root.length) : path;
}

// History moves with its folder only while the Results folder, which lists the runs, stays.
export function changeNotes(change: FolderChange, resultsMove = false): string[] {
  const notes = change.creates ? ['Save creates the new folder.'] : [];
  if (!change.stays || change.key === 'share') return notes;
  const one = change.stays === 1 && !change.more_entries;
  return [...notes, change.key === 'archive' && !resultsMove
    ? 'At the restart NightAgent copies the past prompts to the new folder. The old folder stays as it is.'
    : `${entries(change.stays, change.more_entries)} ${one ? 'stays' : 'stay'} in the old folder. NightAgent does not move ${one ? 'it' : 'them'}.`];
}
