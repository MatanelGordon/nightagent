import type { Source, SourceDraft, SourceKind, SourceStatus } from '../../lib/sources';

export function clone<T>(value: T): T {
  return JSON.parse(JSON.stringify(value)) as T;
}

export function draftFrom(source: Source): SourceDraft {
  const { builtin: _builtin, environment: _environment, status: _status, ...draft } = clone(source);
  return draft;
}

export function newDraft(kind: SourceKind): SourceDraft {
  return {
    id: '', kind: kind.name, name: '', enabled: true,
    schedule_by_name: false, snapshot: 'move', read_only: false, timeout: '30s',
    fields: Object.fromEntries(kind.fields.map((field) => [field.key, clone(field.default)]))
  };
}

export function connectionKey(draft: SourceDraft): string {
  return JSON.stringify({
    id: draft.id, kind: draft.kind, fields: draft.fields,
    read_only: draft.read_only, timeout: draft.timeout
  });
}

export function relativeAge(value?: string): string {
  if (!value) return 'never';
  const milliseconds = Date.now() - new Date(value).valueOf();
  if (!Number.isFinite(milliseconds) || milliseconds < 0) return 'just now';
  const seconds = Math.floor(milliseconds / 1000);
  if (seconds < 10) return 'just now';
  if (seconds < 60) return `${seconds} s ago`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes} min ago`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours} h ago`;
  return `${Math.floor(hours / 24)} d ago`;
}

export function healthLabel(status: SourceStatus): string {
  return ({ off: 'Off', unknown: 'Not read yet', ok: 'OK', slow: 'Slow', down: 'Down' })[status.health];
}

export function checkLabel(name: string): string {
  return ({
    reach: 'Reach the source', sign_in: 'Sign in', list: 'List waiting prompts',
    write: 'Write a test file', outputs: 'Write to the answers place'
  } as Record<string, string>)[name] ?? name.replaceAll('_', ' ').replace(/^./, (letter) => letter.toUpperCase());
}

export function plural(count: number, singular: string, pluralWord = `${singular}s`): string {
  return `${count} ${count === 1 ? singular : pluralWord}`;
}
