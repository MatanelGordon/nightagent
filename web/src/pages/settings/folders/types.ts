export type FolderKey = 'share' | 'inbox' | 'scheduled' | 'context' | 'results' | 'responses' | 'logs' | 'archive' | 'projects';
export type FolderState = 'ready' | 'missing' | 'read_only' | 'not_folder' | 'denied' | 'no_answer' | 'off_volume' | 'off';
export type FolderIssue = { level: 'error' | 'warning'; text: string };
export type FolderReport = {
  key: FolderKey; value: string; path: string; in_use?: string; environment?: string; state: FolderState;
  entries: number; more_entries?: boolean; free_bytes?: number; network?: string; other_disk?: boolean; can_create?: boolean; issues: FolderIssue[];
};
export type FolderChange = { key: FolderKey; from: string; to: string; follows?: boolean; creates?: boolean; stays: number; more_entries?: boolean };
export type Volume = { path: string; name?: string; host?: string };
export type FoldersView = {
  account: string; restart?: string; container: { runtime: string; volumes: Volume[] } | null;
  folders: FolderReport[]; changes: FolderChange[]; problem?: string;
};
export type Place = { name: string; path: string };
export type BrowseView = {
  path: string; place: string; places: Place[]; folders: { name: string; path: string; writable: boolean }[]; more?: boolean; writable: boolean;
};
export type HistoryStorage = { path: string; keep_days: number; runs: number; prompts: number; bytes: number; partial?: boolean };
// What the save bar has to know about the folders.
export type FoldersState = { blocked: boolean; paths: number };
